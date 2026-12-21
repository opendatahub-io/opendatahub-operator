package trainingservice

import (
	"context"
	"errors"
	"fmt"

	operatorv1 "github.com/openshift/api/operator/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	componentApi "github.com/opendatahub-io/opendatahub-operator/v2/api/components/v1alpha1"
	configApi "github.com/opendatahub-io/opendatahub-operator/v2/api/config/v1alpha2"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
)

const (
	moduleName = componentApi.TrainingServiceComponentName
	crName     = componentApi.TrainingServiceInstanceName

	chartDir = "trainingservice"

	// Rendered Deployment name from the operator Helm chart
	// (operator/charts/training-service-operator/templates/deployment.yaml).
	deploymentName = "training-service-operator-controller-manager"

	controllerImage = "RELATED_IMAGE_ODH_TRAINING_SERVICE_OPERATOR_IMAGE"
)

type handler struct {
	modules.BaseHandler
}

func NewHandler() *handler {
	return &handler{
		BaseHandler: modules.BaseHandler{
			Config: modules.ModuleConfig{
				Name:            moduleName,
				CRName:          crName,
				GVK:             gvk.TrainingService,
				ChartDir:        chartDir,
				ReleaseName:     "training-service-operator",
				ControllerImage: controllerImage,
				DeploymentName:  deploymentName,
				// Operand images (RELATED_IMAGE_ODH_TRAINING_SERVICE_IMAGE,
				// RELATED_IMAGE_ODH_TRAINING_RUNTIME_IMAGE) are not listed yet: they are
				// not built by Konflux or in the Build-Config. Add them once published.
			},
		},
	}
}

func (h *handler) PopulatePlatformModule(pm *configApi.PlatformModules, dscCtx *modules.DSCContext) {
	if pm == nil || dscCtx == nil || dscCtx.DSC == nil {
		return
	}
	ms := dscCtx.DSC.Spec.Components.TrainingService.ManagementState
	if ms == "" {
		ms = operatorv1.Removed
	}
	pm.TrainingService.ManagementState = ms
}

func (h *handler) IsEnabled(modules *configApi.PlatformModules) bool {
	return modules != nil && modules.TrainingService.ManagementState == operatorv1.Managed
}

func (h *handler) BuildModuleCR(
	_ context.Context,
	_ client.Client,
	dscCtx *modules.DSCContext,
	cfg *modules.ModuleCRConfig,
) (*unstructured.Unstructured, error) {
	if dscCtx == nil || dscCtx.DSC == nil {
		return nil, errors.New("DSC is nil, cannot build TrainingService CR")
	}

	spec, err := runtime.DefaultUnstructuredConverter.ToUnstructured(
		&dscCtx.DSC.Spec.Components.TrainingService.TrainingServiceCommonSpec,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to convert TrainingServiceCommonSpec to unstructured: %w", err)
	}

	// The module CRD reads the operand namespace from spec.appNamespace.
	if cfg != nil {
		spec["appNamespace"] = cfg.ApplicationsNamespace
	}

	u := &unstructured.Unstructured{
		Object: map[string]any{
			"spec": spec,
		},
	}
	u.SetGroupVersionKind(h.Config.GVK)
	u.SetName(h.Config.CRName)

	return u, nil
}
