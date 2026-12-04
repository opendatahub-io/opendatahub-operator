//go:build !nowebhook

// Package v2 provides admission webhook logic for defaulting DataScienceCluster v2 resources.
// It ensures required fields are set to their default values when not specified by the user.
package v2

import (
	"context"
	"fmt"

	operatorv1 "github.com/openshift/api/operator/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	componentApi "github.com/opendatahub-io/opendatahub-operator/v2/api/components/v1alpha1"
	dscv2 "github.com/opendatahub-io/opendatahub-operator/v2/api/datasciencecluster/v2"
	webhookutils "github.com/opendatahub-io/opendatahub-operator/v2/pkg/webhook"
)

//+kubebuilder:webhook:path=/mutate-datasciencecluster-v2,matchPolicy=Exact,mutating=true,failurePolicy=fail,sideEffects=None,groups=datasciencecluster.opendatahub.io,resources=datascienceclusters,verbs=create;update,versions=v2,name=datasciencecluster-v2-defaulter.opendatahub.io,admissionReviewVersions=v1
//nolint:lll

// Defaulter implements admission.Defaulter for DataScienceCluster v2 resources.
// It sets default values for fields in the DataScienceCluster CR, such as ModelRegistry.RegistriesNamespace.
type Defaulter struct {
	// Name is used for logging and webhook identification.
	Name string
}

// just assert that Defaulter implements admission.Defaulter.
var _ admission.Defaulter[runtime.Object] = &Defaulter{}

// SetupWithManager registers the defaulting webhook with the provided controller-runtime manager.
//
// Parameters:
//   - mgr: The controller-runtime manager to register the webhook with.
//
// Returns:
//   - error: Always nil (for future extensibility).
func (d *Defaulter) SetupWithManager(mgr ctrl.Manager) error {
	mutateWebhook := admission.WithCustomDefaulter(mgr.GetScheme(), &dscv2.DataScienceCluster{}, d)
	mutateWebhook.LogConstructor = webhookutils.NewWebhookLogConstructor(d.Name)
	mgr.GetWebhookServer().Register("/mutate-datasciencecluster-v2", mutateWebhook)
	// No error to return currently, but return nil for future extensibility
	return nil
}

// Default sets default values on the provided DataScienceCluster v2 object.
//
// Parameters:
//   - ctx: Context for the admission request (logger is extracted from here).
//   - obj: The runtime.Object to default (should be a *DataScienceCluster).
//
// Returns:
//   - error: If the object is not a DataScienceCluster, or if defaulting fails.
func (d *Defaulter) Default(ctx context.Context, obj runtime.Object) error {
	dsc, isDSC := obj.(*dscv2.DataScienceCluster)
	if !isDSC {
		log := logf.FromContext(ctx)
		err := fmt.Errorf("expected DataScienceCluster v2 but got a different type: %T", obj)
		log.Error(err, "Got wrong type")
		return err
	}

	// Set default values
	d.applyDefaults(ctx, dsc)
	return nil
}

// applyDefaults applies default values to the DataScienceCluster v2 resource in-place.
// Logger is extracted from the context.
//
// Parameters:
//   - ctx: Context for the admission request (logger is extracted from here).
//   - dsc: The DataScienceCluster object to mutate.
func (d *Defaulter) applyDefaults(ctx context.Context, dsc *dscv2.DataScienceCluster) {
	log := logf.FromContext(ctx)
	// Match v3 defaulting for an explicitly empty Managed DCH namespace.
	dch := &dsc.Spec.Components.Data.DataConnectHub
	if dch.ManagementState == operatorv1.Managed && dch.Namespace == "" {
		dch.Namespace = componentApi.DefaultDataConnectHubNamespace
	}
	// If ModelRegistry is enabled and RegistriesNamespace is empty, it sets it to the default value.
	modelRegistry := &dsc.Spec.Components.ModelRegistry
	if modelRegistry.ManagementState == operatorv1.Managed {
		if modelRegistry.RegistriesNamespace == "" {
			log.V(1).Info("Setting default RegistriesNamespace for ModelRegistry", "default", componentApi.DefaultModelRegistriesNamespace)
			modelRegistry.RegistriesNamespace = componentApi.DefaultModelRegistriesNamespace
		}
	}

	// If Kserve is enabled and NIM ManagementState is empty, set it to the default value (Managed).
	kserve := &dsc.Spec.Components.Kserve
	if kserve.ManagementState == operatorv1.Managed {
		if kserve.NIM.ManagementState == "" {
			log.V(1).Info("Setting default ManagementState for Kserve NIM", "default", operatorv1.Managed)
			kserve.NIM.ManagementState = operatorv1.Managed
		}
	}
}
