/*
Copyright 2023.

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
	operatorv1 "github.com/openshift/api/operator/v1"

	"github.com/opendatahub-io/opendatahub-operator/v2/api/common"
)

const (
	RayComponentName = "ray"
	// value should match whats set in the XValidation below
	RayInstanceName = "default-" + RayComponentName
	RayKind         = "Ray"
)

type RayCommonSpec struct {
	// PodMonitor controls automatic UWM monitoring for Ray workloads.
	// Removed deletes existing owned PodMonitors and metrics ingress policies.
	// Defaults to Managed when omitted.
	// +kubebuilder:validation:Enum=Managed;Removed
	// +kubebuilder:validation:Type=string
	// +kubebuilder:validation:MaxLength=7
	// +kubebuilder:default=Managed
	// +optional
	PodMonitor operatorv1.ManagementState `json:"podMonitor,omitempty"`
}

// RayCommonStatus defines the shared observed state of Ray
type RayCommonStatus struct {
	common.ComponentReleaseStatus `json:",inline"`
}

// DSCRay contains all the configuration exposed in DSC instance for Ray component
type DSCRay struct {
	common.ManagementSpec `json:",inline"`
	// configuration fields common across components
	RayCommonSpec `json:",inline"`
}

// DSCRayStatus struct holds the status for the Ray component exposed in the DSC
type DSCRayStatus struct {
	common.ManagementSpec `json:",inline"`
	*RayCommonStatus      `json:",inline"`
}
