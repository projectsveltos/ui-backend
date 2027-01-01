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

package server_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/gin-gonic/gin"

	libsveltosv1beta1 "github.com/projectsveltos/libsveltos/api/v1beta1"
	"github.com/projectsveltos/ui-backend/internal/server"
)

// compareContext returns a gin context for a request with the given query.
func compareContext(query url.Values) *gin.Context {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequestWithContext(context.TODO(), http.MethodGet,
		"/compareClusters?"+query.Encode(), http.NoBody)
	return c
}

const (
	fleetNamespace   = "fleet"
	sveltosType      = "Sveltos"
	firstNamespaceP  = "firstNamespace"
	firstNameParam   = "firstName"
	firstTypeParam   = "firstType"
	secondNameParam  = "secondName"
	secondTypeParam  = "secondType"
	secondNamespaceP = "secondNamespace"
)

func compareQuery() url.Values {
	return url.Values{
		firstNamespaceP: {fleetNamespace}, firstNameParam: {"prod-a"}, firstTypeParam: {sveltosType},
		secondNamespaceP: {fleetNamespace}, secondNameParam: {"prod-b"}, secondTypeParam: {sveltosType},
	}
}

var _ = Describe("Compare clusters request", func() {
	It("reads the two clusters and leaves includeIdentical false when it is not given", func() {
		first, second, includeIdentical, err := server.GetCompareClustersQuery(compareContext(compareQuery()))
		Expect(err).To(BeNil())
		Expect(first.Namespace()).To(Equal(fleetNamespace))
		Expect(first.Name()).To(Equal("prod-a"))
		Expect(first.ClusterType()).To(Equal(libsveltosv1beta1.ClusterTypeSveltos))
		Expect(second.Name()).To(Equal("prod-b"))
		Expect(includeIdentical).To(BeFalse())
	})

	It("reads includeIdentical", func() {
		query := compareQuery()
		query.Set("includeIdentical", "true")
		_, _, includeIdentical, err := server.GetCompareClustersQuery(compareContext(query))
		Expect(err).To(BeNil())
		Expect(includeIdentical).To(BeTrue())
	})

	It("accepts clusters of different types", func() {
		query := compareQuery()
		query.Set(secondTypeParam, "capi")
		first, second, _, err := server.GetCompareClustersQuery(compareContext(query))
		Expect(err).To(BeNil())
		Expect(first.ClusterType()).To(Equal(libsveltosv1beta1.ClusterTypeSveltos))
		Expect(second.ClusterType()).To(Equal(libsveltosv1beta1.ClusterTypeCapi))
	})

	It("says which parameter is missing or wrong", func() {
		for _, parameter := range []string{firstNamespaceP, firstNameParam, firstTypeParam,
			secondNamespaceP, secondNameParam, secondTypeParam} {

			query := compareQuery()
			query.Del(parameter)
			_, _, _, err := server.GetCompareClustersQuery(compareContext(query))
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring(parameter))
		}

		query := compareQuery()
		query.Set(secondTypeParam, "unknown")
		_, _, _, err := server.GetCompareClustersQuery(compareContext(query))
		Expect(err).To(MatchError(ContainSubstring("secondType is incorrect")))

		query = compareQuery()
		query.Set("includeIdentical", "maybe")
		_, _, _, err = server.GetCompareClustersQuery(compareContext(query))
		Expect(err).To(MatchError(ContainSubstring("includeIdentical")))
	})

	It("refuses to compare a cluster with itself", func() {
		query := compareQuery()
		query.Set(secondNameParam, "prod-a")
		_, _, _, err := server.GetCompareClustersQuery(compareContext(query))
		Expect(err).To(MatchError(ContainSubstring("must be different")))
	})

	It("compares two clusters with the same name in different namespaces", func() {
		query := compareQuery()
		query.Set(secondNameParam, "prod-a")
		query.Set(secondNamespaceP, "other")
		_, _, _, err := server.GetCompareClustersQuery(compareContext(query))
		Expect(err).To(BeNil())
	})

	It("builds the reference the MCP tool takes, for each cluster type", func() {
		query := compareQuery()
		query.Set(secondTypeParam, "Capi")
		first, second, _, err := server.GetCompareClustersQuery(compareContext(query))
		Expect(err).To(BeNil())

		Expect(first.ObjectReference().Kind).To(Equal(libsveltosv1beta1.SveltosClusterKind))
		Expect(first.ObjectReference().APIVersion).To(Equal(libsveltosv1beta1.GroupVersion.String()))
		Expect(second.ObjectReference().Kind).To(Equal("Cluster"))
		Expect(second.ObjectReference().APIVersion).To(HavePrefix("cluster.x-k8s.io/"))
		Expect(second.ObjectReference().Namespace).To(Equal(fleetNamespace))
		Expect(second.ObjectReference().Name).To(Equal("prod-b"))
	})
})
