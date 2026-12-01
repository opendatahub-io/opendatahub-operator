//go:build !nowebhook

package v2

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	operatorv1 "github.com/openshift/api/operator/v1"
	admissionv1 "k8s.io/api/admission/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/webhook"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	componentApi "github.com/opendatahub-io/opendatahub-operator/v2/api/components/v1alpha1"
	dscv2 "github.com/opendatahub-io/opendatahub-operator/v2/api/datasciencecluster/v2"
	dscApi "github.com/opendatahub-io/opendatahub-operator/v2/api/datasciencecluster/v3"
	dscwebhook "github.com/opendatahub-io/opendatahub-operator/v2/internal/webhook/datasciencecluster"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	webhookutils "github.com/opendatahub-io/opendatahub-operator/v2/pkg/webhook"
)

//+kubebuilder:webhook:path=/validate-datasciencecluster-v2,matchPolicy=Exact,mutating=false,failurePolicy=fail,sideEffects=None,groups=datasciencecluster.opendatahub.io,resources=datascienceclusters;datascienceclusters/status,verbs=create;update,versions=v2,name=datasciencecluster-v2-validator.opendatahub.io,admissionReviewVersions=v1
//nolint:lll

// Validator implements webhook.AdmissionHandler for DataScienceCluster v2 validation webhooks.
// It enforces singleton and component validation rules, and always allows deletion.
type Validator struct {
	Client  client.Reader
	Name    string
	Decoder admission.Decoder
}

// Assert that Validator implements admission.Handler interface.
var _ admission.Handler = &Validator{}

// SetupWithManager registers the validating webhook with the provided controller-runtime manager.
//
// Parameters:
//   - mgr: The controller-runtime manager to register the webhook with.
//
// Returns:
//   - error: Always nil (for future extensibility).
func (v *Validator) SetupWithManager(mgr ctrl.Manager) error {
	hookServer := mgr.GetWebhookServer()
	hookServer.Register("/validate-datasciencecluster-v2", &webhook.Admission{
		Handler:        v,
		LogConstructor: webhookutils.NewWebhookLogConstructor(v.Name),
	})
	return nil
}

// Handle processes admission requests for create and update operations on DataScienceCluster v2 resources.
// It enforces singleton, managementState and v3-only DCH rules, allowing other operations by default.
//
// Parameters:
//   - ctx: Context for the admission request (logger is extracted from here).
//   - req: The admission.Request containing the operation and object details.
//
// Returns:
//   - admission.Response: The result of the admission check, indicating whether the operation is allowed or denied.
func (v *Validator) Handle(ctx context.Context, req admission.Request) admission.Response {
	log := logf.FromContext(ctx)
	ctx = logf.IntoContext(ctx, log)

	if req.Kind.Kind != gvk.DataScienceClusterV2.Kind || req.Kind.Group != gvk.DataScienceClusterV2.Group || req.Kind.Version != gvk.DataScienceClusterV2.Version {
		err := fmt.Errorf("unexpected gvk: %v; expecting: %v", req.Kind, gvk.DataScienceClusterV2)
		logf.FromContext(ctx).Error(err, "got wrong group/version/kind")
		return admission.Errored(http.StatusBadRequest, err)
	}

	allowMessage := fmt.Sprintf("Operation %s on %s v2 allowed", req.Operation, req.Kind.Kind)
	if req.SubResource == "status" && req.Operation == admissionv1.Update {
		return validate(ctx, []validationCheck{denyV2UpdateWithDCH}, allowMessage, v.Client, &req)
	}

	switch req.Operation {
	case admissionv1.Create:
		return validate(ctx, []validationCheck{
			denyMultipleDsc,
			v.denyKueueManagedState,
			v.denyRetiredOperatorManagedState,
			v.denyUnsupportedWVA,
		}, allowMessage, v.Client, &req)
	case admissionv1.Update:
		return validate(ctx, []validationCheck{
			v.denyKueueManagedState,
			v.denyRetiredOperatorManagedState,
			v.denyUnsupportedWVA,
			denyV2UpdateWithDCH,
		}, allowMessage, v.Client, &req)
	default:
		return admission.Allowed(allowMessage)
	}
}

type validationCheck func(context.Context, client.Reader, *admission.Request) admission.Response

// A v2 update cannot represent DCH. Read the stored v3 object directly so an
// update cannot silently discard an enabled capability or its saved settings.
func denyV2UpdateWithDCH(ctx context.Context, cli client.Reader, req *admission.Request) admission.Response {
	current := &dscApi.DataScienceCluster{}
	if err := cli.Get(ctx, client.ObjectKey{Name: req.Name}, current); err != nil {
		// During an upgrade the webhook may start before the v3 CRD is installed.
		// Only allow this when the CRD and its stored versions are strictly v2.
		crd := &apiextensionsv1.CustomResourceDefinition{}
		crdErr := cli.Get(ctx, client.ObjectKey{Name: "datascienceclusters.datasciencecluster.opendatahub.io"}, crd)
		if crdErr == nil && len(crd.Spec.Versions) == 1 && crd.Spec.Versions[0].Name == "v2" &&
			len(crd.Status.StoredVersions) == 1 && crd.Status.StoredVersions[0] == "v2" {
			return admission.Allowed("")
		}
		return admission.Errored(http.StatusInternalServerError, fmt.Errorf("read v3 DSC for DCH validation: %w", err))
	}
	config := current.Spec.Components.Data.DataConnectHub
	if (config.ManagementState != "" && config.ManagementState != operatorv1.Removed) ||
		(config.Namespace != "" && config.Namespace != componentApi.DefaultDataConnectHubNamespace) ||
		config.Gateway != nil || len(config.TokenReviewAudiences) != 0 {
		return admission.Denied("DCH is configured in the v3 DSC; update the DSC using datasciencecluster.opendatahub.io/v3")
	}
	return admission.Allowed("")
}

func validate(ctx context.Context, checks []validationCheck, allowedMessage string, cli client.Reader, request *admission.Request) admission.Response {
	var warnings []string
	for _, check := range checks {
		resp := check(ctx, cli, request)
		if !resp.Allowed {
			return resp
		}
		warnings = append(warnings, resp.Warnings...)
	}

	resp := admission.Allowed(allowedMessage)
	resp.Warnings = warnings
	return resp
}

func denyMultipleDsc(ctx context.Context, cli client.Reader, req *admission.Request) admission.Response {
	return webhookutils.ValidateSingletonCreation(ctx, cli, req, gvk.DataScienceClusterV2)
}

func (v *Validator) denyKueueManagedState(ctx context.Context, _ client.Reader, req *admission.Request) admission.Response {
	dsc := &dscv2.DataScienceCluster{}
	if err := v.Decoder.DecodeRaw(req.Object, dsc); err != nil {
		logf.FromContext(ctx).Error(err, "Error converting request object to "+gvk.DataScienceClusterV2.String())
		return admission.Errored(http.StatusBadRequest, err)
	}
	if dsc.Spec.Components.Kueue.ManagementState == operatorv1.Managed {
		return admission.Denied("Managed is no longer supported as a managementState")
	}

	return admission.Allowed("")
}

func (v *Validator) denyUnsupportedWVA(ctx context.Context, _ client.Reader, req *admission.Request) admission.Response {
	dsc := &dscv2.DataScienceCluster{}
	if err := v.Decoder.DecodeRaw(req.Object, dsc); err != nil {
		logf.FromContext(ctx).Error(err, "Error converting request object to "+gvk.DataScienceClusterV2.String())
		return admission.Errored(http.StatusBadRequest, err)
	}

	return dscwebhook.WVAUnsupportedResponse(dsc.Spec.Components.Kserve.WVA.ManagementState)
}

// denyRetiredOperatorManagedState prevents enabling retired components while
// allowing a component that was already Managed to remain Managed until users
// explicitly remove it.
func (v *Validator) denyRetiredOperatorManagedState(ctx context.Context, _ client.Reader, req *admission.Request) admission.Response {
	dsc := &dscv2.DataScienceCluster{}
	if err := v.Decoder.DecodeRaw(req.Object, dsc); err != nil {
		logf.FromContext(ctx).Error(err, "Error decoding new DataScienceCluster v2 object")
		return admission.Errored(http.StatusBadRequest, fmt.Errorf("decode new DSC: %w", err))
	}

	retiredComponents := []struct {
		newManaged bool
		oldManaged bool
		message    string
	}{
		{
			newManaged: dsc.Spec.Components.TrainingOperator.ManagementState == operatorv1.Managed,
			message:    "TrainingOperator v1 is obsolete in RHOAI 3.6. Set managementState to Removed, then delete the TrainingOperator CR to clean up. Use Trainer v2 instead.",
		},
		{
			newManaged: dsc.Spec.Components.LlamaStackOperator.ManagementState == operatorv1.Managed,
			message:    "LlamaStackOperator has been replaced by OGX. Set managementState to Removed.",
		},
	}

	if req.Operation == admissionv1.Create {
		for _, component := range retiredComponents {
			if component.newManaged {
				return admission.Denied(component.message)
			}
		}
		return admission.Allowed("")
	}

	needsOldObject := false
	for _, component := range retiredComponents {
		needsOldObject = needsOldObject || component.newManaged
	}
	if !needsOldObject {
		return admission.Allowed("")
	}
	if len(req.OldObject.Raw) == 0 {
		return admission.Errored(http.StatusBadRequest, errors.New("old DSC object is required for update validation"))
	}
	old := &dscv2.DataScienceCluster{}
	if err := v.Decoder.DecodeRaw(req.OldObject, old); err != nil {
		logf.FromContext(ctx).Error(err, "Error decoding old DataScienceCluster v2 object")
		return admission.Errored(http.StatusBadRequest, fmt.Errorf("decode old DSC: %w", err))
	}
	retiredComponents[0].oldManaged = old.Spec.Components.TrainingOperator.ManagementState == operatorv1.Managed
	retiredComponents[1].oldManaged = old.Spec.Components.LlamaStackOperator.ManagementState == operatorv1.Managed

	for _, component := range retiredComponents {
		if component.newManaged && !component.oldManaged {
			return admission.Denied(component.message)
		}
	}

	return admission.Allowed("")
}
