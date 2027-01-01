/*
Copyright 2025. projectsveltos.io. All rights reserved.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package mcpclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/go-logr/logr"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	corev1 "k8s.io/api/core/v1"

	configv1beta1 "github.com/projectsveltos/addon-controller/api/v1beta1"
	logs "github.com/projectsveltos/libsveltos/lib/logsettings"
)

const (
	noStructureContentError = "tool returned no structured content"
	clusterRefKey           = "clusterRef"
	namespaceKey            = "namespace"
	nameKey                 = "name"
	kindKey                 = "kind"
	apiVersionKey           = "apiVersion"

	// forbiddenMarker is part of every Kubernetes API server Forbidden message, for instance:
	// `clustersummaries.config.projectsveltos.io is forbidden: User "x" cannot list resource ...`.
	// The MCP server reports a failed tool as text only, so this is how a denied request is
	// told apart from any other failure.
	forbiddenMarker = " is forbidden: "

	// licenseMarker is the message every MCP tool fails with when the Sveltos license is missing,
	// expired or does not include the MCP feature.
	licenseMarker = "valid Sveltos license is required"
)

var (
	// ErrMCPServerUnavailable indicates the MCP server could not be reached (e.g. it is not
	// deployed, or its Service has no endpoints yet). Callers can use errors.Is to distinguish
	// this from errors returned by the MCP tools themselves.
	ErrMCPServerUnavailable = errors.New("mcp server is not available")

	// ErrInvalidToken indicates the MCP server answered 401 Unauthorized to the bearer token
	// sent with the request. A server not started with --use-bearer-token ignores the token
	// and never returns it. Callers can use errors.Is to tell this apart from
	// ErrMCPServerUnavailable.
	ErrInvalidToken = errors.New("mcp server did not accept the token as valid")

	// ErrForbidden indicates a MCP tool failed because the Kubernetes API server denied the
	// caller access to a resource (only possible when the MCP server runs with
	// --use-bearer-token, so the tool queries the API server with the caller's token). The
	// error message says what the caller is not allowed to do.
	ErrForbidden = errors.New("permission denied")

	// ErrLicenseRequired indicates a MCP tool failed because the Sveltos license is missing,
	// expired or does not include the MCP feature. The MCP server refuses every tool in this
	// case, so the dashboard can tell the user what is needed instead of a generic failure.
	ErrLicenseRequired = errors.New("a Sveltos Enterprise license that includes the MCP feature is required")
)

// bearerTokenTransport adds the caller's token to every request sent to the MCP server
// (initialize included, as the server validates the token on each request) and turns a 401
// answer into ErrInvalidToken. The SDK reports a non-2xx answer only as a status text, so
// this is the one place where the status code is still known.
type bearerTokenTransport struct {
	token string
	base  http.RoundTripper
}

func (t *bearerTokenTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// RoundTrip must not modify the request it is given.
	authorized := req.Clone(req.Context())
	authorized.Header.Set("Authorization", "Bearer "+t.token)

	resp, err := t.base.RoundTrip(authorized)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode == http.StatusUnauthorized {
		resp.Body.Close()
		return nil, ErrInvalidToken
	}

	return resp, nil
}

// contentToString renders MCP tool result content (typically a single TextContent block
// describing an error) as a human-readable string. mcp.Content is an interface with no
// String() method, so formatting it directly with %v prints pointer addresses instead of
// the actual message.
func contentToString(content []mcp.Content) string {
	var parts []string
	for _, c := range content {
		if tc, ok := c.(*mcp.TextContent); ok {
			parts = append(parts, tc.Text)
		}
	}
	if len(parts) == 0 {
		return fmt.Sprintf("%d content block(s)", len(content))
	}
	return strings.Join(parts, "; ")
}

// toolError returns the error for a MCP tool that failed. If the tool failed because the caller
// is not allowed to read a resource, the error wraps ErrForbidden and its message is the reason
// reported by the API server, so it can be shown to the user. If it failed because of the
// license, the error is ErrLicenseRequired.
func toolError(toolName string, content []mcp.Content, logger logr.Logger) error {
	text := contentToString(content)
	logger.V(logs.LogInfo).Info(fmt.Sprintf("MCP %s returned error: %s", toolName, text))

	if strings.Contains(text, licenseMarker) {
		return ErrLicenseRequired
	}

	if strings.Contains(text, forbiddenMarker) {
		return fmt.Errorf("%w: %s", ErrForbidden, text)
	}

	return fmt.Errorf("MCP %s returned error: %s", toolName, text)
}

// connect to Sveltos mcp server. The token is the caller's bearer token: it is always sent,
// the server uses it only when started with --use-bearer-token and ignores it otherwise.
func connect(ctx context.Context, url, token string, logger logr.Logger) (*mcp.ClientSession, error) {
	// Create the URL for the server.
	logger.V(logs.LogInfo).Info(fmt.Sprintf("Connecting to MCP server at %s", url))

	// Create an MCP client.
	client := mcp.NewClient(&mcp.Implementation{
		Name:    "sveltos-client",
		Version: "1.0.0",
	}, nil)

	transport := &mcp.StreamableClientTransport{
		Endpoint:   url,
		HTTPClient: &http.Client{Transport: &bearerTokenTransport{token: token, base: http.DefaultTransport}},
	}

	// Connect to the server.
	session, err := client.Connect(ctx, transport, nil)
	if err != nil {
		logger.V(logs.LogInfo).Info(fmt.Sprintf("failed to connect: %v", err))
		if errors.Is(err, ErrInvalidToken) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %w", ErrMCPServerUnavailable, err)
	}

	logger.V(logs.LogDebug).Info(fmt.Sprintf("Connected to server (session ID: %s)", session.ID()))

	// First, list available tools.
	logger.V(logs.LogDebug).Info("Listing available tools...")
	toolsResult, err := session.ListTools(ctx, nil)
	if err != nil {
		logger.V(logs.LogInfo).Info(fmt.Sprintf("failed to list tool: %v", err))
		return nil, err
	}

	for _, tool := range toolsResult.Tools {
		logger.V(logs.LogInfo).Info(fmt.Sprintf("  - %s: %s\n", tool.Name, tool.Description))
	}

	return session, nil
}

// SveltosInstallationResult reports the outcome of the Sveltos installation verification.
type SveltosInstallationResult struct {
	IsCorrectlyInstalled bool     `json:"is_correctly_installed"`
	Details              []string `json:"details,omitempty"`
}

func CheckInstallation(ctx context.Context, url, token string, logger logr.Logger) (*SveltosInstallationResult, error) {
	session, err := connect(ctx, url, token, logger)
	if err != nil {
		logger.V(logs.LogInfo).Info(fmt.Sprintf("failed to connect: %v", err))
		return nil, err
	}
	defer session.Close()

	result, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "installation_status",
		Arguments: nil,
	})

	if err != nil {
		logger.V(logs.LogInfo).Info(fmt.Sprintf("failed to invoked installation_status tool: %v", err))
		return nil, err
	}

	if result.IsError {
		return nil, toolError("installation_status", result.Content, logger)
	}

	// Check for structured content. It should contain our result.
	if result.StructuredContent == nil {
		errorMsg := noStructureContentError
		logger.V(logs.LogInfo).Info(errorMsg)
		return nil, errors.New(errorMsg)
	}

	// Marshal the StructuredContent to JSON and then unmarshal it into our struct.
	// This is a common pattern for converting `any` to a specific type.
	data, err := json.Marshal(result.StructuredContent)
	if err != nil {
		errorMsg := fmt.Sprintf("failed to marshal structured content: %v", err)
		logger.V(logs.LogInfo).Info(errorMsg)
		return nil, errors.New(errorMsg)
	}

	var installationResult SveltosInstallationResult
	err = json.Unmarshal(data, &installationResult)
	if err != nil {
		return nil, fmt.Errorf("failed to unmarshal structured content: %w", err)
	}

	logger.V(logs.LogInfo).Info(fmt.Sprintf("installation_status result: %v", installationResult))

	// Check the boolean field from the unmarshaled struct to get the result.
	if installationResult.IsCorrectlyInstalled {
		logger.V(logs.LogInfo).Info("Sveltos installation is correct.")
	} else {
		logger.V(logs.LogInfo).Info(fmt.Sprintf("Sveltos installation is incorrect: %v",
			installationResult.Details))
	}

	return &installationResult, nil
}

// DeploymentError represents a single deployment failure for a Sveltos profile.
type DeploymentStatus struct {
	ProfileName   string   `json:"profileName" jsonschema:"The name of the Sveltos profile that is failing"`
	ProfileKind   string   `json:"profileKind" jsonschema:"The profile kind (ClusterProfile vs Profile)"`
	IsSuccessfull bool     `json:"isSuccessful" jsonschema:"Indicates if the profile was deployed without any errors."`
	Causes        []string `json:"causes,omitempty" jsonschema:"The reasons for the deployment failure"`
}

func CheckProfileDeploymentOnCluster(ctx context.Context, url, token string, clusterRef,
	profileRef *corev1.ObjectReference, logger logr.Logger) (*DeploymentStatus, error) {

	session, err := connect(ctx, url, token, logger)
	if err != nil {
		logger.V(logs.LogInfo).Info(fmt.Sprintf("failed to connect: %v", err))
		return nil, err
	}
	defer session.Close()

	input := map[string]any{
		clusterRefKey: map[string]any{
			namespaceKey:  clusterRef.Namespace,
			nameKey:       clusterRef.Name,
			kindKey:       clusterRef.Kind,
			apiVersionKey: clusterRef.APIVersion,
		},
		"profileRef": map[string]any{
			namespaceKey:  profileRef.Namespace,
			nameKey:       profileRef.Name,
			kindKey:       profileRef.Kind,
			apiVersionKey: profileRef.APIVersion,
		},
	}

	result, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "analyze_profile_deployment",
		Arguments: input,
	})

	if err != nil {
		logger.V(logs.LogInfo).Info(fmt.Sprintf("failed to invoked analyze_profile_deployment tool: %v", err))
		return nil, err
	}

	if result.IsError {
		return nil, toolError("analyze_profile_deployment", result.Content, logger)
	}

	// Check for structured content. It should contain our result.
	if result.StructuredContent == nil {
		errorMsg := noStructureContentError
		logger.V(logs.LogInfo).Info(errorMsg)
		return nil, errors.New(errorMsg)
	}

	// Marshal the StructuredContent to JSON and then unmarshal it into our struct.
	// This is a common pattern for converting `any` to a specific type.
	data, err := json.Marshal(result.StructuredContent)
	if err != nil {
		errorMsg := fmt.Sprintf("failed to marshal structured content: %v", err)
		logger.V(logs.LogInfo).Info(errorMsg)
		return nil, errors.New(errorMsg)
	}

	var deploymentResult DeploymentStatus
	err = json.Unmarshal(data, &deploymentResult)
	if err != nil {
		return nil, fmt.Errorf("failed to unmarshal structured content: %w", err)
	}

	logger.V(logs.LogInfo).Info(fmt.Sprintf("analyze_profile_deployment result: %v", deploymentResult))

	profileName := profileRef.Name
	if profileRef.Kind == configv1beta1.ProfileKind {
		profileName = fmt.Sprintf("%s/%s", profileRef.Namespace, profileRef.Name)
	}

	// Check the boolean field from the unmarshaled struct to get the result.
	if len(deploymentResult.Causes) == 0 {
		logger.V(logs.LogInfo).Info(fmt.Sprintf("%s %s is properly deployed on Cluster %s %s/%s",
			profileRef.Kind, profileName,
			clusterRef.Kind, clusterRef.Namespace, clusterRef.Namespace))
	} else {
		logger.V(logs.LogInfo).Info(fmt.Sprintf("%s %s is not properly deployed on Cluster %s %s/%s. Following errors detected: %v",
			profileRef.Kind, profileName,
			clusterRef.Kind, clusterRef.Namespace, clusterRef.Namespace,
			deploymentResult.Causes))
	}

	return &deploymentResult, nil
}

type FailedDeployments struct {
	FailedProfiles []DeploymentStatus `json:"failedProfiles" jsonschema:"List of all profiles failing to deploy or whose deployment has failed."`
}

func CheckClusterDeploymentStatuses(ctx context.Context, url, token string, clusterRef *corev1.ObjectReference,
	logger logr.Logger) (*FailedDeployments, error) {

	session, err := connect(ctx, url, token, logger)
	if err != nil {
		logger.V(logs.LogInfo).Info(fmt.Sprintf("failed to connect: %v", err))
		return nil, err
	}
	defer session.Close()

	input := map[string]any{
		namespaceKey:  clusterRef.Namespace,
		nameKey:       clusterRef.Name,
		kindKey:       clusterRef.Kind,
		apiVersionKey: clusterRef.APIVersion,
	}

	result, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "list_deployement_errors",
		Arguments: input,
	})

	if err != nil {
		logger.V(logs.LogInfo).Info(fmt.Sprintf("failed to invoked list_deployement_errors tool: %v", err))
		return nil, err
	}

	if result.IsError {
		return nil, toolError("list_deployement_errors", result.Content, logger)
	}

	// Check for structured content. It should contain our result.
	if result.StructuredContent == nil {
		errorMsg := noStructureContentError
		logger.V(logs.LogInfo).Info(errorMsg)
		return nil, errors.New(errorMsg)
	}

	// Marshal the StructuredContent to JSON and then unmarshal it into our struct.
	// This is a common pattern for converting `any` to a specific type.
	data, err := json.Marshal(result.StructuredContent)
	if err != nil {
		errorMsg := fmt.Sprintf("failed to marshal structured content: %v", err)
		logger.V(logs.LogInfo).Info(errorMsg)
		return nil, errors.New(errorMsg)
	}

	var deploymentResult FailedDeployments
	err = json.Unmarshal(data, &deploymentResult)
	if err != nil {
		return nil, fmt.Errorf("failed to unmarshal structured content: %w", err)
	}

	logger.V(logs.LogInfo).Info(fmt.Sprintf("analyze_profile_deployment result: %v", deploymentResult))

	if len(deploymentResult.FailedProfiles) == 0 {
		logger.V(logs.LogInfo).Info(fmt.Sprintf("all matching profiles are successfully deployed on cluster %s %s/%s",
			clusterRef.Kind, clusterRef.Namespace, clusterRef.Namespace))
	}

	for i := range deploymentResult.FailedProfiles {
		logger.V(logs.LogInfo).Info(fmt.Sprintf("%s %s is not properly deployed. Following errors detected: %v",
			deploymentResult.FailedProfiles[i].ProfileKind, deploymentResult.FailedProfiles[i].ProfileName,
			deploymentResult.FailedProfiles[i].Causes))
	}

	return &deploymentResult, nil
}

// pipelineIssues is the common shape shared by every pipeline-tracing MCP tool's structured
// result: regardless of how many stage-specific fields the tool reports, callers here only
// ever consume the final Issues list.
type pipelineIssues struct {
	Issues []string `json:"issues,omitempty"`
}

// analyzePipeline invokes a pipeline-tracing MCP tool (analyze_event_deployment_pipeline,
// analyze_classifier_pipeline, ...) for one resource/cluster pair and returns the issues it
// detected. resourceKey/resourceName is the tool-specific identifier argument, e.g.
// ("eventTriggerName", "my-trigger") or ("classifierName", "my-classifier").
func analyzePipeline(ctx context.Context, url, token, toolName, resourceKey, resourceName string,
	clusterRef *corev1.ObjectReference, logger logr.Logger) ([]string, error) {

	session, err := connect(ctx, url, token, logger)
	if err != nil {
		logger.V(logs.LogInfo).Info(fmt.Sprintf("failed to connect: %v", err))
		return nil, err
	}
	defer session.Close()

	input := map[string]any{
		clusterRefKey: map[string]any{
			namespaceKey:  clusterRef.Namespace,
			nameKey:       clusterRef.Name,
			kindKey:       clusterRef.Kind,
			apiVersionKey: clusterRef.APIVersion,
		},
		resourceKey: resourceName,
	}

	result, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      toolName,
		Arguments: input,
	})

	if err != nil {
		logger.V(logs.LogInfo).Info(fmt.Sprintf("failed to invoked %s tool: %v", toolName, err))
		return nil, err
	}

	if result.IsError {
		return nil, toolError(toolName, result.Content, logger)
	}

	// Check for structured content. It should contain our result.
	if result.StructuredContent == nil {
		errorMsg := noStructureContentError
		logger.V(logs.LogInfo).Info(errorMsg)
		return nil, errors.New(errorMsg)
	}

	// Marshal the StructuredContent to JSON and then unmarshal it into our struct.
	// This is a common pattern for converting `any` to a specific type.
	data, err := json.Marshal(result.StructuredContent)
	if err != nil {
		errorMsg := fmt.Sprintf("failed to marshal structured content: %v", err)
		logger.V(logs.LogInfo).Info(errorMsg)
		return nil, errors.New(errorMsg)
	}

	var status pipelineIssues
	if err := json.Unmarshal(data, &status); err != nil {
		errorMsg := fmt.Sprintf("failed to unmarshal %s result: %v", toolName, err)
		logger.V(logs.LogInfo).Info(errorMsg)
		return nil, errors.New(errorMsg)
	}

	logger.V(logs.LogInfo).Info(fmt.Sprintf("%s result: %v", toolName, status))

	if len(status.Issues) == 0 {
		logger.V(logs.LogInfo).Info(fmt.Sprintf("%s successfully processed for cluster %s %s/%s",
			resourceName, clusterRef.Kind, clusterRef.Namespace, clusterRef.Name))
		return []string{}, nil
	}

	for i := range status.Issues {
		logger.V(logs.LogInfo).Info(fmt.Sprintf("Issue: %s", status.Issues[i]))
	}

	return status.Issues, nil
}

func AnalyzeEventPipeline(ctx context.Context, url, token string, clusterRef *corev1.ObjectReference,
	eventTriggerName string, logger logr.Logger) ([]string, error) {

	return analyzePipeline(ctx, url, token, "analyze_event_deployment_pipeline", "eventTriggerName",
		eventTriggerName, clusterRef, logger)
}

func AnalyzeClassifierPipeline(ctx context.Context, url, token string, clusterRef *corev1.ObjectReference,
	classifierName string, logger logr.Logger) ([]string, error) {

	return analyzePipeline(ctx, url, token, "analyze_classifier_pipeline", "classifierName",
		classifierName, clusterRef, logger)
}
