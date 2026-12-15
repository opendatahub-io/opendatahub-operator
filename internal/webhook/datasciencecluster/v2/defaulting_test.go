package v2_test

import (
	"testing"

	operatorv1 "github.com/openshift/api/operator/v1"

	componentApi "github.com/opendatahub-io/opendatahub-operator/v2/api/components/v1alpha1"
	dscv2 "github.com/opendatahub-io/opendatahub-operator/v2/api/datasciencecluster/v2"
	v2webhook "github.com/opendatahub-io/opendatahub-operator/v2/internal/webhook/datasciencecluster/v2"

	. "github.com/onsi/gomega"
)

// ptrManagementState returns a pointer to the given ManagementState.
func ptrManagementState(ms operatorv1.ManagementState) *operatorv1.ManagementState {
	return new(ms)
}

func TestDefaulterV2_DataConnectHubNamespace(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		state     operatorv1.ManagementState
		namespace string
		want      string
	}{
		{"Managed empty namespace", operatorv1.Managed, "", componentApi.DefaultDataConnectHubNamespace},
		{"Managed override", operatorv1.Managed, "custom-dch", "custom-dch"},
		{"Removed empty namespace", operatorv1.Removed, "", ""},
		{"Removed override", operatorv1.Removed, "custom-dch", "custom-dch"},
		{"omitted capability", "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			dsc := &dscv2.DataScienceCluster{}
			dsc.Spec.Components.Data.DataConnectHub.ManagementState = tc.state
			dsc.Spec.Components.Data.DataConnectHub.Namespace = tc.namespace
			g.Expect((&v2webhook.Defaulter{Name: "test-v2"}).Default(t.Context(), dsc)).To(Succeed())
			g.Expect(dsc.Spec.Components.Data.DataConnectHub.Namespace).To(Equal(tc.want))
		})
	}
}

// TestDefaulterV2_DefaultingLogic exercises the defaulting webhook logic for DataScienceCluster v2 resources.
func TestDefaulterV2_DefaultingLogic(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)
	ctx := t.Context()

	testCases := []struct {
		name                string
		managementState     *operatorv1.ManagementState // pointer: nil means ModelRegistry not set at all
		registriesNamespace *string                     // pointer: nil means not set
		expectedNamespace   string
	}{
		{
			name:                "Sets default RegistriesNamespace if empty and Managed",
			managementState:     new(operatorv1.Managed),
			registriesNamespace: new(""),
			expectedNamespace:   componentApi.DefaultModelRegistriesNamespace,
		},
		{
			name:                "Does not overwrite custom RegistriesNamespace if set",
			managementState:     new(operatorv1.Managed),
			registriesNamespace: new("custom-ns"),
			expectedNamespace:   "custom-ns",
		},
		{
			name:                "Does nothing if not Managed",
			managementState:     new(operatorv1.Removed),
			registriesNamespace: new(""),
			expectedNamespace:   "",
		},
		{
			name:                "Does nothing if ModelRegistry is not set at all (upgrade case)",
			managementState:     nil, // ModelRegistry not set at all
			registriesNamespace: nil, // not set
			expectedNamespace:   "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dsc := &dscv2.DataScienceCluster{}
			if tc.managementState != nil || tc.registriesNamespace != nil {
				// Only set ModelRegistry if at least one field is set
				if tc.managementState != nil {
					dsc.Spec.Components.ModelRegistry.ManagementState = *tc.managementState
				}
				if tc.registriesNamespace != nil {
					dsc.Spec.Components.ModelRegistry.RegistriesNamespace = *tc.registriesNamespace
				}
			}

			defaulter := &v2webhook.Defaulter{Name: "test-v2"}
			err := defaulter.Default(ctx, dsc)
			g.Expect(err).ToNot(HaveOccurred())
			g.Expect(dsc.Spec.Components.ModelRegistry.RegistriesNamespace).To(Equal(tc.expectedNamespace))
		})
	}
}

// TestDefaulterV2_NIMDefaultingLogic exercises the NIM defaulting webhook logic for DataScienceCluster v2 resources.
func TestDefaulterV2_NIMDefaultingLogic(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)
	ctx := t.Context()

	testCases := []struct {
		name                  string
		kserveManagementState *operatorv1.ManagementState
		nimManagementState    *operatorv1.ManagementState
		expectedNIMState      operatorv1.ManagementState
	}{
		{
			name:                  "Sets default NIM ManagementState if empty and Kserve is Managed",
			kserveManagementState: new(operatorv1.Managed),
			nimManagementState:    ptrManagementState(""),
			expectedNIMState:      operatorv1.Managed,
		},
		{
			name:                  "Does not overwrite NIM ManagementState if already set",
			kserveManagementState: new(operatorv1.Managed),
			nimManagementState:    new(operatorv1.Removed),
			expectedNIMState:      operatorv1.Removed,
		},
		{
			name:                  "Does nothing if Kserve is not Managed",
			kserveManagementState: new(operatorv1.Removed),
			nimManagementState:    ptrManagementState(""),
			expectedNIMState:      "",
		},
		{
			name:                  "Does nothing if Kserve is not set at all (upgrade case)",
			kserveManagementState: nil,
			nimManagementState:    nil,
			expectedNIMState:      "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dsc := &dscv2.DataScienceCluster{}
			if tc.kserveManagementState != nil {
				dsc.Spec.Components.Kserve.ManagementState = *tc.kserveManagementState
			}
			if tc.nimManagementState != nil {
				dsc.Spec.Components.Kserve.NIM.ManagementState = *tc.nimManagementState
			}

			defaulter := &v2webhook.Defaulter{Name: "test-v2"}
			err := defaulter.Default(ctx, dsc)
			g.Expect(err).ToNot(HaveOccurred())
			g.Expect(dsc.Spec.Components.Kserve.NIM.ManagementState).To(Equal(tc.expectedNIMState))
		})
	}
}
