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

package server

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	corev1 "k8s.io/api/core/v1"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"

	libsveltosv1beta1 "github.com/projectsveltos/libsveltos/api/v1beta1"
)

const (
	firstClusterPrefix  = "first"
	secondClusterPrefix = "second"

	// licenseRequiredCode is sent in the body of a 402 answer, so the dashboard can tell a missing
	// license from any other failure without reading the message.
	licenseRequiredCode = "license_required"
	codeKey             = "code"
)

// clusterQuery identifies a cluster given in the query of a request.
type clusterQuery struct {
	namespace   string
	name        string
	clusterType libsveltosv1beta1.ClusterType
}

func (q clusterQuery) String() string {
	return fmt.Sprintf("%s:%s/%s", q.clusterType, q.namespace, q.name)
}

// objectReference returns the reference the MCP tools take for the cluster.
func (q clusterQuery) objectReference() *corev1.ObjectReference {
	if q.clusterType == libsveltosv1beta1.ClusterTypeSveltos {
		return &corev1.ObjectReference{
			Kind:       libsveltosv1beta1.SveltosClusterKind,
			APIVersion: libsveltosv1beta1.GroupVersion.String(),
			Namespace:  q.namespace,
			Name:       q.name,
		}
	}

	return &corev1.ObjectReference{
		Kind:       clusterv1.ClusterKind,
		APIVersion: clusterv1.GroupVersion.String(),
		Namespace:  q.namespace,
		Name:       q.name,
	}
}

// getClusterQuery reads the cluster whose parameters start with prefix: <prefix>Namespace, <prefix>Name
// and <prefix>Type (Sveltos or Capi). The error says which parameter is missing or wrong.
func getClusterQuery(c *gin.Context, prefix string) (clusterQuery, error) {
	query := clusterQuery{
		namespace: c.Query(prefix + "Namespace"),
		name:      c.Query(prefix + "Name"),
	}

	if query.namespace == "" {
		return clusterQuery{}, fmt.Errorf("%sNamespace is required", prefix)
	}
	if query.name == "" {
		return clusterQuery{}, fmt.Errorf("%sName is required", prefix)
	}

	queryType := c.Query(prefix + "Type")
	switch {
	case strings.EqualFold(queryType, string(libsveltosv1beta1.ClusterTypeSveltos)):
		query.clusterType = libsveltosv1beta1.ClusterTypeSveltos
	case strings.EqualFold(queryType, string(libsveltosv1beta1.ClusterTypeCapi)):
		query.clusterType = libsveltosv1beta1.ClusterTypeCapi
	case queryType == "":
		return clusterQuery{}, fmt.Errorf("%sType is required", prefix)
	default:
		return clusterQuery{}, fmt.Errorf("%sType is incorrect", prefix)
	}

	return query, nil
}

// getCompareClustersQuery reads the two clusters to compare and whether to list what is identical too.
func getCompareClustersQuery(c *gin.Context) (first, second clusterQuery, includeIdentical bool, err error) {
	first, err = getClusterQuery(c, firstClusterPrefix)
	if err != nil {
		return clusterQuery{}, clusterQuery{}, false, err
	}

	second, err = getClusterQuery(c, secondClusterPrefix)
	if err != nil {
		return clusterQuery{}, clusterQuery{}, false, err
	}

	if first == second {
		return clusterQuery{}, clusterQuery{}, false, errors.New("the two clusters to compare must be different")
	}

	if value := c.Query("includeIdentical"); value != "" {
		includeIdentical, err = strconv.ParseBool(value)
		if err != nil {
			return clusterQuery{}, clusterQuery{}, false, errors.New("includeIdentical must be true or false")
		}
	}

	return first, second, includeIdentical, nil
}
