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
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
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
// publishes it into every namespace, and the gateway namespace is the one
// the operator caches.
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

// backendTLSTarget identifies a Service the gateways forward to over TLS;
// it becomes the target of a BackendTLSPolicy. Ports scope the per-port policies.
type backendTLSTarget struct {
	Namespace string
	Name      string
	Ports     []int32
}

// backendTLSArtifactsKey carries the backend TLS artifacts this reconcile wants
// to exist, so the garbage collector can delete artifacts whose route is gone
// (route deletion never bumps the GatewayConfig generation).
const backendTLSArtifactsKey = "gateway.backendTLSArtifacts"

// backendTLSArtifacts is the desired artifact set of one reconcile, split by
// kind: policies are named per Service, bundles are one per namespace.
type backendTLSArtifacts struct {
	Policies map[types.NamespacedName]struct{}
	Bundles  map[types.NamespacedName]struct{}
}

// backendTLSDesiredArtifacts returns the artifact set recorded earlier in this
// reconcile. The second result is false when none was recorded (action skipped
// or empty bundle), making the collector fall back to its default rules.
func backendTLSDesiredArtifacts(rr *odhtypes.ReconciliationRequest) (backendTLSArtifacts, bool) {
	if rr.Extensions == nil {
		return backendTLSArtifacts{}, false
	}
	artifacts, ok := rr.Extensions[backendTLSArtifactsKey].(backendTLSArtifacts)

	return artifacts, ok
}

// recordBackendTLSArtifacts stores the artifacts this reconcile wants to exist,
// replacing any previous set. No objects means an empty set: every existing
// artifact becomes collectable.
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

// backendTLSArtifactCollectable reports whether resource is a backend TLS
// artifact this reconcile no longer wants; the second result is false for
// other objects, so callers fall back to their own rules.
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

		return !desired, true
	case gvk.ConfigMap.GroupKind():
		// Only the trust bundle ConfigMap belongs to this action; the
		// operator's namespaces hold many other ConfigMaps.
		if resource.GetName() != BackendTLSCABundleConfigMapName {
			return false, false
		}
		_, desired := artifacts.Bundles[key]

		return !desired, true
	default:
		return false, false
	}
}

// createBackendTLSPolicies renders a trust-bundle ConfigMap and a BackendTLSPolicy
// per operator-owned TLS backend. istiod compiles each policy into a per-host
// DestinationRule overriding the wildcard insecureSkipVerify rule.
func createBackendTLSPolicies(ctx context.Context, rr *odhtypes.ReconciliationRequest, platformCAReader client.Reader) error {
	// Gateway API CRDs older than v1.4 do not serve BackendTLSPolicy v1;
	// rendering would fail deployment.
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
		// Every artifact this operator owns is now stale: no operator-owned
		// route points at a backend any more.
		recordBackendTLSArtifacts(rr)

		return nil
	}

	serviceCA, err := fetchServiceCA(ctx, rr.Client)
	if err != nil {
		return err
	}
	issuerCA, err := fetchPlatformIssuerCA(ctx, rr.Client, platformCAReader, gatewayConfig.Spec.Certificate)
	if err != nil {
		return err
	}
	bundle := mergePEM(serviceCA, issuerCA)
	if bundle == "" {
		logf.FromContext(ctx).V(1).Info(
			"no trust bundle available for backend TLS verification; skipping BackendTLSPolicy rendering",
			"backends", len(backends))
		return nil
	}

	var resources []client.Object
	bundles := make(map[string]*corev1.ConfigMap)
	for _, backend := range backends {
		bundleConfigMap, ok := bundles[backend.Namespace]
		if !ok {
			bundleConfigMap, err = buildBackendTLSCABundleConfigMap(gatewayConfig, backend.Namespace, bundle, rr.Client.Scheme())
			if err != nil {
				return fmt.Errorf("failed to build backend TLS bundle ConfigMap for namespace %s: %w", backend.Namespace, err)
			}
			bundles[backend.Namespace] = bundleConfigMap
			resources = append(resources, bundleConfigMap)
		}

		policies, err := buildBackendTLSPolicies(ctx, rr.Client, gatewayConfig, backend, bundleConfigMap.Name)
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

// backendTLSPolicyCRDServed reports whether the cluster serves
// BackendTLSPolicy v1 (CRD present, v1 resolvable, not Terminating) via the
// shared cluster.HasCRD helper — the same check the watch predicate uses.
func backendTLSPolicyCRDServed(ctx context.Context, cli client.Client) (bool, error) {
	return cluster.HasCRD(ctx, cli, gvk.BackendTLSPolicy)
}

// fetchServiceCA reads the OpenShift service CA bundle from the gateway
// namespace; non-OpenShift clusters have no such source. A missing ConfigMap
// on OpenShift is an error — the platform always publishes it — not a skip.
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

// fetchPlatformIssuerCA resolves the platform issuer CA: absent PKI returns ""
// without error, an unreadable existing Secret errors (no silent reduced
// bundle). ClusterIssuer Secrets live in the cert-manager namespace.
func fetchPlatformIssuerCA(ctx context.Context, cli client.Client, secretReader client.Reader, certSpec *infrav1.CertificateSpec) (string, error) {
	issuerName, issuerKind := resolveIssuerRef(certSpec)

	issuer := &unstructured.Unstructured{}
	secretNamespace := GetGatewayNamespace()
	switch issuerKind {
	case gvk.CertManagerIssuer.Kind:
		issuer.SetGroupVersionKind(gvk.CertManagerIssuer)
		issuer.SetNamespace(secretNamespace)
	default:
		issuer.SetGroupVersionKind(gvk.CertManagerClusterIssuer)
		secretNamespace = certmanager.DefaultBootstrapConfig().CertManagerNamespace
	}
	issuer.SetName(issuerName)

	if err := cli.Get(ctx, types.NamespacedName{
		Name:      issuer.GetName(),
		Namespace: issuer.GetNamespace(),
	}, issuer); err != nil {
		if k8serr.IsNotFound(err) || meta.IsNoMatchError(err) {
			return "", nil
		}
		return "", fmt.Errorf("failed to read %s %s: %w", issuerKind, issuerName, err)
	}

	secretName, found, err := unstructured.NestedString(issuer.Object, "spec", "ca", "secretName")
	if err != nil {
		return "", fmt.Errorf("failed to read CA secret reference from %s %s: %w", issuerKind, issuerName, err)
	}
	if !found || secretName == "" {
		// Not a CA-backed issuer; the platform PKI cannot contribute a CA.
		return "", nil
	}

	// Read through an uncached client: a ClusterIssuer's CA Secret can live
	// outside the operator's Secret cache, where the cached client errors.
	secret := &corev1.Secret{}
	if err := secretReader.Get(ctx, types.NamespacedName{
		Name:      secretName,
		Namespace: secretNamespace,
	}, secret); err != nil {
		if k8serr.IsNotFound(err) {
			return "", nil
		}
		// NotFound is a legitimate skip; any other read error requeues rather
		// than silently shrinking the bundle.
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

// backendTLSAllowedNamespaces returns the namespaces a backend TLS artifact may
// live in: gateway and application namespaces — matching the listener's
// allowedRoutes and the operator's cache, so forged routes cannot escape them.
func backendTLSAllowedNamespaces() map[string]bool {
	return map[string]bool{
		GetGatewayNamespace():             true,
		cluster.GetApplicationNamespace(): true,
	}
}

// enumerateBackendTLSTargets lists the distinct Service backends referenced by
// operator-owned HTTPRoutes (part-of label, allowed namespaces, gateway
// group/kind) attached to the named gateways; foreign user routes excluded.
func enumerateBackendTLSTargets(ctx context.Context, cli client.Client, gatewayNames []string) ([]backendTLSTarget, error) {
	if len(gatewayNames) == 0 {
		return nil, nil
	}

	gatewaySet := make(map[string]bool, len(gatewayNames))
	for _, name := range gatewayNames {
		gatewaySet[name] = true
	}

	routeList := &gwapiv1.HTTPRouteList{}
	if err := cli.List(ctx, routeList); err != nil {
		return nil, fmt.Errorf("failed to list HTTPRoutes: %w", err)
	}

	gatewayNamespace := GetGatewayNamespace()
	allowedNamespaces := backendTLSAllowedNamespaces()

	type backendKey struct {
		namespace string
		name      string
	}
	backends := make(map[backendKey]*backendTLSTarget)

	for _, route := range routeList.Items {
		// Only operator-rendered routes in managed namespaces may direct
		// rendering of backend TLS artifacts.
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
			// Gateway API resolves an unset parentRef namespace to the
			// route's own namespace, so a route without an explicit
			// namespace never attaches to a gateway in another namespace.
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

				// Default backendRef kind is Service; only core Service
				// backends are eligible for a BackendTLSPolicy.
				if ref.Kind != nil && string(*ref.Kind) != "Service" {
					continue
				}
				if ref.Group != nil && string(*ref.Group) != "" {
					continue
				}

				namespace := route.Namespace
				if ref.Namespace != nil {
					namespace = string(*ref.Namespace)
				}
				// Artifacts live in the backend's namespace; restrict to
				// namespaces the operator manages and caches.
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

// buildBackendTLSCABundleConfigMap builds the operator-owned trust bundle
// ConfigMap for a backend namespace. One ConfigMap is shared by every backend
// in the namespace: BackendTLSPolicy requires it in the policy's namespace.
func buildBackendTLSCABundleConfigMap(
	owner *serviceApi.GatewayConfig,
	namespace, bundle string,
	scheme *runtime.Scheme,
) (*corev1.ConfigMap, error) {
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
	if err := controllerutil.SetControllerReference(owner, configMap, scheme); err != nil {
		return nil, fmt.Errorf("failed to set owner reference on backend TLS bundle ConfigMap: %w", err)
	}

	return configMap, nil
}

// buildBackendTLSPolicies builds the policies for one backend: the validation
// hostname doubles as SNI and expected SAN (an authority-derived SAN never
// matches service-DNS certs); multi-port Services get per-port policies.
func buildBackendTLSPolicies(
	ctx context.Context,
	cli client.Client,
	owner *serviceApi.GatewayConfig,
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
		policy, err := buildBackendTLSPolicy(owner, backend, "", bundleConfigMapName, cli.Scheme())
		if err != nil {
			return nil, err
		}
		return []client.Object{policy}, nil
	}

	portNames := make(map[int32]string, len(service.Spec.Ports))
	for _, port := range service.Spec.Ports {
		portNames[port.Port] = port.Name
	}

	var policies []client.Object
	for _, referencedPort := range backend.Ports {
		portName, ok := portNames[referencedPort]
		if !ok {
			// The route references a port the Service does not expose.
			continue
		}
		policy, err := buildBackendTLSPolicy(owner, backend, portName, bundleConfigMapName, cli.Scheme())
		if err != nil {
			return nil, err
		}
		policies = append(policies, policy)
	}

	return policies, nil
}

// buildBackendTLSPolicy builds a single BackendTLSPolicy. An empty sectionName
// targets the whole Service; otherwise the policy is named
// <service>.<sectionName> and pinned to that port.
func buildBackendTLSPolicy(
	owner *serviceApi.GatewayConfig,
	backend backendTLSTarget,
	sectionName, bundleConfigMapName string,
	scheme *runtime.Scheme,
) (*gwapiv1.BackendTLSPolicy, error) {
	coreGroup := ""
	serviceKind := "Service"
	configMapKind := "ConfigMap"

	name := backend.Name
	var targetSectionName *gwapiv1.SectionName
	if sectionName != "" {
		// Service names cannot contain dots, so a per-port policy name can
		// never collide with another Service's policy.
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
					Group: gwapiv1.Group(coreGroup),
					Kind:  gwapiv1.Kind(serviceKind),
					Name:  gwapiv1.ObjectName(backend.Name),
				},
				SectionName: targetSectionName,
			}},
			Validation: gwapiv1.BackendTLSPolicyValidation{
				Hostname: gwapiv1.PreciseHostname(fmt.Sprintf("%s.%s.svc.cluster.local", backend.Name, backend.Namespace)),
				CACertificateRefs: []gwapiv1.LocalObjectReference{{
					Group: gwapiv1.Group(coreGroup),
					Kind:  gwapiv1.Kind(configMapKind),
					Name:  gwapiv1.ObjectName(bundleConfigMapName),
				}},
			},
		},
	}
	if err := controllerutil.SetControllerReference(owner, policy, scheme); err != nil {
		return nil, fmt.Errorf("failed to set owner reference on BackendTLSPolicy: %w", err)
	}

	return policy, nil
}

// pemBlockDelimiters bound a single PEM certificate block.
const (
	pemBeginBlock = "-----BEGIN CERTIFICATE-----"
	pemEndBlock   = "-----END CERTIFICATE-----"
)

// mergePEM concatenates the certificate blocks of the given bundles in order,
// dropping duplicate blocks and ignoring bundles without complete blocks.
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

// splitPEMBlocks splits a PEM bundle into its complete certificate blocks,
// each normalized to end with a newline.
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
