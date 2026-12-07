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

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/klog/v2/textlogger"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	configv1beta1 "github.com/projectsveltos/addon-controller/api/v1beta1"
	"github.com/projectsveltos/addon-controller/lib/clusterops"
	libsveltosv1beta1 "github.com/projectsveltos/libsveltos/api/v1beta1"
	"github.com/projectsveltos/ui-backend/internal/server"
)

const (
	stageQA   = "qa"
	stageProd = "prod"
)

func sveltosClusterRef(namespace, name string) corev1.ObjectReference {
	return corev1.ObjectReference{
		Kind:       libsveltosv1beta1.SveltosClusterKind,
		APIVersion: libsveltosv1beta1.GroupVersion.String(),
		Namespace:  namespace,
		Name:       name,
	}
}

func newPromotion(name string, stages ...configv1beta1.Stage) *configv1beta1.ClusterPromotion {
	return &configv1beta1.ClusterPromotion{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec:       configv1beta1.ClusterPromotionSpec{Stages: stages},
	}
}

var _ = Describe("ClusterPromotion max failed clusters", func() {
	maxFailed := func(value *intstr.IntOrString, matching int32) int32 {
		stage := &configv1beta1.Stage{Name: stageProd, MaxFailedClusters: value}
		return server.GetMaxFailedClusters(stage, matching)
	}

	It("is zero when not set", func() {
		Expect(maxFailed(nil, 10)).To(Equal(int32(0)))
	})

	It("is the number when absolute", func() {
		Expect(maxFailed(ptr.To(intstr.FromInt32(3)), 10)).To(Equal(int32(3)))
	})

	It("is a number in a string", func() {
		Expect(maxFailed(ptr.To(intstr.FromString("4")), 10)).To(Equal(int32(4)))
	})

	It("rounds a percentage up, like the ClusterPromotion controller", func() {
		Expect(maxFailed(ptr.To(intstr.FromString("5%")), 42)).To(Equal(int32(3)))
		Expect(maxFailed(ptr.To(intstr.FromString("10%")), 0)).To(Equal(int32(0)))
	})
})

var _ = Describe("ClusterPromotion list", func() {
	var logger = textlogger.NewLogger(textlogger.NewConfig())

	It("reports where each stage is, using the stage status", func() {
		promotion := newPromotion(randomString(),
			configv1beta1.Stage{
				Name:    stageQA,
				Trigger: &configv1beta1.Trigger{Auto: &configv1beta1.AutoTrigger{}},
			},
			configv1beta1.Stage{
				Name:                  stageProd,
				MaxFailedClusters:     ptr.To(intstr.FromString("10%")),
				WaitForPausedClusters: ptr.To(false),
			},
		)
		promotion.Status = configv1beta1.ClusterPromotionStatus{
			CurrentStageName: stageProd,
			Stages: []configv1beta1.StageStatus{
				{
					Name:                     stageProd,
					ClusterCounts:            &configv1beta1.StageClusterCounts{Matching: 25, Provisioned: 20, Provisioning: 2, Pending: 1, Failed: 2},
					CurrentStatusDescription: ptr.To("Waiting for all clusters to be Provisioned"),
					FailureMessage:           ptr.To("2 clusters failed"),
				},
			},
		}

		c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(promotion).Build()
		m := server.NewTestInstance(c, logger)

		result, err := m.GetPromotions(context.TODO(), true, "", "", nil)
		Expect(err).To(BeNil())
		Expect(result.TotalPromotions).To(Equal(1))

		summary := result.Promotions[0]
		Expect(summary.CurrentStageName).To(Equal(stageProd))
		Expect(summary.Stages).To(HaveLen(2))

		// A stage the controller has not reported yet has no counts
		qa := summary.Stages[0]
		Expect(qa.Trigger).To(Equal("auto"))
		Expect(qa.ClusterCounts).To(BeNil())
		Expect(qa.WaitForPausedClusters).To(BeTrue())
		Expect(qa.ClusterProfileName).To(Equal(promotion.Name + "-" + stageQA))

		prod := summary.Stages[1]
		Expect(prod.Trigger).To(BeEmpty())
		Expect(prod.WaitForPausedClusters).To(BeFalse())
		Expect(prod.ClusterCounts.Failed).To(Equal(int32(2)))
		// 10% of the 25 matching clusters, rounded up
		Expect(prod.MaxFailedClusters).To(Equal(int32(3)))
		Expect(prod.CurrentStatusDescription).To(Equal("Waiting for all clusters to be Provisioned"))
		Expect(prod.FailureMessage).To(Equal("2 clusters failed"))
	})

	It("sorts by name, filters by name and skips promotions being deleted", func() {
		deleting := newPromotion("zzz-deleting", configv1beta1.Stage{Name: stageQA})
		deleting.Finalizers = []string{configv1beta1.ClusterPromotionFinalizer}
		deleting.DeletionTimestamp = &metav1.Time{Time: metav1.Now().Time}

		c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(
			newPromotion("nginx", configv1beta1.Stage{Name: stageQA}),
			newPromotion("cert-manager", configv1beta1.Stage{Name: stageQA}),
			deleting,
		).Build()
		m := server.NewTestInstance(c, logger)

		result, err := m.GetPromotions(context.TODO(), true, "", "", nil)
		Expect(err).To(BeNil())
		Expect(result.TotalPromotions).To(Equal(2))
		Expect(result.Promotions[0].Name).To(Equal("cert-manager"))
		Expect(result.Promotions[1].Name).To(Equal("nginx"))

		result, err = m.GetPromotions(context.TODO(), true, "NGI", "", nil)
		Expect(err).To(BeNil())
		Expect(result.Promotions).To(HaveLen(1))
		Expect(result.Promotions[0].Name).To(Equal("nginx"))
	})

	It("counts what the promotion deploys", func() {
		promotion := newPromotion(randomString(), configv1beta1.Stage{Name: stageQA})
		promotion.Spec.ProfileSpec.KustomizationRefs = []configv1beta1.KustomizationRef{{Name: "first"}}
		promotion.Spec.ProfileSpec.PolicyRefs = []configv1beta1.PolicyRef{{Name: "a"}, {Name: "b"}, {Name: "c"}}
		promotion.Spec.ProfileSpec.HelmCharts = []configv1beta1.HelmChart{{ChartName: "x"}, {ChartName: "y"}}

		c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(promotion).Build()
		m := server.NewTestInstance(c, logger)

		result, err := m.GetPromotions(context.TODO(), true, "", "", nil)
		Expect(err).To(BeNil())
		Expect(result.Promotions[0].Deployed).To(Equal(server.DeployedCounts{
			HelmCharts: 2, PolicyRefs: 3, KustomizationRefs: 1,
		}))
	})

	It("returns an empty list, not null, when there are no promotions", func() {
		c := fake.NewClientBuilder().WithScheme(scheme).Build()
		m := server.NewTestInstance(c, logger)

		result, err := m.GetPromotions(context.TODO(), true, "", "", nil)
		Expect(err).To(BeNil())
		Expect(result.Promotions).ToNot(BeNil())
		Expect(result.Promotions).To(BeEmpty())
	})

	It("returns an empty list when the ClusterPromotion CRD is not installed", func() {
		// envtest does not install any CRD
		realClient, err := client.New(cfg, client.Options{Scheme: scheme})
		Expect(err).To(BeNil())
		m := server.NewTestInstance(realClient, logger)

		result, err := m.GetPromotions(context.TODO(), true, "", "", nil)
		Expect(err).To(BeNil())
		Expect(result.Promotions).To(BeEmpty())

		details, err := m.GetPromotionDetails(context.TODO(), randomString())
		Expect(err).To(BeNil())
		Expect(details).To(BeNil())
	})
})

var _ = Describe("ClusterPromotion permissions", func() {
	var k8sClient client.Client

	BeforeEach(func() {
		var err error
		k8sClient, err = client.New(cfg, client.Options{Scheme: scheme})
		Expect(err).To(BeNil())
	})

	grant := func(user string, rule rbacv1.PolicyRule) {
		role := &rbacv1.ClusterRole{
			ObjectMeta: metav1.ObjectMeta{Name: randomString()},
			Rules:      []rbacv1.PolicyRule{rule},
		}
		Expect(k8sClient.Create(context.TODO(), role)).To(Succeed())
		binding := &rbacv1.ClusterRoleBinding{
			ObjectMeta: metav1.ObjectMeta{Name: randomString()},
			RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: clusterRoleKind, Name: role.Name},
			Subjects:   []rbacv1.Subject{{Kind: rbacv1.UserKind, Name: user, APIGroup: rbacv1.GroupName}},
		}
		Expect(k8sClient.Create(context.TODO(), binding)).To(Succeed())
	}

	It("a user with get on one promotion only sees that promotion", func() {
		allowed := newPromotion(randomString(), configv1beta1.Stage{Name: stageQA})
		hidden := newPromotion(randomString(), configv1beta1.Stage{Name: stageQA})

		user := randomString()
		grant(user, rbacv1.PolicyRule{
			APIGroups:     []string{configv1beta1.GroupVersion.Group},
			Resources:     []string{rbacClusterPromotions},
			ResourceNames: []string{allowed.Name},
			Verbs:         []string{verbGet},
		})

		fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(allowed, hidden).Build()
		m := server.NewTestInstanceWithConfig(cfg, fakeClient, textlogger.NewLogger(textlogger.NewConfig()))

		Eventually(func() bool {
			ok, err := m.CanGetClusterPromotion(allowed.Name, user, nil)
			return err == nil && ok
		}).Should(BeTrue())

		canListAll, err := m.CanGetClusterPromotions(user, nil)
		Expect(err).To(BeNil())
		Expect(canListAll).To(BeFalse())

		result, err := m.GetPromotions(context.TODO(), canListAll, "", user, nil)
		Expect(err).To(BeNil())
		Expect(result.Promotions).To(HaveLen(1))
		Expect(result.Promotions[0].Name).To(Equal(allowed.Name))
	})
})

var _ = Describe("ClusterPromotion details", func() {
	var logger = textlogger.NewLogger(textlogger.NewConfig())

	It("reports the spec of the promotion and, for each stage, its selector, trigger and counts", func() {
		promotion := newPromotion(randomString(), configv1beta1.Stage{
			Name:            stageProd,
			ClusterSelector: libsveltosv1beta1.Selector{LabelSelector: metav1.LabelSelector{MatchLabels: map[string]string{"env": stageProd}}},
			Trigger:         &configv1beta1.Trigger{Manual: &configv1beta1.ManualTrigger{}},
		})
		promotion.Spec.ProfileSpec.Tier = 50
		promotion.Status.Stages = []configv1beta1.StageStatus{{
			Name:          stageProd,
			ClusterCounts: &configv1beta1.StageClusterCounts{Matching: 3, Failed: 1, Provisioning: 1, Pending: 1},
			// The clusters are not returned: /profile has them for the stage's ClusterProfile
			FailedClusters: []configv1beta1.FailedCluster{
				{ClusterRef: sveltosClusterRef("mgmt", "failed"), FailureMessage: "helm install: timeout"},
			},
		}}

		c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(promotion).Build()
		m := server.NewTestInstance(c, logger)

		details, err := m.GetPromotionDetails(context.TODO(), promotion.Name)
		Expect(err).To(BeNil())

		Expect(details.ProfileSpec.Tier).To(Equal(int32(50)))
		Expect(details.Stages).To(HaveLen(1))
		stage := details.Stages[0]
		Expect(stage.ClusterSelector.MatchLabels).To(HaveKeyWithValue("env", stageProd))
		Expect(stage.Trigger.Manual).ToNot(BeNil())
		Expect(stage.ClusterCounts.Failed).To(Equal(int32(1)))
		Expect(stage.ClusterProfileName).To(Equal(promotion.Name + "-" + stageProd))
	})

	It("returns nil when the promotion does not exist", func() {
		c := fake.NewClientBuilder().WithScheme(scheme).Build()
		m := server.NewTestInstance(c, logger)

		details, err := m.GetPromotionDetails(context.TODO(), randomString())
		Expect(err).To(BeNil())
		Expect(details).To(BeNil())
	})
})

var _ = Describe("ClusterPromotion stage counts worked out by ui-backend", func() {
	var logger = textlogger.NewLogger(textlogger.NewConfig())

	// newStageProfile returns the ClusterProfile of a stage, matching the clusters
	newStageProfile := func(promotionName, stageName string, clusters ...string) *configv1beta1.ClusterProfile {
		profile := &configv1beta1.ClusterProfile{
			ObjectMeta: metav1.ObjectMeta{Name: promotionName + "-" + stageName},
		}
		for _, cluster := range clusters {
			profile.Status.MatchingClusterRefs = append(profile.Status.MatchingClusterRefs,
				sveltosClusterRef("mgmt", cluster))
		}
		return profile
	}

	// summaryOf returns the cached status of the ClusterSummary which deploys the stage's profile to the cluster
	summaryOf := func(profile *configv1beta1.ClusterProfile, cluster string,
		status libsveltosv1beta1.FeatureStatus, failure *string) (corev1.ObjectReference, server.ClusterProfileStatus) {

		name := clusterops.GetClusterSummaryName(configv1beta1.ClusterProfileKind, profile.Name, cluster, true)
		ref := corev1.ObjectReference{
			Namespace:  "mgmt",
			Name:       name,
			Kind:       configv1beta1.ClusterSummaryKind,
			APIVersion: configv1beta1.GroupVersion.String(),
		}
		return ref, server.ClusterProfileStatus{
			Summary: []server.ClusterFeatureSummary{
				{FeatureID: libsveltosv1beta1.FeatureHelm, Status: status, FailureMessage: failure},
			},
		}
	}

	It("counts the clusters by state when the controller does not report the counts", func() {
		promotion := newPromotion(randomString(),
			configv1beta1.Stage{Name: stageQA, MaxFailedClusters: ptr.To(intstr.FromString("50%"))},
			configv1beta1.Stage{Name: stageProd},
		)
		// The controller says which stage it is on, nothing else
		promotion.Status.CurrentStageName = stageQA
		promotion.Status.Stages = []configv1beta1.StageStatus{{
			Name:                     stageQA,
			CurrentStatusDescription: ptr.To("Clusters are being provisioned"),
		}}

		profile := newStageProfile(promotion.Name, stageQA, "ok", "broken", "retrying", "working", "waiting", "stopped")
		statuses := map[corev1.ObjectReference]server.ClusterProfileStatus{}
		add := func(cluster string, status libsveltosv1beta1.FeatureStatus, failure *string) {
			ref, clusterStatus := summaryOf(profile, cluster, status, failure)
			statuses[ref] = clusterStatus
		}
		add("ok", libsveltosv1beta1.FeatureStatusProvisioned, nil)
		add("broken", libsveltosv1beta1.FeatureStatusFailed, ptr.To("Widget not found"))
		// Retriable errors go back to Provisioning keeping the failure message: still a failure
		add("retrying", libsveltosv1beta1.FeatureStatusProvisioning, ptr.To("timeout"))
		add("working", libsveltosv1beta1.FeatureStatusProvisioning, nil)
		add("stopped", libsveltosv1beta1.FeatureStatusFailedNonRetriable, ptr.To("invalid chart"))
		// "waiting" has no ClusterSummary yet

		c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(promotion, profile).Build()
		m := server.NewTestInstance(c, logger).SetClusterSummaryStatuses(statuses)

		result, err := m.GetPromotions(context.TODO(), true, "", "", nil)
		Expect(err).To(BeNil())
		Expect(result.Promotions).To(HaveLen(1))

		qa := result.Promotions[0].Stages[0]
		Expect(qa.ClusterCounts).ToNot(BeNil())
		Expect(*qa.ClusterCounts).To(Equal(configv1beta1.StageClusterCounts{
			Matching: 6, Provisioned: 1, Provisioning: 1, Pending: 1, Failed: 3,
		}))
		// Sveltos keeps retrying "broken" and "retrying", not "stopped"
		Expect(qa.FailedNonRetriable).To(Equal(int32(1)))
		// A percentage is of the clusters worked out here
		Expect(qa.MaxFailedClusters).To(Equal(int32(3)))
		Expect(qa.CurrentStatusDescription).To(Equal("Clusters are being provisioned"))

		// The ClusterProfile of the stage does not exist: the stage has not been reached
		Expect(result.Promotions[0].Stages[1].ClusterCounts).To(BeNil())

		details, err := m.GetPromotionDetails(context.TODO(), promotion.Name)
		Expect(err).To(BeNil())
		Expect(details.Stages[0].ClusterCounts).To(Equal(qa.ClusterCounts))
	})

	It("reports nothing for a stage the current run has not reached, even if its ClusterProfile is left from the previous run", func() {
		promotion := newPromotion(randomString(),
			configv1beta1.Stage{Name: stageQA},
			configv1beta1.Stage{Name: stageProd},
		)
		promotion.Status.CurrentStageName = stageQA
		promotion.Status.Stages = []configv1beta1.StageStatus{{
			Name:                     stageQA,
			CurrentStatusDescription: ptr.To("Clusters are being provisioned"),
		}}

		// Provisioned by the previous run of the pipeline
		qaProfile := newStageProfile(promotion.Name, stageQA, "one")
		prodProfile := newStageProfile(promotion.Name, stageProd, "two")
		statuses := map[corev1.ObjectReference]server.ClusterProfileStatus{}
		ref, clusterStatus := summaryOf(prodProfile, "two", libsveltosv1beta1.FeatureStatusProvisioned, nil)
		statuses[ref] = clusterStatus

		c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(promotion, qaProfile, prodProfile).Build()
		m := server.NewTestInstance(c, logger).SetClusterSummaryStatuses(statuses)

		result, err := m.GetPromotions(context.TODO(), true, "", "", nil)
		Expect(err).To(BeNil())
		prod := result.Promotions[0].Stages[1]
		Expect(prod.ClusterCounts).To(BeNil())
		Expect(prod.FailedNonRetriable).To(Equal(int32(0)))
	})

	It("prefers the counts reported by the controller", func() {
		promotion := newPromotion(randomString(), configv1beta1.Stage{Name: stageQA})
		promotion.Status.Stages = []configv1beta1.StageStatus{{
			Name:          stageQA,
			ClusterCounts: &configv1beta1.StageClusterCounts{Matching: 9, Provisioned: 9},
		}}

		profile := newStageProfile(promotion.Name, stageQA, "one")
		ref, clusterStatus := summaryOf(profile, "one", libsveltosv1beta1.FeatureStatusFailed, nil)
		statuses := map[corev1.ObjectReference]server.ClusterProfileStatus{ref: clusterStatus}

		c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(promotion, profile).Build()
		m := server.NewTestInstance(c, logger).SetClusterSummaryStatuses(statuses)

		result, err := m.GetPromotions(context.TODO(), true, "", "", nil)
		Expect(err).To(BeNil())
		Expect(*result.Promotions[0].Stages[0].ClusterCounts).To(Equal(
			configv1beta1.StageClusterCounts{Matching: 9, Provisioned: 9}))
		// No failed cluster reported: nothing to look at
		Expect(result.Promotions[0].Stages[0].FailedNonRetriable).To(Equal(int32(0)))
	})

	It("tells which failed clusters are not retried even when the controller reports the counts", func() {
		promotion := newPromotion(randomString(), configv1beta1.Stage{Name: stageQA})
		promotion.Status.Stages = []configv1beta1.StageStatus{{
			Name:          stageQA,
			ClusterCounts: &configv1beta1.StageClusterCounts{Matching: 2, Failed: 2},
		}}

		profile := newStageProfile(promotion.Name, stageQA, "retried", "stopped")
		statuses := map[corev1.ObjectReference]server.ClusterProfileStatus{}
		ref, clusterStatus := summaryOf(profile, "retried", libsveltosv1beta1.FeatureStatusFailed, ptr.To("timeout"))
		statuses[ref] = clusterStatus
		ref, clusterStatus = summaryOf(profile, "stopped", libsveltosv1beta1.FeatureStatusFailedNonRetriable,
			ptr.To("invalid chart"))
		statuses[ref] = clusterStatus

		c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(promotion, profile).Build()
		m := server.NewTestInstance(c, logger).SetClusterSummaryStatuses(statuses)

		result, err := m.GetPromotions(context.TODO(), true, "", "", nil)
		Expect(err).To(BeNil())
		stage := result.Promotions[0].Stages[0]
		Expect(*stage.ClusterCounts).To(Equal(configv1beta1.StageClusterCounts{Matching: 2, Failed: 2}))
		Expect(stage.FailedNonRetriable).To(Equal(int32(1)))
	})
})
