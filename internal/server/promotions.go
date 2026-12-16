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

package server

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"

	configv1beta1 "github.com/projectsveltos/addon-controller/api/v1beta1"
	"github.com/projectsveltos/addon-controller/lib/clusterops"
	libsveltosv1beta1 "github.com/projectsveltos/libsveltos/api/v1beta1"
	logs "github.com/projectsveltos/libsveltos/lib/logsettings"
)

const (
	triggerManual = "manual"
	triggerAuto   = "auto"
)

// PromotionStageSummary is what the list of promotions reports about a stage: where the stage is,
// not which clusters are in each state (see PromotionStageDetails).
type PromotionStageSummary struct {
	Name string `json:"name"`
	// Trigger tells how the pipeline moves past this stage: "manual", "auto" or empty (last stage).
	Trigger string `json:"trigger,omitempty"`
	// MaxFailedClusters is the number of clusters of this stage allowed to fail, already resolved
	// when the stage sets a percentage.
	MaxFailedClusters int32 `json:"maxFailedClusters"`
	// AwaitingApproval is true when the promotion is done with this stage, nothing is left to do before moving on to the
	// next one except the approval of the manual trigger, and nobody approved yet. Only then can the stage be approved.
	AwaitingApproval bool `json:"awaitingApproval,omitempty"`
	// WaitForPausedClusters tells whether the stage waits for the paused clusters it selects.
	WaitForPausedClusters bool `json:"waitForPausedClusters"`
	// ClusterProfileName is the name of the ClusterProfile deployed for this stage. It exists only
	// once the pipeline reaches the stage. /profile returns every matching cluster of it.
	ClusterProfileName string `json:"clusterProfileName"`
	// ClusterCounts is nil until the stage is reached. Reported by the ClusterPromotion controller. Older
	// controllers do not report them: they are then worked out from the stage's ClusterProfile and the status
	// of its ClusterSummaries (see deriveStageClusterCounts).
	ClusterCounts *configv1beta1.StageClusterCounts `json:"clusterCounts,omitempty"`
	// FailedNonRetriable is how many of the failed clusters Sveltos stopped retrying (FailedNonRetriable): they
	// need somebody to fix them. The other failed clusters keep being retried. Not set when no cluster failed.
	FailedNonRetriable        int32        `json:"failedNonRetriable,omitempty"`
	CurrentStatusDescription  string       `json:"currentStatusDescription,omitempty"`
	FailureMessage            string       `json:"failureMessage,omitempty"`
	LastSuccessfulAppliedTime *metav1.Time `json:"lastSuccessfulAppliedTime,omitempty"`
}

// DeployedCounts is how much a ClusterPromotion deploys. The same for every stage. /promotion returns the
// profileSpec: what exactly is deployed is there.
type DeployedCounts struct {
	HelmCharts int `json:"helmCharts"`
	// PolicyRefs are the ConfigMaps and Secrets (and sources) whose content is deployed
	PolicyRefs        int `json:"policyRefs"`
	KustomizationRefs int `json:"kustomizationRefs"`
}

// PromotionSummary is a ClusterPromotion in the list of promotions.
type PromotionSummary struct {
	Name     string         `json:"name"`
	Deployed DeployedCounts `json:"deployed"`
	// CurrentStageName is the stage being processed. When the pipeline is paused or completed, it is
	// the last stage that reached a target state.
	CurrentStageName  string                  `json:"currentStageName,omitempty"`
	LastPromotionTime *metav1.Time            `json:"lastPromotionTime,omitempty"`
	Stages            []PromotionStageSummary `json:"stages"`
}

// PromotionResult is the response of /promotions.
type PromotionResult struct {
	TotalPromotions int                `json:"totalPromotions"`
	Promotions      []PromotionSummary `json:"promotions"`
}

// PromotionStageDetails is a stage of a promotion, with its cluster selector and trigger. The clusters of the
// stage, whatever their state, are returned by /profile for the stage's ClusterProfile (ClusterProfileName):
// that is also where each cluster is checked against what the user can get. The lists of clusters in the
// ClusterPromotion status are not returned, only the counts.
type PromotionStageDetails struct {
	PromotionStageSummary
	ClusterSelector libsveltosv1beta1.Selector `json:"clusterSelector"`
	Trigger         *configv1beta1.Trigger     `json:"triggerSpec,omitempty"`
}

// PromotionDetails is the response of /promotion.
type PromotionDetails struct {
	PromotionSummary
	// CanApprove tells whether the caller is allowed to approve the stage which is waiting for it (see
	// PromotionStageSummary.AwaitingApproval). It is false when no stage is waiting: the permission is not checked then.
	CanApprove  bool                      `json:"canApprove"`
	ProfileSpec configv1beta1.ProfileSpec `json:"profileSpec"`
	Stages      []PromotionStageDetails   `json:"stages"`
}

// clusterProfileNameForStage returns the name of the ClusterProfile created for a stage of a ClusterPromotion.
// The format is duplicated from the ClusterPromotion controller (sveltos-enterprise).
func clusterProfileNameForStage(promotionName, stageName string) string {
	return fmt.Sprintf("%s-%s", promotionName, stageName)
}

// getMaxFailedClusters returns how many of the matching clusters of a stage are allowed to fail.
// Same rule as the ClusterPromotion controller (sveltos-enterprise): a percentage is of the clusters
// the stage selects, rounded up; a plain number in a string is that number.
func getMaxFailedClusters(stage *configv1beta1.Stage, matching int32) int32 {
	if stage.MaxFailedClusters == nil {
		return 0
	}

	maxFailed := stage.MaxFailedClusters
	if maxFailed.Type == intstr.String {
		if number, err := strconv.ParseInt(maxFailed.StrVal, 10, 32); err == nil {
			return int32(number)
		}
	}

	value, err := intstr.GetScaledValueFromIntOrPercent(maxFailed, int(matching), true)
	if err != nil {
		// The CRD validates the format
		return 0
	}
	if value < 0 || value > math.MaxInt32 {
		return 0
	}

	return int32(value)
}

// findStageStatus returns the status of the stage, nil when the controller has not reported it yet
func findStageStatus(promotion *configv1beta1.ClusterPromotion, stageName string) *configv1beta1.StageStatus {
	for i := range promotion.Status.Stages {
		if promotion.Status.Stages[i].Name == stageName {
			return &promotion.Status.Stages[i]
		}
	}

	return nil
}

func getTriggerType(stage *configv1beta1.Stage) string {
	switch {
	case stage.Trigger == nil:
		return ""
	case stage.Trigger.Manual != nil:
		return triggerManual
	case stage.Trigger.Auto != nil:
		return triggerAuto
	}

	return ""
}

// stageClusterState is what ui-backend works out about the clusters of a stage from its cache
type stageClusterState struct {
	// counts is set only when the controller does not report the counts of the stage
	counts *configv1beta1.StageClusterCounts
	// failedNonRetriable is how many failed clusters Sveltos stopped retrying
	failedNonRetriable int32
}

// newPromotionStageSummary returns the summary of a stage. clusterState.counts is used only when the controller does
// not report the counts of the stage.
func newPromotionStageSummary(promotion *configv1beta1.ClusterPromotion, stage *configv1beta1.Stage,
	status *configv1beta1.StageStatus, clusterState stageClusterState) PromotionStageSummary {

	summary := PromotionStageSummary{
		Name:                  stage.Name,
		Trigger:               getTriggerType(stage),
		WaitForPausedClusters: stage.WaitForPausedClusters == nil || *stage.WaitForPausedClusters,
		ClusterProfileName:    clusterProfileNameForStage(promotion.Name, stage.Name),
	}

	summary.ClusterCounts = clusterState.counts
	summary.FailedNonRetriable = clusterState.failedNonRetriable
	if status != nil {
		if status.ClusterCounts != nil {
			summary.ClusterCounts = status.ClusterCounts
		}
		summary.LastSuccessfulAppliedTime = status.LastSuccessfulAppliedTime
		if status.CurrentStatusDescription != nil {
			summary.CurrentStatusDescription = *status.CurrentStatusDescription
		}
		if status.FailureMessage != nil {
			summary.FailureMessage = *status.FailureMessage
		}
	}

	var matching int32
	if summary.ClusterCounts != nil {
		matching = summary.ClusterCounts.Matching
	}
	summary.MaxFailedClusters = getMaxFailedClusters(stage, matching)

	return summary
}

func (m *instance) newPromotionSummary(ctx context.Context, promotion *configv1beta1.ClusterPromotion) PromotionSummary {
	stages := make([]PromotionStageSummary, len(promotion.Spec.Stages))
	for i := range promotion.Spec.Stages {
		stage := &promotion.Spec.Stages[i]
		status := findStageStatus(promotion, stage.Name)
		stages[i] = newPromotionStageSummary(promotion, stage, status, m.getStageClusterState(ctx, promotion, stage, status))
		stages[i].AwaitingApproval = isStageAwaitingApproval(promotion, i)
	}

	return PromotionSummary{
		Name: promotion.Name,
		Deployed: DeployedCounts{
			HelmCharts:        len(promotion.Spec.ProfileSpec.HelmCharts),
			PolicyRefs:        len(promotion.Spec.ProfileSpec.PolicyRefs),
			KustomizationRefs: len(promotion.Spec.ProfileSpec.KustomizationRefs),
		},
		CurrentStageName:  promotion.Status.CurrentStageName,
		LastPromotionTime: promotion.Status.LastPromotionTime,
		Stages:            stages,
	}
}

func getPromotionFilterFromQuery(c *gin.Context) string {
	return c.Query("name")
}

// getPromotions returns the ClusterPromotions the user can see, sorted by name. If canListAll is false, only
// the ones the user has explicit get access to are returned. A management cluster where the ClusterPromotion
// CRD is not installed has no promotions.
func (m *instance) getPromotions(ctx context.Context, canListAll bool, nameFilter string, user string,
	groups []string) (*PromotionResult, error) {

	promotions := &configv1beta1.ClusterPromotionList{}
	err := m.client.List(ctx, promotions)
	if err != nil {
		if meta.IsNoMatchError(err) {
			return &PromotionResult{Promotions: []PromotionSummary{}}, nil
		}
		return nil, err
	}

	result := make([]PromotionSummary, 0, len(promotions.Items))
	for i := range promotions.Items {
		promotion := &promotions.Items[i]

		if !promotion.GetDeletionTimestamp().IsZero() {
			continue
		}
		if nameFilter != "" && !strings.Contains(strings.ToLower(promotion.Name), strings.ToLower(nameFilter)) {
			continue
		}
		if !canListAll {
			ok, err := m.canGetClusterPromotion(promotion.Name, user, groups)
			if err != nil || !ok {
				continue
			}
		}

		result = append(result, m.newPromotionSummary(ctx, promotion))
	}

	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })

	return &PromotionResult{TotalPromotions: len(result), Promotions: result}, nil
}

// getPromotionDetails returns nil when the ClusterPromotion does not exist
func (m *instance) getPromotionDetails(ctx context.Context, name string) (*PromotionDetails, error) {
	promotion := &configv1beta1.ClusterPromotion{}
	err := m.client.Get(ctx, types.NamespacedName{Name: name}, promotion)
	if err != nil {
		if apierrors.IsNotFound(err) || meta.IsNoMatchError(err) {
			return nil, nil
		}
		return nil, err
	}

	summary := m.newPromotionSummary(ctx, promotion)
	stages := make([]PromotionStageDetails, len(promotion.Spec.Stages))
	for i := range promotion.Spec.Stages {
		stage := &promotion.Spec.Stages[i]
		stages[i] = PromotionStageDetails{
			PromotionStageSummary: summary.Stages[i],
			ClusterSelector:       stage.ClusterSelector,
			Trigger:               stage.Trigger,
		}
	}

	return &PromotionDetails{
		PromotionSummary: summary,
		ProfileSpec:      promotion.Spec.ProfileSpec,
		Stages:           stages,
	}, nil
}

// getStageClusterState looks at the clusters of the stage only when needed: the counts are missing (the controller
// does not report them), or some clusters failed and we want to know whether Sveltos still retries them.
func (m *instance) getStageClusterState(ctx context.Context, promotion *configv1beta1.ClusterPromotion,
	stage *configv1beta1.Stage, status *configv1beta1.StageStatus) stageClusterState {

	// The controller clears the status of a stage when a new run of the pipeline starts, and writes it again when
	// the run reaches the stage. Until then the stage's ClusterProfile is still the one of the previous run: its
	// clusters are provisioned, but not with what the promotion deploys now. Nothing to report about the stage yet.
	if status == nil {
		return stageClusterState{}
	}

	reported := status.ClusterCounts != nil
	if reported && status.ClusterCounts.Failed == 0 {
		return stageClusterState{}
	}

	counts, failedNonRetriable := m.deriveStageClusterCounts(ctx, clusterProfileNameForStage(promotion.Name, stage.Name))
	if reported {
		// The counts of the controller win
		return stageClusterState{failedNonRetriable: failedNonRetriable}
	}

	return stageClusterState{counts: counts, failedNonRetriable: failedNonRetriable}
}

// deriveStageClusterCounts works out how many clusters of a stage are provisioned, being provisioned, pending and
// failed, and how many of the failed ones Sveltos does not retry. ClusterPromotion controllers which do not report
// the counts leave the stage looking as if it is working even when a cluster failed: the failure is only in the
// ClusterSummary of that cluster.
// The counts come from what ui-backend already caches: the clusters matching the stage's ClusterProfile and the
// status of the ClusterSummary of each one (the same data /profile returns). Returns nil counts when the stage's
// ClusterProfile does not exist: the pipeline has not reached the stage.
func (m *instance) deriveStageClusterCounts(ctx context.Context, clusterProfileName string,
) (counts *configv1beta1.StageClusterCounts, failedNonRetriable int32) {

	clusterProfile, err := m.getClusterProfileInstance(ctx, clusterProfileName)
	if err != nil {
		if !apierrors.IsNotFound(err) {
			m.logger.V(logs.LogInfo).Info(fmt.Sprintf("failed to get ClusterProfile %s: %v", clusterProfileName, err))
		}
		return nil, 0
	}

	counts = &configv1beta1.StageClusterCounts{}

	m.clusterStatusesMux.RLock()
	defer m.clusterStatusesMux.RUnlock()

	for i := range clusterProfile.Status.MatchingClusterRefs {
		cluster := &clusterProfile.Status.MatchingClusterRefs[i]

		clusterSummaryName := clusterops.GetClusterSummaryName(configv1beta1.ClusterProfileKind, clusterProfileName,
			cluster.Name, cluster.Kind == libsveltosv1beta1.SveltosClusterKind)
		clusterSummaryRef := corev1.ObjectReference{
			Namespace:  cluster.Namespace,
			Name:       clusterSummaryName,
			Kind:       configv1beta1.ClusterSummaryKind,
			APIVersion: configv1beta1.GroupVersion.String(),
		}

		counts.Matching++
		clusterStatus, found := m.clusterSummaryReport[clusterSummaryRef]
		switch {
		case !found:
			counts.Pending++
		case clusterSummaryHasIssues(clusterStatus.Summary):
			counts.Failed++
			if hasNonRetriableFailure(clusterStatus.Summary) {
				failedNonRetriable++
			}
		case allFeaturesProvisioned(clusterStatus.Summary):
			counts.Provisioned++
		default:
			counts.Provisioning++
		}
	}

	return counts, failedNonRetriable
}

// hasNonRetriableFailure returns true when Sveltos stopped retrying one of the features
func hasNonRetriableFailure(features []ClusterFeatureSummary) bool {
	for i := range features {
		if features[i].Status == libsveltosv1beta1.FeatureStatusFailedNonRetriable {
			return true
		}
	}

	return false
}
