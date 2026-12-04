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

// Package datasciencecluster contains controller logic of CRD DataScienceCluster
package datasciencecluster

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	dscApi "github.com/opendatahub-io/opendatahub-operator/v2/api/datasciencecluster/v3"
	dsciv2 "github.com/opendatahub-io/opendatahub-operator/v2/api/dscinitialization/v2"
	serviceApi "github.com/opendatahub-io/opendatahub-operator/v2/api/services/v1alpha1"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/status"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/actions/deploy"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/gates"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/predicates/dependent"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/predicates/resources"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/reconciler"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/types"
	odhresources "github.com/opendatahub-io/opendatahub-operator/v2/pkg/resources"
)

func NewDataScienceClusterReconciler(ctx context.Context, mgr ctrl.Manager) error {
	// Dashboard Secret grants can live outside the manager's Role and
	// RoleBinding cache. Keep live reads scoped to this reconciler's grants.
	secretGrantClient, err := client.New(mgr.GetConfig(), client.Options{
		HTTPClient: mgr.GetHTTPClient(), Scheme: mgr.GetScheme(), Mapper: mgr.GetRESTMapper(),
	})
	if err != nil {
		return fmt.Errorf("creating Dashboard Secret grant client: %w", err)
	}

	componentsPredicate := dependent.New(dependent.WithWatchStatus(true))

	b := reconciler.ReconcilerFor(mgr, &dscApi.DataScienceCluster{}).
		WithDynamicOwnership(
			// Platform is shared with DSCI. DSC must not take controller
			// ownership or Kubernetes GC would delete it (and monitoring)
			// when DSC is removed. Owner refs are set explicitly as
			// controller=false in syncPlatformCR.
			reconciler.ExcludeGVKs(gvk.Platform),
			reconciler.WithDefaultPredicates(componentsPredicate),
		)

	_ = modules.ForConfigSource(modules.ConfigFromDSC, func(h modules.ModuleHandler, _ bool) error {
		moduleGVK := h.GetGVK()
		b = b.WatchesGVK(moduleGVK,
			reconciler.Dynamic(reconciler.CrdExists(moduleGVK)),
			reconciler.WithEventMapper(func(ctx context.Context, _ client.Object) []reconcile.Request {
				return watchDataScienceClusters(ctx, mgr.GetClient())
			}),
			reconciler.WithPredicates(componentsPredicate),
		)
		return nil
	})

	b = b.
		Watches(
			&dsciv2.DSCInitialization{},
			reconciler.WithEventMapper(func(ctx context.Context, _ client.Object) []reconcile.Request {
				return watchDataScienceClusters(ctx, mgr.GetClient())
			})).
		Watches(
			&serviceApi.GatewayConfig{},
			reconciler.WithEventMapper(func(ctx context.Context, _ client.Object) []reconcile.Request {
				return watchDataScienceClusters(ctx, mgr.GetClient())
			}),
			reconciler.WithPredicates(resources.GatewayConfigModuleInputsChanged())).
		Watches(
			&corev1.ConfigMap{},
			reconciler.WithEventMapper(func(ctx context.Context, _ client.Object) []reconcile.Request {
				return watchDataScienceClusters(ctx, mgr.GetClient())
			}),
			reconciler.WithPredicates(
				resources.CreatedOrUpdatedOrDeletedNamed(gates.AcksConfigMap),
			)).
		Watches(
			odhresources.GvkToUnstructured(gvk.CustomResourceDefinition),
			reconciler.WithEventMapper(func(ctx context.Context, _ client.Object) []reconcile.Request {
				return watchDataScienceClusters(ctx, mgr.GetClient())
			}),
			reconciler.WithPredicates(
				resources.CreatedOrUpdatedOrDeletedNamed(gvk.GPUOperatorClusterPolicyCRDName),
			))

	b = modules.AddModuleCRDWatches(b, func(ctx context.Context, _ client.Object) []reconcile.Request {
		return watchDataScienceClusters(ctx, mgr.GetClient())
	})

	_, err = b.
		WithAction(checkPreConditions).
		WithAction(checkGPUOperatorPrerequisite).
		WithAction(updateStatus).
		WithAction(syncPlatformCR).
		WithAction(cleanupDisabledComponents).
		WithAction(cleanupDisabledModuleCRs).
		WithAction(provisionComponents).
		WithAction(func(ctx context.Context, rr *types.ReconciliationRequest) error {
			return provisionModuleCRsWith(ctx, rr, modules.DefaultRegistry(), secretGrantClient)
		}).
		WithAction(deploy.NewAction(
			deploy.WithContinueOnError(),
			deploy.WithCache(),
		)).
		WithFinalizer(disableDSCModulesOnDelete).
		WithConditions(reconciler.DependentConditions(status.ConditionTypeComponentsReady, status.ConditionTypeModulesReady)...).
		Build(ctx)

	if err != nil {
		return err
	}

	return nil
}
