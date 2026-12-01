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

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	dscApi "github.com/opendatahub-io/opendatahub-operator/v2/api/datasciencecluster/v3"
	dsciv2 "github.com/opendatahub-io/opendatahub-operator/v2/api/dscinitialization/v2"
	serviceApi "github.com/opendatahub-io/opendatahub-operator/v2/api/services/v1alpha1"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules"
	dashboardmodule "github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules/dashboard"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/status"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/actions/deploy"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/gates"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/predicates/dependent"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/predicates/resources"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/reconciler"
	odhresources "github.com/opendatahub-io/opendatahub-operator/v2/pkg/resources"
)

func NewDataScienceClusterReconciler(ctx context.Context, mgr ctrl.Manager) error {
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
		Owns(&rbacv1.Role{}, reconciler.WithPredicates(predicate.ResourceVersionChangedPredicate{})).
		Owns(&rbacv1.RoleBinding{}, reconciler.WithPredicates(predicate.ResourceVersionChangedPredicate{})).
		Watches(
			&corev1.Namespace{},
			reconciler.WithEventMapper(func(ctx context.Context, object client.Object) []reconcile.Request {
				return watchDashboardNamespacedRBACTargets(ctx, mgr.GetClient(), object)
			})).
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

	_, err := b.
		WithAction(checkPreConditions).
		WithAction(checkGPUOperatorPrerequisite).
		WithAction(updateStatus).
		WithAction(syncPlatformCR).
		WithAction(cleanupDisabledComponents).
		WithAction(cleanupDisabledModuleCRs).
		WithAction(provisionComponents).
		WithAction(syncDashboardNamespacedRBAC).
		WithAction(provisionModuleCRs).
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

func watchDashboardNamespacedRBACTargets(ctx context.Context, cli client.Client, object client.Object) []reconcile.Request {
	var dscs dscApi.DataScienceClusterList
	if err := cli.List(ctx, &dscs); err != nil {
		return nil
	}
	release := cluster.GetRelease()
	requests := make([]reconcile.Request, 0, len(dscs.Items))
	for i := range dscs.Items {
		dsc := &dscs.Items[i]
		targets := dashboardmodule.NamespacedRBACTargets(buildDSCContext(dsc), &modules.ModuleCRConfig{Release: release})
		for _, target := range targets {
			if target == object.GetName() {
				requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(dsc)})
				break
			}
		}
	}
	return requests
}
