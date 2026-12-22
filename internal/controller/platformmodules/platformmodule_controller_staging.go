package platformmodules

import (
	"context"
	"fmt"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/actions/deploy"
	odhtype "github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/types"
)

type moduleAction = func(context.Context, *odhtype.ReconciliationRequest) error

// stageModuleOperatorResources applies a staging handler's prerequisite
// resources before the rest of the chart. apiReader reads the API server
// directly: it rechecks the DSC and verifies what staging applied, so neither
// depends on informer lag. Writes and every other read go through rr.Client.
func stageModuleOperatorResources(registry *modules.Registry, apiReader client.Reader) moduleAction {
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
		if err := platformCtx.ResolveModuleOperatorValues(ctx, apiReader, handler); err != nil {
			return err
		}
		if len(platformCtx.PendingOperatorValues) > 0 {
			// The DSC controller watches these namespaces and updates the module
			// CR once they are ready, which reconciles this module again.
			logf.FromContext(ctx).Info("deploying module without operator values that are not ready yet",
				"module", handler.GetName(), "pending", platformCtx.PendingOperatorValues)
		}
		return stager.StageOperatorResources(ctx, apiReader, platformCtx.OperatorValues, rr.Resources,
			func(resources []unstructured.Unstructured) error {
				staged := *rr
				staged.Resources = resources
				if err := apply(ctx, &staged); err != nil {
					return fmt.Errorf("applying prerequisite resources: %w", err)
				}
				return nil
			})
	}
}
