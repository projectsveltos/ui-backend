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
	"net/http"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/util/retry"
	"k8s.io/utils/ptr"

	configv1beta1 "github.com/projectsveltos/addon-controller/api/v1beta1"
	libsveltosv1beta1 "github.com/projectsveltos/libsveltos/api/v1beta1"
	"github.com/projectsveltos/ui-backend/internal/server"
)

const (
	// The chart is only part of the ClusterPromotion spec: nothing deploys it
	promotionChartName = "ingress-nginx"

	promotionStagingStage    = "staging"
	promotionProductionStage = "production"

	promotionStatusDescription = "Waiting for manual approval to move to production"
	// clusterPromotionsResource is the resource name of ClusterPromotions in an RBAC rule
	clusterPromotionsResource = "clusterpromotions"
	// What the ClusterPromotion controller reports once a stage waits for an approval (see awaitingApprovalDescription).
	// The controller appends a timestamp.
	promotionAwaitingApproval = "Paused: Awaiting Manual Approval (2026-12-16T17:53:59Z)"
	promotionStillDeploying   = "Waiting for all clusters to be Provisioned"
	promotionFailureMessage   = "helm install: timeout"
)

// ui-backend only reads ClusterPromotions, so the status of pipeline is set here. The ClusterPromotion controller
// of the cluster these specs run against reconciles both ClusterPromotions too: it sets the current stage and
// writes the status of every stage on its first pass. The status is therefore set only after that pass (see
// waitForClusterPromotionFirstPass), and the specs wait for what only this file sets.
//
// Two ClusterPromotions only: more than two need a license, and the controller would not reconcile them.
// Ordered because the two instances are shared by the specs.
var _ = Describe("ClusterPromotion", Ordered, func() {
	var (
		// pipeline is a two stages promotion with a failed cluster in the staging stage
		pipeline *configv1beta1.ClusterPromotion
		// gated is a two stages promotion: the first stage waits for an approval before the promotion moves on
		gated *configv1beta1.ClusterPromotion
	)

	BeforeAll(func() {
		pipeline = newPipelinePromotion()
		Byf("Creating ClusterPromotion %s", pipeline.Name)
		Expect(k8sClient.Create(context.TODO(), pipeline)).To(Succeed())
		waitForClusterPromotionFirstPass(pipeline.Name)
		setPipelinePromotionStatus(pipeline.Name)

		gated = newGatedPromotion()
		Byf("Creating ClusterPromotion %s", gated.Name)
		Expect(k8sClient.Create(context.TODO(), gated)).To(Succeed())
		waitForClusterPromotionFirstPass(gated.Name)
		setGatedPromotionStatus(gated.Name, promotionAwaitingApproval)
	})

	AfterAll(func() {
		deleteIgnoringNotFound(pipeline)
		deleteIgnoringNotFound(gated)
	})

	It("/promotions reports where each ClusterPromotion is", Label("FV"), func() {
		token, cleanup := createAdminToken()
		defer cleanup()

		localPort, stopChan := portForwardToPod(uiBackendPodLabels)
		defer close(stopChan)

		// The status of pipeline is set after the ClusterPromotion is created: wait until ui-backend sees it too
		Byf("Verifying /promotions reports both ClusterPromotions, sorted by name")
		Eventually(func() bool {
			result, err := getPromotions(localPort, token, "")
			if err != nil {
				return false
			}
			summary := promotionNamed(result, pipeline.Name)
			return summary != nil && len(summary.Stages) > 0 &&
				summary.Stages[0].FailureMessage == promotionFailureMessage &&
				promotionNamed(result, gated.Name) != nil
		}, timeout, pollingInterval).Should(BeTrue())

		result, err := getPromotions(localPort, token, "")
		Expect(err).To(BeNil())
		Expect(result.TotalPromotions).To(Equal(len(result.Promotions)))
		for i := 1; i < len(result.Promotions); i++ {
			Expect(result.Promotions[i-1].Name < result.Promotions[i].Name).To(BeTrue())
		}

		Byf("Verifying the position of %s", pipeline.Name)
		summary := promotionNamed(result, pipeline.Name)
		Expect(summary.CurrentStageName).To(Equal(promotionStagingStage))
		Expect(summary.Stages).To(HaveLen(2))

		staging := summary.Stages[0]
		Expect(staging.Name).To(Equal(promotionStagingStage))
		Expect(staging.Trigger).To(Equal("auto"))
		Expect(staging.ClusterProfileName).To(Equal(pipeline.Name + "-" + promotionStagingStage))
		Expect(staging.WaitForPausedClusters).To(BeTrue())
		Expect(staging.FailureMessage).To(Equal(promotionFailureMessage))
		Expect(staging.ClusterCounts).ToNot(BeNil())
		Expect(*staging.ClusterCounts).To(Equal(configv1beta1.StageClusterCounts{
			Matching: 8, Provisioned: 4, Provisioning: 1, Pending: 2, Failed: 1,
		}))
		// 25% of 8 matching clusters
		Expect(staging.MaxFailedClusters).To(Equal(int32(2)))

		production := summary.Stages[1]
		Expect(production.Name).To(Equal(promotionProductionStage))
		Expect(production.Trigger).To(Equal("manual"))
		Expect(production.WaitForPausedClusters).To(BeFalse())
		Expect(production.MaxFailedClusters).To(Equal(int32(1)))
		Expect(production.CurrentStatusDescription).To(Equal(promotionStatusDescription))
		// The controller has not looked at the stage yet
		Expect(production.ClusterCounts).To(BeNil())

		Byf("Verifying %s, whose first stage waits for an approval", gated.Name)
		summary = promotionNamed(result, gated.Name)
		Expect(summary.Stages).To(HaveLen(2))
		Expect(summary.Stages[0].Name).To(Equal(promotionStagingStage))
		Expect(summary.Stages[0].Trigger).To(Equal("manual"))
		Expect(summary.Stages[0].AwaitingApproval).To(BeTrue())
		Expect(summary.Stages[1].Name).To(Equal(promotionProductionStage))
		Expect(summary.Stages[1].Trigger).To(BeEmpty())
		Expect(summary.Stages[1].AwaitingApproval).To(BeFalse())

		Byf("Verifying the name filter")
		result, err = getPromotions(localPort, token, gated.Name)
		Expect(err).To(BeNil())
		Expect(result.Promotions).To(HaveLen(1))
		Expect(result.Promotions[0].Name).To(Equal(gated.Name))
	})

	It("/promotion reports what is deployed and how each stage is configured", Label("FV"), func() {
		token, cleanup := createAdminToken()
		defer cleanup()

		localPort, stopChan := portForwardToPod(uiBackendPodLabels)
		defer close(stopChan)

		var details *server.PromotionDetails
		// The status of pipeline is set after the ClusterPromotion is created: wait until ui-backend sees it too
		Eventually(func() bool {
			var err error
			details, err = getPromotion(localPort, token, pipeline.Name)
			return err == nil && len(details.Stages) > 0 &&
				details.Stages[0].FailureMessage == promotionFailureMessage
		}, timeout, pollingInterval).Should(BeTrue())

		Byf("Verifying what is being deployed")
		Expect(details.Name).To(Equal(pipeline.Name))
		Expect(details.ProfileSpec.Tier).To(Equal(int32(promotionTier)))
		Expect(details.ProfileSpec.SyncMode).To(Equal(configv1beta1.SyncModeContinuous))
		Expect(details.ProfileSpec.HelmCharts).To(HaveLen(1))

		Byf("Verifying the stages")
		Expect(details.Stages).To(HaveLen(2))
		Expect(details.Stages[0].ClusterSelector.MatchLabels).To(HaveKeyWithValue(key, promotionStagingStage))
		Expect(details.Stages[0].Trigger).ToNot(BeNil())
		Expect(details.Stages[0].Trigger.Auto).ToNot(BeNil())
		Expect(details.Stages[0].ClusterCounts).ToNot(BeNil())
		Expect(details.Stages[0].ClusterCounts.Failed).To(Equal(int32(1)))

		Expect(details.Stages[1].ClusterSelector.MatchLabels).To(HaveKeyWithValue(key, promotionProductionStage))
		Expect(details.Stages[1].Trigger.Manual).ToNot(BeNil())
		Expect(details.Stages[1].ClusterProfileName).To(Equal(pipeline.Name + "-" + promotionProductionStage))

		Byf("Verifying a ClusterPromotion which does not exist is not found")
		statusCode, err := getStatusCode(localPort, token, "/promotion?name="+randomString())
		Expect(err).To(BeNil())
		Expect(statusCode).To(Equal(http.StatusNotFound))

		Byf("Verifying the name is required")
		statusCode, err = getStatusCode(localPort, token, "/promotion")
		Expect(err).To(BeNil())
		Expect(statusCode).To(Equal(http.StatusBadRequest))
	})

	It("only returns the ClusterPromotions the caller can individually get", Label("FV"), func() {
		namespace := randomString()
		Expect(k8sClient.Create(context.TODO(), &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{Name: namespace},
		})).To(Succeed())
		defer deleteIgnoringNotFound(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace}})

		saName := randomString()
		Expect(k8sClient.Create(context.TODO(), &corev1.ServiceAccount{
			ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: saName},
		})).To(Succeed())
		token := getServiceAccountToken(namespace, saName)

		Byf("Granting get on ONLY ClusterPromotion %s", gated.Name)
		clusterRole := &rbacv1.ClusterRole{
			ObjectMeta: metav1.ObjectMeta{Name: randomString()},
			Rules: []rbacv1.PolicyRule{
				{
					APIGroups:     []string{configv1beta1.GroupVersion.Group},
					Resources:     []string{clusterPromotionsResource},
					ResourceNames: []string{gated.Name},
					Verbs:         []string{verbGet},
				},
			},
		}
		Expect(k8sClient.Create(context.TODO(), clusterRole)).To(Succeed())
		defer deleteIgnoringNotFound(clusterRole)

		binding := &rbacv1.ClusterRoleBinding{
			ObjectMeta: metav1.ObjectMeta{Name: randomString()},
			RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: clusterRoleKind, Name: clusterRole.Name},
			Subjects:   []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Namespace: namespace, Name: saName}},
		}
		Expect(k8sClient.Create(context.TODO(), binding)).To(Succeed())
		defer deleteIgnoringNotFound(binding)

		localPort, stopChan := portForwardToPod(uiBackendPodLabels)
		defer close(stopChan)

		Byf("Verifying /promotions includes %s and excludes %s", gated.Name, pipeline.Name)
		Eventually(func() bool {
			result, err := getPromotions(localPort, token, "")
			if err != nil {
				return false
			}
			return promotionNamed(result, gated.Name) != nil && promotionNamed(result, pipeline.Name) == nil
		}, timeout, pollingInterval).Should(BeTrue())

		Byf("Verifying /promotion is forbidden for %s", pipeline.Name)
		statusCode, err := getStatusCode(localPort, token, "/promotion?name="+pipeline.Name)
		Expect(err).To(BeNil())
		Expect(statusCode).To(Equal(http.StatusForbidden))

		Byf("Verifying /promotion is allowed for %s", gated.Name)
		statusCode, err = getStatusCode(localPort, token, "/promotion?name="+gated.Name)
		Expect(err).To(BeNil())
		Expect(statusCode).To(Equal(http.StatusOK))
	})

	It("/promotion tells which stage waits for an approval and whether the caller can give it", Label("FV"), func() {
		adminToken, cleanup := createAdminToken()
		defer cleanup()
		viewerToken, cleanup := createPromotionUserToken(gated.Name, verbGet)
		defer cleanup()

		localPort, stopChan := portForwardToPod(uiBackendPodLabels)
		defer close(stopChan)

		Byf("Verifying a caller with patch can approve %s", gated.Name)
		Eventually(func() bool {
			details, err := getPromotion(localPort, adminToken, gated.Name)
			return err == nil && len(details.Stages) == 2 && details.Stages[0].AwaitingApproval && details.CanApprove
		}, timeout, pollingInterval).Should(BeTrue())

		Byf("Verifying a caller with get only sees the stage waiting but cannot approve it")
		Eventually(func() bool {
			details, err := getPromotion(localPort, viewerToken, gated.Name)
			return err == nil && len(details.Stages) == 2 && details.Stages[0].AwaitingApproval && !details.CanApprove
		}, timeout, pollingInterval).Should(BeTrue())
	})

	It("approves a stage as the caller, and only when the stage waits for it", Label("FV"), func() {
		approverToken, cleanup := createPromotionUserToken(gated.Name, verbGet, verbPatch)
		defer cleanup()
		viewerToken, cleanup := createPromotionUserToken(gated.Name, verbGet)
		defer cleanup()

		localPort, stopChan := portForwardToPod(uiBackendPodLabels)
		defer close(stopChan)

		approve := func(token, stage string) int {
			return postJSONWithStatus(localPort, token, http.MethodPost, "/promotion/approve",
				server.ApprovePromotionRequest{Name: gated.Name, Stage: stage}, nil)
		}

		Byf("Verifying a caller without patch is forbidden by the API server")
		Expect(approve(viewerToken, promotionStagingStage)).To(Equal(http.StatusForbidden))
		Expect(isGatedStageApproved(gated.Name)).To(BeFalse())

		Byf("Verifying a stage which does not exist, and the last stage, are rejected")
		Expect(approve(approverToken, randomString())).To(Equal(http.StatusBadRequest))
		Expect(approve(approverToken, promotionProductionStage)).To(Equal(http.StatusBadRequest))

		Byf("Verifying the stage is not approved while the promotion has something else to do first")
		setGatedPromotionStatus(gated.Name, promotionStillDeploying)
		Eventually(func() int {
			return approve(approverToken, promotionStagingStage)
		}, timeout, pollingInterval).Should(Equal(http.StatusConflict))
		Expect(isGatedStageApproved(gated.Name)).To(BeFalse())

		Byf("Verifying the stage is approved once the promotion waits for it")
		setGatedPromotionStatus(gated.Name, promotionAwaitingApproval)
		Eventually(func() int {
			return approve(approverToken, promotionStagingStage)
		}, timeout, pollingInterval).Should(Equal(http.StatusNoContent))
		Expect(isGatedStageApproved(gated.Name)).To(BeTrue())

		Byf("Verifying approving again changes nothing")
		Expect(approve(approverToken, promotionStagingStage)).To(Equal(http.StatusNoContent))
		Expect(isGatedStageApproved(gated.Name)).To(BeTrue())

		Byf("Verifying the stage is not reported as waiting anymore")
		Eventually(func() bool {
			details, err := getPromotion(localPort, approverToken, gated.Name)
			return err == nil && len(details.Stages) == 2 && !details.Stages[0].AwaitingApproval && !details.CanApprove
		}, timeout, pollingInterval).Should(BeTrue())
	})
})

const promotionTier = 50

// createPromotionUserToken returns the token of a ServiceAccount allowed verbs on the ClusterPromotion name only
func createPromotionUserToken(promotionName string, verbs ...string) (token string, cleanup func()) {
	namespace := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: randomString()}}
	Expect(k8sClient.Create(context.TODO(), namespace)).To(Succeed())

	serviceAccount := &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Namespace: namespace.Name, Name: randomString()}}
	Expect(k8sClient.Create(context.TODO(), serviceAccount)).To(Succeed())

	clusterRole := &rbacv1.ClusterRole{
		ObjectMeta: metav1.ObjectMeta{Name: randomString()},
		Rules: []rbacv1.PolicyRule{
			{
				APIGroups:     []string{configv1beta1.GroupVersion.Group},
				Resources:     []string{clusterPromotionsResource},
				ResourceNames: []string{promotionName},
				Verbs:         verbs,
			},
		},
	}
	Expect(k8sClient.Create(context.TODO(), clusterRole)).To(Succeed())

	binding := &rbacv1.ClusterRoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: randomString()},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: clusterRoleKind, Name: clusterRole.Name},
		Subjects:   []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Namespace: namespace.Name, Name: serviceAccount.Name}},
	}
	Expect(k8sClient.Create(context.TODO(), binding)).To(Succeed())

	return getServiceAccountToken(namespace.Name, serviceAccount.Name), func() {
		deleteIgnoringNotFound(binding)
		deleteIgnoringNotFound(clusterRole)
		deleteIgnoringNotFound(namespace)
	}
}

// isGatedStageApproved returns true when the manual trigger of the first stage is approved
func isGatedStageApproved(name string) bool {
	promotion := &configv1beta1.ClusterPromotion{}
	Expect(k8sClient.Get(context.TODO(), types.NamespacedName{Name: name}, promotion)).To(Succeed())

	manual := promotion.Spec.Stages[0].Trigger.Manual

	return manual.Approved != nil && *manual.Approved
}

func newPromotionSelector(stage string) libsveltosv1beta1.Selector {
	return libsveltosv1beta1.Selector{
		LabelSelector: metav1.LabelSelector{MatchLabels: map[string]string{key: stage}},
	}
}

// newPipelinePromotion returns a ClusterPromotion with an automatic staging stage and a manual production one
func newPipelinePromotion() *configv1beta1.ClusterPromotion {
	return &configv1beta1.ClusterPromotion{
		ObjectMeta: metav1.ObjectMeta{Name: randomString()},
		Spec: configv1beta1.ClusterPromotionSpec{
			ProfileSpec: configv1beta1.ProfileSpec{
				SyncMode: configv1beta1.SyncModeContinuous,
				Tier:     promotionTier,
				HelmCharts: []configv1beta1.HelmChart{
					{
						RepositoryURL:    "https://kubernetes.github.io/ingress-nginx",
						RepositoryName:   promotionChartName,
						ChartName:        promotionChartName + "/ingress-nginx",
						ChartVersion:     "4.11.0",
						ReleaseName:      promotionChartName,
						ReleaseNamespace: promotionChartName,
						HelmChartAction:  configv1beta1.HelmChartActionInstall,
					},
				},
			},
			Stages: []configv1beta1.Stage{
				{
					Name:              promotionStagingStage,
					ClusterSelector:   newPromotionSelector(promotionStagingStage),
					Trigger:           &configv1beta1.Trigger{Auto: &configv1beta1.AutoTrigger{}},
					MaxFailedClusters: ptr.To(intstr.FromString("25%")),
				},
				{
					Name:                  promotionProductionStage,
					ClusterSelector:       newPromotionSelector(promotionProductionStage),
					Trigger:               &configv1beta1.Trigger{Manual: &configv1beta1.ManualTrigger{}},
					MaxFailedClusters:     ptr.To(intstr.FromInt32(1)),
					WaitForPausedClusters: ptr.To(false),
				},
			},
		},
	}
}

// newGatedPromotion returns a ClusterPromotion whose first stage has a manual trigger: the promotion does not move on
// to the second stage until somebody approves. The delay is long, so the ClusterPromotion controller, which reconciles
// the ClusterPromotion again when the stage is approved, does not move on and reset the approval.
func newGatedPromotion() *configv1beta1.ClusterPromotion {
	return &configv1beta1.ClusterPromotion{
		ObjectMeta: metav1.ObjectMeta{Name: randomString()},
		Spec: configv1beta1.ClusterPromotionSpec{
			ProfileSpec: configv1beta1.ProfileSpec{SyncMode: configv1beta1.SyncModeOneTime},
			Stages: []configv1beta1.Stage{
				{
					Name:            promotionStagingStage,
					ClusterSelector: newPromotionSelector(promotionStagingStage),
					Trigger: &configv1beta1.Trigger{
						Manual: &configv1beta1.ManualTrigger{Delay: &metav1.Duration{Duration: time.Hour}},
					},
				},
				{Name: promotionProductionStage, ClusterSelector: newPromotionSelector(promotionProductionStage)},
			},
		},
	}
}

// setGatedPromotionStatus sets what the first stage of the ClusterPromotion reports as where it is
func setGatedPromotionStatus(name, description string) {
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		promotion := &configv1beta1.ClusterPromotion{}
		Expect(k8sClient.Get(context.TODO(), types.NamespacedName{Name: name}, promotion)).To(Succeed())

		promotion.Status.CurrentStageName = promotionStagingStage
		promotion.Status.Stages = []configv1beta1.StageStatus{
			{Name: promotionStagingStage, CurrentStatusDescription: ptr.To(description)},
		}

		return k8sClient.Status().Update(context.TODO(), promotion)
	})
	Expect(err).To(BeNil())
}

// waitForClusterPromotionFirstPass waits until the ClusterPromotion controller has reconciled the ClusterPromotion
// once. It overwrites the stages of the status on that pass, so a status set before it can be lost. After it, the
// controller reconciles the ClusterPromotion again only when its spec changes.
func waitForClusterPromotionFirstPass(name string) {
	Byf("Waiting for the ClusterPromotion controller to reconcile ClusterPromotion %s", name)
	Eventually(func() bool {
		promotion := &configv1beta1.ClusterPromotion{}
		err := k8sClient.Get(context.TODO(), types.NamespacedName{Name: name}, promotion)
		return err == nil && len(promotion.Status.StagesHash) > 0
	}, timeout, pollingInterval).Should(BeTrue())
}

// setPipelinePromotionStatus sets the status the ClusterPromotion controller would write: staging is being
// deployed with one failed cluster, production has not been looked at yet.
func setPipelinePromotionStatus(name string) {
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		promotion := &configv1beta1.ClusterPromotion{}
		Expect(k8sClient.Get(context.TODO(), types.NamespacedName{Name: name}, promotion)).To(Succeed())

		now := metav1.NewTime(time.Now())
		promotion.Status.CurrentStageName = promotionStagingStage
		promotion.Status.LastPromotionTime = &now
		promotion.Status.Stages = []configv1beta1.StageStatus{
			{
				Name:           promotionStagingStage,
				FailureMessage: ptr.To(promotionFailureMessage),
				ClusterCounts: &configv1beta1.StageClusterCounts{
					Matching: 8, Provisioned: 4, Provisioning: 1, Pending: 2, Failed: 1,
				},
			},
			{
				Name:                     promotionProductionStage,
				CurrentStatusDescription: ptr.To(promotionStatusDescription),
			},
		}

		return k8sClient.Status().Update(context.TODO(), promotion)
	})
	Expect(err).To(BeNil())
}

func promotionNamed(result *server.PromotionResult, name string) *server.PromotionSummary {
	for i := range result.Promotions {
		if result.Promotions[i].Name == name {
			return &result.Promotions[i]
		}
	}
	return nil
}

func getPromotions(localPort int, token, nameFilter string) (*server.PromotionResult, error) {
	path := "/promotions"
	if nameFilter != "" {
		path = fmt.Sprintf("%s?name=%s", path, nameFilter)
	}
	result := &server.PromotionResult{}
	err := getJSON(localPort, token, path, result)
	return result, err
}

func getPromotion(localPort int, token, name string) (*server.PromotionDetails, error) {
	result := &server.PromotionDetails{}
	err := getJSON(localPort, token, "/promotion?name="+name, result)
	return result, err
}

// getStatusCode calls ui-backend's HTTP API, through the local port opened by portForwardToPod, at path,
// authenticating with token, and returns the HTTP status code.
func getStatusCode(localPort int, token, path string) (int, error) {
	req, err := http.NewRequestWithContext(context.TODO(), http.MethodGet,
		fmt.Sprintf("http://127.0.0.1:%d%s", localPort, path), http.NoBody)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	return resp.StatusCode, nil
}
