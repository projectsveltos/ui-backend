/*
Copyright 2027. projectsveltos.io. All rights reserved.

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

	"github.com/go-logr/logr"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	corev1 "k8s.io/api/core/v1"

	logs "github.com/projectsveltos/libsveltos/lib/logsettings"
)

const (
	compareToolName        = "compare_managed_clusters"
	firstClusterKey        = "firstCluster"
	secondClusterKey       = "secondCluster"
	includeIdenticalKey    = "includeIdentical"
	failedToMarshalMessage = "failed to marshal structured content: %v"
)

// CompareManagedClusters calls the compare_managed_clusters tool and returns what it answers,
// as it is. The answer is not decoded: the dashboard reads it, and a field added to the tool
// reaches the dashboard without a change here.
func CompareManagedClusters(ctx context.Context, url, token string, firstCluster, secondCluster *corev1.ObjectReference,
	includeIdentical bool, logger logr.Logger) (json.RawMessage, error) {

	session, err := connect(ctx, url, token, logger)
	if err != nil {
		logger.V(logs.LogInfo).Info(fmt.Sprintf("failed to connect: %v", err))
		return nil, err
	}
	defer session.Close()

	input := map[string]any{
		firstClusterKey:     clusterReferenceArguments(firstCluster),
		secondClusterKey:    clusterReferenceArguments(secondCluster),
		includeIdenticalKey: includeIdentical,
	}

	result, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      compareToolName,
		Arguments: input,
	})
	if err != nil {
		logger.V(logs.LogInfo).Info(fmt.Sprintf("failed to invoke %s tool: %v", compareToolName, err))
		return nil, err
	}

	if result.IsError {
		return nil, toolError(compareToolName, result.Content, logger)
	}

	if result.StructuredContent == nil {
		logger.V(logs.LogInfo).Info(noStructureContentError)
		return nil, errors.New(noStructureContentError)
	}

	data, err := json.Marshal(result.StructuredContent)
	if err != nil {
		errorMsg := fmt.Sprintf(failedToMarshalMessage, err)
		logger.V(logs.LogInfo).Info(errorMsg)
		return nil, errors.New(errorMsg)
	}

	return json.RawMessage(data), nil
}

func clusterReferenceArguments(clusterRef *corev1.ObjectReference) map[string]any {
	return map[string]any{
		namespaceKey:  clusterRef.Namespace,
		nameKey:       clusterRef.Name,
		kindKey:       clusterRef.Kind,
		apiVersionKey: clusterRef.APIVersion,
	}
}
