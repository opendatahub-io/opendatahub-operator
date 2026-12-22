package resources

import (
	"context"
	"fmt"
	"reflect"
	"slices"

	fwres "github.com/opendatahub-io/odh-platform-utilities/framework/controller/predicates/resources"
	configv1 "github.com/openshift/api/config/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	dscApi "github.com/opendatahub-io/opendatahub-operator/v2/api/datasciencecluster/v3"
	serviceApi "github.com/opendatahub-io/opendatahub-operator/v2/api/services/v1alpha1"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/metadata/annotations"
	metadatalabels "github.com/opendatahub-io/opendatahub-operator/v2/pkg/metadata/labels"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/resources"
)

type DeploymentPredicate = fwres.DeploymentPredicate

var (
	NewDeploymentPredicate                    = fwres.NewDeploymentPredicate
	Deleted                                   = fwres.Deleted
	CMContentChangedPredicate                 = fwres.CMContentChangedPredicate
	SecretContentChangedPredicate             = fwres.SecretContentChangedPredicate
	AnnotationChanged                         = fwres.AnnotationChanged
	CreatedOrUpdatedName                      = fwres.CreatedOrUpdatedName
	CreatedOrUpdatedOrDeletedNamed            = fwres.CreatedOrUpdatedOrDeletedNamed
	CreatedOrUpdatedOrDeletedNamedInNamespace = fwres.CreatedOrUpdatedOrDeletedNamedInNamespace
	CreatedOrUpdatedOrDeletedNamePrefixed     = fwres.CreatedOrUpdatedOrDeletedNamePrefixed
	CreatedOrUpdatedOrDeletedNameSuffixed     = fwres.CreatedOrUpdatedOrDeletedNameSuffixed
	GatewayCertificateSecret                  = fwres.GatewayCertificateSecret
	CreatedOrUpdatedOrDeletedLabeled          = fwres.CreatedOrUpdatedOrDeletedLabeled
)

func hasGVK(u *unstructured.Unstructured, expected schema.GroupVersionKind) bool {
	objGVK := u.GetObjectKind().GroupVersionKind()
	return objGVK == expected
}

// GatewayStatusChanged returns a predicate that watches for Gateway status changes.
func GatewayStatusChanged() predicate.Predicate {
	return fwres.StatusChanged()
}

// HTTPRouteReferencesConfiguredGateway matches HTTPRoutes whose parentRef
// targets any Gateway the GatewayConfig singleton currently configures — the
// default Gateway plus every additional ingress. The GatewayConfig is read
// at event time so additional ingresses added or removed after operator
// startup are covered without restart. Update events match the old object
// too, so detaching a route from a configured gateway still triggers the
// reconcile that garbage-collects its backend TLS policy.
func HTTPRouteReferencesConfiguredGateway(ctx context.Context, cli client.Client, defaultGatewayName, gatewayNamespace string) predicate.Predicate {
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

		configuredGateways := map[string]bool{defaultGatewayName: true}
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
			if configuredGateways[string(ref.Name)] && refNamespace == gatewayNamespace {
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

// FIXME: is this function correct? By default CreateFunc and UpdateFunc are true.
var DSCDeletionPredicate = predicate.Funcs{
	DeleteFunc: func(e event.DeleteEvent) bool {
		return true
	},
}

func getDSC(obj client.Object) (*dscApi.DataScienceCluster, bool) {
	if dsc, ok := obj.(*dscApi.DataScienceCluster); ok {
		return dsc, true
	}

	u, err := resources.ToUnstructured(obj)
	if err != nil {
		return nil, false
	}
	dsc := &dscApi.DataScienceCluster{}
	err = runtime.DefaultUnstructuredConverter.FromUnstructured(u.Object, dsc)
	if err != nil {
		return nil, false
	}
	return dsc, true
}

var DSCComponentUpdatePredicate = predicate.Funcs{
	UpdateFunc: func(e event.UpdateEvent) bool {
		oldDSC, ok := getDSC(e.ObjectOld)
		if !ok {
			return false
		}
		newDSC, ok := getDSC(e.ObjectNew)
		if !ok {
			return false
		}
		if !reflect.DeepEqual(oldDSC.Spec.Components, newDSC.Spec.Components) {
			return true
		}

		oldConditions := oldDSC.Status.Conditions
		newConditions := newDSC.Status.Conditions
		if len(oldConditions) != len(newConditions) {
			return true
		}

		for _, nc := range newConditions {
			for _, oc := range oldConditions {
				if nc.Type == oc.Type {
					if !reflect.DeepEqual(nc.Status, oc.Status) {
						return true
					}
				}
			}
		}
		return false
	},
}

// GatewayProviderService filters Services created for the specified Gateway.
func GatewayProviderService(gatewayName, gatewayNamespace string) predicate.Predicate {
	isGatewayProviderService := func(obj client.Object) bool {
		return obj != nil && obj.GetNamespace() == gatewayNamespace &&
			obj.GetLabels()[metadatalabels.GatewayAPI.GatewayName] == gatewayName
	}

	return predicate.Funcs{
		CreateFunc: func(e event.CreateEvent) bool {
			return isGatewayProviderService(e.Object)
		},
		UpdateFunc: func(e event.UpdateEvent) bool {
			return isGatewayProviderService(e.ObjectOld) || isGatewayProviderService(e.ObjectNew)
		},
		DeleteFunc: func(e event.DeleteEvent) bool {
			return isGatewayProviderService(e.Object)
		},
		GenericFunc: func(e event.GenericEvent) bool {
			return isGatewayProviderService(e.Object)
		},
	}
}

func toGatewayConfig(obj client.Object) (*serviceApi.GatewayConfig, error) {
	if gc, ok := obj.(*serviceApi.GatewayConfig); ok {
		return gc, nil
	}

	if unstr, ok := obj.(*unstructured.Unstructured); ok {
		var gc serviceApi.GatewayConfig
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(unstr.Object, &gc); err != nil {
			return nil, fmt.Errorf("failed to convert unstructured to GatewayConfig: %w", err)
		}
		return &gc, nil
	}

	return nil, fmt.Errorf("object is neither typed GatewayConfig nor unstructured: %T", obj)
}

// GatewayConfigModuleInputsChanged triggers projection when the gateway
// domain or published additional ingress assignments change.
func GatewayConfigModuleInputsChanged() predicate.Predicate {
	return predicate.Funcs{
		CreateFunc: func(e event.CreateEvent) bool {
			return true
		},
		DeleteFunc: func(e event.DeleteEvent) bool {
			return true
		},
		UpdateFunc: func(e event.UpdateEvent) bool {
			oldGC, err := toGatewayConfig(e.ObjectOld)
			if err != nil {
				return false
			}

			newGC, err := toGatewayConfig(e.ObjectNew)
			if err != nil {
				return false
			}

			return oldGC.Status.Domain != newGC.Status.Domain ||
				oldGC.Spec.IngressMode != newGC.Spec.IngressMode ||
				oldGC.Spec.Subdomain != newGC.Spec.Subdomain ||
				oldGC.GetAnnotations()[annotations.DashboardRedirects] !=
					newGC.GetAnnotations()[annotations.DashboardRedirects] ||
				!slices.EqualFunc(oldGC.Status.AdditionalIngresses, newGC.Status.AdditionalIngresses,
					func(a, b serviceApi.AdditionalIngressStatus) bool {
						return a.Name == b.Name && a.Hostname == b.Hostname && a.GatewayRef == b.GatewayRef
					})
		},
		GenericFunc: func(e event.GenericEvent) bool {
			return false
		},
	}
}

// APIServerTLSSecurityProfileChanged returns a predicate that triggers reconciliation when the
// cluster APIServer TLS profile or adherence policy changes.
func APIServerTLSSecurityProfileChanged() predicate.Predicate {
	return predicate.Funcs{
		CreateFunc: func(e event.CreateEvent) bool {
			return isClusterAPIServer(e.Object)
		},
		DeleteFunc: func(e event.DeleteEvent) bool {
			return isClusterAPIServer(e.Object)
		},
		UpdateFunc: func(e event.UpdateEvent) bool {
			if !isClusterAPIServer(e.ObjectNew) {
				return false
			}
			oldAPI, oldErr := toAPIServer(e.ObjectOld)
			newAPI, newErr := toAPIServer(e.ObjectNew)
			if oldErr != nil || newErr != nil {
				// Reconcile when either object cannot be converted so TLS args stay in sync.
				return true
			}
			return !reflect.DeepEqual(oldAPI.Spec.TLSSecurityProfile, newAPI.Spec.TLSSecurityProfile) ||
				oldAPI.Spec.TLSAdherence != newAPI.Spec.TLSAdherence
		},
		GenericFunc: func(e event.GenericEvent) bool {
			return false
		},
	}
}

func isClusterAPIServer(obj client.Object) bool {
	if obj == nil {
		return false
	}
	return obj.GetName() == cluster.ClusterAPIServerObj
}

func toAPIServer(obj client.Object) (*configv1.APIServer, error) {
	if apiServer, ok := obj.(*configv1.APIServer); ok {
		return apiServer, nil
	}
	if unstr, ok := obj.(*unstructured.Unstructured); ok {
		if !hasGVK(unstr, gvk.OpenshiftAPIServer) {
			return nil, fmt.Errorf("unexpected GVK: %v", unstr.GetObjectKind().GroupVersionKind())
		}
		var apiServer configv1.APIServer
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(unstr.Object, &apiServer); err != nil {
			return nil, fmt.Errorf("failed to convert unstructured to APIServer: %w", err)
		}
		return &apiServer, nil
	}
	return nil, fmt.Errorf("object is neither typed APIServer nor unstructured: %T", obj)
}
