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

	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/klog/v2/textlogger"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	configv1beta1 "github.com/projectsveltos/addon-controller/api/v1beta1"
	"github.com/projectsveltos/ui-backend/internal/server"
)

const stageStaging = "staging"

// newPromotionWithManualQA returns a promotion qa -> staging -> prod. qa has a manual trigger with a delay, which
// approving must leave alone. qa reports awaitingDescription as its status.
func newPromotionWithManualQA(awaitingDescription string) *configv1beta1.ClusterPromotion {
	promotion := newPromotion(randomString(),
		configv1beta1.Stage{
			Name: stageQA,
			Trigger: &configv1beta1.Trigger{
				Manual: &configv1beta1.ManualTrigger{
					Delay:          &metav1.Duration{Duration: 600000000000},
					AutomaticReset: true,
				},
			},
		},
		configv1beta1.Stage{
			Name:    stageStaging,
			Trigger: &configv1beta1.Trigger{Auto: &configv1beta1.AutoTrigger{}},
		},
		configv1beta1.Stage{Name: stageProd},
	)
	promotion.Status.Stages = []configv1beta1.StageStatus{
		{Name: stageQA, CurrentStatusDescription: ptr.To(awaitingDescription)},
	}

	return promotion
}

func getPromotionSpecStage(c client.Client, promotionName, stageName string) *configv1beta1.Stage {
	promotion := &configv1beta1.ClusterPromotion{}
	Expect(c.Get(context.TODO(), types.NamespacedName{Name: promotionName}, promotion)).To(Succeed())
	for i := range promotion.Spec.Stages {
		if promotion.Spec.Stages[i].Name == stageName {
			return &promotion.Spec.Stages[i]
		}
	}
	Fail("stage " + stageName + " not found")
	return nil
}

var _ = Describe("ClusterPromotion stage awaiting approval", func() {
	var logger = textlogger.NewLogger(textlogger.NewConfig())

	awaitingStages := func(promotion *configv1beta1.ClusterPromotion) map[string]bool {
		c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(promotion).Build()
		m := server.NewTestInstance(c, logger)

		details, err := m.GetPromotionDetails(context.TODO(), promotion.Name)
		Expect(err).To(BeNil())

		awaiting := map[string]bool{}
		for i := range details.Stages {
			awaiting[details.Stages[i].Name] = details.Stages[i].AwaitingApproval
		}
		return awaiting
	}

	It("is set only on a stage with a manual trigger which the controller reports as waiting for approval", func() {
		promotion := newPromotionWithManualQA(server.AwaitingApprovalDescription)

		Expect(awaitingStages(promotion)).To(Equal(map[string]bool{stageQA: true, stageStaging: false, stageProd: false}))
	})

	It("is set when the controller appends a timestamp to the description", func() {
		promotion := newPromotionWithManualQA(server.AwaitingApprovalDescription + " (2026-12-16T17:53:59Z)")

		Expect(awaitingStages(promotion)[stageQA]).To(BeTrue())
	})

	It("is not set while the stage still has something to do before the approval", func() {
		promotion := newPromotionWithManualQA("Waiting for all clusters to be Provisioned")

		Expect(awaitingStages(promotion)[stageQA]).To(BeFalse())
	})

	It("is not set when the stage has no status yet", func() {
		promotion := newPromotionWithManualQA(server.AwaitingApprovalDescription)
		promotion.Status.Stages = nil

		Expect(awaitingStages(promotion)[stageQA]).To(BeFalse())
	})

	It("is not set once the stage is approved", func() {
		promotion := newPromotionWithManualQA(server.AwaitingApprovalDescription)
		promotion.Spec.Stages[0].Trigger.Manual.Approved = ptr.To(true)

		Expect(awaitingStages(promotion)[stageQA]).To(BeFalse())
	})

	It("is not set on an automatic trigger, even if the status says so", func() {
		promotion := newPromotionWithManualQA(server.AwaitingApprovalDescription)
		promotion.Status.Stages = append(promotion.Status.Stages,
			configv1beta1.StageStatus{Name: stageStaging, CurrentStatusDescription: ptr.To(server.AwaitingApprovalDescription)})

		Expect(awaitingStages(promotion)[stageStaging]).To(BeFalse())
	})

	It("is not set on the last stage: there is no next stage to move on to", func() {
		promotion := newPromotionWithManualQA(server.AwaitingApprovalDescription)
		promotion.Spec.Stages[2].Trigger = &configv1beta1.Trigger{Manual: &configv1beta1.ManualTrigger{}}
		promotion.Status.Stages = append(promotion.Status.Stages,
			configv1beta1.StageStatus{Name: stageProd, CurrentStatusDescription: ptr.To(server.AwaitingApprovalDescription)})

		Expect(awaitingStages(promotion)[stageProd]).To(BeFalse())
	})
})

var _ = Describe("Approve a stage of a ClusterPromotion", func() {
	approve := func(c client.Client, promotionName, stageName string) error {
		return server.ApprovePromotionStage(context.TODO(), c,
			&server.ApprovePromotionRequest{Name: promotionName, Stage: stageName})
	}

	It("sets approved on the stage which waits for it and leaves the rest of the spec alone", func() {
		promotion := newPromotionWithManualQA(server.AwaitingApprovalDescription)
		c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(promotion).Build()

		Expect(approve(c, promotion.Name, stageQA)).To(Succeed())

		manual := getPromotionSpecStage(c, promotion.Name, stageQA).Trigger.Manual
		Expect(manual.Approved).To(Equal(ptr.To(true)))
		Expect(manual.Delay).ToNot(BeNil())
		Expect(manual.AutomaticReset).To(BeTrue())

		Expect(getPromotionSpecStage(c, promotion.Name, stageStaging).Trigger.Auto).ToNot(BeNil())
		Expect(getPromotionSpecStage(c, promotion.Name, stageProd).Trigger).To(BeNil())
	})

	It("succeeds and changes nothing when the stage is approved already, whatever its status", func() {
		promotion := newPromotionWithManualQA("Running Post-Promotion Health Checks")
		promotion.Spec.Stages[0].Trigger.Manual.Approved = ptr.To(true)
		c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(promotion).Build()

		Expect(approve(c, promotion.Name, stageQA)).To(Succeed())

		Expect(getPromotionSpecStage(c, promotion.Name, stageQA).Trigger.Manual.Approved).To(Equal(ptr.To(true)))
	})

	It("rejects a stage which is not waiting for approval and does not touch the ClusterPromotion", func() {
		promotion := newPromotionWithManualQA("Waiting for all clusters to be Provisioned")
		c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(promotion).Build()

		err := approve(c, promotion.Name, stageQA)
		Expect(err).To(MatchError(server.ErrPromotionNotAwaitingApproval))

		Expect(getPromotionSpecStage(c, promotion.Name, stageQA).Trigger.Manual.Approved).To(BeNil())
	})

	It("rejects a stage which does not exist", func() {
		promotion := newPromotionWithManualQA(server.AwaitingApprovalDescription)
		c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(promotion).Build()

		Expect(approve(c, promotion.Name, randomString())).To(MatchError(server.ErrInvalidRequest))
	})

	It("rejects a stage with an automatic trigger", func() {
		promotion := newPromotionWithManualQA(server.AwaitingApprovalDescription)
		c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(promotion).Build()

		Expect(approve(c, promotion.Name, stageStaging)).To(MatchError(server.ErrInvalidRequest))
	})

	It("rejects the last stage", func() {
		promotion := newPromotionWithManualQA(server.AwaitingApprovalDescription)
		promotion.Spec.Stages[2].Trigger = &configv1beta1.Trigger{Manual: &configv1beta1.ManualTrigger{}}
		c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(promotion).Build()

		Expect(approve(c, promotion.Name, stageProd)).To(MatchError(server.ErrInvalidRequest))
	})

	It("requires the name of the promotion and of the stage", func() {
		c := fake.NewClientBuilder().WithScheme(scheme).Build()

		Expect(approve(c, "", stageQA)).To(MatchError(server.ErrInvalidRequest))
		Expect(approve(c, randomString(), "")).To(MatchError(server.ErrInvalidRequest))
	})

	It("reports a ClusterPromotion which does not exist as not found", func() {
		c := fake.NewClientBuilder().WithScheme(scheme).Build()

		Expect(apierrors.IsNotFound(approve(c, randomString(), stageQA))).To(BeTrue())
	})

	It("reports a ClusterPromotion which changed while approving as changed", func() {
		promotion := newPromotionWithManualQA(server.AwaitingApprovalDescription)
		// What the API server answers when the test operation of the JSON Patch fails
		patchFails := func(_ context.Context, _ client.WithWatch, obj client.Object, _ client.Patch,
			_ ...client.PatchOption) error {

			return apierrors.NewInvalid(schema.GroupKind{Group: configv1beta1.GroupVersion.Group, Kind: "ClusterPromotion"},
				obj.GetName(), nil)
		}
		c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(promotion).
			WithInterceptorFuncs(interceptor.Funcs{Patch: patchFails}).Build()

		Expect(approve(c, promotion.Name, stageQA)).To(MatchError(server.ErrPromotionChanged))
	})

	It("does not hide an error of the API server, such as forbidden", func() {
		promotion := newPromotionWithManualQA(server.AwaitingApprovalDescription)
		forbidden := func(_ context.Context, _ client.WithWatch, obj client.Object, _ client.Patch,
			_ ...client.PatchOption) error {

			return apierrors.NewForbidden(schema.GroupResource{Group: configv1beta1.GroupVersion.Group,
				Resource: "clusterpromotions"}, obj.GetName(), nil)
		}
		c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(promotion).
			WithInterceptorFuncs(interceptor.Funcs{Patch: forbidden}).Build()

		Expect(apierrors.IsForbidden(approve(c, promotion.Name, stageQA))).To(BeTrue())
	})
})

var _ = Describe("ClusterPromotion approval permission", func() {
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

	It("is granted by patch on that ClusterPromotion, and not by get", func() {
		approver := randomString()
		viewer := randomString()
		promotionName := randomString()
		otherPromotionName := randomString()

		grant(approver, rbacv1.PolicyRule{
			APIGroups:     []string{configv1beta1.GroupVersion.Group},
			Resources:     []string{rbacClusterPromotions},
			ResourceNames: []string{promotionName},
			Verbs:         []string{verbGet, verbPatch},
		})
		grant(viewer, rbacv1.PolicyRule{
			APIGroups: []string{configv1beta1.GroupVersion.Group},
			Resources: []string{rbacClusterPromotions},
			Verbs:     []string{verbGet},
		})

		fakeClient := fake.NewClientBuilder().WithScheme(scheme).Build()
		m := server.NewTestInstanceWithConfig(cfg, fakeClient, textlogger.NewLogger(textlogger.NewConfig()))

		Eventually(func() bool {
			ok, err := m.CanPatchClusterPromotion(promotionName, approver, nil)
			return err == nil && ok
		}).Should(BeTrue())

		ok, err := m.CanPatchClusterPromotion(otherPromotionName, approver, nil)
		Expect(err).To(BeNil())
		Expect(ok).To(BeFalse())

		ok, err = m.CanPatchClusterPromotion(promotionName, viewer, nil)
		Expect(err).To(BeNil())
		Expect(ok).To(BeFalse())
	})
})
