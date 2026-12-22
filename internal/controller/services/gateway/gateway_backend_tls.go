/*
Copyright 2026.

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
	"maps"
	"slices"
	"sort"
	"strings"

	corev1 "k8s.io/api/core/v1"
	k8serr "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	infrav1 "github.com/opendatahub-io/opendatahub-operator/v2/api/infrastructure/v1"
	serviceApi "github.com/opendatahub-io/opendatahub-operator/v2/api/services/v1alpha1"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/actions/dependency/certmanager"
	odhtypes "github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/types"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/metadata/labels"
)

// The service CA bundle is read from the gateway namespace: OpenShift
// publishes it into every namespace, and that one is cached.
const (
	ServiceCAConfigMapName = "openshift-service-ca.crt"
	ServiceCAConfigMapKey  = "service-ca.crt"
)

// The bundle ConfigMap key follows the BackendTLSPolicy documentation; istiod
// accepts both "cacert" and "ca.crt" (verified live on Istio 1.30.5).
const (
	BackendTLSCABundleConfigMapName = "data-science-tls-ca-bundle"
	BackendTLSCABundleConfigMapKey  = "ca.crt"
)

type backendTLSTarget struct {
	Namespace string
	Name      string
	Ports     []int32
}

// backendTLSArtifactsKey carries the artifacts this reconcile wants, so the
// collector can delete those whose route is gone (route deletion never bumps
// the GatewayConfig generation).
const backendTLSArtifactsKey = "gateway.backendTLSArtifacts"

type backendTLSArtifacts struct {
	// Preserve keeps deployed artifacts when no bundle could be assembled,
	// overriding the generation-based default collector.
	Preserve bool
	Policies map[types.NamespacedName]struct{}
	Bundles  map[types.NamespacedName]struct{}
}

// False when none was recorded, so the collector keeps its default rules.
func backendTLSDesiredArtifacts(rr *odhtypes.ReconciliationRequest) (backendTLSArtifacts, bool) {
	if rr.Extensions == nil {
		return backendTLSArtifacts{}, false
	}
	artifacts, ok := rr.Extensions[backendTLSArtifactsKey].(backendTLSArtifacts)

	return artifacts, ok
}

// No objects records an empty set: everything existing becomes collectable.
func recordBackendTLSArtifacts(rr *odhtypes.ReconciliationRequest, objects ...client.Object) {
	artifacts := backendTLSArtifacts{
		Policies: map[types.NamespacedName]struct{}{},
		Bundles:  map[types.NamespacedName]struct{}{},
	}
	for _, obj := range objects {
		key := types.NamespacedName{Namespace: obj.GetNamespace(), Name: obj.GetName()}
		switch obj.(type) {
		case *gwapiv1.BackendTLSPolicy:
			artifacts.Policies[key] = struct{}{}
		case *corev1.ConfigMap:
			artifacts.Bundles[key] = struct{}{}
		}
	}

	if rr.Extensions == nil {
		rr.Extensions = map[string]any{}
	}
	rr.Extensions[backendTLSArtifactsKey] = artifacts
}

// The second result is false for other objects, so callers keep their rules.
func backendTLSArtifactCollectable(
	rr *odhtypes.ReconciliationRequest,
	resource unstructured.Unstructured,
) (bool, bool) {
	artifacts, ok := backendTLSDesiredArtifacts(rr)
	if !ok {
		return false, false
	}

	key := types.NamespacedName{Namespace: resource.GetNamespace(), Name: resource.GetName()}
	switch resource.GroupVersionKind().GroupKind() {
	case gvk.BackendTLSPolicy.GroupKind():
		_, desired := artifacts.Policies[key]

		return !artifacts.Preserve && !desired, true
	case gvk.ConfigMap.GroupKind():
		// Only the trust bundle ConfigMap belongs to this action.
		if resource.GetName() != BackendTLSCABundleConfigMapName {
			return false, false
		}
		_, desired := artifacts.Bundles[key]

		return !artifacts.Preserve && !desired, true
	default:
		return false, false
	}
}

// createBackendTLSPolicies renders a policy per operator-owned TLS backend;
// istiod compiles each into a per-host DestinationRule overriding the
// wildcard insecureSkipVerify rule.
func createBackendTLSPolicies(ctx context.Context, rr *odhtypes.ReconciliationRequest) error {
	// Older Gateway API CRDs do not serve v1; rendering would fail deployment.
	served, err := backendTLSPolicyCRDServed(ctx, rr.Client)
	if err != nil {
		return fmt.Errorf("failed to check BackendTLSPolicy CRD presence: %w", err)
	}
	if !served {
		logf.FromContext(ctx).V(1).Info("BackendTLSPolicy CRD is not served; skipping backend TLS policy rendering")
		return nil
	}

	gatewayConfig, err := validateGatewayConfig(rr)
	if err != nil {
		return err
	}

	gatewayNames := []string{GetDefaultGatewayName()}
	for _, ingress := range gatewayConfig.Spec.AdditionalIngresses {
		gatewayNames = append(gatewayNames, ingress.Name)
	}

	backends, err := enumerateBackendTLSTargets(ctx, rr.Client, gatewayNames)
	if err != nil {
		return err
	}
	if len(backends) == 0 {
		// No operator-owned route points at a backend any more.
		recordBackendTLSArtifacts(rr)

		return nil
	}

	serviceCA, err := fetchServiceCA(ctx, rr.Client)
	if err != nil {
		return err
	}
	issuerCA, err := fetchPlatformIssuerCA(ctx, rr.Client, gatewayConfig.Spec.Certificate)
	if err != nil {
		return err
	}
	bundle := mergePEM(serviceCA, issuerCA)
	if bundle == "" {
		logf.FromContext(ctx).V(1).Info(
			"no trust bundle available for backend TLS verification; skipping BackendTLSPolicy rendering",
			"backends", len(backends))
		// Preserve what is deployed: falling back to the generation-based
		// collector would delete artifacts on a generation change and drop
		// verified backends to the wildcard skip-verify rule.
		recordBackendTLSArtifacts(rr)
		artifacts, _ := backendTLSDesiredArtifacts(rr)
		artifacts.Preserve = true
		rr.Extensions[backendTLSArtifactsKey] = artifacts
		return nil
	}

	var resources []client.Object
	bundles := make(map[string]*corev1.ConfigMap)
	for _, backend := range backends {
		bundleConfigMap, ok := bundles[backend.Namespace]
		if !ok {
			bundleConfigMap = buildBackendTLSCABundleConfigMap(backend.Namespace, bundle)
			bundles[backend.Namespace] = bundleConfigMap
			resources = append(resources, bundleConfigMap)
		}

		policies, err := buildBackendTLSPolicies(ctx, rr.Client, backend, bundleConfigMap.Name)
		if err != nil {
			return fmt.Errorf("failed to build BackendTLSPolicy for %s/%s: %w", backend.Namespace, backend.Name, err)
		}
		resources = append(resources, policies...)
	}

	if err := rr.AddResources(resources...); err != nil {
		return fmt.Errorf("failed to add backend TLS resources: %w", err)
	}

	recordBackendTLSArtifacts(rr, resources...)

	return nil
}

// Delegates to cluster.HasCRD — the same check the watch uses.
func backendTLSPolicyCRDServed(ctx context.Context, cli client.Client) (bool, error) {
	return cluster.HasCRD(ctx, cli, gvk.BackendTLSPolicy)
}

// Missing on OpenShift is an error (the platform always publishes it);
// non-OpenShift clusters have no service CA.
func fetchServiceCA(ctx context.Context, cli client.Client) (string, error) {
	if cluster.GetClusterInfo().Type != cluster.ClusterTypeOpenShift {
		return "", nil
	}

	cm := &corev1.ConfigMap{}
	if err := cli.Get(ctx, types.NamespacedName{
		Name:      ServiceCAConfigMapName,
		Namespace: GetGatewayNamespace(),
	}, cm); err != nil {
		return "", fmt.Errorf("failed to read OpenShift service CA ConfigMap %s/%s: %w",
			GetGatewayNamespace(), ServiceCAConfigMapName, err)
	}

	return cm.Data[ServiceCAConfigMapKey], nil
}

// resolvePlatformIssuerCASecretRef resolves the name and namespace of the CA
// Secret backing certSpec's platform issuer, without reading the Secret
// itself. Shared by fetchPlatformIssuerCA (render path) and the Secret watch
// predicate (isPlatformIssuerCASecret), so the two cannot resolve different
// secrets.
func resolvePlatformIssuerCASecretRef(ctx context.Context, cli client.Client, certSpec *infrav1.CertificateSpec) (string, string, error) {
	issuerName, issuerKind := resolveIssuerRef(certSpec)

	issuer := &unstructured.Unstructured{}
	secretNamespace := GetGatewayNamespace()
	switch issuerKind {
	case gvk.CertManagerIssuer.Kind:
		issuer.SetGroupVersionKind(gvk.CertManagerIssuer)
		issuer.SetNamespace(secretNamespace)
	case gvk.CertManagerClusterIssuer.Kind:
		issuer.SetGroupVersionKind(gvk.CertManagerClusterIssuer)
		secretNamespace = certmanager.DefaultBootstrapConfig().CertManagerNamespace
	default:
		// A typo must fail the reconcile, not silently resolve the wrong issuer.
		return "", "", fmt.Errorf("unsupported platform issuer kind %q", issuerKind)
	}
	issuer.SetName(issuerName)

	if err := cli.Get(ctx, types.NamespacedName{
		Name:      issuer.GetName(),
		Namespace: issuer.GetNamespace(),
	}, issuer); err != nil {
		if k8serr.IsNotFound(err) || meta.IsNoMatchError(err) {
			return "", "", nil
		}
		return "", "", fmt.Errorf("failed to read %s %s: %w", issuerKind, issuerName, err)
	}

	secretName, found, err := unstructured.NestedString(issuer.Object, "spec", "ca", "secretName")
	if err != nil {
		return "", "", fmt.Errorf("failed to read CA secret reference from %s %s: %w", issuerKind, issuerName, err)
	}
	if !found || secretName == "" {
		return "", "", nil
	}

	return secretName, secretNamespace, nil
}

// Absent PKI returns "" without error; an unreadable existing Secret errors
// (no silent reduced bundle).
func fetchPlatformIssuerCA(ctx context.Context, cli client.Client, certSpec *infrav1.CertificateSpec) (string, error) {
	secretName, secretNamespace, err := resolvePlatformIssuerCASecretRef(ctx, cli, certSpec)
	if err != nil {
		return "", err
	}
	if secretName == "" {
		return "", nil
	}

	secret := &corev1.Secret{}
	if err := cli.Get(ctx, types.NamespacedName{
		Name:      secretName,
		Namespace: secretNamespace,
	}, secret); err != nil {
		if k8serr.IsNotFound(err) {
			return "", nil
		}
		// NotFound is a legitimate skip; other errors requeue rather than shrink the bundle.
		return "", fmt.Errorf("failed to read the platform issuer CA Secret %s/%s: %w",
			secretNamespace, secretName, err)
	}

	if ca := secret.Data["ca.crt"]; len(ca) > 0 {
		return string(ca), nil
	}
	if cert := secret.Data["tls.crt"]; len(cert) > 0 {
		return string(cert), nil
	}

	return "", nil
}

// isPlatformIssuerCASecret reports whether obj is the CA Secret currently
// resolved for the GatewayConfig singleton's configured platform issuer.
// Used as a watch predicate so that creating, updating, or rotating that
// Secret triggers a reconcile instead of waiting for an unrelated event.
func isPlatformIssuerCASecret(ctx context.Context, cli client.Client, obj client.Object) bool {
	gatewayConfig := &serviceApi.GatewayConfig{}
	if err := cli.Get(ctx, types.NamespacedName{Name: serviceApi.GatewayConfigName}, gatewayConfig); err != nil {
		return false
	}

	secretName, secretNamespace, err := resolvePlatformIssuerCASecretRef(ctx, cli, gatewayConfig.Spec.Certificate)
	if err != nil || secretName == "" {
		return false
	}

	return obj.GetName() == secretName && obj.GetNamespace() == secretNamespace
}

// BackendTLSNamespaces returns the namespaces backend TLS verification
// reads HTTPRoutes from: the gateway and applications namespaces, matching
// the listener's allowedRoutes. The HTTPRoute informer scope in cmd/main.go
// derives from the same set.
func BackendTLSNamespaces() []string {
	return []string{GetGatewayNamespace(), cluster.GetApplicationNamespace()}
}

func backendTLSAllowedNamespaces() map[string]bool {
	allowed := make(map[string]bool, len(BackendTLSNamespaces()))
	for _, namespace := range BackendTLSNamespaces() {
		allowed[namespace] = true
	}
	return allowed
}

// backendServicePortsChanged matches Service events in the namespaces backend
// TLS verification reads, whenever the port set a rendered policy could pin
// changes: creation and deletion of a Service in scope, and updates that add,
// remove, or rename TCP ports. Other Service edits do not affect any rendered
// BackendTLSPolicy and must not reconcile.
func backendServicePortsChanged() predicate.Predicate {
	// The allowed namespaces are fixed once the cluster is initialized; the
	// Service informer is cluster-wide, so this runs on every Service event.
	allowedNamespaces := backendTLSAllowedNamespaces()

	inScope := func(obj client.Object) bool {
		return obj != nil && allowedNamespaces[obj.GetNamespace()]
	}

	// buildBackendTLSPolicies pins sectionName to the name of each TCP port,
	// keyed by port number — but switches to a whole-Service policy when the
	// Service has at most one port of ANY protocol. Both facts must be
	// compared: the TCP map, and the all-protocol one-port boundary.
	servicePorts := func(obj client.Object) ([]string, int, bool) {
		svc, ok := obj.(*corev1.Service)
		if !ok {
			unstr, isUnstructured := obj.(*unstructured.Unstructured)
			if !isUnstructured {
				return nil, 0, false
			}
			svc = &corev1.Service{}
			if err := runtime.DefaultUnstructuredConverter.FromUnstructured(unstr.Object, svc); err != nil {
				return nil, 0, false
			}
		}

		ports := make([]string, 0, len(svc.Spec.Ports))
		for _, port := range svc.Spec.Ports {
			if port.Protocol == "" || port.Protocol == corev1.ProtocolTCP {
				ports = append(ports, fmt.Sprintf("%d:%s", port.Port, port.Name))
			}
		}
		return ports, len(svc.Spec.Ports), true
	}

	portsEqual := func(oldObj, newObj client.Object) bool {
		oldPorts, oldTotal, oldOK := servicePorts(oldObj)
		newPorts, newTotal, newOK := servicePorts(newObj)
		if !oldOK || !newOK {
			// Unreadable forms fail open: an extra reconcile is harmless, a
			// missed port rename leaves a stale sectionName.
			return false
		}
		slices.Sort(oldPorts)
		slices.Sort(newPorts)

		return slices.Equal(oldPorts, newPorts) &&
			(oldTotal <= 1) == (newTotal <= 1)
	}

	return predicate.Funcs{
		CreateFunc: func(e event.CreateEvent) bool {
			return inScope(e.Object)
		},
		UpdateFunc: func(e event.UpdateEvent) bool {
			return inScope(e.ObjectNew) && !portsEqual(e.ObjectOld, e.ObjectNew)
		},
		DeleteFunc: func(e event.DeleteEvent) bool {
			return inScope(e.Object)
		},
		GenericFunc: func(e event.GenericEvent) bool {
			return inScope(e.Object)
		},
	}
}

// Operator-owned means the part-of label plus allowed namespaces; foreign
// routes are excluded.
func enumerateBackendTLSTargets(ctx context.Context, cli client.Client, gatewayNames []string) ([]backendTLSTarget, error) {
	if len(gatewayNames) == 0 {
		return nil, nil
	}

	gatewaySet := make(map[string]bool, len(gatewayNames))
	for _, name := range gatewayNames {
		gatewaySet[name] = true
	}

	allowedNamespaces := backendTLSAllowedNamespaces()

	routeList := &gwapiv1.HTTPRouteList{}
	gatewayNamespace := GetGatewayNamespace()
	for _, namespace := range slices.Sorted(maps.Keys(allowedNamespaces)) {
		namespacedList := &gwapiv1.HTTPRouteList{}
		if err := cli.List(ctx, namespacedList, client.InNamespace(namespace)); err != nil {
			return nil, fmt.Errorf("failed to list HTTPRoutes in namespace %s: %w", namespace, err)
		}
		routeList.Items = append(routeList.Items, namespacedList.Items...)
	}

	type backendKey struct {
		namespace string
		name      string
	}
	backends := make(map[backendKey]*backendTLSTarget)

	for _, route := range routeList.Items {
		// Any non-empty part-of value opts a route into verification;
		// component routes carry component-specific values.
		if route.Labels[labels.PlatformPartOf] == "" || !allowedNamespaces[route.Namespace] {
			continue
		}

		attached := false
		for _, ref := range route.Spec.ParentRefs {
			if ref.Group != nil && string(*ref.Group) != gvk.KubernetesGateway.Group {
				continue
			}
			if ref.Kind != nil && string(*ref.Kind) != gvk.KubernetesGateway.Kind {
				continue
			}
			// An unset parentRef namespace resolves to the route's own
			// namespace, where no gateway exists — set it explicitly.
			refNamespace := route.Namespace
			if ref.Namespace != nil {
				refNamespace = string(*ref.Namespace)
			}
			if gatewaySet[string(ref.Name)] && refNamespace == gatewayNamespace {
				attached = true
				break
			}
		}
		if !attached {
			continue
		}

		for _, rule := range route.Spec.Rules {
			for _, backendRef := range rule.BackendRefs {
				ref := backendRef.BackendObjectReference

				if ref.Kind != nil && string(*ref.Kind) != gvk.Service.Kind {
					continue
				}
				if ref.Group != nil && string(*ref.Group) != gvk.Service.Group {
					continue
				}

				namespace := route.Namespace
				if ref.Namespace != nil {
					namespace = string(*ref.Namespace)
				}
				if !allowedNamespaces[namespace] {
					continue
				}

				key := backendKey{namespace: namespace, name: string(ref.Name)}
				backend, ok := backends[key]
				if !ok {
					backend = &backendTLSTarget{Namespace: namespace, Name: string(ref.Name)}
					backends[key] = backend
				}

				if ref.Port != nil {
					port := *ref.Port
					if !slices.Contains(backend.Ports, port) {
						backend.Ports = append(backend.Ports, port)
					}
				}
			}
		}
	}

	result := make([]backendTLSTarget, 0, len(backends))
	for _, backend := range backends {
		slices.Sort(backend.Ports)
		result = append(result, *backend)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Namespace != result[j].Namespace {
			return result[i].Namespace < result[j].Namespace
		}
		return result[i].Name < result[j].Name
	})

	return result, nil
}

// One per namespace: BackendTLSPolicy requires the ConfigMap in the policy's
// own namespace.
func buildBackendTLSCABundleConfigMap(namespace, bundle string) *corev1.ConfigMap {
	configMap := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      BackendTLSCABundleConfigMapName,
			Namespace: namespace,
			Labels: map[string]string{
				labels.PlatformPartOf: PartOfGatewayConfig,
			},
		},
		Data: map[string]string{
			BackendTLSCABundleConfigMapKey: bundle,
		},
	}
	return configMap
}

// The validation hostname doubles as SNI and expected SAN (authority-derived
// SANs never match service-DNS certs).
func buildBackendTLSPolicies(
	ctx context.Context,
	cli client.Client,
	backend backendTLSTarget,
	bundleConfigMapName string,
) ([]client.Object, error) {
	service := &corev1.Service{}
	serviceLookupFailed := false
	if err := cli.Get(ctx, types.NamespacedName{
		Namespace: backend.Namespace,
		Name:      backend.Name,
	}, service); err != nil {
		if !k8serr.IsNotFound(err) {
			return nil, fmt.Errorf("failed to read backend Service %s/%s: %w", backend.Namespace, backend.Name, err)
		}
		serviceLookupFailed = true
	}

	if serviceLookupFailed || len(service.Spec.Ports) <= 1 {
		return []client.Object{buildBackendTLSPolicy(backend, "", bundleConfigMapName)}, nil
	}

	portNames := make(map[int32]string, len(service.Spec.Ports))
	for _, port := range service.Spec.Ports {
		if port.Protocol == "" || port.Protocol == corev1.ProtocolTCP {
			portNames[port.Port] = port.Name
		}
	}

	var policies []client.Object
	for _, referencedPort := range backend.Ports {
		portName, ok := portNames[referencedPort]
		if !ok {
			// The backend keeps the wildcard rule until the Service exposes
			// the port again.
			logf.FromContext(ctx).V(1).Info("route references a port the Service does not expose; keeping the wildcard rule",
				"service", backend.Name, "namespace", backend.Namespace, "port", referencedPort)
			continue
		}
		policies = append(policies, buildBackendTLSPolicy(backend, portName, bundleConfigMapName))
	}

	return policies, nil
}

func buildBackendTLSPolicy(backend backendTLSTarget, sectionName, bundleConfigMapName string) *gwapiv1.BackendTLSPolicy {
	name := backend.Name
	var targetSectionName *gwapiv1.SectionName
	if sectionName != "" {
		// Service names cannot contain dots, so per-port names never collide.
		name = backend.Name + "." + sectionName
		targetSectionName = (*gwapiv1.SectionName)(&sectionName)
	}

	policy := &gwapiv1.BackendTLSPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: backend.Namespace,
			Labels: map[string]string{
				labels.PlatformPartOf: PartOfGatewayConfig,
			},
		},
		Spec: gwapiv1.BackendTLSPolicySpec{
			TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{{
				LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
					Group: gwapiv1.Group(gvk.Service.Group),
					Kind:  gwapiv1.Kind(gvk.Service.Kind),
					Name:  gwapiv1.ObjectName(backend.Name),
				},
				SectionName: targetSectionName,
			}},
			Validation: gwapiv1.BackendTLSPolicyValidation{
				Hostname: gwapiv1.PreciseHostname(fmt.Sprintf("%s.%s.svc.cluster.local", backend.Name, backend.Namespace)),
				CACertificateRefs: []gwapiv1.LocalObjectReference{{
					Group: gwapiv1.Group(gvk.Service.Group),
					Kind:  gwapiv1.Kind(gvk.ConfigMap.Kind),
					Name:  gwapiv1.ObjectName(bundleConfigMapName),
				}},
			},
		},
	}
	return policy
}

const (
	pemBeginBlock = "-----BEGIN CERTIFICATE-----"
	pemEndBlock   = "-----END CERTIFICATE-----"
)

// Drops duplicate blocks; bundles without complete blocks are ignored.
func mergePEM(bundles ...string) string {
	seen := make(map[string]bool)
	var merged []string

	for _, bundle := range bundles {
		for _, block := range splitPEMBlocks(bundle) {
			if seen[block] {
				continue
			}
			seen[block] = true
			merged = append(merged, block)
		}
	}

	return strings.Join(merged, "")
}

func splitPEMBlocks(bundle string) []string {
	var blocks []string
	current := make([]string, 0, 2)
	inBlock := false

	for line := range strings.SplitSeq(bundle, "\n") {
		switch {
		case strings.HasPrefix(line, pemBeginBlock):
			current = append(current[:0], line)
			inBlock = true
		case inBlock:
			current = append(current, line)
			if strings.HasPrefix(line, pemEndBlock) {
				blocks = append(blocks, strings.Join(current, "\n")+"\n")
				current = nil
				inBlock = false
			}
		}
	}

	return blocks
}
