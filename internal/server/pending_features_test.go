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
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/klog/v2/textlogger"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	configv1beta1 "github.com/projectsveltos/addon-controller/api/v1beta1"
	libsveltosv1beta1 "github.com/projectsveltos/libsveltos/api/v1beta1"
	"github.com/projectsveltos/ui-backend/internal/server"
)

const (
	helmChartKind   = "HelmChart"
	certManagerName = "cert-manager"
	kyvernoName     = "kyverno"
)

var _ = Describe("Pending features", func() {
	It("getPendingFeaturesResult returns an empty, non nil list when nothing is pending", func() {
		statuses := []server.ClusterProfileStatus{
			{ProfileName: randomString(), ProfileType: configv1beta1.ClusterProfileKind},
		}

		result := server.GetPendingFeaturesResult(statuses)
		Expect(result.TotalPendingFeatures).To(BeZero())
		Expect(result.PendingFeatures).ToNot(BeNil())
		Expect(result.PendingFeatures).To(BeEmpty())
	})

	It("getPendingFeaturesResult reports the profile, reason, message and items of each pending feature", func() {
		profileName := randomString()
		message := "what changed is not known until it is deployed again"

		statuses := []server.ClusterProfileStatus{
			{
				ProfileName: profileName,
				ProfileType: configv1beta1.ClusterProfileKind,
				PendingFeatures: []configv1beta1.PendingFeature{
					{
						FeatureID: libsveltosv1beta1.FeatureHelm,
						Reason:    configv1beta1.PendingReasonConfigurationChanged,
						Items: []configv1beta1.PendingItem{
							{
								Kind: helmChartKind, Namespace: certManagerName, Name: certManagerName,
								Change: configv1beta1.PendingChangeChanged, Detail: "version v1.14.2 -> v1.15.0",
							},
						},
						ItemsTruncated: true,
					},
					{
						FeatureID: libsveltosv1beta1.FeatureResources,
						Reason:    configv1beta1.PendingReasonConfigurationChanged,
						Message:   &message,
					},
				},
			},
		}

		result := server.GetPendingFeaturesResult(statuses)
		Expect(result.TotalPendingFeatures).To(Equal(2))
		Expect(result.PendingFeatures).To(HaveLen(2))

		helm := result.PendingFeatures[0]
		Expect(helm.ProfileName).To(Equal(profileName))
		Expect(helm.ProfileType).To(Equal(configv1beta1.ClusterProfileKind))
		Expect(helm.FeatureID).To(Equal(libsveltosv1beta1.FeatureHelm))
		Expect(helm.Reason).To(Equal(configv1beta1.PendingReasonConfigurationChanged))
		Expect(helm.Message).To(BeEmpty())
		Expect(helm.Items).To(HaveLen(1))
		Expect(helm.Items[0].Detail).To(Equal("version v1.14.2 -> v1.15.0"))
		Expect(helm.ItemsTruncated).To(BeTrue())

		resources := result.PendingFeatures[1]
		Expect(resources.FeatureID).To(Equal(libsveltosv1beta1.FeatureResources))
		Expect(resources.Message).To(Equal(message))
		// The dashboard iterates over items: it must be an empty list, never null
		Expect(resources.Items).ToNot(BeNil())
		Expect(resources.Items).To(BeEmpty())
	})

	It("getPendingFeaturesResult orders by profile type, profile name and feature", func() {
		pending := func(featureID libsveltosv1beta1.FeatureID) configv1beta1.PendingFeature {
			return configv1beta1.PendingFeature{
				FeatureID: featureID, Reason: configv1beta1.PendingReasonNotDeployed,
			}
		}

		statuses := []server.ClusterProfileStatus{
			{
				ProfileName: "b", ProfileType: configv1beta1.ProfileKind,
				PendingFeatures: []configv1beta1.PendingFeature{pending(libsveltosv1beta1.FeatureHelm)},
			},
			{
				ProfileName: "b", ProfileType: configv1beta1.ClusterProfileKind,
				PendingFeatures: []configv1beta1.PendingFeature{
					pending(libsveltosv1beta1.FeatureResources), pending(libsveltosv1beta1.FeatureHelm),
				},
			},
			{
				ProfileName: "a", ProfileType: configv1beta1.ClusterProfileKind,
				PendingFeatures: []configv1beta1.PendingFeature{pending(libsveltosv1beta1.FeatureHelm)},
			},
		}

		result := server.GetPendingFeaturesResult(statuses)
		Expect(result.PendingFeatures).To(HaveLen(4))

		type key struct {
			profileType, profileName string
			featureID                libsveltosv1beta1.FeatureID
		}
		keys := make([]key, 0, len(result.PendingFeatures))
		for i := range result.PendingFeatures {
			keys = append(keys, key{
				profileType: result.PendingFeatures[i].ProfileType,
				profileName: result.PendingFeatures[i].ProfileName,
				featureID:   result.PendingFeatures[i].FeatureID,
			})
		}

		Expect(keys).To(Equal([]key{
			{configv1beta1.ClusterProfileKind, "a", libsveltosv1beta1.FeatureHelm},
			{configv1beta1.ClusterProfileKind, "b", libsveltosv1beta1.FeatureHelm},
			{configv1beta1.ClusterProfileKind, "b", libsveltosv1beta1.FeatureResources},
			{configv1beta1.ProfileKind, "b", libsveltosv1beta1.FeatureHelm},
		}))
	})

	It("AddClusterProfileStatus caches the pending features of a ClusterSummary, and clears them when resumed", func() {
		scheme, err := setupScheme()
		Expect(err).To(BeNil())
		c := fake.NewClientBuilder().WithScheme(scheme).Build()
		logger := textlogger.NewLogger(textlogger.NewConfig())

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		server.InitializeManagerInstance(ctx, nil, c, scheme, randomPort(), logger)
		manager := server.GetManagerInstance()

		namespace := randomString()
		clusterName := randomString()
		clusterSummary := createTestClusterSummary(randomString(), namespace, namespace, clusterName,
			[]configv1beta1.FeatureSummary{})
		clusterSummary.Status.PendingFeatures = []configv1beta1.PendingFeature{
			{
				FeatureID: libsveltosv1beta1.FeatureHelm,
				Reason:    configv1beta1.PendingReasonConfigurationChanged,
				Items: []configv1beta1.PendingItem{
					{Kind: helmChartKind, Namespace: kyvernoName, Name: kyvernoName, Change: configv1beta1.PendingChangeAdded},
				},
			},
		}

		manager.AddClusterProfileStatus(clusterSummary)

		statuses := manager.GetClusterProfileStatusesByCluster(&namespace, &clusterName, libsveltosv1beta1.ClusterTypeCapi)
		Expect(statuses).To(HaveLen(1))
		Expect(statuses[0].PendingFeatures).To(HaveLen(1))
		Expect(statuses[0].PendingFeatures[0].FeatureID).To(Equal(libsveltosv1beta1.FeatureHelm))

		// The cache does not share memory with the object received from the informer
		clusterSummary.Status.PendingFeatures[0].Items[0].Name = "changed-after-caching"
		statuses = manager.GetClusterProfileStatusesByCluster(&namespace, &clusterName, libsveltosv1beta1.ClusterTypeCapi)
		Expect(statuses[0].PendingFeatures[0].Items[0].Name).To(Equal(kyvernoName))

		// Cluster is resumed: addon-controller clears Status.PendingFeatures
		clusterSummary.Status.PendingFeatures = nil
		manager.AddClusterProfileStatus(clusterSummary)

		statuses = manager.GetClusterProfileStatusesByCluster(&namespace, &clusterName, libsveltosv1beta1.ClusterTypeCapi)
		Expect(statuses).To(HaveLen(1))
		Expect(statuses[0].PendingFeatures).To(BeEmpty())
		Expect(server.GetPendingFeaturesResult(statuses).PendingFeatures).To(BeEmpty())

		manager.RemoveClusterProfileStatus(namespace, clusterSummary.Name)
	})
})
