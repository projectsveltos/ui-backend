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

package mcpclient_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/klog/v2/textlogger"

	"github.com/projectsveltos/ui-backend/internal/mcpclient"
)

const (
	fakeServerName           = "fake-sveltos-mcp-server"
	fakeServerVersion        = "1.0.0"
	fakeToolDescription      = "fake"
	summaryKey               = "summary"
	apiVersionKey            = "apiVersion"
	kindKey                  = "kind"
	nameKey                  = "name"
	namespaceKey             = "namespace"
	sveltosClusterKind       = "SveltosCluster"
	sveltosClusterAPIVersion = "lib.projectsveltos.io/v1beta1"
)

// compareArguments are the arguments the fake compare_managed_clusters tool was called with.
type compareArguments struct {
	FirstCluster     map[string]string `json:"firstCluster"`
	SecondCluster    map[string]string `json:"secondCluster"`
	IncludeIdentical bool              `json:"includeIdentical"`
}

// newCompareServer starts a MCP server exposing compare_managed_clusters. The tool answers with
// answer, or fails with toolErr when it is set. The arguments of the last call are stored in received.
func newCompareServer(answer map[string]any, toolErr error, received *compareArguments) *httptest.Server {
	mcpServer := mcp.NewServer(&mcp.Implementation{Name: fakeServerName, Version: fakeServerVersion}, nil)
	mcp.AddTool(mcpServer, &mcp.Tool{Name: "compare_managed_clusters", Description: fakeToolDescription},
		func(_ context.Context, _ *mcp.CallToolRequest, in compareArguments) (*mcp.CallToolResult, map[string]any, error) {
			*received = in
			if toolErr != nil {
				return nil, nil, toolErr
			}
			return nil, answer, nil
		})

	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return mcpServer }, nil)
	return httptest.NewServer(mcpHandler)
}

func sveltosCluster(namespace, name string) *corev1.ObjectReference {
	return &corev1.ObjectReference{
		Namespace:  namespace,
		Name:       name,
		Kind:       sveltosClusterKind,
		APIVersion: sveltosClusterAPIVersion,
	}
}

var _ = Describe("CompareManagedClusters", func() {
	var logger = textlogger.NewLogger(textlogger.NewConfig())

	It("sends the two clusters and includeIdentical to the tool", func() {
		var received compareArguments
		server := newCompareServer(map[string]any{summaryKey: map[string]any{}}, nil, &received)
		defer server.Close()

		_, err := mcpclient.CompareManagedClusters(context.TODO(), server.URL, randomString(),
			sveltosCluster("fleet", "prod-a"), sveltosCluster("other", "prod-b"), true, logger)
		Expect(err).To(BeNil())

		Expect(received.FirstCluster).To(Equal(map[string]string{
			namespaceKey: "fleet", nameKey: "prod-a", kindKey: sveltosClusterKind, apiVersionKey: sveltosClusterAPIVersion,
		}))
		Expect(received.SecondCluster).To(Equal(map[string]string{
			namespaceKey: "other", nameKey: "prod-b", kindKey: sveltosClusterKind, apiVersionKey: sveltosClusterAPIVersion,
		}))
		Expect(received.IncludeIdentical).To(BeTrue())
	})

	It("returns the answer of the tool as it is, fields it does not know included", func() {
		var received compareArguments
		answer := map[string]any{
			summaryKey: map[string]any{"totalDifferences": 3},
			"profiles": []any{map[string]any{"name": "ingress", "aFieldAddedLater": "kept"}},
		}
		server := newCompareServer(answer, nil, &received)
		defer server.Close()

		result, err := mcpclient.CompareManagedClusters(context.TODO(), server.URL, randomString(),
			sveltosCluster("fleet", "prod-a"), sveltosCluster("fleet", "prod-b"), false, logger)
		Expect(err).To(BeNil())

		expected, err := json.Marshal(answer)
		Expect(err).To(BeNil())
		Expect(result).To(MatchJSON(expected))
		Expect(received.IncludeIdentical).To(BeFalse())
	})

	It("returns ErrLicenseRequired when the tool refuses because of the license", func() {
		var received compareArguments
		server := newCompareServer(nil, errors.New("valid Sveltos license is required"), &received)
		defer server.Close()

		_, err := mcpclient.CompareManagedClusters(context.TODO(), server.URL, randomString(),
			sveltosCluster("fleet", "prod-a"), sveltosCluster("fleet", "prod-b"), false, logger)
		Expect(err).To(MatchError(mcpclient.ErrLicenseRequired))
		Expect(err).ToNot(MatchError(mcpclient.ErrForbidden))
	})

	It("returns ErrForbidden with the reason when the caller cannot read what the tool needs", func() {
		var received compareArguments
		reason := `configmaps is forbidden: User "viewer" cannot get resource "configmaps"`
		server := newCompareServer(nil, errors.New(reason), &received)
		defer server.Close()

		_, err := mcpclient.CompareManagedClusters(context.TODO(), server.URL, randomString(),
			sveltosCluster("fleet", "prod-a"), sveltosCluster("fleet", "prod-b"), false, logger)
		Expect(err).To(MatchError(mcpclient.ErrForbidden))
		Expect(err.Error()).To(ContainSubstring(reason))
		Expect(err).ToNot(MatchError(mcpclient.ErrLicenseRequired))
	})

	It("returns ErrInvalidToken when the MCP server does not accept the token", func() {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "invalid token", http.StatusUnauthorized)
		}))
		defer server.Close()

		_, err := mcpclient.CompareManagedClusters(context.TODO(), server.URL, randomString(),
			sveltosCluster("fleet", "prod-a"), sveltosCluster("fleet", "prod-b"), false, logger)
		Expect(err).To(MatchError(mcpclient.ErrInvalidToken))
	})
})
