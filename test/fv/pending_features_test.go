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

package fv_test

import (
	"context"
	"fmt"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/retry"
	"k8s.io/utils/ptr"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"

	configv1beta1 "github.com/projectsveltos/addon-controller/api/v1beta1"
	libsveltosv1beta1 "github.com/projectsveltos/libsveltos/api/v1beta1"
	"github.com/projectsveltos/ui-backend/internal/server"
)

const namespaceYAML = `apiVersion: v1
kind: Namespace
metadata:
  name: %s
  labels:
    name: fv`

// Serial: the spec pauses the kind workload cluster, which every other spec uses. Ginkgo runs Serial
// specs alone, after all the parallel specs have finished.
var _ = Describe("Pending features of a paused cluster", Serial, func() {
	It("reports what is not deployed while the cluster is paused, and nothing once it is resumed", Label("FV"), func() {
		Byf("Creating a cluster-admin-bound ServiceAccount to query ui-backend with")
		token, cleanupAdmin := createAdminToken()
		defer cleanupAdmin()

		Byf("Pausing the cluster")
		// A failed spec must not leave the cluster paused for the next ones
		defer setClusterPaused(false)
		setClusterPaused(true)

		Byf("Creating a ClusterProfile matching the cluster")
		clusterProfile := getClusterProfile("pending-", map[string]string{key: value})
		clusterProfile.Spec.SyncMode = configv1beta1.SyncModeContinuous
		Expect(k8sClient.Create(context.TODO(), clusterProfile)).To(Succeed())

		Eventually(func() bool {
			return getClusterSummary(clusterProfile.Name) != nil
		}, timeout, pollingInterval).Should(BeTrue())

		Byf("Updating the ClusterProfile to reference a ConfigMap with a Namespace")
		configMap := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Namespace: metav1.NamespaceDefault, Name: randomString()},
			Data:       map[string]string{"namespace.yaml": fmt.Sprintf(namespaceYAML, randomString())},
		}
		Expect(k8sClient.Create(context.TODO(), configMap)).To(Succeed())
		defer deleteIgnoringNotFound(configMap)

		err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
			currentClusterProfile := &configv1beta1.ClusterProfile{}
			Expect(k8sClient.Get(context.TODO(), types.NamespacedName{Name: clusterProfile.Name}, currentClusterProfile)).To(Succeed())
			currentClusterProfile.Spec.PolicyRefs = []configv1beta1.PolicyRef{
				{
					Kind:      string(libsveltosv1beta1.ConfigMapReferencedResourceKind),
					Namespace: configMap.Namespace,
					Name:      configMap.Name,
				},
			}
			return k8sClient.Update(context.TODO(), currentClusterProfile)
		})
		Expect(err).To(BeNil())

		Byf("Port-forwarding to ui-backend-manager")
		localPort, stopChan := portForwardToPod(uiBackendPodLabels)
		defer close(stopChan)

		Byf("Verifying /pendingFeatures reports the ConfigMap as not deployed")
		Eventually(func() bool {
			pending := getPendingFeatureOfProfile(localPort, token, clusterProfile.Name)
			return pending != nil &&
				pending.ProfileType == configv1beta1.ClusterProfileKind &&
				pending.FeatureID == libsveltosv1beta1.FeatureResources &&
				pending.Reason == configv1beta1.PendingReasonNotDeployed &&
				len(pending.Items) == 1 &&
				pending.Items[0].Kind == string(libsveltosv1beta1.ConfigMapReferencedResourceKind) &&
				pending.Items[0].Namespace == configMap.Namespace &&
				pending.Items[0].Name == configMap.Name &&
				pending.Items[0].Change == configv1beta1.PendingChangeAdded
		}, timeout, pollingInterval).Should(BeTrue())

		Byf("Resuming the cluster")
		setClusterPaused(false)

		Byf("Verifying /pendingFeatures does not report the ClusterProfile anymore")
		Eventually(func() bool {
			return getPendingFeatureOfProfile(localPort, token, clusterProfile.Name) == nil
		}, timeout, pollingInterval).Should(BeTrue())

		deleteClusterProfile(clusterProfile)
	})
})

// setClusterPaused sets spec.paused on the kind workload cluster.
func setClusterPaused(paused bool) {
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		cluster := &clusterv1.Cluster{}
		Expect(k8sClient.Get(context.TODO(),
			types.NamespacedName{Namespace: kindWorkloadCluster.Namespace, Name: kindWorkloadCluster.Name}, cluster)).To(Succeed())
		cluster.Spec.Paused = ptr.To(paused)
		return k8sClient.Update(context.TODO(), cluster)
	})
	Expect(err).To(BeNil())
}

// getPendingFeatureOfProfile returns the pending feature /pendingFeatures reports for the given ClusterProfile
// on the kind workload cluster, or nil. A request error is a nil result too: callers poll.
func getPendingFeatureOfProfile(localPort int, token, clusterProfileName string) *server.PendingFeatureResult {
	query := workloadClusterQuery()
	query.Set("type", string(libsveltosv1beta1.ClusterTypeCapi))

	result := &server.PendingFeaturesResult{}
	if err := getJSON(localPort, token, "/pendingFeatures?"+query.Encode(), result); err != nil {
		return nil
	}

	for i := range result.PendingFeatures {
		if result.PendingFeatures[i].ProfileName == clusterProfileName {
			return &result.PendingFeatures[i]
		}
	}

	return nil
}
