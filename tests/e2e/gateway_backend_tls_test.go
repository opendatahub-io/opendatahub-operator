package e2e_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"testing"
	"time"

	operatorv1 "github.com/openshift/api/operator/v1"
	appsv1 "k8s.io/api/apps/v1"
	authenticationv1 "k8s.io/api/authentication/v1"
	corev1 "k8s.io/api/core/v1"
	k8serr "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	serviceApi "github.com/opendatahub-io/opendatahub-operator/v2/api/services/v1alpha1"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/services/gateway"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/actions/dependency/certmanager"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/metadata/labels"

	. "github.com/onsi/gomega"
)

const (
	backendTLSHostileName = "backend-tls-hostile"
	backendTLSTrustedName = "backend-tls-trusted"
	backendTLSHostilePath = "/backend-tls-hostile"
	backendTLSTrustedPath = "/backend-tls-trusted"
	backendTLSPort        = int32(8443)

	backendTLSHostileReaderName = backendTLSHostileName + "-reader"

	backendTLSEnvoyConfigMapName = "backend-tls-envoy-config"
	backendTLSTokenExpiration    = int64(3600)
)

// backendTLSEnvoyBootstrap is the Envoy configuration both backends run: a
// static HTTPS server answering 200 with the mounted certificate — the
// gateway's response reflects only whether upstream TLS verification passed.
const backendTLSEnvoyBootstrap = `admin:
  address: { socket_address: { address: 127.0.0.1, port_value: 9901 } }
static_resources:
  listeners:
    - name: https
      address: { socket_address: { address: 0.0.0.0, port_value: 8443 } }
      filter_chains:
        - transport_socket:
            name: envoy.transport_sockets.tls
            typed_config:
              "@type": type.googleapis.com/envoy.extensions.transport_sockets.tls.v3.DownstreamTlsContext
              common_tls_context:
                tls_certificates:
                  - certificate_chain: { filename: /etc/tls/private/tls.crt }
                    private_key: { filename: /etc/tls/private/tls.key }
          filters:
            - name: envoy.filters.network.http_connection_manager
              typed_config:
                "@type": type.googleapis.com/envoy.extensions.filters.network.http_connection_manager.v3.HttpConnectionManager
                stat_prefix: backend_tls
                codec_type: AUTO
                route_config:
                  name: local
                  virtual_hosts:
                    - name: backend
                      domains: ["*"]
                      routes:
                        - match: { prefix: "/" }
                          direct_response: { status: 200, body: { inline_string: ok } }
                http_filters:
                  - name: envoy.filters.http.router
                    typed_config:
                      "@type": type.googleapis.com/envoy.extensions.filters.http.router.v3.Router
`

// skipUnlessBackendTLSPolicyV1Served skips when the cluster does not serve
// BackendTLSPolicy v1 (Gateway API < v1.4, or a terminating CRD) — the
// operator's gate keeps verification off.
func (tc *GatewayTestCtx) skipUnlessBackendTLSPolicyV1Served(t *testing.T) {
	t.Helper()

	served, err := cluster.HasCRD(tc.Context(), tc.Client(), gvk.BackendTLSPolicy)
	if err != nil {
		t.Fatalf("failed to check whether BackendTLSPolicy v1 is served: %v", err)
	}
	if !served {
		t.Skip("BackendTLSPolicy v1 is not served or its CRD is terminating; backend TLS verification is disabled by design on this cluster")
	}
}

// ValidateBackendTLSPolicies verifies the rendered artifacts for the
// operator's own backends (the always-rendered oauth-callback route is the
// expected case).
func (tc *GatewayTestCtx) ValidateBackendTLSPolicies(t *testing.T) {
	t.Helper()

	tc.skipUnlessBackendTLSPolicyV1Served(t)

	ctx := tc.Context()

	bundle := &corev1.ConfigMap{}
	tc.g.Eventually(func(g Gomega) {
		g.Expect(tc.Client().Get(ctx, types.NamespacedName{
			Name:      gateway.BackendTLSCABundleConfigMapName,
			Namespace: tc.gatewayNamespace(),
		}, bundle)).To(Succeed())
		assertGatewayConfigOwnership(g, bundle)
		g.Expect(bundle.Data).To(HaveKeyWithValue(gateway.BackendTLSCABundleConfigMapKey,
			ContainSubstring("-----BEGIN CERTIFICATE-----")),
			"trust bundle ConfigMap must carry a PEM CA bundle")
	}).Should(Succeed())

	policy := &gwapiv1.BackendTLSPolicy{}
	tc.g.Eventually(func(g Gomega) {
		g.Expect(tc.Client().Get(ctx, types.NamespacedName{
			Name:      kubeAuthProxyName + ".https",
			Namespace: tc.gatewayNamespace(),
		}, policy)).To(Succeed())
		assertGatewayConfigOwnership(g, policy)
		g.Expect(policy.Spec.TargetRefs).To(HaveLen(1))
		g.Expect(string(policy.Spec.TargetRefs[0].Kind)).To(Equal("Service"))
		g.Expect(string(policy.Spec.TargetRefs[0].Name)).To(Equal(kubeAuthProxyName))
		g.Expect(policy.Spec.TargetRefs[0].SectionName).NotTo(BeNil())
		g.Expect(string(*policy.Spec.TargetRefs[0].SectionName)).To(Equal("https"))
		g.Expect(string(policy.Spec.Validation.Hostname)).To(Equal(
			fmt.Sprintf("%s.%s.svc.cluster.local", kubeAuthProxyName, tc.gatewayNamespace())))
		g.Expect(policy.Spec.Validation.CACertificateRefs).To(HaveLen(1))
		g.Expect(string(policy.Spec.Validation.CACertificateRefs[0].Kind)).To(Equal("ConfigMap"))
		g.Expect(string(policy.Spec.Validation.CACertificateRefs[0].Name)).To(Equal(gateway.BackendTLSCABundleConfigMapName))
	}).Should(Succeed())

	t.Log("BackendTLSPolicy and trust bundle rendering verified")
}

// ValidateBackendTLSRejectsUntrustedCertificate proves enforcement: identical
// twins ride the gateway, service-CA-signed serves while the self-signed 503s;
// removing a route garbage-collects its policy.
func (tc *GatewayTestCtx) ValidateBackendTLSRejectsUntrustedCertificate(t *testing.T) {
	t.Helper()

	skipUnless(t, Tier1)
	tc.SkipIfXKSCluster(t)
	tc.skipUnlessBackendTLSPolicyV1Served(t)

	ctx := tc.Context()

	envoyImage := tc.getGatewayImage(t)
	if envoyImage == "" {
		t.Skip("no gateway pods found; backend TLS verification needs the gateway's Envoy image")
	}

	// The applications namespace is admitted by the gateway listener and
	// managed by the operator, so the operator renders the policies there.
	appsNamespace := tc.AppsNamespace

	envoyConfig := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: backendTLSEnvoyConfigMapName, Namespace: appsNamespace},
		Data:       map[string]string{"envoy.yaml": backendTLSEnvoyBootstrap},
	}
	err := tc.Client().Create(ctx, envoyConfig)
	tc.g.Expect(client.IgnoreAlreadyExists(err)).To(Succeed())
	// A closure, not a bare defer: defer evaluates arguments at defer time,
	// so the Delete must live inside the deferred function.
	defer func() {
		tc.g.Expect(client.IgnoreNotFound(tc.Client().Delete(ctx, envoyConfig))).To(Succeed())
	}()

	// Register cleanup before setup: a setup failure aborts deferred calls,
	// so a later defer would leak the objects.
	defer tc.deleteBackendTLSBackend(t, backendTLSTrustedName, appsNamespace)
	tc.createBackendTLSStaticBackend(t, envoyImage, backendTLSTrustedName, appsNamespace, true)
	defer tc.deleteBackendTLSBackend(t, backendTLSHostileName, appsNamespace)
	tc.createBackendTLSStaticBackend(t, envoyImage, backendTLSHostileName, appsNamespace, false)

	// A route that never attached would probe the catch-all backend: assert
	// acceptance so a routing failure cannot masquerade as a TLS verdict.
	for _, backend := range []string{backendTLSTrustedName, backendTLSHostileName} {
		backendName := backend
		tc.g.Eventually(func(g Gomega) {
			route := &gwapiv1.HTTPRoute{}
			g.Expect(tc.Client().Get(ctx, types.NamespacedName{
				Name: backendName, Namespace: appsNamespace,
			}, route)).To(Succeed())
			g.Expect(route.Status.Parents).NotTo(BeEmpty())
			accepted := meta.FindStatusCondition(route.Status.Parents[0].Conditions, string(gwapiv1.RouteConditionAccepted))
			g.Expect(accepted).NotTo(BeNil())
			g.Expect(accepted.Status).To(Equal(metav1.ConditionTrue),
				"route %s must attach to the gateway: %s", backendName, accepted.Message)
		}).Should(Succeed())
	}

	// Also proves the label-scoped enumeration follows new routes.
	for _, backend := range []string{backendTLSTrustedName, backendTLSHostileName} {
		policy := &gwapiv1.BackendTLSPolicy{}
		backendName := backend
		tc.g.Eventually(func(g Gomega) {
			g.Expect(tc.Client().Get(ctx, types.NamespacedName{
				Name:      backendName,
				Namespace: appsNamespace,
			}, policy)).To(Succeed())
		}).Should(Succeed(), "operator must render a BackendTLSPolicy for the new operator-owned route %s", backendName)
	}

	gatewayURL := fmt.Sprintf("https://%s", tc.getExpectedGatewayHostname(t))
	// Deleted by name: the helper creates the ServiceAccount after this
	// defer is registered, so there is no object to capture yet.
	defer func() {
		tc.g.Expect(client.IgnoreNotFound(tc.Client().Delete(ctx, &corev1.ServiceAccount{
			ObjectMeta: metav1.ObjectMeta{Name: backendTLSHostileReaderName, Namespace: appsNamespace},
		}))).To(Succeed())
	}()
	token := tc.createBackendTLSTestToken(t, appsNamespace)

	httpClient := &http.Client{
		Timeout: 30 * time.Second,
		// Redirects are never followed: a followed one would report the login
		// page's 200 and weaken every probe.
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				// #nosec G402 -- e2e test environment; the gateway serves a cluster certificate.
				InsecureSkipVerify: true,
			},
		},
	}

	// Trusted twin: the service-CA-signed backend must answer with the static
	// body — the positive control that makes the hostile twin's 503 meaningful.
	tc.g.Eventually(func(g Gomega) {
		status, body := tc.probeBackendTLSPath(g, ctx, httpClient, gatewayURL+backendTLSTrustedPath, token)
		g.Expect(status).To(Equal(http.StatusOK),
			"backend with a service-CA-signed certificate must not be rejected")
		g.Expect(body).To(Equal("ok"),
			"the trusted backend itself must answer, not some other hop")
	}).Should(Succeed())

	// Hostile twin: rejection with 503 is upstream TLS verification failure.
	tc.g.Eventually(func(g Gomega) {
		status, _ := tc.probeBackendTLSPath(g, ctx, httpClient, gatewayURL+backendTLSHostilePath, token)
		g.Expect(status).To(Equal(http.StatusServiceUnavailable),
			"gateway must reject a backend whose certificate does not chain to the trust bundle")
	}).Should(Succeed())

	// Isolation: the auth-proxy hop keeps working; its health signal is the
	// 302 login redirect.
	resp, err := httpClient.Get(gatewayURL + authProxyOAuth2Path + "/start") //nolint:noctx // e2e probe
	tc.g.Expect(err).NotTo(HaveOccurred())
	defer resp.Body.Close()
	tc.g.Expect(resp.StatusCode).To(Equal(http.StatusFound),
		"auth-proxy hop must stay healthy while another backend is rejected")

	// Removing a route garbage-collects its policy.
	tc.g.Expect(tc.Client().Delete(ctx, &gwapiv1.HTTPRoute{
		ObjectMeta: metav1.ObjectMeta{Name: backendTLSHostileName, Namespace: appsNamespace},
	})).To(Succeed())
	tc.g.Eventually(func() error {
		err := tc.Client().Get(ctx, types.NamespacedName{
			Name:      backendTLSHostileName,
			Namespace: appsNamespace,
		}, &gwapiv1.BackendTLSPolicy{})
		if err == nil {
			return fmt.Errorf("BackendTLSPolicy %s/%s still exists", appsNamespace, backendTLSHostileName)
		}
		return client.IgnoreNotFound(err)
	}).Should(Succeed(), "BackendTLSPolicy must be garbage-collected after its route is removed")

	t.Log("Backend TLS verification enforcement and GC verified")
}

const (
	backendTLSIngressBackendName = "backend-tls-ingress-refresh"
	backendTLSRenameBackendName  = "backend-tls-rename"
	backendTLSRenamedPort        = "websecure"
	backendTLSMetricsPort        = int32(9090)

	backendTLSRotationMarkerPrefix = "ROTATIONMARKER"
)

// assertBackendTLSPolicyShape pins the shape the render produces for a
// section-scoped backend: target Service, pinned sectionName, DNS hostname,
// and the trust-bundle ConfigMap reference.
func assertBackendTLSPolicyShape(g Gomega, policy *gwapiv1.BackendTLSPolicy, backendName, namespace, sectionName string) {
	g.Expect(policy.Spec.TargetRefs).To(HaveLen(1))
	g.Expect(string(policy.Spec.TargetRefs[0].Kind)).To(Equal("Service"))
	g.Expect(string(policy.Spec.TargetRefs[0].Name)).To(Equal(backendName))
	g.Expect(policy.Spec.TargetRefs[0].SectionName).NotTo(BeNil())
	g.Expect(string(*policy.Spec.TargetRefs[0].SectionName)).To(Equal(sectionName))
	g.Expect(string(policy.Spec.Validation.Hostname)).To(Equal(
		fmt.Sprintf("%s.%s.svc.cluster.local", backendName, namespace)))
	g.Expect(policy.Spec.Validation.CACertificateRefs).To(HaveLen(1))
	g.Expect(string(policy.Spec.Validation.CACertificateRefs[0].Kind)).To(Equal("ConfigMap"))
	g.Expect(string(policy.Spec.Validation.CACertificateRefs[0].Name)).To(Equal(gateway.BackendTLSCABundleConfigMapName))
}

// backendTLSForeignService creates a multi-port Service the operator does not
// own. Rendering reads only its port list, so no pods or selector are needed.
func (tc *GatewayTestCtx) backendTLSForeignService(t *testing.T, name, namespace string) *corev1.Service {
	t.Helper()

	service := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Spec: corev1.ServiceSpec{
			Ports: []corev1.ServicePort{
				{Name: "https", Port: backendTLSPort, Protocol: corev1.ProtocolTCP},
				{Name: "metrics", Port: backendTLSMetricsPort, Protocol: corev1.ProtocolTCP},
			},
		},
	}
	tc.g.Expect(tc.Client().Create(tc.Context(), service)).To(Succeed())

	return service
}

// backendTLSOwnedRoute creates an operator-owned HTTPRoute (part-of label)
// riding the given gateway and pointing at the named backend Service port.
func (tc *GatewayTestCtx) backendTLSOwnedRoute(t *testing.T, name, namespace, gatewayName, backendName string, backendPort int32) *gwapiv1.HTTPRoute {
	t.Helper()

	gatewayNamespace := tc.gatewayNamespace()
	route := &gwapiv1.HTTPRoute{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
			Labels:    map[string]string{labels.PlatformPartOf: "backend-tls-e2e"},
		},
		Spec: gwapiv1.HTTPRouteSpec{
			CommonRouteSpec: gwapiv1.CommonRouteSpec{
				// The namespace is explicit: an unset one resolves to the
				// route's own namespace, where no gateway exists.
				ParentRefs: []gwapiv1.ParentReference{{
					Name:      gwapiv1.ObjectName(gatewayName),
					Namespace: (*gwapiv1.Namespace)(&gatewayNamespace),
				}},
			},
			Rules: []gwapiv1.HTTPRouteRule{{
				BackendRefs: []gwapiv1.HTTPBackendRef{{
					BackendRef: gwapiv1.BackendRef{
						BackendObjectReference: gwapiv1.BackendObjectReference{
							Name: gwapiv1.ObjectName(backendName),
							Port: &backendPort,
						},
					},
				}},
			}},
		},
	}
	tc.g.Expect(tc.Client().Create(tc.Context(), route)).To(Succeed())

	return route
}

// ValidateAdditionalIngressBackendTLSPolicyRefresh proves a route created
// on an additional ingress gateway renders its
// backend's BackendTLSPolicy without an unrelated reconcile, and removing
// the route collects the policy again. Rendering reads only the Gateway
// object, so this deploys a single shard and does not wait for the per-shard
// auth-proxy readiness that small test clusters cannot schedule.
func (tc *GatewayTestCtx) ValidateAdditionalIngressBackendTLSPolicyRefresh(t *testing.T) {
	t.Helper()

	skipUnless(t, Tier1)
	tc.SkipIfXKSCluster(t)
	tc.skipUnlessBackendTLSPolicyV1Served(t)

	ctx := tc.Context()
	appsNamespace := tc.AppsNamespace

	original := &serviceApi.GatewayConfig{}
	tc.g.Expect(tc.Client().Get(ctx, types.NamespacedName{Name: gatewayConfigName}, original)).To(Succeed())
	tc.g.Expect(original.Spec.AdditionalIngresses).To(BeEmpty(),
		"spec requires a GatewayConfig with no pre-existing additional ingresses")
	originalGateway, err := tc.getGateway(ctx)
	tc.g.Expect(err).NotTo(HaveOccurred())

	shardName := fmt.Sprintf("e2e-btls-%x", time.Now().UnixNano())
	ingress := serviceApi.AdditionalIngress{
		Name:                  shardName,
		Hostname:              shardName + ".e2e.invalid",
		IngressControllerName: shardName,
		RouteLabels:           map[string]string{"example.com/ingress": shardName},
	}
	controller := types.NamespacedName{Name: shardName, Namespace: cluster.IngressControllerName.Namespace}

	// Cleanups registered before anything is created, LIFO: identity Secrets
	// go last, restore runs after the evidence dump.
	oidcSecretNames := make([]string, 0, 1)
	t.Cleanup(func() { tc.deleteFixtureOIDCIdentities(t, oidcSecretNames) })
	t.Cleanup(func() {
		restoreAdditionalIngressGatewayTest(t, tc, original, originalGateway, []string{shardName}, controller)
	})
	t.Cleanup(func() { tc.logAdditionalIngressEvidence(t, controller) })

	replicas := int32(1)
	tc.g.Expect(tc.Client().Create(ctx, &operatorv1.IngressController{
		ObjectMeta: metav1.ObjectMeta{Name: controller.Name, Namespace: controller.Namespace},
		Spec: operatorv1.IngressControllerSpec{
			Domain:   ingress.Hostname,
			Replicas: &replicas,
			EndpointPublishingStrategy: &operatorv1.EndpointPublishingStrategy{
				Type: operatorv1.PrivateStrategyType,
			},
			RouteSelector: &metav1.LabelSelector{MatchLabels: ingress.RouteLabels},
		},
	})).To(Succeed())

	// One slice for both calls: injectFixtureOIDCIdentities mutates its
	// elements in place, and the GatewayConfig must apply that mutation.
	ingresses := serviceApi.AdditionalIngresses{ingress}
	if original.Spec.OIDC != nil {
		tc.injectFixtureOIDCIdentities(t, ingresses, &oidcSecretNames)
	}

	tc.g.Eventually(func() error {
		return retry.RetryOnConflict(retry.DefaultBackoff, func() error {
			current := &serviceApi.GatewayConfig{}
			if err := tc.Client().Get(ctx, types.NamespacedName{Name: gatewayConfigName}, current); err != nil {
				return err
			}
			current.Spec.AdditionalIngresses = ingresses
			return tc.Client().Update(ctx, current)
		})
	}).Should(Succeed())

	tc.validateAdditionalGatewayAndRoute(t, ingress)

	backendName := fmt.Sprintf("%s-%x", backendTLSIngressBackendName, time.Now().UnixNano())
	backend := tc.backendTLSForeignService(t, backendName, appsNamespace)
	backendUID := backend.UID
	t.Cleanup(func() {
		tc.g.Expect(client.IgnoreNotFound(tc.Client().Delete(ctx, backend,
			client.Preconditions{UID: &backendUID}))).To(Succeed())
	})

	route := tc.backendTLSOwnedRoute(t, backendName, appsNamespace, ingress.Name, backendName, backendTLSPort)
	routeUID := route.UID
	t.Cleanup(func() {
		tc.g.Expect(client.IgnoreNotFound(tc.Client().Delete(ctx, route,
			client.Preconditions{UID: &routeUID}))).To(Succeed())
	})

	policy := &gwapiv1.BackendTLSPolicy{}
	tc.g.Eventually(func(g Gomega) {
		g.Expect(tc.Client().Get(ctx, types.NamespacedName{
			Name:      backendName + ".https",
			Namespace: appsNamespace,
		}, policy)).To(Succeed())
		assertGatewayConfigOwnership(g, policy)
		assertBackendTLSPolicyShape(g, policy, backendName, appsNamespace, "https")
	}).Should(Succeed(), "a route on an additional ingress gateway must render its backend policy")

	// Backend-set change on the shard: removing the route must collect the policy.
	tc.g.Expect(tc.Client().Delete(ctx, route)).To(Succeed())
	tc.g.Eventually(func() error {
		err := tc.Client().Get(ctx, types.NamespacedName{
			Name:      backendName + ".https",
			Namespace: appsNamespace,
		}, &gwapiv1.BackendTLSPolicy{})
		if err == nil {
			return fmt.Errorf("BackendTLSPolicy %s/%s still exists", appsNamespace, backendName+".https")
		}
		return client.IgnoreNotFound(err)
	}).Should(Succeed(), "removing the route must collect its BackendTLSPolicy")
}

// ValidateBackendTLSPortRename proves renaming the routed port on a
// multi-port backend Service rebuilds the section-pinned
// policy under the new port name and removes the stale one.
func (tc *GatewayTestCtx) ValidateBackendTLSPortRename(t *testing.T) {
	t.Helper()

	tc.skipUnlessBackendTLSPolicyV1Served(t)

	ctx := tc.Context()
	appsNamespace := tc.AppsNamespace

	backendName := fmt.Sprintf("%s-%x", backendTLSRenameBackendName, time.Now().UnixNano())
	backend := tc.backendTLSForeignService(t, backendName, appsNamespace)
	backendUID := backend.UID
	t.Cleanup(func() {
		tc.g.Expect(client.IgnoreNotFound(tc.Client().Delete(ctx, backend,
			client.Preconditions{UID: &backendUID}))).To(Succeed())
	})

	route := tc.backendTLSOwnedRoute(t, backendName, appsNamespace, tc.gatewayName(), backendName, backendTLSPort)
	routeUID := route.UID
	t.Cleanup(func() {
		tc.g.Expect(client.IgnoreNotFound(tc.Client().Delete(ctx, route,
			client.Preconditions{UID: &routeUID}))).To(Succeed())
	})

	policy := &gwapiv1.BackendTLSPolicy{}
	tc.g.Eventually(func(g Gomega) {
		g.Expect(tc.Client().Get(ctx, types.NamespacedName{
			Name:      backendName + ".https",
			Namespace: appsNamespace,
		}, policy)).To(Succeed())
		assertGatewayConfigOwnership(g, policy)
		assertBackendTLSPolicyShape(g, policy, backendName, appsNamespace, "https")
	}).Should(Succeed(), "the initial policy must render pinned to the https port")

	// Rename the routed port: the number stays, only the pinned sectionName changes.
	tc.g.Eventually(func() error {
		return retry.RetryOnConflict(retry.DefaultBackoff, func() error {
			current := &corev1.Service{}
			if err := tc.Client().Get(ctx, client.ObjectKeyFromObject(backend), current); err != nil {
				return err
			}
			for i, port := range current.Spec.Ports {
				if port.Name == "https" {
					current.Spec.Ports[i].Name = backendTLSRenamedPort
				}
			}
			return tc.Client().Update(ctx, current)
		})
	}).Should(Succeed())

	tc.g.Eventually(func(g Gomega) {
		g.Expect(tc.Client().Get(ctx, types.NamespacedName{
			Name:      backendName + "." + backendTLSRenamedPort,
			Namespace: appsNamespace,
		}, policy)).To(Succeed())
		assertGatewayConfigOwnership(g, policy)
		assertBackendTLSPolicyShape(g, policy, backendName, appsNamespace, backendTLSRenamedPort)
	}).Should(Succeed(), "the policy must be rebuilt for the renamed port")

	tc.g.Eventually(func() error {
		err := tc.Client().Get(ctx, types.NamespacedName{
			Name:      backendName + ".https",
			Namespace: appsNamespace,
		}, &gwapiv1.BackendTLSPolicy{})
		if err == nil {
			return fmt.Errorf("stale BackendTLSPolicy %s/%s still exists", appsNamespace, backendName+".https")
		}
		return client.IgnoreNotFound(err)
	}).Should(Succeed(), "the stale pre-rename policy must be collected")
}

// ValidateTrustBundleCARotation proves rotating the platform issuer's CA
// Secret refreshes the backend TLS trust bundle without
// an unrelated reconcile. The appended test CA is removed again on cleanup.
func (tc *GatewayTestCtx) ValidateTrustBundleCARotation(t *testing.T) {
	t.Helper()

	skipUnless(t, Tier1)
	tc.SkipIfXKSCluster(t)
	tc.skipUnlessBackendTLSPolicyV1Served(t)

	ctx := tc.Context()
	gatewayNamespace := tc.gatewayNamespace()

	// Mirror the operator's resolution (resolveIssuerRef + the kind switch in
	// the backend TLS render path): the GatewayConfig's issuerRef overrides
	// the bootstrap defaults, and the CA Secret's namespace follows the kind.
	issuerName := certmanager.DefaultBootstrapConfig().CAIssuerName
	issuerKind := certmanager.DefaultBootstrapConfig().IssuerRefKind
	var issuerGVK schema.GroupVersionKind
	gatewayConfig := &serviceApi.GatewayConfig{}
	tc.g.Expect(tc.Client().Get(ctx, types.NamespacedName{Name: gatewayConfigName}, gatewayConfig)).To(Succeed())
	if gatewayConfig.Spec.Certificate != nil && gatewayConfig.Spec.Certificate.IssuerRef != nil {
		if ref := gatewayConfig.Spec.Certificate.IssuerRef; ref.Name != "" {
			issuerName = ref.Name
		}
		if ref := gatewayConfig.Spec.Certificate.IssuerRef; ref.Kind != "" {
			issuerKind = ref.Kind
		}
	}
	switch issuerKind {
	case gvk.CertManagerClusterIssuer.Kind:
		issuerGVK = gvk.CertManagerClusterIssuer
	case gvk.CertManagerIssuer.Kind:
		issuerGVK = gvk.CertManagerIssuer
	default:
		t.Skipf("unsupported platform issuer kind %q; nothing to rotate", issuerKind)
	}

	issuer := &unstructured.Unstructured{}
	issuer.SetGroupVersionKind(issuerGVK)
	issuer.SetName(issuerName)
	issuerKey := types.NamespacedName{Name: issuer.GetName()}
	if issuerGVK == gvk.CertManagerIssuer {
		issuerKey.Namespace = gatewayNamespace
	}
	err := tc.Client().Get(ctx, issuerKey, issuer)
	if k8serr.IsNotFound(err) || meta.IsNoMatchError(err) {
		t.Skipf("platform issuer %s (%s) not found; trust bundle is service-CA-only on this cluster", issuerName, issuerKind)
	}
	tc.g.Expect(err).NotTo(HaveOccurred())

	secretName, found, err := unstructured.NestedString(issuer.Object, "spec", "ca", "secretName")
	tc.g.Expect(err).NotTo(HaveOccurred())
	if !found || secretName == "" {
		t.Skip("platform issuer carries no CA secret reference; nothing to rotate")
	}

	secretNamespace := certmanager.DefaultBootstrapConfig().CertManagerNamespace
	if issuerGVK == gvk.CertManagerIssuer {
		secretNamespace = gatewayNamespace
	}
	caSecret := &corev1.Secret{}
	secretKey := types.NamespacedName{Name: secretName, Namespace: secretNamespace}
	err = tc.Client().Get(ctx, secretKey, caSecret)
	if k8serr.IsNotFound(err) {
		t.Skipf("platform issuer CA Secret %s not found; nothing to rotate", secretKey)
	}
	tc.g.Expect(err).NotTo(HaveOccurred())

	caKey := "ca.crt"
	if len(caSecret.Data[caKey]) == 0 {
		caKey = "tls.crt"
	}
	originalCA := append([]byte(nil), caSecret.Data[caKey]...)
	if len(originalCA) == 0 {
		t.Skipf("platform issuer CA Secret %s carries no CA data; nothing to rotate", secretKey)
	}
	var nonce [8]byte
	_, err = rand.Read(nonce[:])
	tc.g.Expect(err).NotTo(HaveOccurred())
	// A real parseable certificate: the platform issuer's CA Secret is
	// cert-manager-owned and shared; an unparseable block would break every
	// consumer of the trust bundle while the rotation is live.
	rotationCertPEM, _, err := generateSelfSignedCertPEM(
		fmt.Sprintf("%s-%x", backendTLSRotationMarkerPrefix, nonce))
	tc.g.Expect(err).NotTo(HaveOccurred())
	rotationBlock, _ := pem.Decode(rotationCertPEM)
	tc.g.Expect(rotationBlock).NotTo(BeNil())
	rotationCert, err := x509.ParseCertificate(rotationBlock.Bytes)
	tc.g.Expect(err).NotTo(HaveOccurred())
	caSecretUID := caSecret.UID
	rotatedCA := append(append([]byte(nil), originalCA...), rotationCertPEM...)

	// Registered before mutation: an aborted assertion path still removes the
	// test CA. cert-manager owns this Secret and may renew it concurrently;
	// the restore removes only the exact value on the exact Secret UID this
	// test wrote, so a genuine renewal or replacement wins and is never reverted.
	t.Cleanup(func() {
		tc.g.Eventually(func() error {
			return retry.RetryOnConflict(retry.DefaultBackoff, func() error {
				current := &corev1.Secret{}
				if err := tc.Client().Get(ctx, secretKey, current); err != nil {
					if k8serr.IsNotFound(err) {
						return nil
					}
					return err
				}
				if current.UID != caSecretUID || !bytes.Equal(current.Data[caKey], rotatedCA) {
					return nil
				}
				current.Data[caKey] = originalCA
				return tc.Client().Update(ctx, current)
			})
		}).Should(Succeed(), "must remove the rotated test CA from the platform issuer CA Secret")
	})

	// Snapshot the pre-rotation bundle so the assertion can prove a change.
	bundleBefore := ""
	tc.g.Eventually(func(g Gomega) {
		bundle := &corev1.ConfigMap{}
		g.Expect(tc.Client().Get(ctx, types.NamespacedName{
			Name:      gateway.BackendTLSCABundleConfigMapName,
			Namespace: gatewayNamespace,
		}, bundle)).To(Succeed())
		bundleBefore = bundle.Data[gateway.BackendTLSCABundleConfigMapKey]
		g.Expect(bundleBefore).To(ContainSubstring("-----BEGIN CERTIFICATE-----"))
	}).Should(Succeed())

	// Rotate: append a distinct CA block to the issuer's CA Secret.
	tc.g.Eventually(func() error {
		return retry.RetryOnConflict(retry.DefaultBackoff, func() error {
			current := &corev1.Secret{}
			if err := tc.Client().Get(ctx, secretKey, current); err != nil {
				return err
			}
			if current.UID != caSecretUID {
				return fmt.Errorf("platform issuer CA Secret %s was replaced (UID %s != %s); refusing to mutate a Secret this test did not snapshot", secretKey, current.UID, caSecretUID)
			}
			if !bytes.Equal(current.Data[caKey], originalCA) {
				return fmt.Errorf("platform issuer CA Secret %s changed since the snapshot (a concurrent renewal); refusing to overwrite it", secretKey)
			}
			current.Data[caKey] = rotatedCA
			return tc.Client().Update(ctx, current)
		})
	}).Should(Succeed())

	tc.g.Eventually(func(g Gomega) {
		bundle := &corev1.ConfigMap{}
		g.Expect(tc.Client().Get(ctx, types.NamespacedName{
			Name:      gateway.BackendTLSCABundleConfigMapName,
			Namespace: gatewayNamespace,
		}, bundle)).To(Succeed())
		data := bundle.Data[gateway.BackendTLSCABundleConfigMapKey]
		g.Expect(data).NotTo(Equal(bundleBefore),
			"the trust bundle must change on rotation")

		// Prove a usable CA became trusted: every block parses, and the
		// bundle contains exactly the certificate this run rotated in.
		var found bool
		rest := []byte(data)
		for {
			var block *pem.Block
			block, rest = pem.Decode(rest)
			if block == nil {
				break
			}
			cert, err := x509.ParseCertificate(block.Bytes)
			g.Expect(err).NotTo(HaveOccurred(),
				"trust bundle must contain only parseable certificates")
			if cert.Equal(rotationCert) {
				found = true
			}
		}
		g.Expect(bytes.TrimSpace(rest)).To(BeEmpty(),
			"trust bundle must be entirely PEM certificate blocks")
		g.Expect(found).To(BeTrue(),
			"the trust bundle must pick up the rotated issuer CA")
	}).Should(Succeed())
}

func (tc *GatewayTestCtx) probeBackendTLSPath(g Gomega, ctx context.Context, httpClient *http.Client, url, token string) (int, string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	g.Expect(err).NotTo(HaveOccurred())
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := httpClient.Do(req)
	g.Expect(err).NotTo(HaveOccurred())
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1024))
	g.Expect(err).NotTo(HaveOccurred())

	return resp.StatusCode, string(body)
}

// The static backends reuse the gateway's image: pullable on-cluster by
// definition, mirrored registries included.
func (tc *GatewayTestCtx) getGatewayImage(t *testing.T) string {
	t.Helper()

	pods := &corev1.PodList{}
	err := tc.Client().List(tc.Context(), pods,
		client.InNamespace(tc.gatewayNamespace()),
		client.MatchingLabels{"gateway.networking.k8s.io/gateway-name": tc.gatewayName()})
	if err != nil {
		// A List failure (permissions, transient API error) must fail the
		// test, not degrade into the caller's no-gateway-pod skip.
		t.Fatalf("failed to list gateway pods in %s: %v", tc.gatewayNamespace(), err)
	}

	for _, pod := range pods.Items {
		for _, container := range pod.Spec.Containers {
			if container.Image != "" {
				return container.Image
			}
		}
	}

	return ""
}

// createBackendTLSStaticBackend deploys a static-200 HTTPS backend plus an
// operator-owned HTTPRoute; trusted=true adds the serving-cert annotation,
// else a self-signed certificate is mounted.
func (tc *GatewayTestCtx) createBackendTLSStaticBackend(t *testing.T, image, name, namespace string, trusted bool) {
	t.Helper()

	ctx := tc.Context()

	serviceMeta := metav1.ObjectMeta{Name: name, Namespace: namespace}
	if trusted {
		serviceMeta.Annotations = map[string]string{
			"service.beta.openshift.io/serving-cert-secret-name": name + "-tls",
		}
	} else {
		certPEM, keyPEM, err := generateSelfSignedCertPEM(
			fmt.Sprintf("%s.%s.svc.cluster.local", name, namespace))
		tc.g.Expect(err).NotTo(HaveOccurred(), "failed to generate the hostile backend certificate")
		tlsSecret := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: name + "-tls", Namespace: namespace},
			Type:       corev1.SecretTypeTLS,
			Data:       map[string][]byte{"tls.crt": certPEM, "tls.key": keyPEM},
		}
		err = tc.Client().Create(ctx, tlsSecret)
		tc.g.Expect(client.IgnoreAlreadyExists(err)).To(Succeed())
	}

	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Spec: appsv1.DeploymentSpec{
			Replicas: &[]int32{1}[0],
			Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": name}},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": name}},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{
						Name:    "server",
						Image:   image,
						Command: []string{"envoy"},
						Args:    []string{"-c", "/etc/envoy/envoy.yaml", "--base-id", "1"},
						Ports:   []corev1.ContainerPort{{Name: "https", ContainerPort: backendTLSPort}},
						VolumeMounts: []corev1.VolumeMount{
							{Name: "config", MountPath: "/etc/envoy", ReadOnly: true},
							{Name: "tls", MountPath: "/etc/tls/private", ReadOnly: true},
						},
						ReadinessProbe: &corev1.Probe{
							ProbeHandler: corev1.ProbeHandler{
								TCPSocket: &corev1.TCPSocketAction{
									Port: intstr.FromInt32(backendTLSPort),
								},
							},
						},
					}},
					Volumes: []corev1.Volume{
						{
							Name: "config",
							VolumeSource: corev1.VolumeSource{
								ConfigMap: &corev1.ConfigMapVolumeSource{
									LocalObjectReference: corev1.LocalObjectReference{Name: backendTLSEnvoyConfigMapName},
								},
							},
						},
						{
							Name: "tls",
							VolumeSource: corev1.VolumeSource{
								Secret: &corev1.SecretVolumeSource{SecretName: name + "-tls"},
							},
						},
					},
				},
			},
		},
	}
	err := tc.Client().Create(ctx, deployment)
	tc.g.Expect(client.IgnoreAlreadyExists(err)).To(Succeed())

	service := &corev1.Service{
		ObjectMeta: serviceMeta,
		Spec: corev1.ServiceSpec{
			Selector: map[string]string{"app": name},
			Ports: []corev1.ServicePort{{
				Name:       "https",
				Port:       backendTLSPort,
				TargetPort: intstr.FromInt32(backendTLSPort),
			}},
		},
	}
	err = tc.Client().Create(ctx, service)
	tc.g.Expect(client.IgnoreAlreadyExists(err)).To(Succeed())

	pathValue := "/" + name
	backendPort := backendTLSPort
	gatewayNamespace := tc.gatewayNamespace()
	route := &gwapiv1.HTTPRoute{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
			// The part-of label makes the route operator-owned.
			Labels: map[string]string{labels.PlatformPartOf: "backend-tls-e2e"},
		},
		Spec: gwapiv1.HTTPRouteSpec{
			CommonRouteSpec: gwapiv1.CommonRouteSpec{
				// The namespace is explicit: an unset one resolves to the
				// route's own namespace, where no gateway exists.
				ParentRefs: []gwapiv1.ParentReference{{
					Name:      gwapiv1.ObjectName(tc.gatewayName()),
					Namespace: (*gwapiv1.Namespace)(&gatewayNamespace),
				}},
			},
			Rules: []gwapiv1.HTTPRouteRule{{
				Matches: []gwapiv1.HTTPRouteMatch{{
					Path: &gwapiv1.HTTPPathMatch{
						Type:  &backendTLSPathType,
						Value: &pathValue,
					},
				}},
				BackendRefs: []gwapiv1.HTTPBackendRef{{
					BackendRef: gwapiv1.BackendRef{
						BackendObjectReference: gwapiv1.BackendObjectReference{
							Name: gwapiv1.ObjectName(name),
							Port: &backendPort,
						},
					},
				}},
			}},
		},
	}
	err = tc.Client().Create(ctx, route)
	tc.g.Expect(client.IgnoreAlreadyExists(err)).To(Succeed())

	// So the result is about the certificate, not a missing endpoint.
	tc.g.Eventually(func(g Gomega) bool {
		ready := &appsv1.Deployment{}
		g.Expect(tc.Client().Get(ctx, types.NamespacedName{
			Name:      name,
			Namespace: namespace,
		}, ready)).To(Succeed())
		return ready.Status.ReadyReplicas > 0
	}).Should(BeTrue(), "backend deployment %s must become ready", name)
}

func (tc *GatewayTestCtx) deleteBackendTLSBackend(t *testing.T, name, namespace string) {
	t.Helper()

	ctx := tc.Context()
	for _, obj := range []client.Object{
		&gwapiv1.HTTPRoute{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace}},
		&corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace}},
		&appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: name + "-tls", Namespace: namespace}},
	} {
		tc.g.Expect(client.IgnoreNotFound(tc.Client().Delete(ctx, obj))).To(Succeed())
	}
}

// kube-auth-proxy accepts the token via TokenReview; unauthenticated
// requests are redirected before reaching the backend.
func (tc *GatewayTestCtx) createBackendTLSTestToken(t *testing.T, namespace string) string {
	t.Helper()

	ctx := tc.Context()

	serviceAccount := &corev1.ServiceAccount{
		ObjectMeta: metav1.ObjectMeta{Name: backendTLSHostileReaderName, Namespace: namespace},
	}
	err := tc.Client().Create(ctx, serviceAccount)
	tc.g.Expect(client.IgnoreAlreadyExists(err)).To(Succeed())

	tokenExpiration := backendTLSTokenExpiration
	tokenRequest := &authenticationv1.TokenRequest{
		Spec: authenticationv1.TokenRequestSpec{
			ExpirationSeconds: &tokenExpiration,
		},
	}
	err = tc.Client().SubResource("token").Create(ctx, serviceAccount, tokenRequest)
	tc.g.Expect(err).NotTo(HaveOccurred(), "failed to request a service account token")

	return tokenRequest.Status.Token
}

// generateSelfSignedCertPEM generates a fresh self-signed certificate and
// returns it PEM-encoded with its key. Not signed by any CA in the operator
// trust bundle — callers decide whether that makes the cert trusted or hostile.
func generateSelfSignedCertPEM(dnsName string) ([]byte, []byte, error) {
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to generate a private key: %w", err)
	}

	template := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: dnsName},
		DNSNames:     []string{dnsName},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
	}
	derBytes, err := x509.CreateCertificate(rand.Reader, &template, &template, &privateKey.PublicKey, privateKey)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create the certificate: %w", err)
	}

	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: derBytes})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(privateKey)})

	return certPEM, keyPEM, nil
}

var backendTLSPathType = gwapiv1.PathMatchPathPrefix
