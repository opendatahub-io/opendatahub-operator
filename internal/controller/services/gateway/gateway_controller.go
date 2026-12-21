/*
Copyright 2025.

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

package gateway

import (
	"context"
	"fmt"
	"strings"

	configv1 "github.com/openshift/api/config/v1"
	operatorv1 "github.com/openshift/api/operator/v1"
	corev1 "k8s.io/api/core/v1"
	extv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	infrav1 "github.com/opendatahub-io/opendatahub-operator/v2/api/infrastructure/v1"
	serviceApi "github.com/opendatahub-io/opendatahub-operator/v2/api/services/v1alpha1"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/actions/deploy"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/actions/gc"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/actions/render/template"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/handlers"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/precondition"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/predicates"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/predicates/resources"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/reconciler"
	odhtypes "github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/types"
)

// gatewayCRDWatchPredicate matches CRD events that must re-trigger a GatewayConfig reconcile:
//
//   - the cert-manager Certificate CRD, which gates certificate handling and retries a
//     previously blocked XKS reconcile when cert-manager is installed after the operator;
//   - the BackendTLSPolicy CRD, which gates backend TLS rendering — including a version
//     upgrade that starts serving v1 (e.g. Gateway API v1alpha3-only to v1).
func gatewayCRDWatchPredicate() predicate.Predicate {
	return predicate.Or(
		resources.CreatedOrUpdatedOrDeletedNamed(gvk.CertManagerCertificateCRDName),
		resources.CreatedOrUpdatedOrDeletedNamed(gvk.BackendTLSPolicyCRDName),
	)
}

// httpRouteReferencesConfiguredGateway matches HTTPRoutes whose parentRef
// targets any Gateway the GatewayConfig singleton currently configures — the
// default Gateway plus every additional ingress. The GatewayConfig is read
// at event time so additional ingresses added or removed after operator
// startup are covered without restart. Update events match the old object
// too, so detaching a route from a configured gateway still triggers the
// reconcile that garbage-collects its backend TLS policy.
func httpRouteReferencesConfiguredGateway(ctx context.Context, cli client.Client) predicate.Predicate {
	getHTTPRoute := func(obj client.Object) (*gwapiv1.HTTPRoute, bool) {
		httpRoute, ok := obj.(*gwapiv1.HTTPRoute)
		if ok {
			return httpRoute, true
		}
		unstr, isUnstructured := obj.(*unstructured.Unstructured)
		if !isUnstructured {
			return nil, false
		}
		httpRoute = &gwapiv1.HTTPRoute{}
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(unstr.Object, httpRoute); err != nil {
			return nil, false
		}
		return httpRoute, true
	}

	referencesConfiguredGateway := func(obj client.Object) bool {
		// Update events during test or shimmed setups may carry a nil old
		// object; a nil reference never matches.
		if obj == nil {
			return false
		}

		gatewayConfig := &serviceApi.GatewayConfig{}
		if err := cli.Get(ctx, types.NamespacedName{Name: serviceApi.GatewayConfigName}, gatewayConfig); err != nil {
			return false
		}

		configuredGateways := map[string]bool{GetDefaultGatewayName(): true}
		for _, ingress := range gatewayConfig.Spec.AdditionalIngresses {
			configuredGateways[ingress.Name] = true
		}

		httpRoute, ok := getHTTPRoute(obj)
		if !ok {
			return false
		}
		for _, ref := range httpRoute.Spec.ParentRefs {
			// Same kind/group filtering as the render path: a matching name on
			// a non-Gateway ref never attaches and must not reconcile.
			if ref.Kind != nil && string(*ref.Kind) != gvk.KubernetesGateway.Kind {
				continue
			}
			if ref.Group != nil && string(*ref.Group) != gvk.KubernetesGateway.Group {
				continue
			}
			// An omitted namespace resolves to the route's own, matching the
			// render path and the Gateway API spec.
			refNamespace := httpRoute.Namespace
			if ref.Namespace != nil {
				refNamespace = string(*ref.Namespace)
			}
			if configuredGateways[string(ref.Name)] && refNamespace == GetGatewayNamespace() {
				return true
			}
		}
		return false
	}

	return predicate.Funcs{
		CreateFunc: func(e event.CreateEvent) bool {
			return referencesConfiguredGateway(e.Object)
		},
		UpdateFunc: func(e event.UpdateEvent) bool {
			return referencesConfiguredGateway(e.ObjectOld) || referencesConfiguredGateway(e.ObjectNew)
		},
		DeleteFunc: func(e event.DeleteEvent) bool {
			return referencesConfiguredGateway(e.Object)
		},
		GenericFunc: func(e event.GenericEvent) bool {
			return referencesConfiguredGateway(e.Object)
		},
	}
}

// Only changes to the cluster authentication type alter whether the proxy is desired.
// The watch is registered for typed &configv1.Authentication, while reconciler.Dynamic
// may deliver unstructured forms; both are filtered on spec.type.
func gatewayAuthenticationWatchPredicate() predicate.Predicate {
	isClusterAuthentication := func(obj client.Object) bool {
		return obj != nil && obj.GetName() == cluster.ClusterAuthenticationObj
	}
	authType := func(obj client.Object) (string, bool) {
		switch auth := obj.(type) {
		case *configv1.Authentication:
			return string(auth.Spec.Type), true
		case *unstructured.Unstructured:
			value, found, err := unstructured.NestedString(auth.Object, "spec", "type")
			if err != nil || !found {
				return "", false
			}
			return value, true
		default:
			return "", false
		}
	}
	return predicate.Funcs{
		CreateFunc: func(e event.CreateEvent) bool {
			return isClusterAuthentication(e.Object)
		},
		DeleteFunc: func(e event.DeleteEvent) bool {
			return isClusterAuthentication(e.Object)
		},
		UpdateFunc: func(e event.UpdateEvent) bool {
			if !isClusterAuthentication(e.ObjectNew) {
				return false
			}
			oldType, oldOK := authType(e.ObjectOld)
			newType, newOK := authType(e.ObjectNew)
			// Unknown or unreadable forms fail safe and trigger reconciliation.
			return !oldOK || !newOK || oldType != newType
		},
	}
}

// gatewayDeploymentWatchPredicate also observes proxy availability, which changes in the
// Deployment status without changing its generation, labels, or annotations.
func gatewayDeploymentWatchPredicate() predicate.Predicate {
	return predicate.Or(
		predicates.DefaultPredicate,
		predicate.Funcs{
			UpdateFunc: func(e event.UpdateEvent) bool {
				oldDeployment, oldOK := e.ObjectOld.(*unstructured.Unstructured)
				newDeployment, newOK := e.ObjectNew.(*unstructured.Unstructured)
				if !oldOK || !newOK ||
					(newDeployment.GetName() != KubeAuthProxyName && !strings.HasPrefix(newDeployment.GetName(), KubeAuthProxyName+"-")) ||
					newDeployment.GetNamespace() != GetGatewayNamespace() {
					return false
				}

				for _, field := range []string{"availableReplicas", "observedGeneration"} {
					oldValue, oldFound, oldErr := unstructured.NestedInt64(oldDeployment.Object, "status", field)
					newValue, newFound, newErr := unstructured.NestedInt64(newDeployment.Object, "status", field)
					if oldErr != nil || newErr != nil || oldFound != newFound || oldValue != newValue {
						return true
					}
				}
				return false
			},
		},
	)
}

func gatewayCertManagerPrecondition() precondition.PreCondition {
	return precondition.MonitorCRD(
		gvk.CertManagerCertificateCRDName,
		precondition.WithClusterTypes(cluster.ClusterTypeKubernetes),
		precondition.WithSkipFunc(func(_ context.Context, rr *odhtypes.ReconciliationRequest) (bool, error) {
			gatewayConfig, err := validateGatewayConfig(rr)
			if err != nil {
				return false, err
			}
			return gatewayConfig.Spec.Certificate != nil &&
				gatewayConfig.Spec.Certificate.Type == infrav1.Provided &&
				gatewayConfig.Spec.OIDC == nil, nil
		}),
		precondition.WithStopReconciliation(),
		precondition.WithMessage("cert-manager Certificate CRD is required for XKS certificate issuance"),
	)
}

func (h *ServiceHandler) NewReconciler(ctx context.Context, mgr ctrl.Manager) error {
	gw := reconciler.ReconcilerFor(mgr, &serviceApi.GatewayConfig{})
	// special for ROSA: auth is defined in day0 and OAuth not registered in apiserver
	if ok, err := cluster.IsIntegratedOAuth(ctx, mgr.GetAPIReader()); err == nil && ok {
		gw.OwnsGVK(gvk.OAuthClient)
	}

	gw.OwnsGVK(gvk.GatewayClass).
		OwnsGVK(gvk.KubernetesGateway, reconciler.WithPredicates(resources.GatewayStatusChanged())).
		OwnsGVK(gvk.Secret).
		OwnsGVK(gvk.ConfigMap).
		OwnsGVK(gvk.Service).
		OwnsGVK(gvk.NetworkPolicy).
		OwnsGVK(gvk.Deployment, reconciler.WithPredicates(gatewayDeploymentWatchPredicate())).
		OwnsGVK(gvk.HorizontalPodAutoscaler).
		OwnsGVK(gvk.ServiceAccount).
		OwnsGVK(gvk.HTTPRoute).
		// BackendTLSPolicy requires Gateway API v1.4 CRDs; gate the watch so
		// clusters serving older CRDs do not fail cache sync.
		OwnsGVK(gvk.BackendTLSPolicy, reconciler.Dynamic(reconciler.CrdExists(gvk.BackendTLSPolicy))).
		OwnsGVK(gvk.Route,
			reconciler.WithPredicates(predicate.ResourceVersionChangedPredicate{}),
			reconciler.Dynamic(reconciler.ClusterIsOpenShift())).
		OwnsGVK(gvk.ClusterRoleBinding).
		OwnsGVK(gvk.EnvoyFilter, reconciler.Dynamic(reconciler.CrdExists(gvk.EnvoyFilter))).
		OwnsGVK(gvk.DestinationRule, reconciler.Dynamic(reconciler.CrdExists(gvk.DestinationRule))).
		OwnsGVK(gvk.CertManagerCertificate, reconciler.Dynamic(reconciler.CrdExists(gvk.CertManagerCertificate))).
		// Only the default provider Service is read to detect an unset ingress mode.
		// Additional provider Services do not affect reconciliation or readiness.
		// Backend Services in the allowed namespaces are watched for port-set
		// changes, so a renamed port re-renders its section-pinned BackendTLSPolicy.
		Watches(
			&corev1.Service{},
			reconciler.WithEventHandler(handlers.ToNamed(serviceApi.GatewayConfigName)),
			reconciler.WithPredicates(predicate.Or(
				resources.GatewayProviderService(GetDefaultGatewayName(), GetGatewayNamespace()),
				backendServicePortsChanged(),
			)),
		).
		Watches(
			&operatorv1.IngressController{},
			reconciler.WithEventHandler(handlers.ToNamed(serviceApi.GatewayConfigName)),
			reconciler.WithPredicates(predicate.And(
				predicate.ResourceVersionChangedPredicate{},
				predicate.NewPredicateFuncs(func(obj client.Object) bool {
					return obj.GetNamespace() == cluster.IngressControllerName.Namespace
				}),
			)),
			reconciler.Dynamic(reconciler.ClusterIsOpenShift()),
		).
		Watches(
			&corev1.Namespace{},
			reconciler.WithEventHandler(handlers.ToNamed(serviceApi.GatewayConfigName)),
			reconciler.WithPredicates(resources.CreatedOrUpdatedOrDeletedNamed(GetGatewayNamespace())),
			reconciler.Dynamic(reconciler.ClusterIsOpenShift()),
		).
		Watches(
			&configv1.Ingress{},
			reconciler.WithEventHandler(handlers.ToNamed(serviceApi.GatewayConfigName)),
			reconciler.WithPredicates(resources.CreatedOrUpdatedOrDeletedNamed("cluster")),
			reconciler.Dynamic(reconciler.ClusterIsOpenShift()),
		).
		Watches(
			&extv1.CustomResourceDefinition{},
			reconciler.WithEventHandler(
				handlers.ToNamed(serviceApi.GatewayConfigName)),
			reconciler.WithPredicates(gatewayCRDWatchPredicate()),
		).
		// Watch Gateway certificates, referenced secrets, XKS cert-manager TLS
		// Secrets, and the platform issuer's CA Secret (so a rotated issuer CA
		// refreshes the backend TLS trust bundle without an unrelated reconcile).
		Watches(
			&corev1.Secret{},
			reconciler.WithEventHandler(handlers.ToNamed(serviceApi.GatewayConfigName)),
			reconciler.WithPredicates(predicate.Or(
				resources.GatewayCertificateSecret(func(obj client.Object) bool {
					return isGatewayCertificateOrReferencedSecret(ctx, mgr.GetClient(), obj, GetGatewayNamespace())
				}),
				resources.GatewayCertificateSecret(func(obj client.Object) bool {
					return IsXKSCertManagerSecret(ctx, mgr.GetClient(), obj, GetGatewayNamespace())
				}),
				resources.GatewayCertificateSecret(func(obj client.Object) bool {
					return isPlatformIssuerCASecret(ctx, mgr.GetClient(), obj)
				}),
			)),
		).
		Watches(
			&gwapiv1.HTTPRoute{},
			reconciler.WithEventHandler(handlers.ToNamed(serviceApi.GatewayConfigName)),
			reconciler.WithPredicates(httpRouteReferencesConfiguredGateway(ctx, mgr.GetClient())),
		).
		// Reconcile when the gateway-namespace service CA bundle rotates, so
		// the backend TLS trust bundle is refreshed.
		Watches(
			&corev1.ConfigMap{},
			reconciler.WithEventHandler(handlers.ToNamed(serviceApi.GatewayConfigName)),
			reconciler.WithPredicates(resources.CreatedOrUpdatedOrDeletedNamedInNamespace(ServiceCAConfigMapName, GetGatewayNamespace())),
			reconciler.Dynamic(reconciler.ClusterIsOpenShift()),
		).
		// Reconcile when cluster APIServer TLS profile changes (kube-auth-proxy TLS args).
		WatchesGVK(
			gvk.OpenshiftAPIServer,
			reconciler.Dynamic(reconciler.ClusterIsOpenShift()),
			reconciler.WithEventHandler(handlers.ToNamed(serviceApi.GatewayConfigName)),
			reconciler.WithPredicates(resources.APIServerTLSSecurityProfileChanged()),
		).
		// Reconcile when the cluster authentication type changes, including to or from external auth.
		Watches(
			&configv1.Authentication{},
			reconciler.Dynamic(reconciler.ClusterIsOpenShift()),
			reconciler.WithEventHandler(handlers.ToNamed(serviceApi.GatewayConfigName)),
			reconciler.WithPredicates(gatewayAuthenticationWatchPredicate()),
		).
		WithReconcilerOpts(reconciler.WithPreConditions([]precondition.PreCondition{
			gatewayCertManagerPrecondition(),
		})).
		WithAction(reportDeprecatedNetworkPolicyConfig).
		WithAction(syncAdditionalIngressStatus).
		WithAction(createGatewayInfrastructure).
		WithAction(createKubeAuthProxyInfrastructure).
		WithAction(cleanupKubeAuthProxyResources).
		WithAction(createOCPRoutes).
		WithAction(createBackendTLSPolicies).
		WithAction(template.NewAction(
			// Template data depends on watched resources such as the default
			// IngressController, which can change without a new GatewayConfig generation.
			template.WithCache(false),
			template.WithDataFn(getTemplateData),
		)).
		WithAction(deploy.NewAction(
			deploy.WithCache(),
		)).
		WithAction(syncAdditionalIngressReadiness).
		WithAction(syncGatewayConfigStatus).
		// Preserve failed auth targets while collecting resources for removed ingresses.
		WithAction(gc.NewAction(gc.WithObjectPredicate(gatewayResourceCollectable))).
		WithPostStatusFn(syncAdditionalIngressReadyStatuses).
		WithConditions(reconciler.DependentConditions(ReadyConditionType, serviceApi.AdditionalGatewaysReadyConditionType)...)

	if _, err := gw.Build(ctx); err != nil {
		return fmt.Errorf("could not create the GatewayConfig controller: %w", err)
	}
	return nil
}
