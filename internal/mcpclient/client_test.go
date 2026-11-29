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

package mcpclient_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"k8s.io/klog/v2/textlogger"

	"github.com/projectsveltos/ui-backend/internal/mcpclient"
)

// installationResult is what the fake installation_status tool returns.
type installationResult struct {
	IsCorrectlyInstalled bool `json:"is_correctly_installed"`
}

// headerRecorder remembers the Authorization header of every request that reaches the
// MCP server, so a spec can verify that all of them carried the token.
type headerRecorder struct {
	mu          sync.Mutex
	authorizers []string
}

func (r *headerRecorder) record(req *http.Request) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.authorizers = append(r.authorizers, req.Header.Get("Authorization"))
}

func (r *headerRecorder) headers() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.authorizers...)
}

// newMCPServer starts a MCP server exposing installation_status, behind a handler that runs
// before the MCP handler on every request. If toolErr is set, the tool fails with it.
func newMCPServer(before func(w http.ResponseWriter, req *http.Request) bool, toolErr error) *httptest.Server {
	mcpServer := mcp.NewServer(&mcp.Implementation{Name: "fake-sveltos-mcp-server", Version: "1.0.0"}, nil)
	mcp.AddTool(mcpServer, &mcp.Tool{Name: "installation_status", Description: "fake"},
		func(_ context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, installationResult, error) {
			if toolErr != nil {
				return nil, installationResult{}, toolErr
			}
			return nil, installationResult{IsCorrectlyInstalled: true}, nil
		})

	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return mcpServer }, nil)

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if before(w, req) {
			mcpHandler.ServeHTTP(w, req)
		}
	}))
}

var _ = Describe("MCP client token", func() {
	var logger = textlogger.NewLogger(textlogger.NewConfig())

	It("sends the token on every request to the MCP server", func() {
		recorder := &headerRecorder{}
		server := newMCPServer(func(_ http.ResponseWriter, req *http.Request) bool {
			recorder.record(req)
			return true
		}, nil)
		defer server.Close()

		token := "token-" + randomString()
		result, err := mcpclient.CheckInstallation(context.TODO(), server.URL, token, logger)
		Expect(err).To(BeNil())
		Expect(result.IsCorrectlyInstalled).To(BeTrue())

		headers := recorder.headers()
		// initialize, initialized notification, tools/list and tools/call at least
		Expect(len(headers)).To(BeNumerically(">=", 4))
		for i := range headers {
			Expect(headers[i]).To(Equal("Bearer " + token))
		}
	})

	It("returns ErrInvalidToken when the MCP server answers 401", func() {
		server := newMCPServer(func(w http.ResponseWriter, _ *http.Request) bool {
			http.Error(w, "invalid token", http.StatusUnauthorized)
			return false
		}, nil)
		defer server.Close()

		_, err := mcpclient.CheckInstallation(context.TODO(), server.URL, randomString(), logger)
		Expect(err).To(HaveOccurred())
		Expect(err).To(MatchError(mcpclient.ErrInvalidToken))
		Expect(err).ToNot(MatchError(mcpclient.ErrMCPServerUnavailable))
	})

	It("returns ErrMCPServerUnavailable when the MCP server cannot be reached", func() {
		server := newMCPServer(func(http.ResponseWriter, *http.Request) bool { return true }, nil)
		url := server.URL
		server.Close()

		_, err := mcpclient.CheckInstallation(context.TODO(), url, randomString(), logger)
		Expect(err).To(MatchError(mcpclient.ErrMCPServerUnavailable))
	})

	It("returns ErrForbidden with the reason when the tool fails because the caller is not allowed to read", func() {
		reason := `failed to get ClusterSummaries instances: clustersummaries.config.projectsveltos.io is forbidden: ` +
			`User "system:serviceaccount:mgmt:viewer" cannot list resource "clustersummaries" in the namespace "mgmt"`
		server := newMCPServer(func(http.ResponseWriter, *http.Request) bool { return true }, errors.New(reason))
		defer server.Close()

		_, err := mcpclient.CheckInstallation(context.TODO(), server.URL, randomString(), logger)
		Expect(err).To(MatchError(mcpclient.ErrForbidden))
		Expect(err.Error()).To(ContainSubstring(reason))
	})

	It("does not return ErrForbidden when the tool fails for any other reason", func() {
		server := newMCPServer(func(http.ResponseWriter, *http.Request) bool { return true },
			errors.New("cluster not found"))
		defer server.Close()

		_, err := mcpclient.CheckInstallation(context.TODO(), server.URL, randomString(), logger)
		Expect(err).To(HaveOccurred())
		Expect(err).ToNot(MatchError(mcpclient.ErrForbidden))
		Expect(err.Error()).To(ContainSubstring("cluster not found"))
	})
})
