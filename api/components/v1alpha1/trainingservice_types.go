/*
Copyright 2026.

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

package v1alpha1

import (
	"github.com/opendatahub-io/opendatahub-operator/v2/api/common"
)

const (
	// TrainingServiceComponentName is the DSC/Platform JSON key and module registry name.
	TrainingServiceComponentName = "trainingservice"

	// TrainingServiceInstanceName is the cluster-scoped TrainingService singleton.
	// It must match the CEL rule on the module CRD: metadata.name == default-trainingservice.
	TrainingServiceInstanceName = "default-" + TrainingServiceComponentName

	// TrainingServiceKind is the Kubernetes kind of the module CR
	// (components.platform.opendatahub.io).
	TrainingServiceKind = "TrainingService"
)

// TrainingServiceCommonSpec is the configuration shared between the DSC stanza
// and the TrainingService module CR. It is empty for now: the module CR fields
// (featureGates, service resources, exposure) are not yet exposed on the DSC.
type TrainingServiceCommonSpec struct{}

// TrainingServiceCommonStatus is the shared observed state mirrored onto DSC.
type TrainingServiceCommonStatus struct {
	common.ComponentReleaseStatus `json:",inline"`
}

// DSCTrainingService is the configuration exposed on DataScienceCluster.
type DSCTrainingService struct {
	// configuration fields common across components
	common.ManagementSpec `json:",inline"`
	// trainingservice specific fields
	TrainingServiceCommonSpec `json:",inline"`
}

// DSCTrainingServiceStatus is the observed state exposed on DataScienceCluster.
type DSCTrainingServiceStatus struct {
	common.ManagementSpec        `json:",inline"`
	*TrainingServiceCommonStatus `json:",inline"`
}
