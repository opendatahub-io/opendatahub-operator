package platformmodules

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/actions/deploy"
	odherrors "github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/actions/errors"
	odhtype "github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/types"
)

const (
	moduleResourceClientKey = "platformmodule.moduleResourceClient"
	stagedResourcesKey      = "platformmodule.stagedResources"

	// pendingOperatorValuesRequeue retries while a chart input is held back,
	// for example until a target namespace exists.
	pendingOperatorValuesRequeue = time.Minute
)

type moduleAction = func(context.Context, *odhtype.ReconciliationRequest) error

// withModuleResourceClient hands the live client to the steps that read or
// write a staging handler's resources, which can live outside the manager's
// namespace cache: staging, stale cleanup and finalization. rr.Client stays on
// the cache for the rest of the reconcile.
func withModuleResourceClient(live client.Client, registry *modules.Registry, action moduleAction) moduleAction {
	return func(ctx context.Context, rr *odhtype.ReconciliationRequest) error {
		if _, ok := registry.Lookup(rr.Instance.GetName()).(modules.OperatorResourceStager); ok {
			if rr.Extensions == nil {
				rr.Extensions = make(map[string]any)
			}
			rr.Extensions[moduleResourceClientKey] = live
		}
		return action(ctx, rr)
	}
}

// moduleResourceClient returns the client for the module's tracked resources:
// the live client for staging handlers, otherwise the cached client.
func moduleResourceClient(rr *odhtype.ReconciliationRequest) client.Client {
	if cli, ok := rr.Extensions[moduleResourceClientKey].(client.Client); ok {
		return cli
	}
	return rr.Client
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
		cli := moduleResourceClient(rr)
		err := stager.StageOperatorResources(ctx, cli, platformCtx.OperatorValues, rr.Resources, func(resources []unstructured.Unstructured) error {
			staged := *rr
			staged.Client = cli
			staged.Resources = resources
			if err := apply(ctx, &staged); err != nil {
				return fmt.Errorf("applying prerequisite resources: %w", err)
			}
			if rr.Extensions == nil {
				rr.Extensions = make(map[string]any)
			}
			rr.Extensions[stagedResourcesKey] = resourceKeySet(resources)
			return nil
		})
		if len(platformCtx.PendingOperatorValues) == 0 {
			return err
		}
		if _, requeue := errors.AsType[odherrors.RequeueAfterError](err); err != nil && !requeue {
			return err
		}
		logf.FromContext(ctx).Info("deploying module without pending operator values; retrying until they resolve",
			"module", handler.GetName(), "pending", platformCtx.PendingOperatorValues)
		return odherrors.NewRequeueAfterError(pendingOperatorValuesRequeue)
	}
}

// withoutStagedResources runs the cached deployment over the resources that
// staging has not already applied. Staged resources can live outside the
// manager cache, where a cached lookup fails. Staging applied them with the
// same field owners and verified them through the live client.
func withoutStagedResources(action moduleAction) moduleAction {
	return func(ctx context.Context, rr *odhtype.ReconciliationRequest) error {
		staged, _ := rr.Extensions[stagedResourcesKey].(map[platformModuleResourceKey]struct{})
		if len(staged) == 0 {
			return action(ctx, rr)
		}
		all := rr.Resources
		defer func() { rr.Resources = all }()
		rr.Resources = slices.DeleteFunc(slices.Clone(all), func(obj unstructured.Unstructured) bool {
			_, found := staged[resourceKey(resourceRefs([]unstructured.Unstructured{obj})[0])]
			return found
		})
		return action(ctx, rr)
	}
}

func resourceKeySet(objects []unstructured.Unstructured) map[platformModuleResourceKey]struct{} {
	keys := make(map[platformModuleResourceKey]struct{}, len(objects))
	for _, ref := range resourceRefs(objects) {
		keys[resourceKey(ref)] = struct{}{}
	}
	return keys
}
