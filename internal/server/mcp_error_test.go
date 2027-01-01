/*
Copyright 2026. projectsveltos.io. All rights reserved.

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

package server_test

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/gin-gonic/gin"

	"github.com/projectsveltos/ui-backend/internal/mcpclient"
	"github.com/projectsveltos/ui-backend/internal/server"
)

var _ = Describe("AbortMCPError", func() {
	It("responds with 503 when the MCP server is unreachable", func() {
		gin.SetMode(gin.TestMode)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)

		server.AbortMCPError(c, mcpclient.ErrMCPServerUnavailable)

		Expect(c.Writer.Status()).To(Equal(http.StatusServiceUnavailable))
	})

	It("responds with 401 when the MCP server did not accept the token", func() {
		gin.SetMode(gin.TestMode)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)

		server.AbortMCPError(c, fmt.Errorf("wrapped: %w", mcpclient.ErrInvalidToken))

		Expect(c.Writer.Status()).To(Equal(http.StatusUnauthorized))
		Expect(w.Body.String()).To(ContainSubstring(mcpclient.ErrInvalidToken.Error()))
	})

	It("responds with 403 and the reason when the caller is not allowed to read a resource", func() {
		gin.SetMode(gin.TestMode)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)

		reason := randomString()
		server.AbortMCPError(c, fmt.Errorf("%w: %s", mcpclient.ErrForbidden, reason))

		Expect(c.Writer.Status()).To(Equal(http.StatusForbidden))
		Expect(w.Body.String()).To(ContainSubstring(reason))
	})

	It("responds with 402 and the code license_required when the license is missing", func() {
		gin.SetMode(gin.TestMode)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)

		server.AbortMCPError(c, fmt.Errorf("wrapped: %w", mcpclient.ErrLicenseRequired))

		Expect(c.Writer.Status()).To(Equal(http.StatusPaymentRequired))
		Expect(w.Body.String()).To(ContainSubstring(`"code":"license_required"`))
		Expect(w.Body.String()).To(ContainSubstring(mcpclient.ErrLicenseRequired.Error()))
	})

	It("responds with 500 for any other error", func() {
		gin.SetMode(gin.TestMode)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)

		server.AbortMCPError(c, errors.New(randomString()))

		Expect(c.Writer.Status()).To(Equal(http.StatusInternalServerError))
	})
})

var _ = Describe("AbortForbidden", func() {
	It("responds with 403, never 401, and the reason in the body", func() {
		gin.SetMode(gin.TestMode)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)

		reason := randomString()
		server.AbortForbidden(c, reason)

		// the dashboard sends the user to the login page on a 401
		Expect(c.Writer.Status()).To(Equal(http.StatusForbidden))
		Expect(w.Body.String()).To(ContainSubstring(reason))
		Expect(c.IsAborted()).To(BeTrue())
	})
})
