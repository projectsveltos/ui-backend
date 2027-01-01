/*
Copyright 2024. projectsveltos.io. All rights reserved.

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
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/labels"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"

	configv1beta1 "github.com/projectsveltos/addon-controller/api/v1beta1"
	libsveltosv1beta1 "github.com/projectsveltos/libsveltos/api/v1beta1"
	logs "github.com/projectsveltos/libsveltos/lib/logsettings"
	libsveltosset "github.com/projectsveltos/libsveltos/lib/set"
	"github.com/projectsveltos/ui-backend/internal/mcpclient"
)

const (
	maxItems                 = 6
	namespaceRequiredError   = "namespace is required"
	clusterNameRequiredError = "cluster name is required"
	nameRequiredError        = "name is required"
	errorKey                 = "error"
)

type Token struct {
	Value string `json:"token,omitempty"`
}

func getMCPServerURL() string {
	domain := os.Getenv("KUBERNETES_CLUSTER_DOMAIN")
	if domain == "" {
		domain = "cluster.local"
	}
	return fmt.Sprintf("http://mcp-server.projectsveltos.svc.%s", domain)
}

var (
	ginLogger logr.Logger

	getManagedCAPIClusters = func(c *gin.Context) {
		ginLogger.V(logs.LogDebug).Info("get managed ClusterAPI Clusters")

		manager := GetManagerInstance()

		// ClusterAPI is optional; treat a missing Cluster CRD as zero CAPI clusters
		// rather than an error.
		installed, err := manager.isCAPIInstalled(c.Request.Context())
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to check for ClusterAPI CRD: %v", err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}
		if !installed {
			c.JSON(http.StatusOK, ClusterResult{
				TotalClusters:   0,
				ManagedClusters: []ManagedCluster{},
			})
			return
		}

		limit, skip := getLimitAndSkipFromQuery(c)
		ginLogger.V(logs.LogDebug).Info(fmt.Sprintf("limit %d skip %d", limit, skip))
		filters, err := getClusterFiltersFromQuery(c)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("bad request %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusBadRequest, err)
			return
		}
		ginLogger.V(logs.LogDebug).Info(fmt.Sprintf("filters: namespace %q name %q labels %q",
			filters.Namespace, filters.Name, filters.labelSelector))

		user, groups, err := validateToken(c)
		if err != nil {
			_ = c.AbortWithError(http.StatusUnauthorized, err)
			return
		}

		canListAll, err := manager.canListCAPIClusters(user, groups)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to verify permissions %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}

		clusters, err := manager.GetManagedCAPIClusters(c.Request.Context(), canListAll, user, groups)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to verify permissions %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}

		managedClusterData := getManagedClusterData(clusters, filters, manager, libsveltosv1beta1.ClusterTypeCapi)
		sort.Sort(managedClusterData)

		result, err := getClustersInRange(managedClusterData, limit, skip)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("bad request %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusBadRequest, err)
			return
		}

		response := ClusterResult{
			TotalClusters:   len(managedClusterData),
			ManagedClusters: result,
		}

		// Return JSON response
		c.JSON(http.StatusOK, response)
	}

	getManagedSveltosClusters = func(c *gin.Context) {
		ginLogger.V(logs.LogDebug).Info("get managed SveltosClusters")

		limit, skip := getLimitAndSkipFromQuery(c)
		ginLogger.V(logs.LogDebug).Info(fmt.Sprintf("limit %d skip %d", limit, skip))
		filters, err := getClusterFiltersFromQuery(c)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("bad request %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusBadRequest, err)
			return
		}
		ginLogger.V(logs.LogDebug).Info(fmt.Sprintf("filters: namespace %q name %q labels %q",
			filters.Namespace, filters.Name, filters.labelSelector))

		user, groups, err := validateToken(c)
		if err != nil {
			_ = c.AbortWithError(http.StatusUnauthorized, err)
			return
		}

		manager := GetManagerInstance()

		canListAll, err := manager.canListSveltosClusters(user, groups)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to verify permissions %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}

		clusters, err := manager.GetManagedSveltosClusters(c.Request.Context(), canListAll, user, groups)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to verify permissions %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}

		managedClusterData := getManagedClusterData(clusters, filters, manager, libsveltosv1beta1.ClusterTypeSveltos)
		sort.Sort(managedClusterData)

		result, err := getClustersInRange(managedClusterData, limit, skip)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("bad request %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusBadRequest, err)
			return
		}

		response := ClusterResult{
			TotalClusters:   len(managedClusterData),
			ManagedClusters: result,
		}

		// Return JSON response
		c.JSON(http.StatusOK, response)
	}

	getDeployedHelmCharts = func(c *gin.Context) {
		ginLogger.V(logs.LogDebug).Info("get deployed HelmCharts")

		namespace, name, clusterType := getClusterFromQuery(c)
		ginLogger.V(logs.LogDebug).Info(fmt.Sprintf("cluster %s:%s/%s", clusterType, namespace, name))

		limit, skip := getLimitAndSkipFromQuery(c)
		ginLogger.V(logs.LogDebug).Info(fmt.Sprintf("limit %d skip %d", limit, skip))

		helmFilters := getHelmFiltersFromQuery(c)
		ginLogger.V(logs.LogDebug).Info(fmt.Sprintf("helm filters: namespace %q name %q",
			helmFilters.ReleaseNamespace, helmFilters.ReleaseName))

		user, groups, err := validateToken(c)
		if err != nil {
			_ = c.AbortWithError(http.StatusUnauthorized, err)
			return
		}

		manager := GetManagerInstance()

		canGetCluster, err := manager.canGetCluster(namespace, name, user, groups, clusterType)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to verify permissions %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}

		if !canGetCluster {
			abortForbidden(c, "no permissions to access this cluster")
			return
		}

		helmCharts, err := manager.getHelmChartsForCluster(c.Request.Context(),
			namespace, name, clusterType, helmFilters)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("bad request %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusBadRequest, err)
			return
		}
		sort.Slice(helmCharts, func(i, j int) bool {
			return sortHelmCharts(helmCharts, i, j)
		})

		result, err := getHelmReleaseInRange(helmCharts, limit, skip)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("bad request %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusBadRequest, err)
			return
		}

		response := HelmReleaseResult{
			TotalHelmReleases: len(helmCharts),
			HelmReleases:      result,
		}

		// Return JSON response
		c.JSON(http.StatusOK, response)
	}

	getDeployedResources = func(c *gin.Context) {
		ginLogger.V(logs.LogDebug).Info("get deployed Kubernetes resources")

		namespace, name, clusterType := getClusterFromQuery(c)
		ginLogger.V(logs.LogDebug).Info(fmt.Sprintf("cluster %s:%s/%s", clusterType, namespace, name))

		limit, skip := getLimitAndSkipFromQuery(c)
		ginLogger.V(logs.LogDebug).Info(fmt.Sprintf("limit %d skip %d", limit, skip))

		resourceFilters := getResourceFiltersFromQuery(c)
		ginLogger.V(logs.LogDebug).Info(fmt.Sprintf("helm filters: kind: %q namespace %q name %q",
			resourceFilters.Kind, resourceFilters.Namespace, resourceFilters.Name))

		user, groups, err := validateToken(c)
		if err != nil {
			_ = c.AbortWithError(http.StatusUnauthorized, err)
			return
		}

		manager := GetManagerInstance()

		canGetCluster, err := manager.canGetCluster(namespace, name, user, groups, clusterType)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to verify permissions %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}

		if !canGetCluster {
			abortForbidden(c, "no permissions to access this cluster")
			return
		}

		resources, err := manager.getResourcesForCluster(c.Request.Context(),
			namespace, name, clusterType, resourceFilters)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("bad request %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusBadRequest, err)
			return
		}
		sort.Slice(resources, func(i, j int) bool {
			return sortResources(resources, i, j)
		})

		result, err := getResourcesInRange(resources, limit, skip)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("bad request %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusBadRequest, err)
			return
		}

		response := ResourceResult{
			TotalResources: len(resources),
			Resources:      result,
		}

		// Return JSON response
		c.JSON(http.StatusOK, response)
	}

	getClusterStatus = func(c *gin.Context) {
		ginLogger.V(logs.LogDebug).Info("get list of profiles (and their status) matching a cluster")

		namespace, name, clusterType := getClusterFromQuery(c)
		ginLogger.V(logs.LogDebug).Info(fmt.Sprintf("cluster %s:%s/%s", clusterType, namespace, name))

		failedOnly := getFailedOnlyFromQuery(c)
		limit, skip := getLimitAndSkipFromQuery(c)
		ginLogger.V(logs.LogDebug).Info(fmt.Sprintf("limit %d skip %d", limit, skip))
		ginLogger.V(logs.LogDebug).Info(fmt.Sprintf("failed %t", failedOnly))

		filters := getProfileFiltersFromQuery(c)
		ginLogger.V(logs.LogDebug).Info(fmt.Sprintf("filters: kind %q namespace %q name %q",
			filters.Kind, filters.Namespace, filters.Name))

		user, groups, err := validateToken(c)
		if err != nil {
			_ = c.AbortWithError(http.StatusUnauthorized, err)
			return
		}

		manager := GetManagerInstance()

		canGetCluster, err := manager.canGetCluster(namespace, name, user, groups, clusterType)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to verify permissions %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}

		if !canGetCluster {
			abortForbidden(c, "no permissions to access this cluster")
			return
		}

		clusterProfileStatuses := manager.GetClusterProfileStatusesByCluster(&namespace, &name, clusterType)

		flattenedProfileStatuses := flattenProfileStatuses(clusterProfileStatuses, failedOnly, filters)
		sort.Slice(flattenedProfileStatuses, func(i, j int) bool {
			return sortClusterProfileStatus(flattenedProfileStatuses, i, j)
		})

		result, err := getFlattenedProfileStatusesInRange(flattenedProfileStatuses, limit, skip)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("bad request %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusBadRequest, err)
			return
		}

		health := manager.GetClusterHealth(clusterType, namespace, name)
		setProfileHealthStatus(result, profileHealthStates(&health))

		c.JSON(http.StatusOK, gin.H{
			"totalResources": len(flattenedProfileStatuses),
			"profiles":       result,
		})
	}

	getPendingFeatures = func(c *gin.Context) {
		ginLogger.V(logs.LogDebug).Info("get features of a cluster with changes not deployed yet")

		namespace, name, clusterType := getClusterFromQuery(c)
		if clusterType == "" {
			// getClusterFromQuery already wrote the error
			return
		}
		ginLogger.V(logs.LogDebug).Info(fmt.Sprintf("cluster %s:%s/%s", clusterType, namespace, name))

		user, groups, err := validateToken(c)
		if err != nil {
			_ = c.AbortWithError(http.StatusUnauthorized, err)
			return
		}

		manager := GetManagerInstance()

		canGetCluster, err := manager.canGetCluster(namespace, name, user, groups, clusterType)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to verify permissions %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}

		if !canGetCluster {
			abortForbidden(c, "no permissions to access this cluster")
			return
		}

		clusterProfileStatuses := manager.GetClusterProfileStatusesByCluster(&namespace, &name, clusterType)

		c.JSON(http.StatusOK, getPendingFeaturesResult(clusterProfileStatuses))
	}

	getClusterHealth = func(c *gin.Context) {
		ginLogger.V(logs.LogDebug).Info("get not healthy resources of a cluster")

		namespace, name, clusterType := getClusterFromQuery(c)
		ginLogger.V(logs.LogDebug).Info(fmt.Sprintf("cluster %s:%s/%s", clusterType, namespace, name))

		limit, skip := getLimitAndSkipFromQuery(c)
		ginLogger.V(logs.LogDebug).Info(fmt.Sprintf("limit %d skip %d", limit, skip))

		profileFilters := getProfileFiltersFromQuery(c)
		resourceFilters := getResourceFiltersFromQuery(c)
		ginLogger.V(logs.LogDebug).Info(fmt.Sprintf("filters: profile kind %q namespace %q name %q, "+
			"resource kind %q namespace %q name %q",
			profileFilters.Kind, profileFilters.Namespace, profileFilters.Name,
			resourceFilters.Kind, resourceFilters.Namespace, resourceFilters.Name))

		user, groups, err := validateToken(c)
		if err != nil {
			_ = c.AbortWithError(http.StatusUnauthorized, err)
			return
		}

		manager := GetManagerInstance()

		canGetCluster, err := manager.canGetCluster(namespace, name, user, groups, clusterType)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to verify permissions %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}

		if !canGetCluster {
			abortForbidden(c, "no permissions to access this cluster")
			return
		}

		result, err := manager.getClusterHealthResult(clusterType, namespace, name,
			profileFilters, resourceFilters, limit, skip)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("bad request %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusBadRequest, err)
			return
		}

		c.JSON(http.StatusOK, result)
	}

	getProfiles = func(c *gin.Context) {
		ginLogger.V(logs.LogDebug).Info("get managed ClusterProfiles/Profiles")

		filters := getProfileFiltersFromQuery(c)
		ginLogger.V(logs.LogDebug).Info(fmt.Sprintf("filters: kind %q namespace %q name %q dryRun: %t",
			filters.Kind, filters.Namespace, filters.Name, filters.DryRun))

		user, groups, err := validateToken(c)
		if err != nil {
			_ = c.AbortWithError(http.StatusUnauthorized, err)
			return
		}

		manager := GetManagerInstance()

		canListClusterProfiles, err := manager.canListClusterProfiles(user, groups)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to verify permissions %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}

		canListProfiles, err := manager.canListProfiles(user, groups)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to verify permissions %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}

		profiles, err := manager.GetProfiles(c.Request.Context(), canListClusterProfiles, canListProfiles, user, groups)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to verify permissions %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}

		profileData := getProfileData(profiles, filters)
		for k := range profileData {
			sort.Sort(profileData[k])
		}

		response := map[int32]ProfileResult{}
		for k := range profileData {
			response[k] = ProfileResult{
				TotalProfiles: len(profileData[k]),
				Profiles:      profileData[k],
			}
		}

		// Return JSON response
		c.JSON(http.StatusOK, response)
	}

	getProfile = func(c *gin.Context) {
		ginLogger.V(logs.LogDebug).Info("get a ClusterProfile/Profile")

		filters := getProfileFiltersFromQuery(c)
		ginLogger.V(logs.LogDebug).Info(fmt.Sprintf("filters: kind %q namespace %q name %q",
			filters.Kind, filters.Namespace, filters.Name))

		if filters.Kind != configv1beta1.ClusterProfileKind &&
			filters.Kind != configv1beta1.ProfileKind {
			msg := fmt.Sprintf("supported kinds are %q and %q",
				configv1beta1.ClusterProfileKind, configv1beta1.ProfileKind)
			ginLogger.V(logs.LogInfo).Info(msg)
			_ = c.AbortWithError(http.StatusBadRequest, errors.New(msg))
		}

		if filters.Kind == configv1beta1.ProfileKind {
			if filters.Namespace == "" {
				msg := fmt.Sprintf("namespace is required for %q", configv1beta1.ProfileKind)
				ginLogger.V(logs.LogInfo).Info(msg)
				_ = c.AbortWithError(http.StatusBadRequest, errors.New(msg))
			}
		}

		if filters.Name == "" {
			msg := "profile name is required"
			ginLogger.V(logs.LogInfo).Info(msg)
			_ = c.AbortWithError(http.StatusBadRequest, errors.New(msg))
		}

		user, groups, err := validateToken(c)
		if err != nil {
			_ = c.AbortWithError(http.StatusBadRequest, err)
			return
		}

		manager := GetManagerInstance()

		var canGetResource bool
		if filters.Kind == configv1beta1.ClusterProfileKind {
			canGetResource, err = manager.canGetClusterProfile(filters.Name, user, groups)
		} else {
			canGetResource, err = manager.canGetProfile(filters.Namespace, filters.Name, user, groups)
		}

		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to verify permissions %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}
		if !canGetResource {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("user does not have permission to access resource. URI: %s", c.Request.URL))
			abortForbidden(c, "no permissions to access this resource")
			return
		}

		profileRef := &corev1.ObjectReference{
			Kind:       filters.Kind,
			APIVersion: configv1beta1.GroupVersion.String(),
			Namespace:  filters.Namespace,
			Name:       filters.Name,
		}

		profileInfo := manager.GetProfile(profileRef)

		if reflect.DeepEqual(profileInfo, ProfileInfo{}) {
			c.JSON(http.StatusOK, "")
		}

		spec, matchingClusters, rollout, err := manager.getProfileSpecAndMatchingClusters(c.Request.Context(), profileRef, user, groups)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to get profile instance. %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}

		result := Profile{
			Kind:             profileRef.Kind,
			Namespace:        profileRef.Namespace,
			Name:             profileRef.Name,
			Spec:             *spec,
			MatchingClusters: matchingClusters,
			Rollout:          rollout,
			Dependencies:     transformSetToSlice(profileInfo.Dependencies),
			Dependents:       transformSetToSlice(profileInfo.Dependents),
		}

		// Return JSON response
		c.JSON(http.StatusOK, result)
	}

	getPromotions = func(c *gin.Context) {
		ginLogger.V(logs.LogDebug).Info("get ClusterPromotions")

		nameFilter := getPromotionFilterFromQuery(c)
		ginLogger.V(logs.LogDebug).Info(fmt.Sprintf("filters: name %q", nameFilter))

		user, groups, err := validateToken(c)
		if err != nil {
			_ = c.AbortWithError(http.StatusUnauthorized, err)
			return
		}

		manager := GetManagerInstance()

		canListAll, err := manager.canGetClusterPromotions(user, groups)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to verify permissions %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}

		result, err := manager.getPromotions(c.Request.Context(), canListAll, nameFilter, user, groups)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to get ClusterPromotions %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}

		c.JSON(http.StatusOK, result)
	}

	getPromotion = func(c *gin.Context) {
		ginLogger.V(logs.LogDebug).Info("get a ClusterPromotion")

		name := c.Query("name")
		if name == "" {
			msg := "promotion name is required"
			ginLogger.V(logs.LogInfo).Info(msg)
			_ = c.AbortWithError(http.StatusBadRequest, errors.New(msg))
			return
		}

		user, groups, err := validateToken(c)
		if err != nil {
			_ = c.AbortWithError(http.StatusUnauthorized, err)
			return
		}

		manager := GetManagerInstance()

		canGet, err := manager.canGetClusterPromotion(name, user, groups)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to verify permissions %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}
		if !canGet {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("user does not have permission to access resource. URI: %s", c.Request.URL))
			abortForbidden(c, "no permissions to access this ClusterPromotion")
			return
		}

		details, err := manager.getPromotionDetails(c.Request.Context(), name)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to get ClusterPromotion %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}
		if details == nil {
			c.AbortWithStatusJSON(http.StatusNotFound, gin.H{errorKey: fmt.Sprintf("ClusterPromotion %s not found", name)})
			return
		}

		if hasStageAwaitingApproval(details.PromotionSummary.Stages) {
			details.CanApprove, err = manager.canPatchClusterPromotion(name, user, groups)
			if err != nil {
				ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to verify permissions %s: %v", c.Request.URL, err))
				_ = c.AbortWithError(http.StatusInternalServerError, err)
				return
			}
		}

		c.JSON(http.StatusOK, details)
	}

	approvePromotion = func(c *gin.Context) {
		ginLogger.V(logs.LogDebug).Info("approve a stage of a ClusterPromotion")

		var req ApprovePromotionRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			_ = c.AbortWithError(http.StatusBadRequest, err)
			return
		}

		token, err := getTokenFromAuthorizationHeader(c)
		if err != nil {
			return // already aborted by getTokenFromAuthorizationHeader
		}

		manager := GetManagerInstance()
		writeClient, err := manager.getImpersonatedClient(token)
		if err != nil {
			_ = c.AbortWithError(http.StatusUnauthorized, err)
			return
		}

		if err := approvePromotionStage(c.Request.Context(), writeClient, &req); err != nil {
			abortPromotionWriteError(c, err)
			return
		}

		c.Status(http.StatusNoContent)
	}

	getEvents = func(c *gin.Context) {
		ginLogger.V(logs.LogDebug).Info("get managed EventTriggers")

		limit, skip := getLimitAndSkipFromQuery(c)
		ginLogger.V(logs.LogDebug).Info(fmt.Sprintf("limit %d skip %d", limit, skip))

		filters := getEventFiltersFromQuery(c)
		ginLogger.V(logs.LogDebug).Info(fmt.Sprintf("filters: name %q", filters.Name))
		ginLogger.V(logs.LogDebug).Info(fmt.Sprintf("filters: clusterNamespace %q clusterName %q",
			filters.ClusterNamespace, filters.ClusterName))

		user, groups, err := validateToken(c)
		if err != nil {
			_ = c.AbortWithError(http.StatusUnauthorized, err)
			return
		}

		manager := GetManagerInstance()

		canListEventTriggers, err := manager.canListEventTriggers(user, groups)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to verify permissions %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}

		eventTriggers, err := manager.getEventTriggers(c.Request.Context(), canListEventTriggers, user, groups)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to get eventTriggers %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}

		eventTriggers, err = visibleEventTriggers(eventTriggers, manager.newClusterAccessChecker(user, groups))
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to verify permissions %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}

		eventData := getEventData(eventTriggers, filters)
		sort.Sort(eventData)

		result, err := getEventsInRange(eventData, limit, skip)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("bad request %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusBadRequest, err)
			return
		}

		response := EventResult{
			TotalEvents:   len(eventData),
			EventTriggers: result,
		}

		// Return JSON response
		c.JSON(http.StatusOK, response)
	}

	getEvent = func(c *gin.Context) {
		ginLogger.V(logs.LogDebug).Info("get a EventTrigegr")

		eventTriggerName := c.Query("name")
		ginLogger.V(logs.LogDebug).Info(fmt.Sprintf("filters: eventTrigger %q",
			eventTriggerName))

		if eventTriggerName == "" {
			msg := "eventTrigger name is required"
			ginLogger.V(logs.LogInfo).Info(msg)
			_ = c.AbortWithError(http.StatusBadRequest, errors.New(msg))
		}

		user, groups, err := validateToken(c)
		if err != nil {
			_ = c.AbortWithError(http.StatusBadRequest, err)
			return
		}

		manager := GetManagerInstance()

		canListEventTriggers, err := manager.canListEventTriggers(user, groups)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to verify permissions %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}

		if !canListEventTriggers {
			canGetEventTrigger, err := manager.canGetEventTrigger(eventTriggerName, user, groups)
			if err != nil {
				ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to verify permissions %s: %v", c.Request.URL, err))
				_ = c.AbortWithError(http.StatusInternalServerError, err)
				return
			}
			if !canGetEventTrigger {
				ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("user does not have permission to access resource. URI: %s", c.Request.URL))
				abortForbidden(c, "no permissions to access this eventTrigger")
				return
			}
		}

		canListAll, err := manager.canListCAPIClusters(user, groups)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to verify permissions %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}

		capiClusters, err := manager.GetManagedCAPIClusters(c.Request.Context(), canListAll, user, groups)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to verify permissions %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}

		canListAll, err = manager.canListSveltosClusters(user, groups)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to verify permissions %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}

		sveltosClusters, err := manager.GetManagedSveltosClusters(c.Request.Context(), canListAll, user, groups)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to verify permissions %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}

		details, err := manager.GetEventTriggerDetails(c.Request.Context(), eventTriggerName, capiClusters, sveltosClusters, ginLogger)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to get eventTrigger details. %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}

		// Return JSON response
		c.JSON(http.StatusOK, details)
	}

	getEventResources = func(c *gin.Context) {
		ginLogger.V(logs.LogDebug).Info("get the resources matching an EventTrigger in a cluster")

		eventTriggerName := c.Query("event_name")
		if eventTriggerName == "" {
			msg := "event_name is required"
			ginLogger.V(logs.LogInfo).Info(msg)
			_ = c.AbortWithError(http.StatusBadRequest, errors.New(msg))
			return
		}

		namespace, name, clusterType := getClusterFromQuery(c)
		if clusterType == "" {
			// getClusterFromQuery already wrote the error
			return
		}

		limit, skip := getLimitAndSkipFromQuery(c)
		resourceFilters := getResourceFiltersFromQuery(c)
		ginLogger.V(logs.LogDebug).Info(fmt.Sprintf("eventTrigger %q cluster %s:%s/%s limit %d skip %d "+
			"filters: resource kind %q namespace %q name %q", eventTriggerName, clusterType, namespace, name,
			limit, skip, resourceFilters.Kind, resourceFilters.Namespace, resourceFilters.Name))

		user, groups, err := validateToken(c)
		if err != nil {
			_ = c.AbortWithError(http.StatusUnauthorized, err)
			return
		}

		manager := GetManagerInstance()

		canListEventTriggers, err := manager.canListEventTriggers(user, groups)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to verify permissions %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}

		if !canListEventTriggers {
			canGetEventTrigger, err := manager.canGetEventTrigger(eventTriggerName, user, groups)
			if err != nil {
				ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to verify permissions %s: %v", c.Request.URL, err))
				_ = c.AbortWithError(http.StatusInternalServerError, err)
				return
			}
			if !canGetEventTrigger {
				abortForbidden(c, "no permissions to access this eventTrigger")
				return
			}
		}

		canGetCluster, err := manager.canGetCluster(namespace, name, user, groups, clusterType)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to verify permissions %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}
		if !canGetCluster {
			abortForbidden(c, "no permissions to access this cluster")
			return
		}

		result, err := getEventMatchingResources(c.Request.Context(), manager.client, eventTriggerName,
			clusterType, namespace, name, resourceFilters, limit, skip, ginLogger)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("bad request %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusBadRequest, err)
			return
		}
		if result == nil {
			_ = c.AbortWithError(http.StatusNotFound, errors.New("eventTrigger not found"))
			return
		}

		c.JSON(http.StatusOK, result)
	}

	getClassifiers = func(c *gin.Context) {
		ginLogger.V(logs.LogDebug).Info("get classifiers")

		limit, skip := getLimitAndSkipFromQuery(c)
		ginLogger.V(logs.LogDebug).Info(fmt.Sprintf("limit %d skip %d", limit, skip))

		filters := getClassifierFiltersFromQuery(c)
		ginLogger.V(logs.LogDebug).Info(fmt.Sprintf("filters: name %q cluster_namespace %q cluster_name %q",
			filters.Name, filters.ClusterNamespace, filters.ClusterName))

		user, groups, err := validateToken(c)
		if err != nil {
			_ = c.AbortWithError(http.StatusUnauthorized, err)
			return
		}

		manager := GetManagerInstance()

		canListClassifiers, err := manager.canListClassifiers(user, groups)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to verify permissions %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}

		canListManagementClusterClassifiers, err := manager.canListManagementClusterClassifiers(user, groups)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to verify permissions %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}

		classifierData, err := manager.getClassifiers(c.Request.Context(), canListClassifiers,
			canListManagementClusterClassifiers, user, groups, filters)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to get classifiers %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}

		sort.Sort(classifierData)

		result, err := getClassifiersInRange(classifierData, limit, skip)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("bad request %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusBadRequest, err)
			return
		}

		response := ClassifiersResult{
			TotalClassifiers: len(classifierData),
			Classifiers:      result,
		}

		// Return JSON response
		c.JSON(http.StatusOK, response)
	}

	getClassifier = func(c *gin.Context) {
		ginLogger.V(logs.LogDebug).Info("get a classifier")

		name := c.Query("name")
		classifierType := c.Query("type")
		ginLogger.V(logs.LogDebug).Info(fmt.Sprintf("filters: name %q type %q", name, classifierType))

		if name == "" {
			msg := nameRequiredError
			ginLogger.V(logs.LogInfo).Info(msg)
			_ = c.AbortWithError(http.StatusBadRequest, errors.New(msg))
			return
		}

		if classifierType != libsveltosv1beta1.ClassifierKind &&
			classifierType != libsveltosv1beta1.ManagementClusterClassifierKind {

			msg := "type must be Classifier or ManagementClusterClassifier"
			ginLogger.V(logs.LogInfo).Info(msg)
			_ = c.AbortWithError(http.StatusBadRequest, errors.New(msg))
			return
		}

		user, groups, err := validateToken(c)
		if err != nil {
			_ = c.AbortWithError(http.StatusBadRequest, err)
			return
		}

		manager := GetManagerInstance()

		var canListAll bool
		if classifierType == libsveltosv1beta1.ClassifierKind {
			canListAll, err = manager.canListClassifiers(user, groups)
		} else {
			canListAll, err = manager.canListManagementClusterClassifiers(user, groups)
		}
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to verify permissions %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}

		if !canListAll {
			var canGet bool
			if classifierType == libsveltosv1beta1.ClassifierKind {
				canGet, err = manager.canGetClassifier(name, user, groups)
			} else {
				canGet, err = manager.canGetManagementClusterClassifier(name, user, groups)
			}
			if err != nil {
				ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to verify permissions %s: %v", c.Request.URL, err))
				_ = c.AbortWithError(http.StatusInternalServerError, err)
				return
			}
			if !canGet {
				ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("user does not have permission to access resource. URI: %s", c.Request.URL))
				abortForbidden(c, "no permissions to access this classifier")
				return
			}
		}

		details, err := manager.GetClassifierDetails(c.Request.Context(), name, classifierType, user, groups)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to get classifier details. %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}

		// Return JSON response
		c.JSON(http.StatusOK, details)
	}

	checkInstallationState = func(c *gin.Context) {
		ginLogger.V(logs.LogDebug).Info("check Sveltos installation status")

		_, _, err := validateToken(c)
		if err != nil {
			_ = c.AbortWithError(http.StatusBadRequest, err)
			return
		}

		token, err := getTokenFromAuthorizationHeader(c)
		if err != nil {
			_ = c.AbortWithError(http.StatusUnauthorized, err)
			return
		}

		result, err := mcpclient.CheckInstallation(c.Request.Context(), getMCPServerURL(), token, ginLogger)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to check installation status: %v", err))
			abortMCPError(c, err)
			return
		}

		c.JSON(http.StatusOK, result)
	}

	checkProfileDeploymentOnCluster = func(c *gin.Context) {
		ginLogger.V(logs.LogDebug).Info("check profile deployment on a given cluster")

		// Get the values from query parameters
		namespace := c.Query("namespace")
		profileName := c.Query("profileName")
		profileKind := c.Query("profileKind")
		clusterName := c.Query("clusterName")
		clusterQueryType := c.Query("clusterType")

		var clusterType libsveltosv1beta1.ClusterType
		if strings.EqualFold(clusterQueryType, string(libsveltosv1beta1.ClusterTypeSveltos)) {
			clusterType = libsveltosv1beta1.ClusterTypeSveltos
		} else if strings.EqualFold(clusterQueryType, string(libsveltosv1beta1.ClusterTypeCapi)) {
			clusterType = libsveltosv1beta1.ClusterTypeCapi
		}

		ginLogger.V(logs.LogDebug).Info(fmt.Sprintf("filters: namespace %q profile %q:%q cluster %q:%q",
			namespace, profileKind, profileName, clusterType, clusterName))

		if namespace == "" {
			ginLogger.V(logs.LogInfo).Info(namespaceRequiredError)
			_ = c.AbortWithError(http.StatusBadRequest, errors.New(namespaceRequiredError))
		}

		if profileKind != configv1beta1.ClusterProfileKind &&
			profileKind != configv1beta1.ProfileKind {
			msg := fmt.Sprintf("supported kinds are %q and %q",
				configv1beta1.ClusterProfileKind, configv1beta1.ProfileKind)
			ginLogger.V(logs.LogInfo).Info(msg)
			_ = c.AbortWithError(http.StatusBadRequest, errors.New(msg))
		}

		if profileName == "" {
			msg := nameRequiredError
			ginLogger.V(logs.LogInfo).Info(msg)
			_ = c.AbortWithError(http.StatusBadRequest, errors.New(msg))
		}

		if clusterName == "" {
			ginLogger.V(logs.LogInfo).Info(clusterNameRequiredError)
			_ = c.AbortWithError(http.StatusBadRequest, errors.New(clusterNameRequiredError))
		}

		user, groups, err := validateToken(c)
		if err != nil {
			_ = c.AbortWithError(http.StatusBadRequest, err)
			return
		}

		manager := GetManagerInstance()

		canGetCluster, err := manager.canGetCluster(namespace, clusterName, user, groups, clusterType)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to verify permissions %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}

		if !canGetCluster {
			abortForbidden(c, "no permissions to access this cluster")
			return
		}

		var canGetResource bool
		if profileKind == configv1beta1.ClusterProfileKind {
			canGetResource, err = manager.canGetClusterProfile(profileName, user, groups)
		} else {
			canGetResource, err = manager.canGetProfile(namespace, profileName, user, groups)
		}

		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to verify permissions %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}
		if !canGetResource {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("user does not have permission to access resource. URI: %s", c.Request.URL))
			abortForbidden(c, "no permissions to access this resource")
			return
		}

		profileRef := &corev1.ObjectReference{
			Kind:       profileKind,
			APIVersion: configv1beta1.GroupVersion.String(),
			Namespace:  namespace,
			Name:       profileName,
		}

		clusterKind := clusterv1.ClusterKind
		clusterApiVersion := clusterv1.GroupVersion.String()
		if clusterType == libsveltosv1beta1.ClusterTypeSveltos {
			clusterApiVersion = libsveltosv1beta1.GroupVersion.String()
			clusterKind = libsveltosv1beta1.SveltosClusterKind
		}
		clusterRef := &corev1.ObjectReference{
			Kind:       clusterKind,
			APIVersion: clusterApiVersion,
			Namespace:  namespace,
			Name:       clusterName,
		}

		token, err := getTokenFromAuthorizationHeader(c)
		if err != nil {
			_ = c.AbortWithError(http.StatusUnauthorized, err)
			return
		}

		result, err := mcpclient.CheckProfileDeploymentOnCluster(c.Request.Context(), getMCPServerURL(), token,
			clusterRef, profileRef, ginLogger)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to check profile deployment status: %v", err))
			abortMCPError(c, err)
			return
		}

		c.JSON(http.StatusOK, result)
	}

	checkClusterDeploymentStatuses = func(c *gin.Context) {
		ginLogger.V(logs.LogDebug).Info("check profile deployment errors on a given cluster")

		namespace, name, clusterType := getClusterFromQuery(c)
		ginLogger.V(logs.LogDebug).Info(fmt.Sprintf("cluster %s:%s/%s", clusterType, namespace, name))

		user, groups, err := validateToken(c)
		if err != nil {
			_ = c.AbortWithError(http.StatusBadRequest, err)
			return
		}

		manager := GetManagerInstance()

		canGetCluster, err := manager.canGetCluster(namespace, name, user, groups, clusterType)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to verify permissions %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}

		if !canGetCluster {
			abortForbidden(c, "no permissions to access this cluster")
			return
		}

		clusterKind := clusterv1.ClusterKind
		clusterApiVersion := clusterv1.GroupVersion.String()
		if clusterType == libsveltosv1beta1.ClusterTypeSveltos {
			clusterApiVersion = libsveltosv1beta1.GroupVersion.String()
			clusterKind = libsveltosv1beta1.SveltosClusterKind
		}
		clusterRef := &corev1.ObjectReference{
			Kind:       clusterKind,
			APIVersion: clusterApiVersion,
			Namespace:  namespace,
			Name:       name,
		}

		token, err := getTokenFromAuthorizationHeader(c)
		if err != nil {
			_ = c.AbortWithError(http.StatusUnauthorized, err)
			return
		}

		result, err := mcpclient.CheckClusterDeploymentStatuses(c.Request.Context(), getMCPServerURL(), token,
			clusterRef, ginLogger)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to check profile deployment errors: %v", err))
			abortMCPError(c, err)
			return
		}

		c.JSON(http.StatusOK, result)
	}

	compareClusters = func(c *gin.Context) {
		ginLogger.V(logs.LogDebug).Info("compare two managed clusters")

		first, second, includeIdentical, err := getCompareClustersQuery(c)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("invalid request %s: %v", c.Request.URL, err))
			c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{errorKey: err.Error()})
			return
		}
		ginLogger.V(logs.LogDebug).Info(fmt.Sprintf("compare cluster %s and %s, includeIdentical %t",
			first, second, includeIdentical))

		user, groups, err := validateToken(c)
		if err != nil {
			_ = c.AbortWithError(http.StatusUnauthorized, err)
			return
		}

		manager := GetManagerInstance()

		for _, cluster := range []clusterQuery{first, second} {
			canGetCluster, err := manager.canGetCluster(cluster.namespace, cluster.name, user, groups, cluster.clusterType)
			if err != nil {
				ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to verify permissions %s: %v", c.Request.URL, err))
				_ = c.AbortWithError(http.StatusInternalServerError, err)
				return
			}

			if !canGetCluster {
				abortForbidden(c, fmt.Sprintf("no permissions to access cluster %s/%s", cluster.namespace, cluster.name))
				return
			}
		}

		token, err := getTokenFromAuthorizationHeader(c)
		if err != nil {
			_ = c.AbortWithError(http.StatusUnauthorized, err)
			return
		}

		result, err := mcpclient.CompareManagedClusters(c.Request.Context(), getMCPServerURL(), token,
			first.objectReference(), second.objectReference(), includeIdentical, ginLogger)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to compare clusters: %v", err))
			abortMCPError(c, err)
			return
		}

		c.JSON(http.StatusOK, result)
	}

	getDryRunChanges = func(c *gin.Context) {
		ginLogger.V(logs.LogDebug).Info("get dryrun changes for profile+cluster")

		// Profile params
		profileKind := c.Query("profile_kind")
		profileNamespace := c.Query("profile_namespace")
		profileName := c.Query("profile_name")

		if profileKind != configv1beta1.ClusterProfileKind &&
			profileKind != configv1beta1.ProfileKind {
			msg := fmt.Sprintf("supported profile kinds are %q and %q",
				configv1beta1.ClusterProfileKind, configv1beta1.ProfileKind)
			ginLogger.V(logs.LogInfo).Info(msg)
			_ = c.AbortWithError(http.StatusBadRequest, errors.New(msg))
			return
		}

		if profileKind == configv1beta1.ProfileKind && profileNamespace == "" {
			msg := fmt.Sprintf("profile_namespace is required for kind %q", configv1beta1.ProfileKind)
			ginLogger.V(logs.LogInfo).Info(msg)
			_ = c.AbortWithError(http.StatusBadRequest, errors.New(msg))
			return
		}

		if profileName == "" {
			msg := "profile_name is required"
			ginLogger.V(logs.LogInfo).Info(msg)
			_ = c.AbortWithError(http.StatusBadRequest, errors.New(msg))
			return
		}

		// Cluster params
		clusterNamespace, clusterName, clusterType := getClusterFromQuery(c)
		if clusterNamespace == "" || clusterName == "" {
			return
		}

		ginLogger.V(logs.LogDebug).Info(fmt.Sprintf(
			"dryrun diff: profile %s %s/%s cluster %s:%s/%s",
			profileKind, profileNamespace, profileName,
			clusterType, clusterNamespace, clusterName))

		user, groups, err := validateToken(c)
		if err != nil {
			_ = c.AbortWithError(http.StatusUnauthorized, err)
			return
		}

		manager := GetManagerInstance()

		canGetCluster, err := manager.canGetCluster(clusterNamespace, clusterName, user, groups, clusterType)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to verify cluster permissions %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}
		if !canGetCluster {
			abortForbidden(c, "no permissions to access this cluster")
			return
		}

		var canGetProfile bool
		if profileKind == configv1beta1.ClusterProfileKind {
			canGetProfile, err = manager.canGetClusterProfile(profileName, user, groups)
		} else {
			canGetProfile, err = manager.canGetProfile(profileNamespace, profileName, user, groups)
		}
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to verify profile permissions %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}
		if !canGetProfile {
			abortForbidden(c, "no permissions to access this profile")
			return
		}

		result, err := manager.getDryRunChanges(c.Request.Context(),
			profileKind, profileNamespace, profileName,
			clusterNamespace, clusterName, clusterType)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to get dryrun changes: %v", err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}

		c.JSON(http.StatusOK, result)
	}

	analyzeEventPipeline = func(c *gin.Context) {
		ginLogger.V(logs.LogDebug).Info("check EventTrigger errors")
		handleAnalyzePipeline(c, "event_name", mcpclient.AnalyzeEventPipeline)
	}

	analyzeClassifierPipeline = func(c *gin.Context) {
		ginLogger.V(logs.LogDebug).Info("check Classifier errors")
		handleAnalyzePipeline(c, "classifier_name", mcpclient.AnalyzeClassifierPipeline)
	}

	createProfile = func(c *gin.Context) {
		ginLogger.V(logs.LogDebug).Info("create a ClusterProfile/Profile")

		var req CreateProfileRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			_ = c.AbortWithError(http.StatusBadRequest, err)
			return
		}

		token, err := getTokenFromAuthorizationHeader(c)
		if err != nil {
			return // already aborted by getTokenFromAuthorizationHeader
		}

		manager := GetManagerInstance()
		writeClient, err := manager.getImpersonatedClient(token)
		if err != nil {
			_ = c.AbortWithError(http.StatusUnauthorized, err)
			return
		}

		if err := manager.createProfileObject(c.Request.Context(), writeClient, &req); err != nil {
			abortProfileWriteError(c, err)
			return
		}

		c.JSON(http.StatusCreated, req.ProfileIdentity)
	}

	updateProfile = func(c *gin.Context) {
		ginLogger.V(logs.LogDebug).Info("update a ClusterProfile/Profile")

		var req UpdateProfileRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			_ = c.AbortWithError(http.StatusBadRequest, err)
			return
		}

		token, err := getTokenFromAuthorizationHeader(c)
		if err != nil {
			return
		}

		manager := GetManagerInstance()
		writeClient, err := manager.getImpersonatedClient(token)
		if err != nil {
			_ = c.AbortWithError(http.StatusUnauthorized, err)
			return
		}

		if err := manager.updateProfileObject(c.Request.Context(), writeClient, &req); err != nil {
			abortProfileWriteError(c, err)
			return
		}

		c.JSON(http.StatusOK, req.ProfileIdentity)
	}

	deleteProfile = func(c *gin.Context) {
		ginLogger.V(logs.LogDebug).Info("delete a ClusterProfile/Profile")

		var req DeleteProfileRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			_ = c.AbortWithError(http.StatusBadRequest, err)
			return
		}

		token, err := getTokenFromAuthorizationHeader(c)
		if err != nil {
			return
		}

		manager := GetManagerInstance()
		writeClient, err := manager.getImpersonatedClient(token)
		if err != nil {
			_ = c.AbortWithError(http.StatusUnauthorized, err)
			return
		}

		if err := manager.deleteProfileObject(c.Request.Context(), writeClient, &req); err != nil {
			abortProfileWriteError(c, err)
			return
		}

		c.Status(http.StatusNoContent)
	}

	getStats = func(c *gin.Context) {
		ginLogger.V(logs.LogDebug).Info("get Sveltos stats")

		user, groups, err := validateToken(c)
		if err != nil {
			_ = c.AbortWithError(http.StatusUnauthorized, err)
			return
		}

		manager := GetManagerInstance()

		stats, err := manager.getSveltosStats(c.Request.Context(), user, groups)
		if err != nil {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to get stats %s: %v", c.Request.URL, err))
			_ = c.AbortWithError(http.StatusInternalServerError, err)
			return
		}

		c.JSON(http.StatusOK, stats)
	}
)

func (m *instance) start(ctx context.Context, port string, logger logr.Logger) {
	ginLogger = logger

	gin.SetMode(gin.ReleaseMode)
	r := gin.Default()

	r.Use(gin.Recovery())

	// Return managed ClusterAPI powered clusters
	r.GET("/capiclusters", getManagedCAPIClusters)
	// Return SveltosClusters
	r.GET("/sveltosclusters", getManagedSveltosClusters)
	// Return helm charts deployed in a given managed cluster
	r.GET("/helmcharts", getDeployedHelmCharts)
	// Return resources deployed in a given managed cluster
	r.GET("/resources", getDeployedResources)
	// Return the specified cluster status
	r.GET("/getClusterStatus", getClusterStatus)
	// Return the not healthy resources of the specified cluster
	r.GET("/clusterHealth", getClusterHealth)
	// Return the features of the specified cluster with changes not deployed yet (cluster paused)
	r.GET("/pendingFeatures", getPendingFeatures)
	// Return existing ClusterProfiles/Profiles
	r.GET("/profiles", getProfiles)
	// Return details about a ClusterProfile/Profile
	r.GET("/profile", getProfile)
	// Create a ClusterProfile/Profile
	r.POST("/profile", createProfile)
	// Update a ClusterProfile/Profile's spec (and, optionally, referenced ConfigMap/Secret content)
	r.PUT("/profile", updateProfile)
	// Delete a ClusterProfile/Profile (optionally its referenced ConfigMap/Secret content too)
	r.DELETE("/profile", deleteProfile)
	// Return existing ClusterPromotions
	r.GET("/promotions", getPromotions)
	// Return details about a ClusterPromotion: spec, and where each stage is
	r.GET("/promotion", getPromotion)
	// Approve the manual trigger of a stage of a ClusterPromotion, as the caller
	r.POST("/promotion/approve", approvePromotion)
	// Return existing events
	r.GET("/events", getEvents)
	// Return details about a specific EventTrigger
	r.GET("/event", getEvent)
	// Return the resources matching the EventSource of a specific EventTrigger in a cluster, paginated
	r.GET("/eventResources", getEventResources)
	// Return existing Classifiers and ManagementClusterClassifiers
	r.GET("/classifiers", getClassifiers)
	// Return details about a specific Classifier or ManagementClusterClassifier
	r.GET("/classifier", getClassifier)
	// Return counts of Sveltos resources accessible to the user
	r.GET("/stats", getStats)

	// MCP tools
	// Return details about Sveltos installation
	r.GET("/installation", checkInstallationState)
	// Return details about deployment status of a given profile on a given cluster
	r.GET("/debugProfileCluster", checkProfileDeploymentOnCluster)
	// Return details about deployment errors on a given cluster
	r.GET("/debugCluster", checkClusterDeploymentStatuses)
	// Return details about event errors for a given EventTrigger and Cluster
	r.GET("/analyzeEventPipeline", analyzeEventPipeline)
	// Return details about classifier errors for a given Classifier/ManagementClusterClassifier and Cluster
	r.GET("/analyzeClassifierPipeline", analyzeClassifierPipeline)
	// Return dryrun diff for a given profile+cluster pair
	r.GET("/dryRunChanges", getDryRunChanges)
	// Return the differences between two managed clusters
	r.GET("/compareClusters", compareClusters)

	const ten = 10
	srv := &http.Server{
		Addr:              port,
		Handler:           r,
		ReadHeaderTimeout: ten * time.Second,
	}

	logger.V(logs.LogDebug).Info(fmt.Sprintf("Listening and serving HTTP on %s\n", port))

	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("server failed: %v", err))
		}
	}()

	<-ctx.Done()
	ginLogger.V(logs.LogInfo).Info("context canceled, shutting down server")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), ten*time.Second)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("server shutdown failed: %v", err))
	}
}

func getManagedClusterData(clusters map[corev1.ObjectReference]ClusterInfo, filters *clusterFilters,
	manager *instance, clusterType libsveltosv1beta1.ClusterType,
) ManagedClusters {

	data := make(ManagedClusters, 0)
	for k := range clusters {
		if filters.Namespace != "" {
			if !strings.Contains(k.Namespace, filters.Namespace) {
				continue
			}
		}

		if filters.Name != "" {
			if !strings.Contains(k.Name, filters.Name) {
				continue
			}
		}

		if !filters.labelSelector.Empty() {
			if !filters.labelSelector.Matches(labels.Set(clusters[k].Labels)) {
				continue
			}
		}

		data = append(data, ManagedCluster{
			Namespace:             k.Namespace,
			Name:                  k.Name,
			ClusterInfo:           clusters[k],
			HasIssues:             manager.ClusterHasIssues(clusterType, k.Namespace, k.Name),
			IsProvisioning:        manager.ClusterIsProvisioning(clusterType, k.Namespace, k.Name),
			HasOutdatedHelmCharts: manager.ClusterHasOutdatedHelmCharts(clusterType, k.Namespace, k.Name),
			HealthStatus:          manager.ClusterHealthStatus(clusterType, k.Namespace, k.Name),
		})
	}

	return data
}

// getProfileData groups profiles by tiers. Returns a map of all profiles for a given tier.
func getProfileData(profiles map[corev1.ObjectReference]ProfileInfo, filters *profileFilters,
) map[int32]Profiles {

	result := make(map[int32]Profiles)

	for k := range profiles {
		profile := profiles[k]
		if filters.Kind != "" {
			if k.Kind != filters.Kind {
				continue
			}
		}

		if filters.Namespace != "" {
			if !strings.Contains(
				strings.ToLower(k.Namespace),
				strings.ToLower(filters.Namespace)) {

				continue
			}
		}

		if filters.Name != "" {
			if !strings.Contains(
				strings.ToLower(k.Name),
				strings.ToLower(filters.Name)) {

				continue
			}
		}

		// If DryRun filter is requested, only include profiles in DryRun mode.
		if filters.DryRun {
			if profile.SyncMode != configv1beta1.SyncModeDryRun {
				continue
			}
		}

		_, ok := result[profile.Tier]
		if !ok {
			result[profile.Tier] = make(Profiles, 0)
		}

		tmpProfile := Profile{
			Kind:         k.Kind,
			Namespace:    k.Namespace,
			Name:         k.Name,
			Dependencies: transformSetToSlice(profile.Dependencies),
			Dependents:   transformSetToSlice(profile.Dependents),
		}

		result[profile.Tier] = append(result[profile.Tier], tmpProfile)
	}

	return result
}

func transformSetToSlice(set *libsveltosset.Set) []corev1.ObjectReference {
	result := make([]corev1.ObjectReference, set.Len())

	dependencies := set.Items()

	for j := range dependencies {
		result[j] = corev1.ObjectReference{
			Kind:       dependencies[j].Kind,
			APIVersion: dependencies[j].APIVersion,
			Namespace:  dependencies[j].Namespace,
			Name:       dependencies[j].Name,
		}
	}

	return result
}

func getLimitAndSkipFromQuery(c *gin.Context) (limit, skip int) {
	// Define default values for limit and skip
	limit = maxItems
	skip = 0

	// Get the values from query parameters
	queryLimit := c.Query("limit")
	querySkip := c.Query("skip")

	// Parse the query parameters to int (handle errors)
	var err error
	if queryLimit != "" {
		limit, err = strconv.Atoi(queryLimit)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{errorKey: "invalid limit parameter"})
			return
		}
	}
	if querySkip != "" {
		skip, err = strconv.Atoi(querySkip)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{errorKey: "invalid skip parameter"})
			return
		}
	}

	return
}

func getFailedOnlyFromQuery(c *gin.Context) bool {
	// Define default values for limit and skip
	failedOnly := false

	// Get the values from query parameters
	queryFailed := c.Query("failed")

	// Parse the query parameters to int (handle errors)
	var err error
	if queryFailed != "" {
		failedOnly, err = strconv.ParseBool(queryFailed)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{errorKey: "invalid failed parameter"})
			return failedOnly
		}
	}

	return failedOnly
}

func getClusterFromQuery(c *gin.Context) (namespace, name string, clusterType libsveltosv1beta1.ClusterType) {
	// Get the values from query parameters
	queryNamespace := c.Query("namespace")
	queryName := c.Query("name")
	queryType := c.Query("type")

	// Parse the query parameters to int (handle errors)
	if queryNamespace == "" {
		c.JSON(http.StatusBadRequest, gin.H{errorKey: namespaceRequiredError})
		return
	}
	if queryName == "" {
		c.JSON(http.StatusBadRequest, gin.H{errorKey: nameRequiredError})
		return
	}
	if queryType == "" {
		c.JSON(http.StatusBadRequest, gin.H{errorKey: "cluster type is required"})
		return
	}

	if strings.EqualFold(queryType, string(libsveltosv1beta1.ClusterTypeSveltos)) {
		return queryNamespace, queryName, libsveltosv1beta1.ClusterTypeSveltos
	} else if strings.EqualFold(queryType, string(libsveltosv1beta1.ClusterTypeCapi)) {
		return queryNamespace, queryName, libsveltosv1beta1.ClusterTypeCapi
	}

	c.JSON(http.StatusBadRequest, gin.H{errorKey: "cluster type is incorrect"})
	return
}

// abortProfileWriteError maps an error from createProfileObject/updateProfileObject/
// deleteProfileObject to the appropriate HTTP status: 400 for a request-shape problem
// (ErrInvalidRequest), 409 for a name collision (ErrProfileAlreadyExists), the apiserver's own
// status for a Forbidden/NotFound response from the impersonated client (passed through as-is,
// per the Authorization model - the caller's own RBAC decided this, not ui-backend's), and 500
// for anything else.
func abortProfileWriteError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, ErrInvalidRequest):
		_ = c.AbortWithError(http.StatusBadRequest, err)
	case errors.Is(err, ErrProfileAlreadyExists):
		_ = c.AbortWithError(http.StatusConflict, err)
	case apierrors.IsForbidden(err):
		_ = c.AbortWithError(http.StatusForbidden, err)
	case apierrors.IsNotFound(err):
		_ = c.AbortWithError(http.StatusNotFound, err)
	default:
		ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("profile write failed %s: %v", c.Request.URL, err))
		_ = c.AbortWithError(http.StatusInternalServerError, err)
	}
}

// abortPromotionWriteError maps an error from approvePromotionStage to the appropriate HTTP status: 409 when the stage
// is not waiting for approval or the ClusterPromotion changed, and whatever abortProfileWriteError answers for the rest.
func abortPromotionWriteError(c *gin.Context, err error) {
	if errors.Is(err, ErrPromotionNotAwaitingApproval) || errors.Is(err, ErrPromotionChanged) {
		_ = c.Error(err)
		c.AbortWithStatusJSON(http.StatusConflict, gin.H{errorKey: err.Error()})
		return
	}

	abortProfileWriteError(c, err)
}

// abortForbidden answers 403 with the reason in the body. A caller who is not allowed to read a resource must
// not get a 401: the dashboard takes a 401 for an invalid session and sends the user to the login page.
func abortForbidden(c *gin.Context, message string) {
	_ = c.Error(errors.New(message))
	c.AbortWithStatusJSON(http.StatusForbidden, gin.H{errorKey: message})
}

// abortMCPError aborts the request for an error returned by an mcpclient call. If the MCP
// server itself could not be reached (e.g. it is not deployed), it responds with 503 instead
// of the generic 500 used for other failures, so the dashboard can show a clear message. If the
// MCP server did not accept the caller's token, it responds with 401. If the caller is not
// allowed to read what the MCP tool needed, it responds with 403. For these two the response
// body carries the reason, so the dashboard can show it. If the MCP server refused the request
// because the Sveltos license is missing or does not include MCP, it responds with 402 and the
// code "license_required", so the dashboard can tell the user what is needed.
func abortMCPError(c *gin.Context, err error) {
	if errors.Is(err, mcpclient.ErrInvalidToken) {
		_ = c.Error(err)
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{errorKey: err.Error()})
		return
	}
	if errors.Is(err, mcpclient.ErrForbidden) {
		_ = c.Error(err)
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{errorKey: err.Error()})
		return
	}
	if errors.Is(err, mcpclient.ErrLicenseRequired) {
		_ = c.Error(err)
		c.AbortWithStatusJSON(http.StatusPaymentRequired,
			gin.H{errorKey: err.Error(), codeKey: licenseRequiredCode})
		return
	}
	if errors.Is(err, mcpclient.ErrMCPServerUnavailable) {
		_ = c.AbortWithError(http.StatusServiceUnavailable, err)
		return
	}
	_ = c.AbortWithError(http.StatusInternalServerError, err)
}

// analyzePipelineFunc matches mcpclient.AnalyzeEventPipeline/AnalyzeClassifierPipeline: trace
// a pipeline for one resource/cluster pair and return the issues detected.
type analyzePipelineFunc func(ctx context.Context, url, token string, clusterRef *corev1.ObjectReference,
	resourceName string, logger logr.Logger) ([]string, error)

// handleAnalyzePipeline is the shared handler body for the /analyzeEventPipeline and
// /analyzeClassifierPipeline MCP debug endpoints: resolve the cluster and resource name from
// the query, check the caller can access the cluster, then delegate to analyze.
func handleAnalyzePipeline(c *gin.Context, resourceQueryParam string, analyze analyzePipelineFunc) {
	namespace, name, clusterType := getClusterFromQuery(c)
	ginLogger.V(logs.LogDebug).Info(fmt.Sprintf("cluster %s:%s/%s", clusterType, namespace, name))
	resourceName := c.Query(resourceQueryParam)
	ginLogger.V(logs.LogDebug).Info(fmt.Sprintf("%s %s", resourceQueryParam, resourceName))

	user, groups, err := validateToken(c)
	if err != nil {
		_ = c.AbortWithError(http.StatusBadRequest, err)
		return
	}

	manager := GetManagerInstance()

	canGetCluster, err := manager.canGetCluster(namespace, name, user, groups, clusterType)
	if err != nil {
		ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to verify permissions %s: %v", c.Request.URL, err))
		_ = c.AbortWithError(http.StatusInternalServerError, err)
		return
	}

	if !canGetCluster {
		abortForbidden(c, "no permissions to access this cluster")
		return
	}

	clusterKind := clusterv1.ClusterKind
	clusterApiVersion := clusterv1.GroupVersion.String()
	if clusterType == libsveltosv1beta1.ClusterTypeSveltos {
		clusterApiVersion = libsveltosv1beta1.GroupVersion.String()
		clusterKind = libsveltosv1beta1.SveltosClusterKind
	}
	clusterRef := &corev1.ObjectReference{
		Kind:       clusterKind,
		APIVersion: clusterApiVersion,
		Namespace:  namespace,
		Name:       name,
	}

	token, err := getTokenFromAuthorizationHeader(c)
	if err != nil {
		_ = c.AbortWithError(http.StatusUnauthorized, err)
		return
	}

	result, err := analyze(c.Request.Context(), getMCPServerURL(), token, clusterRef, resourceName, ginLogger)
	if err != nil {
		ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to analyze pipeline: %v", err))
		abortMCPError(c, err)
		return
	}

	c.JSON(http.StatusOK, result)
}

const (
	// bearerPrefix is the scheme of the Authorization header: "Bearer <token>". The scheme is
	// case-insensitive (RFC 7235).
	bearerPrefix = "Bearer "
)

func getTokenFromAuthorizationHeader(c *gin.Context) (string, error) {
	// Get the authorization header value
	authorizationHeader := c.GetHeader("Authorization")

	// Check if the authorization header is present
	if authorizationHeader == "" {
		errorMsg := "authorization header is missing"
		c.JSON(http.StatusUnauthorized, gin.H{errorKey: errorMsg})
		return "", errors.New(errorMsg)
	}

	// The authorization header format is "Bearer <token>". A shorter header, or another scheme,
	// has no token to extract.
	if len(authorizationHeader) < len(bearerPrefix) ||
		!strings.EqualFold(authorizationHeader[:len(bearerPrefix)], bearerPrefix) {

		errorMsg := "authorization header is not a bearer token"
		c.JSON(http.StatusUnauthorized, gin.H{errorKey: errorMsg})
		return "", errors.New(errorMsg)
	}

	// Extract the token from the authorization header
	token := strings.TrimSpace(authorizationHeader[len(bearerPrefix):])
	// Check if the token is present
	if token == "" {
		errorMsg := "token is missing"
		c.JSON(http.StatusUnauthorized, gin.H{errorKey: errorMsg})
		return "", errors.New(errorMsg)
	}

	return token, nil
}

// validateToken:
//   - gets token from authorization request. Returns an error if missing
//   - validate token. Returns an error if this check fails
//   - get and return user info (username and group memberships). Returns an error if getting
//     user from token fails
func validateToken(c *gin.Context) (user string, groups []string, err error) {
	token, err := getTokenFromAuthorizationHeader(c)
	if err != nil {
		ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to get token from authorization request. Request %s, error %v",
			c.Request.URL, err))
		_ = c.AbortWithError(http.StatusUnauthorized, errors.New("failed to get token from authorization request"))
		return "", nil, err
	}

	manager := GetManagerInstance()
	err = manager.validateToken(token)
	if err != nil {
		// A 401 here is the answer of whatever the token was sent to, and says nothing about why
		// the token was refused. Log what kind of token it was and where it went, never the token.
		ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to validate token: %v. %s",
			err, manager.describeTokenFailure(token)))
		_ = c.AbortWithError(http.StatusUnauthorized, errors.New("failed to validate token"))
		return "", nil, err
	}

	user, groups, err = manager.getUserFromToken(token)
	if err != nil {
		ginLogger.V(logs.LogInfo).Info(fmt.Sprintf("failed to get user from token: %v", err))
		_ = c.AbortWithError(http.StatusUnauthorized, errors.New("failed to get user from token"))
		return "", nil, err
	}

	ginLogger.V(logs.LogDebug).Info(fmt.Sprintf("user %s groups %v", user, groups))

	return user, groups, nil
}
