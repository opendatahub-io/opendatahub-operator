package platformmodules

import (
	"context"
	"fmt"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/actions/deploy"
	odhtype "github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/types"
)

type moduleAction = func(context.Context, *odhtype.ReconciliationRequest) error

// Staging handlers can manage resources outside the manager's namespace cache.
// The same client is used for deployment, inventory pruning, and finalization.
func withModuleDeploymentClient(live client.Client, registry *modules.Registry, action moduleAction) moduleAction {
	return func(ctx context.Context, rr *odhtype.ReconciliationRequest) error {
		if _, ok := registry.Lookup(rr.Instance.GetName()).(modules.OperatorResourceStager); ok {
			rr.Client = live
		}
		return action(ctx, rr)
	}
}

func stageModuleOperatorResources(registry *modules.Registry) moduleAction {
	// Use the same field owner, migration and apply ordering as full deployment,
	// but stop on the first failure. Inventory has already been checkpointed.
	apply := deploy.NewAction(
		deploy.WithPreviousFieldOwners("datasciencecluster", "platform"),
		deploy.WithApplyOrder(),
	)
	return func(ctx context.Context, rr *odhtype.ReconciliationRequest) error {
		if rr.SkipDeploy {
			return nil
		}
		handler := registry.Lookup(rr.Instance.GetName())
		stager, ok := handler.(modules.OperatorResourceStager)
		if !ok {
			return nil
		}
		// Read current config again to catch changes between render and staging.
		platformCtx := modules.PlatformContext{Release: rr.Release}
		if err := platformCtx.ResolveModuleOperatorValues(ctx, rr.Client, handler); err != nil {
			return err
		}
		return stager.StageOperatorResources(ctx, rr.Client, platformCtx.OperatorValues, rr.Resources, func(resources []unstructured.Unstructured) error {
			staged := *rr
			staged.Resources = resources
			if err := apply(ctx, &staged); err != nil {
				return fmt.Errorf("applying prerequisite resources: %w", err)
			}
			return nil
		})
	}
}
