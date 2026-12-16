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
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	configv1beta1 "github.com/projectsveltos/addon-controller/api/v1beta1"
)

// awaitingApprovalDescription is what the ClusterPromotion controller (sveltos-enterprise) reports as the
// currentStatusDescription of a stage with a manual trigger, once everything which comes before the approval is
// satisfied: the clusters of the stage are deployed, and its delay and post delay health checks are done. The
// text is duplicated from the controller, which appends a timestamp to it: compare the prefix.
const (
	awaitingApprovalDescription = "Paused: Awaiting Manual Approval"
)

var (
	// ErrPromotionNotAwaitingApproval is returned when the stage to approve is not waiting for an approval.
	// Approving it anyway would let the promotion move on as soon as the stage is ready, before anybody
	// looked at the result.
	ErrPromotionNotAwaitingApproval = errors.New("the stage is not waiting for approval")

	// ErrPromotionChanged is returned when the ClusterPromotion changed between reading it and approving the
	// stage, so the stage approved might not be the one the caller looked at.
	ErrPromotionChanged = errors.New("the ClusterPromotion changed: reload it and try again")
)

// ApprovePromotionRequest is the body of POST /promotion/approve
type ApprovePromotionRequest struct {
	// Name is the name of the ClusterPromotion
	Name string `json:"name"`
	// Stage is the stage whose manual trigger is approved: the stage which the promotion
	// has finished and which does not move on to the next one until somebody approves.
	Stage string `json:"stage"`
}

// jsonPatchOperation is an operation of a JSON Patch (RFC 6902)
type jsonPatchOperation struct {
	Op    string `json:"op"`
	Path  string `json:"path"`
	Value any    `json:"value"`
}

func findStageIndex(promotion *configv1beta1.ClusterPromotion, stageName string) int {
	for i := range promotion.Spec.Stages {
		if promotion.Spec.Stages[i].Name == stageName {
			return i
		}
	}

	return -1
}

// isStageApproved returns true when the manual trigger of the stage is approved already
func isStageApproved(stage *configv1beta1.Stage) bool {
	return stage.Trigger != nil && stage.Trigger.Manual != nil &&
		stage.Trigger.Manual.Approved != nil && *stage.Trigger.Manual.Approved
}

// isStageAwaitingApproval returns true when the stage at index has a manual trigger, the promotion has nothing
// else to do before moving on to the next stage and nobody approved yet. The last stage has no next one: there is
// nothing to approve.
func isStageAwaitingApproval(promotion *configv1beta1.ClusterPromotion, index int) bool {
	if index >= len(promotion.Spec.Stages)-1 {
		return false
	}

	stage := &promotion.Spec.Stages[index]
	if stage.Trigger == nil || stage.Trigger.Manual == nil || isStageApproved(stage) {
		return false
	}

	status := findStageStatus(promotion, stage.Name)

	return status != nil && status.CurrentStatusDescription != nil &&
		strings.HasPrefix(*status.CurrentStatusDescription, awaitingApprovalDescription)
}

// hasStageAwaitingApproval returns true if any stage of the promotion is waiting to be approved
func hasStageAwaitingApproval(stages []PromotionStageSummary) bool {
	for i := range stages {
		if stages[i].AwaitingApproval {
			return true
		}
	}

	return false
}

// validateApprovalRequest checks the request against the live ClusterPromotion and returns the index of the stage to
// approve. When the stage is approved already, alreadyApproved is true: there is nothing left to do.
func validateApprovalRequest(promotion *configv1beta1.ClusterPromotion, stageName string,
) (index int, alreadyApproved bool, err error) {

	index = findStageIndex(promotion, stageName)
	if index < 0 {
		return 0, false, invalidRequestf("ClusterPromotion %s has no stage %s", promotion.Name, stageName)
	}

	stage := &promotion.Spec.Stages[index]
	if stage.Trigger == nil || stage.Trigger.Manual == nil {
		return 0, false, invalidRequestf("stage %s of ClusterPromotion %s does not have a manual trigger",
			stageName, promotion.Name)
	}
	if index == len(promotion.Spec.Stages)-1 {
		return 0, false, invalidRequestf("stage %s is the last stage of ClusterPromotion %s: there is nothing to approve",
			stageName, promotion.Name)
	}

	if isStageApproved(stage) {
		return index, true, nil
	}

	if !isStageAwaitingApproval(promotion, index) {
		return 0, false, fmt.Errorf("%w: stage %s of ClusterPromotion %s", ErrPromotionNotAwaitingApproval,
			stageName, promotion.Name)
	}

	return index, false, nil
}

// approvePromotionStage sets approved on the manual trigger of a stage, so the ClusterPromotion controller moves on
// to the next stage. writeClient must act as the caller: the API server decides whether the caller is allowed to
// patch the ClusterPromotion.
//
// The caller can only approve: nothing here sets approved back to false, the controller resets it by itself once
// the promotion moved on (see ManualTrigger.AutomaticReset). Approving a stage which is approved already succeeds
// and changes nothing.
func approvePromotionStage(ctx context.Context, writeClient client.Client, req *ApprovePromotionRequest) error {
	if req.Name == "" || req.Stage == "" {
		return invalidRequestf("name and stage are required")
	}

	promotion := &configv1beta1.ClusterPromotion{}
	if err := writeClient.Get(ctx, types.NamespacedName{Name: req.Name}, promotion); err != nil {
		if meta.IsNoMatchError(err) {
			return apierrors.NewNotFound(configv1beta1.GroupVersion.WithResource(resourceClusterPromotions).GroupResource(),
				req.Name)
		}
		return err
	}

	index, alreadyApproved, err := validateApprovalRequest(promotion, req.Stage)
	if err != nil {
		return err
	}
	if alreadyApproved {
		return nil
	}

	// A JSON Patch changes only the approved field, and not the whole list of stages as a merge patch would.
	// The test operation makes the patch fail when the stage at this index is not the one the caller asked for.
	patch, err := json.Marshal([]jsonPatchOperation{
		{Op: "test", Path: fmt.Sprintf("/spec/stages/%d/name", index), Value: req.Stage},
		{Op: "add", Path: fmt.Sprintf("/spec/stages/%d/trigger/manual/approved", index), Value: true},
	})
	if err != nil {
		return err
	}

	err = writeClient.Patch(ctx, promotion, client.RawPatch(types.JSONPatchType, patch))
	if apierrors.IsInvalid(err) {
		// The API server answers Invalid when an operation of a JSON Patch fails: the stage is not there anymore
		return ErrPromotionChanged
	}

	return err
}
