package fakeclient

import (
	"fmt"

	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	clientFake "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/resources"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/scheme"
)

// GVKMapping associates a GVK with a REST scope for registration in the fake
// client's REST mapper. Use this for types that have no Go struct in the scheme
// (e.g. kueue resources used as unstructured).
type GVKMapping struct {
	GVK   schema.GroupVersionKind
	Scope meta.RESTScope
}

type clientOptions struct {
	scheme      *runtime.Scheme
	interceptor interceptor.Funcs
	objects     []client.Object
	status      []client.Object
	gvkMappings []GVKMapping
}
type ClientOpts func(*clientOptions)

func WithInterceptorFuncs(value interceptor.Funcs) ClientOpts {
	return func(o *clientOptions) {
		o.interceptor = value
	}
}

func WithObjects(values ...client.Object) ClientOpts {
	return func(o *clientOptions) {
		o.objects = append(o.objects, values...)
	}
}

// WithStatusSubresources configures objects that support status subresource updates.
func WithStatusSubresources(values ...client.Object) ClientOpts {
	return func(o *clientOptions) {
		o.status = append(o.status, values...)
	}
}

func WithScheme(value *runtime.Scheme) ClientOpts {
	return func(o *clientOptions) {
		o.scheme = value
	}
}

func WithGVKs(mappings ...GVKMapping) ClientOpts {
	return func(o *clientOptions) {
		o.gvkMappings = append(o.gvkMappings, mappings...)
	}
}

func New(opts ...ClientOpts) (client.Client, error) {
	co := clientOptions{}
	for _, o := range opts {
		o(&co)
	}

	s := co.scheme
	if s == nil {
		newScheme, err := scheme.New()
		if err != nil {
			return nil, fmt.Errorf("unable to create default scheme: %w", err)
		}

		s = newScheme
	}

	for _, o := range co.objects {
		if err := resources.EnsureGroupVersionKind(s, o); err != nil {
			return nil, err
		}
	}

	fakeMapper := NewRESTMapper(s, co.gvkMappings)

	b := clientFake.NewClientBuilder()
	b = b.WithScheme(s)
	b = b.WithRESTMapper(fakeMapper)
	b = b.WithObjects(co.objects...)
	b = b.WithStatusSubresource(co.status...)
	b = b.WithInterceptorFuncs(co.interceptor)

	return b.Build(), nil
}

// NewRESTMapper builds a scheme-derived REST mapper for fake clients, so
// RESTMapper-based helpers (cluster.HasCRD, cluster.IsAPIAvailable) behave
// against fakes like they do against a real cluster's discovery surface: a
// kind absent from the scheme does not resolve, exactly like a version the
// cluster does not serve. Every scheme-known type is registered (cluster-scoped
// kinds at root scope), plus any explicit GVK mappings for kinds that have no
// Go struct in the scheme.
func NewRESTMapper(s *runtime.Scheme, gvkMappings []GVKMapping) meta.RESTMapper {
	mapper := meta.NewDefaultRESTMapper(s.PreferredVersionAllGroups())
	for kt := range s.AllKnownTypes() {
		switch kt {
		// k8s
		case gvk.CustomResourceDefinition:
			mapper.Add(kt, meta.RESTScopeRoot)
		case gvk.ClusterRole:
			mapper.Add(kt, meta.RESTScopeRoot)
		// Gateway API (cluster-scoped)
		case gvk.GatewayClass:
			mapper.Add(kt, meta.RESTScopeRoot)
		// ODH
		case gvk.DataScienceCluster:
			mapper.Add(kt, meta.RESTScopeRoot)
		case gvk.DSCInitialization:
			mapper.Add(kt, meta.RESTScopeRoot)
		case gvk.DataScienceClusterV2:
			mapper.Add(kt, meta.RESTScopeRoot)
		case gvk.DSCInitializationV1:
			mapper.Add(kt, meta.RESTScopeRoot)
		case gvk.Auth:
			mapper.Add(kt, meta.RESTScopeRoot)
		case gvk.GatewayConfig:
			mapper.Add(kt, meta.RESTScopeRoot)
		default:
			mapper.Add(kt, meta.RESTScopeNamespace)
		}
	}

	for _, m := range gvkMappings {
		mapper.Add(m.GVK, m.Scope)
	}

	return mapper
}
