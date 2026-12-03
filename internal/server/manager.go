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
	"fmt"
	"maps"
	"sync"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	"sigs.k8s.io/controller-runtime/pkg/client"

	configv1beta1 "github.com/projectsveltos/addon-controller/api/v1beta1"
	libsveltosv1beta1 "github.com/projectsveltos/libsveltos/api/v1beta1"
	logs "github.com/projectsveltos/libsveltos/lib/logsettings"
	libsveltosset "github.com/projectsveltos/libsveltos/lib/set"
)

type ClusterInfo struct {
	Labels         map[string]string `json:"labels"`
	Version        string            `json:"version"`
	Ready          bool              `json:"ready"`
	Paused         bool              `json:"paused"`
	PullMode       bool              `json:"pullMode"`
	FailureMessage *string           `json:"failureMessage"`
}

type ClusterProfileStatus struct {
	ProfileName string                        `json:"profileName"`
	ProfileType string                        `json:"profileType"`
	Namespace   string                        `json:"namespace"`
	ClusterType libsveltosv1beta1.ClusterType `json:"clusterType"`
	ClusterName string                        `json:"clusterName"`
	Summary     []ClusterFeatureSummary       `json:"summary"`
	// Dependencies is the human-readable status from ClusterSummary.Status.Dependencies.
	// Non-empty means the ClusterSummary is waiting for one or more dependencies.
	Dependencies string `json:"dependencies,omitempty"`
	// PendingFeatures is ClusterSummary.Status.PendingFeatures: the features with changes not
	// deployed yet. Only set while reconciliation is suspended (for instance the cluster is paused).
	PendingFeatures []configv1beta1.PendingFeature `json:"pendingFeatures,omitempty"`
}

type ClusterFeatureSummary struct {
	FeatureID      libsveltosv1beta1.FeatureID     `json:"featureID"`
	Status         libsveltosv1beta1.FeatureStatus `json:"status,omitempty"`
	FailureMessage *string                         `json:"failureMessage,omitempty"`
	// DriftHistory lists the resources deployed by this feature that drifted, the most recent first.
	// Only set when the profile syncMode is ContinuousWithDriftDetection and a drift was detected.
	DriftHistory *configv1beta1.DriftHistory `json:"driftHistory,omitempty"`
}

type ProfileInfo struct {
	// Tier is the ClusterProfile/Profile tier
	Tier int32 `json:"tier"`

	ClusterSelector libsveltosv1beta1.Selector `json:"clusterSelector"`

	// Dependencies is the list of ClusterProfile/Profile dependency's names
	Dependencies *libsveltosset.Set `json:"dependencies"`

	// Dependents is the list of ClusterProfile/Profile dependent's names
	Dependents *libsveltosset.Set `json:"dependents"`

	// SyncMode specifies how features are synced in a matching workload cluster.
	SyncMode configv1beta1.SyncMode `json:"syncMode"`
}

type EventTriggerInfo struct {
	ClusterSelector libsveltosv1beta1.Selector `json:"clusterSelector"`

	MatchingClusters []corev1.ObjectReference `json:"matchingClusters"`
}

type instance struct {
	config *rest.Config
	// oidcProxyHost, when non-empty, is the host (scheme://host:port) of an OIDC-aware
	// authenticating proxy (e.g. kube-oidc-proxy) that sits in front of the API server.
	// getKubernetesRestConfig sends the dashboard user's own bearer token here instead of
	// config.Host. Those are the only two flows that ever carry that token: identity
	// resolution in getUserFromToken/validateToken, and impersonated writes in
	// getImpersonatedClient.
	// Every other call (the manager's own watches, m.client reads, and the canList*/canGet*
	// SubjectAccessReview checks) keeps using config directly: they authenticate as this
	// manager's own ServiceAccount, whose token the proxy isn't configured to trust.
	oidcProxyHost string
	// oidcProxyCAFile is the PEM CA bundle used to verify oidcProxyHost's TLS certificate.
	// Ignored when oidcProxyHost is empty. Left empty, the system's default trust store is
	// used instead of pinning to a specific CA.
	oidcProxyCAFile string
	// oidcProxyAPIServerHost, when non-empty and oidcProxyHost is set, is the Host header sent to the
	// proxy with the dashboard user's token (hostname or hostname:port of the API server). The proxy
	// forwards it unchanged to the API server. Left empty, the Host header is the proxy's own address.
	oidcProxyAPIServerHost string
	client                 client.Client
	scheme                 *runtime.Scheme
	clusterMux             sync.RWMutex // use a Mutex to update managed Clusters
	profileMux             sync.RWMutex // use a Mutex to update cached Profiles
	clusterStatusesMux     sync.RWMutex // mutex to update cached ClusterSummary instances
	logger                 logr.Logger

	sveltosClusters      map[corev1.ObjectReference]ClusterInfo
	capiClusters         map[corev1.ObjectReference]ClusterInfo
	clusterSummaryReport map[corev1.ObjectReference]ClusterProfileStatus
	// key: "<clusterType>/<clusterNamespace>/<clusterName>"
	// value: set of ClusterSummary ObjectReferences that have at least one failed feature
	// Entry is created lazily and removed when the set becomes empty.
	clusterWithIssues map[string]*libsveltosset.Set
	// key: same format as clusterWithIssues
	// value: set of ClusterSummary ObjectReferences that are actively provisioning
	// (Provisioning with no failure message, or waiting for dependencies).
	// Entry is created lazily and removed when the set becomes empty.
	clusterProvisioning map[string]*libsveltosset.Set
	// key: same format as clusterWithIssues
	// value: set of ClusterSummary ObjectReferences with at least one actively-managed
	// HelmChartSummary entry whose LatestVersion or LatestPatchVersion is set (a newer
	// version is currently published upstream). Entry is created lazily and removed when
	// the set becomes empty.
	clusterWithOutdatedHelmCharts map[string]*libsveltosset.Set
	profiles                      map[corev1.ObjectReference]ProfileInfo
	// health keeps the data needed to tell how healthy a cluster is (health monitoring).
	// It has its own lock, never held together with the others.
	health *healthCache
}

var (
	managerInstance *instance
	lock            = &sync.RWMutex{}
)

// InitializeManagerInstance initializes manager instance
func InitializeManagerInstance(ctx context.Context, config *rest.Config, c client.Client,
	scheme *runtime.Scheme, port string, logger logr.Logger) {

	if managerInstance == nil {
		lock.Lock()
		defer lock.Unlock()
		if managerInstance == nil {
			managerInstance = &instance{
				config:                        config,
				client:                        c,
				sveltosClusters:               make(map[corev1.ObjectReference]ClusterInfo),
				capiClusters:                  make(map[corev1.ObjectReference]ClusterInfo),
				clusterSummaryReport:          make(map[corev1.ObjectReference]ClusterProfileStatus),
				clusterWithIssues:             make(map[string]*libsveltosset.Set),
				clusterProvisioning:           make(map[string]*libsveltosset.Set),
				clusterWithOutdatedHelmCharts: make(map[string]*libsveltosset.Set),
				profiles:                      make(map[corev1.ObjectReference]ProfileInfo),
				health:                        newHealthCache(),
				clusterMux:                    sync.RWMutex{},
				clusterStatusesMux:            sync.RWMutex{},
				profileMux:                    sync.RWMutex{},
				scheme:                        scheme,
				logger:                        logger,
			}

			go func() {
				managerInstance.start(ctx, port, logger)
			}()
		}
	}
}

func GetManagerInstance() *instance {
	return managerInstance
}

// SetOIDCProxyConfig configures the OIDC-aware proxy (e.g. kube-oidc-proxy) that
// getKubernetesRestConfig routes the dashboard user's own bearer token to. Must be called
// after InitializeManagerInstance. A no-op (falling back to config.Host and the API server's
// own CA) when host is left empty, which is the default when no proxy is in front of the
// API server. apiServerHost, when set, is sent as the Host header to the proxy: see
// oidcProxyAPIServerHost.
func SetOIDCProxyConfig(host, caFile, apiServerHost string) {
	lock.Lock()
	defer lock.Unlock()
	if managerInstance == nil {
		return
	}
	managerInstance.oidcProxyHost = host
	managerInstance.oidcProxyCAFile = caFile
	managerInstance.oidcProxyAPIServerHost = apiServerHost
}

const (
	// capiClusterCRDName is the name of the CustomResourceDefinition that registers CAPI's
	// Cluster kind. ClusterAPI is optional: this CRD may not exist in the management cluster.
	capiClusterCRDName = "clusters.cluster.x-k8s.io"
)

// isCAPIInstalled returns true if the ClusterAPI Cluster CRD is registered in the
// management cluster. Callers must treat "not installed" as zero CAPI clusters rather
// than an error: a client.List for clusterv1.Cluster against a cluster without this CRD
// fails at the RESTMapper with a "no matches for kind" error, not a proper API error.
func (m *instance) isCAPIInstalled(ctx context.Context) (bool, error) {
	clusterCRD := &apiextensionsv1.CustomResourceDefinition{}
	err := m.client.Get(ctx, types.NamespacedName{Name: capiClusterCRDName}, clusterCRD)
	if err != nil {
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func (m *instance) GetManagedSveltosClusters(ctx context.Context, canListAll bool, user string, groups []string,
) (map[corev1.ObjectReference]ClusterInfo, error) {

	// If user can list all SveltosClusters, return a copy of the cached data. The map is read by the
	// caller after the lock is released, while the SveltosCluster controller keeps updating it.
	if canListAll {
		m.clusterMux.RLock()
		defer m.clusterMux.RUnlock()
		return maps.Clone(m.sveltosClusters), nil
	}

	// If user cannot list all SveltosClusters, run a List so to get only SveltosClusters user has access to
	// List (vs using m.sveltosClusters) is intentionally done to avoid taking lock for too long
	sveltosClusters := &libsveltosv1beta1.SveltosClusterList{}
	err := m.client.List(ctx, sveltosClusters)
	if err != nil {
		m.logger.V(logs.LogInfo).Info(fmt.Sprintf("failed to list SveltosClusters: %v", err))
		return nil, err
	}

	result := map[corev1.ObjectReference]ClusterInfo{}
	for i := range sveltosClusters.Items {
		sc := &sveltosClusters.Items[i]
		ok, err := m.canGetSveltosCluster(sc.Namespace, sc.Name, user, groups)
		if err != nil {
			continue
		}
		if ok {
			info := ClusterInfo{
				Labels:         sc.Labels,
				Version:        sc.Status.Version,
				Paused:         sc.Spec.Paused,
				PullMode:       sc.Spec.PullMode,
				Ready:          sc.Status.Ready,
				FailureMessage: sc.Status.FailureMessage,
			}

			sveltosClusterInfo := getKeyFromObject(m.scheme, sc)
			result[*sveltosClusterInfo] = info
		}
	}

	return result, nil
}

func (m *instance) GetManagedCAPIClusters(ctx context.Context, canListAll bool, user string, groups []string,
) (map[corev1.ObjectReference]ClusterInfo, error) {

	// If user can list all CAPI Clusters, return a copy of the cached data. The map is read by the
	// caller after the lock is released, while the Cluster controller keeps updating it.
	if canListAll {
		m.clusterMux.RLock()
		defer m.clusterMux.RUnlock()
		return maps.Clone(m.capiClusters), nil
	}

	// ClusterAPI is optional. If its Cluster CRD isn't installed, there are no CAPI clusters
	// to report; listing clusterv1.Cluster against a cluster without this CRD would otherwise
	// fail at the RESTMapper instead of returning a normal empty-list response.
	installed, err := m.isCAPIInstalled(ctx)
	if err != nil {
		m.logger.V(logs.LogInfo).Info(fmt.Sprintf("failed to check for ClusterAPI CRD: %v", err))
		return nil, err
	}
	if !installed {
		return map[corev1.ObjectReference]ClusterInfo{}, nil
	}

	// If user cannot list all CAPI Clusters, run a List so to get only Clusters user has access to
	// List (vs using m.capiClusters) is intentionally done to avoid taking lock for too long
	clusters := &clusterv1.ClusterList{}
	err = m.client.List(ctx, clusters)
	if err != nil {
		m.logger.V(logs.LogInfo).Info(fmt.Sprintf("failed to list Clusters: %v", err))
		return nil, err
	}

	result := map[corev1.ObjectReference]ClusterInfo{}
	for i := range clusters.Items {
		capiCluster := &clusters.Items[i]
		ok, err := m.canGetCAPICluster(capiCluster.Namespace, capiCluster.Name, user, groups)
		if err != nil {
			continue
		}
		if ok {
			info := ClusterInfo{
				Labels:         capiCluster.Labels,
				Ready:          derefBoolPtr(capiCluster.Status.Initialization.ControlPlaneInitialized),
				FailureMessage: examineClusterConditions(capiCluster),
				PullMode:       false,
				Paused:         derefBoolPtr(capiCluster.Spec.Paused),
			}

			capiClusterInfo := getKeyFromObject(m.scheme, capiCluster)
			result[*capiClusterInfo] = info
		}
	}

	return result, nil
}

// getClusterInfo returns the cached information about a cluster. found is false when the cluster is not cached.
func (m *instance) getClusterInfo(cluster *corev1.ObjectReference) (info ClusterInfo, found bool) {
	m.clusterMux.RLock()
	defer m.clusterMux.RUnlock()

	if cluster.Kind == clusterv1.ClusterKind {
		info, found = m.capiClusters[*cluster]
	} else {
		info, found = m.sveltosClusters[*cluster]
	}

	return info, found
}

func (m *instance) GetClusterProfileStatuses() map[corev1.ObjectReference]ClusterProfileStatus {
	m.clusterStatusesMux.RLock()
	defer m.clusterStatusesMux.RUnlock()
	return maps.Clone(m.clusterSummaryReport)
}

func (m *instance) GetClusterProfileStatusesByCluster(
	clusterNamespace,
	clusterName *string,
	clusterType libsveltosv1beta1.ClusterType) []ClusterProfileStatus {

	m.clusterStatusesMux.Lock()
	defer m.clusterStatusesMux.Unlock()

	clusterProfileStatuses := make([]ClusterProfileStatus, 0)
	for key := range m.clusterSummaryReport {
		clusterProfileStatus := m.clusterSummaryReport[key]
		// since we're sure it is a proper cluster summary => we're sure it has this label
		if clusterProfileStatus.Namespace == *clusterNamespace && clusterProfileStatus.ClusterName == *clusterName &&
			clusterProfileStatus.ClusterType == clusterType {

			clusterProfileStatuses = append(clusterProfileStatuses, clusterProfileStatus)
		}
	}

	return clusterProfileStatuses
}

func (m *instance) AddSveltosCluster(sveltosCluster *libsveltosv1beta1.SveltosCluster) {
	info := ClusterInfo{
		Labels:         sveltosCluster.Labels,
		Version:        sveltosCluster.Status.Version,
		Ready:          sveltosCluster.Status.Ready,
		Paused:         sveltosCluster.Spec.Paused,
		PullMode:       sveltosCluster.Spec.PullMode,
		FailureMessage: sveltosCluster.Status.FailureMessage,
	}

	sveltosClusterInfo := getKeyFromObject(m.scheme, sveltosCluster)

	m.clusterMux.Lock()
	defer m.clusterMux.Unlock()

	delete(m.sveltosClusters, *sveltosClusterInfo)
	m.sveltosClusters[*sveltosClusterInfo] = info
}

func (m *instance) RemoveSveltosCluster(sveltosClusterNamespace, sveltosClusterName string) {
	sveltosClusterInfo := &corev1.ObjectReference{
		Namespace:  sveltosClusterNamespace,
		Name:       sveltosClusterName,
		Kind:       libsveltosv1beta1.SveltosClusterKind,
		APIVersion: libsveltosv1beta1.GroupVersion.String(),
	}
	m.clusterMux.Lock()
	defer m.clusterMux.Unlock()

	delete(m.sveltosClusters, *sveltosClusterInfo)
}

func derefBoolPtr(ptr *bool) bool {
	if ptr == nil {
		return false
	}

	return *ptr
}

func (m *instance) AddCAPICluster(cluster *clusterv1.Cluster) {
	info := ClusterInfo{
		Labels:         cluster.Labels,
		Ready:          derefBoolPtr(cluster.Status.Initialization.ControlPlaneInitialized),
		Paused:         derefBoolPtr(cluster.Spec.Paused),
		PullMode:       false,
		FailureMessage: examineClusterConditions(cluster),
	}

	info.Version = cluster.Spec.Topology.Version

	clusterInfo := getKeyFromObject(m.scheme, cluster)

	m.clusterMux.Lock()
	defer m.clusterMux.Unlock()

	delete(m.capiClusters, *clusterInfo)
	m.capiClusters[*clusterInfo] = info
}

func (m *instance) RemoveCAPICluster(clusterNamespace, clusterName string) {
	clusterInfo := &corev1.ObjectReference{
		Namespace:  clusterNamespace,
		Name:       clusterName,
		Kind:       clusterv1.ClusterKind,
		APIVersion: clusterv1.GroupVersion.String(),
	}
	m.clusterMux.Lock()
	defer m.clusterMux.Unlock()

	delete(m.capiClusters, *clusterInfo)
}

func (m *instance) AddClusterProfileStatus(summary *configv1beta1.ClusterSummary) {
	if !verifyLabelConfiguration(summary) {
		return
	}

	profileOwnerRef, err := configv1beta1.GetProfileOwnerReference(summary)
	if err != nil {
		return
	}

	clusterFeatureSummaries := MapToClusterFeatureSummaries(&summary.Status.FeatureSummaries)

	dependencies := ""
	if summary.Status.Dependencies != nil {
		dependencies = *summary.Status.Dependencies
	}

	clusterProfileStatus := ClusterProfileStatus{
		ProfileName:     profileOwnerRef.Name,
		ProfileType:     profileOwnerRef.Kind,
		Namespace:       summary.Namespace,
		ClusterType:     summary.Spec.ClusterType,
		ClusterName:     summary.Spec.ClusterName,
		Summary:         clusterFeatureSummaries,
		Dependencies:    dependencies,
		PendingFeatures: copyPendingFeatures(summary.Status.PendingFeatures),
	}

	csRef := getKeyFromObject(m.scheme, summary)
	clusterKey := clusterIssuesKey(summary.Spec.ClusterType, summary.Namespace, summary.Spec.ClusterName)

	m.addHealthSummary(summary, csRef, clusterKey)

	m.clusterStatusesMux.Lock()
	defer m.clusterStatusesMux.Unlock()

	m.clusterSummaryReport[*csRef] = clusterProfileStatus
	m.updateClusterWithIssues(clusterKey, csRef, clusterSummaryHasIssues(clusterFeatureSummaries))
	m.updateClusterProvisioning(clusterKey, csRef, clusterSummaryIsProvisioning(clusterFeatureSummaries, dependencies))
	m.updateClusterWithOutdatedHelmCharts(clusterKey, csRef, clusterSummaryHasOutdatedHelmCharts(summary.Status.HelmReleaseSummaries))
}

func (m *instance) RemoveClusterProfileStatus(summaryNamespace, summaryName string) {
	csRef := &corev1.ObjectReference{
		Namespace:  summaryNamespace,
		Name:       summaryName,
		Kind:       configv1beta1.ClusterSummaryKind,
		APIVersion: configv1beta1.GroupVersion.String(),
	}

	m.health.removeSummary(csRef)

	m.clusterStatusesMux.Lock()
	defer m.clusterStatusesMux.Unlock()

	if existing, ok := m.clusterSummaryReport[*csRef]; ok {
		clusterKey := clusterIssuesKey(existing.ClusterType, existing.Namespace, existing.ClusterName)
		m.updateClusterWithIssues(clusterKey, csRef, false)
		m.updateClusterProvisioning(clusterKey, csRef, false)
		m.updateClusterWithOutdatedHelmCharts(clusterKey, csRef, false)
	}

	delete(m.clusterSummaryReport, *csRef)
}

// ClusterHasIssues returns true if the cluster has at least one ClusterSummary with a failed feature.
func (m *instance) ClusterHasIssues(clusterType libsveltosv1beta1.ClusterType, clusterNamespace, clusterName string) bool {
	m.clusterStatusesMux.RLock()
	defer m.clusterStatusesMux.RUnlock()

	key := clusterIssuesKey(clusterType, clusterNamespace, clusterName)
	set, ok := m.clusterWithIssues[key]
	return ok && set.Len() > 0
}

// clusterIssuesKey returns the map key for clusterWithIssues.
func clusterIssuesKey(clusterType libsveltosv1beta1.ClusterType, clusterNamespace, clusterName string) string {
	return fmt.Sprintf("%s/%s/%s", clusterType, clusterNamespace, clusterName)
}

// clusterSummaryHasIssues returns true if any feature shows an issue.
// Two cases are covered:
//  1. Status is explicitly Failed or FailedNonRetriable.
//  2. Status is Provisioning but FailureMessage is non-empty — Sveltos retries retriable
//     errors by moving status back to Provisioning without clearing the failure message;
//     the message is only cleared when the feature reaches Provisioned.
func clusterSummaryHasIssues(features []ClusterFeatureSummary) bool {
	for i := range features {
		f := features[i]
		if f.Status == libsveltosv1beta1.FeatureStatusFailed ||
			f.Status == libsveltosv1beta1.FeatureStatusFailedNonRetriable {

			return true
		}
		if f.Status == libsveltosv1beta1.FeatureStatusProvisioning &&
			f.FailureMessage != nil && *f.FailureMessage != "" {

			return true
		}
	}
	return false
}

// updateClusterWithIssues inserts or erases csRef from the per-cluster issues set.
// Must be called with clusterStatusesMux held for writing.
func (m *instance) updateClusterWithIssues(clusterKey string, csRef *corev1.ObjectReference, hasFailed bool) {
	if hasFailed {
		if m.clusterWithIssues[clusterKey] == nil {
			m.clusterWithIssues[clusterKey] = &libsveltosset.Set{}
		}
		m.clusterWithIssues[clusterKey].Insert(csRef)
	} else {
		if set, ok := m.clusterWithIssues[clusterKey]; ok {
			set.Erase(csRef)
			if set.Len() == 0 {
				delete(m.clusterWithIssues, clusterKey)
			}
		}
	}
}

// ClusterIsProvisioning returns true when the cluster has at least one ClusterSummary that
// is actively deploying (Provisioning with no failure) or waiting for dependencies, AND
// has no issues. Issues take precedence — a cluster with failures is not also "provisioning".
func (m *instance) ClusterIsProvisioning(clusterType libsveltosv1beta1.ClusterType, clusterNamespace, clusterName string) bool {
	m.clusterStatusesMux.RLock()
	defer m.clusterStatusesMux.RUnlock()

	key := clusterIssuesKey(clusterType, clusterNamespace, clusterName)
	if set, ok := m.clusterWithIssues[key]; ok && set.Len() > 0 {
		return false
	}
	set, ok := m.clusterProvisioning[key]
	return ok && set.Len() > 0
}

// clusterSummaryIsProvisioning returns true when the ClusterSummary is actively provisioning
// without errors. Two conditions qualify:
//  1. The dependencies field is non-empty and not all features are Provisioned yet
//     (waiting for another ClusterProfile to finish).
//  2. Any feature has Provisioning status with no failure message (clean in-progress deploy).
//
// If all features are already Provisioned the ClusterSummary is done regardless of what
// the dependencies string says — the addon-controller writes informational messages like
// "All dependencies deployed" even after work is complete.
func clusterSummaryIsProvisioning(features []ClusterFeatureSummary, dependencies string) bool {
	if allFeaturesProvisioned(features) {
		return false
	}
	if dependencies != "" {
		return true
	}
	for i := range features {
		f := features[i]
		if f.Status == libsveltosv1beta1.FeatureStatusProvisioning &&
			(f.FailureMessage == nil || *f.FailureMessage == "") {

			return true
		}
	}
	return false
}

// allFeaturesProvisioned returns true when every feature in the ClusterSummary has
// reached FeatureStatusProvisioned. An empty feature list is not considered fully
// provisioned — the ClusterSummary may still be waiting on dependencies before
// deploying begins.
func allFeaturesProvisioned(features []ClusterFeatureSummary) bool {
	if len(features) == 0 {
		return false
	}
	for i := range features {
		if features[i].Status != libsveltosv1beta1.FeatureStatusProvisioned {
			return false
		}
	}
	return true
}

// updateClusterProvisioning inserts or erases csRef from the per-cluster provisioning set.
// Must be called with clusterStatusesMux held for writing.
func (m *instance) updateClusterProvisioning(clusterKey string, csRef *corev1.ObjectReference, isProvisioning bool) {
	if isProvisioning {
		if m.clusterProvisioning[clusterKey] == nil {
			m.clusterProvisioning[clusterKey] = &libsveltosset.Set{}
		}
		m.clusterProvisioning[clusterKey].Insert(csRef)
	} else {
		if set, ok := m.clusterProvisioning[clusterKey]; ok {
			set.Erase(csRef)
			if set.Len() == 0 {
				delete(m.clusterProvisioning, clusterKey)
			}
		}
	}
}

// ClusterHasOutdatedHelmCharts returns true if the cluster has at least one actively-managed
// Helm chart for which a newer version (or a newer same-minor patch) is currently published
// upstream, per addon-controller's periodic check.
func (m *instance) ClusterHasOutdatedHelmCharts(clusterType libsveltosv1beta1.ClusterType, clusterNamespace, clusterName string) bool {
	m.clusterStatusesMux.RLock()
	defer m.clusterStatusesMux.RUnlock()

	key := clusterIssuesKey(clusterType, clusterNamespace, clusterName)
	set, ok := m.clusterWithOutdatedHelmCharts[key]
	return ok && set.Len() > 0
}

// clusterSummaryHasOutdatedHelmCharts returns true if any actively-managed (Status == Managing)
// HelmChartSummary entry has LatestVersion or LatestPatchVersion set.
func clusterSummaryHasOutdatedHelmCharts(helmReleaseSummaries []configv1beta1.HelmChartSummary) bool {
	for i := range helmReleaseSummaries {
		rs := &helmReleaseSummaries[i]
		if rs.Status != configv1beta1.HelmChartStatusManaging {
			continue
		}
		if rs.LatestVersion != nil || rs.LatestPatchVersion != nil {
			return true
		}
	}
	return false
}

// updateClusterWithOutdatedHelmCharts inserts or erases csRef from the per-cluster outdated-Helm-
// chart set. Must be called with clusterStatusesMux held for writing.
func (m *instance) updateClusterWithOutdatedHelmCharts(clusterKey string, csRef *corev1.ObjectReference, hasOutdated bool) {
	if hasOutdated {
		if m.clusterWithOutdatedHelmCharts[clusterKey] == nil {
			m.clusterWithOutdatedHelmCharts[clusterKey] = &libsveltosset.Set{}
		}
		m.clusterWithOutdatedHelmCharts[clusterKey].Insert(csRef)
	} else {
		if set, ok := m.clusterWithOutdatedHelmCharts[clusterKey]; ok {
			set.Erase(csRef)
			if set.Len() == 0 {
				delete(m.clusterWithOutdatedHelmCharts, clusterKey)
			}
		}
	}
}

// getKeyFromObject returns the Key that can be used in the internal reconciler maps.
func getKeyFromObject(scheme *runtime.Scheme, obj client.Object) *corev1.ObjectReference {
	addTypeInformationToObject(scheme, obj)

	apiVersion, kind := obj.GetObjectKind().GroupVersionKind().ToAPIVersionAndKind()

	return &corev1.ObjectReference{
		Namespace:  obj.GetNamespace(),
		Name:       obj.GetName(),
		Kind:       kind,
		APIVersion: apiVersion,
	}
}

func addTypeInformationToObject(scheme *runtime.Scheme, obj client.Object) {
	gvks, _, err := scheme.ObjectKinds(obj)
	if err != nil {
		panic(1)
	}

	for _, gvk := range gvks {
		if gvk.Kind == "" {
			continue
		}
		if gvk.Version == "" || gvk.Version == runtime.APIVersionInternal {
			continue
		}
		obj.GetObjectKind().SetGroupVersionKind(gvk)
		break
	}
}

func verifyLabelConfiguration(summary *configv1beta1.ClusterSummary) bool {
	if summary.Labels == nil {
		return false
	}

	_, err := configv1beta1.GetProfileOwnerReference(summary)
	if err != nil {
		return false
	}

	return summary.Labels[configv1beta1.ClusterNameLabel] != "" &&
		summary.Labels[configv1beta1.ClusterTypeLabel] != ""
}

func MapToClusterFeatureSummaries(featureSummaries *[]configv1beta1.FeatureSummary) []ClusterFeatureSummary {
	clusterFeatureSummaries := make([]ClusterFeatureSummary, 0, len(*featureSummaries))
	for i := range *featureSummaries {
		featureSummary := &(*featureSummaries)[i]
		clusterFeatureSummary := ClusterFeatureSummary{
			FeatureID:      featureSummary.FeatureID,
			Status:         featureSummary.Status,
			FailureMessage: featureSummary.FailureMessage,
			DriftHistory:   featureSummary.DriftHistory.DeepCopy(),
		}
		clusterFeatureSummaries = append(clusterFeatureSummaries, clusterFeatureSummary)
	}

	return clusterFeatureSummaries
}

func (m *instance) validateToken(token string) error {
	config, err := m.getKubernetesRestConfig(token)
	if err != nil {
		return err
	}

	clientset, err := kubernetes.NewForConfig(config)
	if err != nil {
		return err
	}

	_, err = clientset.Discovery().ServerVersion()
	if err != nil {
		return err
	}

	return nil
}

func (m *instance) GetProfiles(ctx context.Context, canListClusterProfiles, canListProfiles bool, user string,
	groups []string,
) (map[corev1.ObjectReference]ProfileInfo, error) {

	if canListClusterProfiles && canListProfiles {
		return m.getCopyOfProfiles(), nil
	}

	// To avoid blocking on lock, get a copy of cached profiles and from this point on use only the copied version
	profileCopy := m.getCopyOfProfiles()
	result := map[corev1.ObjectReference]ProfileInfo{}

	err := m.getAccessibleClusterProfiles(ctx, user, groups, profileCopy, result)
	if err != nil {
		return result, err
	}
	err = m.getAccessibleProfiles(ctx, user, groups, profileCopy, result)
	if err != nil {
		return result, err
	}

	return result, nil
}

func (m *instance) AddProfile(profile *corev1.ObjectReference, selector libsveltosv1beta1.Selector,
	tier int32, syncMode configv1beta1.SyncMode, dependencies *libsveltosset.Set) {

	if dependencies == nil {
		dependencies = &libsveltosset.Set{}
	}

	m.profileMux.Lock()
	defer m.profileMux.Unlock()

	m.appendProfileAsDependent(profile, dependencies)

	profileInfo := m.getProfileInfo(profile)
	// Get cached dependencies
	if profileInfo.Dependencies != nil {
		// Calculate the difference between the previous and current dependency sets for this profileCalculate the difference
		// between the previous and current dependency sets for this profile
		oldDependencies := profileInfo.Dependencies.Difference(dependencies)
		// Remove profile as dependent for obsolete dependencies
		for i := range oldDependencies {
			m.removeProfileDependency(&oldDependencies[i], profile)
		}
	}

	m.profiles[*profile] = ProfileInfo{
		Tier:            tier,
		ClusterSelector: selector,
		Dependencies:    dependencies,
		Dependents:      profileInfo.Dependents,
		SyncMode:        syncMode,
	}
}

func (m *instance) RemoveProfile(profile *corev1.ObjectReference) {
	m.profileMux.Lock()
	defer m.profileMux.Unlock()

	// Get cached dependencies
	profileInfo := m.profiles[*profile]
	if profileInfo.Dependencies != nil {
		oldDependencies := profileInfo.Dependencies.Items()
		// Remove profile as dependent for obsolete dependencies
		for i := range oldDependencies {
			m.removeProfileDependency(&oldDependencies[i], profile)
		}
	}

	delete(m.profiles, *profile)
}

func (m *instance) GetProfile(profile *corev1.ObjectReference) ProfileInfo {
	m.profileMux.Lock()
	defer m.profileMux.Unlock()

	return m.profiles[*profile]
}

// removeProfileDependency removes oldDependency from source's cached dependents
func (m *instance) removeProfileDependency(source, oldDependency *corev1.ObjectReference) {
	profileInfo, ok := m.profiles[*source]
	if !ok {
		return
	}

	dependents := profileInfo.Dependents
	dependents.Erase(oldDependency)
	profileInfo.Dependents = dependents
	m.profiles[*source] = profileInfo
}

// add profile as dependent for any profile in dependencies.
// Dependencies are profile's dependencies. So profile is a dependent for each one of them.
func (m *instance) appendProfileAsDependent(profile *corev1.ObjectReference, dependencies *libsveltosset.Set) {
	items := dependencies.Items()
	for i := range items {
		p := &corev1.ObjectReference{
			Kind:       profile.Kind,
			APIVersion: profile.APIVersion,
			Namespace:  profile.Namespace,
			Name:       items[i].Name,
		}

		profileInfo := m.getProfileInfo(p)
		profileInfo.Dependents.Insert(profile)
		m.setProfileInfo(p, profileInfo)
	}
}

func (m *instance) getProfileInfo(profile *corev1.ObjectReference) *ProfileInfo {
	profileInfo, ok := m.profiles[*profile]
	if !ok {
		return &ProfileInfo{
			Dependencies: &libsveltosset.Set{},
			Dependents:   &libsveltosset.Set{},
		}
	}

	return &profileInfo
}

func (m *instance) setProfileInfo(profile *corev1.ObjectReference, profileInfo *ProfileInfo) {
	m.profiles[*profile] = *profileInfo
}

func (m *instance) getCopyOfProfiles() map[corev1.ObjectReference]ProfileInfo {
	profileCopy := map[corev1.ObjectReference]ProfileInfo{}
	m.profileMux.RLock()
	defer m.profileMux.RUnlock()

	for k := range m.profiles {
		profileCopy[k] = m.profiles[k]
	}

	return profileCopy
}

func (m *instance) getAccessibleClusterProfiles(ctx context.Context, user string, groups []string,
	cachedProfiles, result map[corev1.ObjectReference]ProfileInfo) error {

	clusterProfiles := &configv1beta1.ClusterProfileList{}
	err := m.client.List(ctx, clusterProfiles)
	if err != nil {
		m.logger.V(logs.LogInfo).Info(fmt.Sprintf("failed to list ClusterProfiles: %v", err))
		return err
	}

	for i := range clusterProfiles.Items {
		cp := &clusterProfiles.Items[i]
		ok, err := m.canGetClusterProfile(cp.Name, user, groups)
		if err != nil {
			continue
		}
		if ok {
			profileInfo := getKeyFromObject(m.scheme, cp)
			if v, ok := cachedProfiles[*profileInfo]; ok {
				result[*profileInfo] = v
			}
		}
	}

	return nil
}

func (m *instance) getAccessibleProfiles(ctx context.Context, user string, groups []string,
	cachedProfiles, result map[corev1.ObjectReference]ProfileInfo) error {

	// If user cannot list all Profiles, run a List so to get only Profiles user has access to
	// List (vs using m.profiles) is intentionally done to avoid taking lock for too long
	profiles := &configv1beta1.ProfileList{}
	err := m.client.List(ctx, profiles)
	if err != nil {
		m.logger.V(logs.LogInfo).Info(fmt.Sprintf("failed to list Profiles: %v", err))
		return err
	}

	for i := range profiles.Items {
		p := &profiles.Items[i]
		ok, err := m.canGetProfile(p.Namespace, p.Name, user, groups)
		if err != nil {
			continue
		}
		if ok {
			profileInfo := getKeyFromObject(m.scheme, p)
			if v, ok := cachedProfiles[*profileInfo]; ok {
				result[*profileInfo] = v
			}
		}
	}

	return nil
}
