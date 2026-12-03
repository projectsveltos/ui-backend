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
	"sort"

	configv1beta1 "github.com/projectsveltos/addon-controller/api/v1beta1"
	libsveltosv1beta1 "github.com/projectsveltos/libsveltos/api/v1beta1"
)

// PendingFeatureResult is a feature of a cluster with changes not deployed yet, with the
// (Cluster)Profile it belongs to.
type PendingFeatureResult struct {
	ProfileName string                             `json:"profileName"`
	ProfileType string                             `json:"profileType"`
	FeatureID   libsveltosv1beta1.FeatureID        `json:"featureID"`
	Reason      configv1beta1.PendingFeatureReason `json:"reason"`
	Message     string                             `json:"message,omitempty"`
	Items       []configv1beta1.PendingItem        `json:"items"`
	// ItemsTruncated is true when more items changed than the ones listed in Items
	ItemsTruncated bool `json:"itemsTruncated"`
}

// PendingFeaturesResult is the response of /pendingFeatures.
type PendingFeaturesResult struct {
	TotalPendingFeatures int                    `json:"totalPendingFeatures"`
	PendingFeatures      []PendingFeatureResult `json:"pendingFeatures"`
}

// copyPendingFeatures returns a deep copy of the pending features of a ClusterSummary, or nil when
// there are none. The cache must not share memory with the object received from the informer.
func copyPendingFeatures(pendingFeatures []configv1beta1.PendingFeature) []configv1beta1.PendingFeature {
	if len(pendingFeatures) == 0 {
		return nil
	}

	result := make([]configv1beta1.PendingFeature, len(pendingFeatures))
	for i := range pendingFeatures {
		pendingFeatures[i].DeepCopyInto(&result[i])
	}

	return result
}

// getPendingFeaturesResult flattens the pending features of the (Cluster)Profiles deployed in a cluster.
// Sorted by ProfileType first, ProfileName later and finally by FeatureID.
func getPendingFeaturesResult(clusterProfileStatuses []ClusterProfileStatus) *PendingFeaturesResult {
	pendingFeatures := make([]PendingFeatureResult, 0)

	for i := range clusterProfileStatuses {
		status := &clusterProfileStatuses[i]
		for j := range status.PendingFeatures {
			pendingFeatures = append(pendingFeatures, newPendingFeatureResult(status, &status.PendingFeatures[j]))
		}
	}

	sort.Slice(pendingFeatures, func(i, j int) bool {
		return sortPendingFeatures(pendingFeatures, i, j)
	})

	return &PendingFeaturesResult{
		TotalPendingFeatures: len(pendingFeatures),
		PendingFeatures:      pendingFeatures,
	}
}

func newPendingFeatureResult(status *ClusterProfileStatus,
	pendingFeature *configv1beta1.PendingFeature) PendingFeatureResult {

	message := ""
	if pendingFeature.Message != nil {
		message = *pendingFeature.Message
	}

	// The dashboard iterates over items: never send null
	items := make([]configv1beta1.PendingItem, len(pendingFeature.Items))
	copy(items, pendingFeature.Items)

	return PendingFeatureResult{
		ProfileName:    status.ProfileName,
		ProfileType:    status.ProfileType,
		FeatureID:      pendingFeature.FeatureID,
		Reason:         pendingFeature.Reason,
		Message:        message,
		Items:          items,
		ItemsTruncated: pendingFeature.ItemsTruncated,
	}
}

func sortPendingFeatures(pendingFeatures []PendingFeatureResult, i, j int) bool {
	if pendingFeatures[i].ProfileType != pendingFeatures[j].ProfileType {
		return pendingFeatures[i].ProfileType < pendingFeatures[j].ProfileType
	}

	if pendingFeatures[i].ProfileName != pendingFeatures[j].ProfileName {
		return pendingFeatures[i].ProfileName < pendingFeatures[j].ProfileName
	}

	return pendingFeatures[i].FeatureID < pendingFeatures[j].FeatureID
}
