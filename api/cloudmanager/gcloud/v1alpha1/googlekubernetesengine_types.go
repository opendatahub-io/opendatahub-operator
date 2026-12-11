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
	"github.com/opendatahub-io/opendatahub-operator/v2/api/cloudmanager/common"
	apicommon "github.com/opendatahub-io/opendatahub-operator/v2/api/common"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	GoogleKubernetesEngineKind         = "GoogleKubernetesEngine"
	GoogleKubernetesEngineInstanceName = "default-googlekubernetesengine"
)

// Check that the component implements common.KubernetesEngineInstance.
var _ common.KubernetesEngineInstance = (*GoogleKubernetesEngine)(nil)

// GoogleKubernetesEngineSpec defines the desired state of GoogleKubernetesEngine.
type GoogleKubernetesEngineSpec struct {
	// Dependencies defines the dependency configurations for the Google Kubernetes Engine.
	// +optional
	Dependencies common.Dependencies `json:"dependencies,omitempty"`
}

// GoogleKubernetesEngineStatus defines the observed state of GoogleKubernetesEngine.
type GoogleKubernetesEngineStatus struct {
	apicommon.Status `json:",inline"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster
// +kubebuilder:validation:XValidation:rule="self.metadata.name == 'default-googlekubernetesengine'",message="GoogleKubernetesEngine name must be default-googlekubernetesengine"
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type=="Ready")].status`,description="Ready"
// +kubebuilder:printcolumn:name="Reason",type=string,JSONPath=`.status.conditions[?(@.type=="Ready")].reason`,description="Reason"
// +kubebuilder:printcolumn:name="Deps Available",type=string,JSONPath=`.status.conditions[?(@.type=="DependenciesAvailable")].status`,description="DependenciesAvailable"

// GoogleKubernetesEngine is the Schema for the googlekubernetesengines API.
// It represents the configuration for a Google Kubernetes Engine (GKE) cluster.
type GoogleKubernetesEngine struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   GoogleKubernetesEngineSpec   `json:"spec,omitempty"`
	Status GoogleKubernetesEngineStatus `json:"status,omitempty"`
}

func (e *GoogleKubernetesEngine) GetDependencies() common.Dependencies {
	return e.Spec.Dependencies
}

// +kubebuilder:object:root=true

// GoogleKubernetesEngineList contains a list of GoogleKubernetesEngine.
type GoogleKubernetesEngineList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []GoogleKubernetesEngine `json:"items"`
}

func (s *GoogleKubernetesEngine) GetConditions() []apicommon.Condition {
	return s.Status.GetConditions()
}

func (s *GoogleKubernetesEngine) GetStatus() *apicommon.Status {
	return &s.Status.Status
}

func (c *GoogleKubernetesEngine) SetConditions(conditions []apicommon.Condition) {
	c.Status.SetConditions(conditions)
}

func init() {
	SchemeBuilder.Register(&GoogleKubernetesEngine{}, &GoogleKubernetesEngineList{})
}
