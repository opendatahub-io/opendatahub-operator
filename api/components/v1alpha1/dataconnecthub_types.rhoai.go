//go:build rhoai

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

// DefaultDataConnectHubNamespace contains shared DCH application infrastructure.
const DefaultDataConnectHubNamespace = "redhat-dch-infra"

// DataConnectHubCommonSpec defines the public DCH namespace configuration.
// +kubebuilder:validation:XValidation:rule="!has(self.managementState) || self.managementState != 'Managed' || !has(oldSelf.managementState) || oldSelf.managementState != 'Managed' || (has(self.__namespace__) && size(self.__namespace__) > 0 ? self.__namespace__ : 'redhat-dch-infra') == (has(oldSelf.__namespace__) && size(oldSelf.__namespace__) > 0 ? oldSelf.__namespace__ : 'redhat-dch-infra')",message="DCH namespace is immutable while Managed; set Removed before changing it"
//
//nolint:lll
type DataConnectHubCommonSpec struct {
	// Namespace optionally overrides where DCH services run, not the module/controller.
	// When omitted or empty, the runtime uses "redhat-dch-infra" without
	// writing the default into the DSC. The effective namespace cannot change
	// while DCH remains Managed; set Removed before changing it.
	// +kubebuilder:validation:Pattern="^([a-z0-9]([-a-z0-9]*[a-z0-9])?)?$"
	// +kubebuilder:validation:MaxLength=63
	Namespace string `json:"namespace,omitempty"`
}
