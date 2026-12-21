//go:build !integration

//nolint:testpackage
package gateway

import (
	"context"
	"testing"

	"github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	k8serr "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/opendatahub-io/opendatahub-operator/v2/api/common"
	infrav1 "github.com/opendatahub-io/opendatahub-operator/v2/api/infrastructure/v1"
	serviceApi "github.com/opendatahub-io/opendatahub-operator/v2/api/services/v1alpha1"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	odhtypes "github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/types"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/metadata/labels"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/fakeclient"
)

const (
	testPEMA = `-----BEGIN CERTIFICATE-----
AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA
AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA
-----END CERTIFICATE-----
`
	testPEMB = `-----BEGIN CERTIFICATE-----
BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB
BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB
-----END CERTIFICATE-----
`
)

func setClusterType(t *testing.T, clusterType string) {
	t.Helper()
	original := cluster.GetClusterInfo()
	cluster.SetClusterInfo(cluster.ClusterInfo{Type: clusterType})
	t.Cleanup(func() { cluster.SetClusterInfo(original) })
}

// Operator-owned (part-of label) HTTPRoute on one of the operator's gateways.
func gatewayRoute(name, namespace string, gatewayName string, backendNamespace, backendName string, backendPort int32) *gwapiv1.HTTPRoute {
	return &gwapiv1.HTTPRoute{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
			Labels:    map[string]string{labels.PlatformPartOf: "test-component"},
		},
		Spec: gwapiv1.HTTPRouteSpec{
			CommonRouteSpec: gwapiv1.CommonRouteSpec{
				ParentRefs: []gwapiv1.ParentReference{{
					Name:      gwapiv1.ObjectName(gatewayName),
					Namespace: (*gwapiv1.Namespace)(&routeGatewayNamespace),
				}},
			},
			Rules: []gwapiv1.HTTPRouteRule{{
				BackendRefs: []gwapiv1.HTTPBackendRef{{
					BackendRef: gwapiv1.BackendRef{
						BackendObjectReference: gwapiv1.BackendObjectReference{
							Name:      gwapiv1.ObjectName(backendName),
							Namespace: (*gwapiv1.Namespace)(&backendNamespace),
							Port:      &backendPort,
						},
					},
				}},
			}},
		},
	}
}

var routeGatewayNamespace = "openshift-ingress"

// backendTLSCRD builds the served BackendTLSPolicy CRD (v1, Established),
// typed so the RESTMapper-based cluster.HasCRD resolves it on the fake client.
func backendTLSCRD() *apiextensionsv1.CustomResourceDefinition {
	return &apiextensionsv1.CustomResourceDefinition{
		ObjectMeta: metav1.ObjectMeta{Name: gvk.BackendTLSPolicyCRDName},
		Spec: apiextensionsv1.CustomResourceDefinitionSpec{
			Group: gvk.BackendTLSPolicy.Group,
			Names: apiextensionsv1.CustomResourceDefinitionNames{
				Plural:   "backendtlspolicies",
				Singular: "backendtlspolicy",
				Kind:     gvk.BackendTLSPolicy.Kind,
			},
			Scope: apiextensionsv1.NamespaceScoped,
			Versions: []apiextensionsv1.CustomResourceDefinitionVersion{{
				Name:    "v1",
				Served:  true,
				Storage: true,
			}},
		},
		Status: apiextensionsv1.CustomResourceDefinitionStatus{
			Conditions: []apiextensionsv1.CustomResourceDefinitionCondition{{
				Type:   apiextensionsv1.Established,
				Status: apiextensionsv1.ConditionTrue,
			}},
		},
	}
}

// The shape Gateway API v1.3 installs (v1alpha3 only).
func backendTLSCRDWithoutV1() *apiextensionsv1.CustomResourceDefinition {
	crd := backendTLSCRD()
	crd.Spec.Versions = []apiextensionsv1.CustomResourceDefinitionVersion{{
		Name:    "v1alpha3",
		Served:  true,
		Storage: true,
	}}
	return crd
}

func TestMergePEM(t *testing.T) {
	t.Run("concatenates distinct bundles", func(t *testing.T) {
		g := gomega.NewWithT(t)
		got := mergePEM(testPEMA, testPEMB)
		g.Expect(got).To(gomega.ContainSubstring("AAAAAAAA"))
		g.Expect(got).To(gomega.ContainSubstring("BBBBBBBB"))
	})

	t.Run("drops duplicate blocks", func(t *testing.T) {
		g := gomega.NewWithT(t)
		got := mergePEM(testPEMA, testPEMB, testPEMA)
		g.Expect(got).To(gomega.Equal(testPEMA + testPEMB))
	})

	t.Run("ignores empty bundles", func(t *testing.T) {
		g := gomega.NewWithT(t)
		got := mergePEM("", testPEMA, "")
		g.Expect(got).To(gomega.Equal(testPEMA))
	})

	t.Run("all empty yields empty", func(t *testing.T) {
		g := gomega.NewWithT(t)
		g.Expect(mergePEM("", "")).To(gomega.Equal(""))
	})
}

func TestBackendTLSPolicyCRDServed(t *testing.T) {
	ctx := context.Background()

	t.Run("served v1 CRD reports true", func(t *testing.T) {
		g := gomega.NewWithT(t)
		cli := setupTestClient().WithObjects(backendTLSCRD()).Build()

		served, err := backendTLSPolicyCRDServed(ctx, cli)
		g.Expect(err).NotTo(gomega.HaveOccurred())
		g.Expect(served).To(gomega.BeTrue())
	})

	t.Run("missing CRD reports false without error", func(t *testing.T) {
		g := gomega.NewWithT(t)
		cli := setupTestClient().Build()

		served, err := backendTLSPolicyCRDServed(ctx, cli)
		g.Expect(err).NotTo(gomega.HaveOccurred())
		g.Expect(served).To(gomega.BeFalse())
	})

	// Gateway API v1.3 installs BackendTLSPolicy as v1alpha3 only. The fake
	// mapper's scheme stands in for discovery, so registering only the
	// v1alpha3 type reproduces that cluster.
	t.Run("v1 not served reports false", func(t *testing.T) {
		g := gomega.NewWithT(t)
		noV1Scheme := runtime.NewScheme()
		g.Expect(apiextensionsv1.AddToScheme(noV1Scheme)).To(gomega.Succeed())
		noV1Scheme.AddKnownTypeWithName(
			schema.GroupVersionKind{Group: gvk.BackendTLSPolicy.Group, Version: "v1alpha3", Kind: gvk.BackendTLSPolicy.Kind},
			&unstructured.Unstructured{},
		)
		cli, err := fakeclient.New(
			fakeclient.WithScheme(noV1Scheme),
			fakeclient.WithObjects(backendTLSCRDWithoutV1()),
		)
		g.Expect(err).NotTo(gomega.HaveOccurred())

		served, err := backendTLSPolicyCRDServed(ctx, cli)
		g.Expect(err).NotTo(gomega.HaveOccurred())
		g.Expect(served).To(gomega.BeFalse())
	})

	// A CRD being deleted must keep the gate closed even while it still
	// serves v1: rendering new policies against it would race the deletion.
	// cluster.HasCRD treats a Terminating CRD as absent.
	t.Run("Terminating v1 CRD reports false", func(t *testing.T) {
		g := gomega.NewWithT(t)
		crd := backendTLSCRD()
		crd.Status.Conditions = append(crd.Status.Conditions, apiextensionsv1.CustomResourceDefinitionCondition{
			Type:   apiextensionsv1.Terminating,
			Status: apiextensionsv1.ConditionTrue,
		})
		cli := setupTestClient().WithObjects(crd).Build()

		served, err := backendTLSPolicyCRDServed(ctx, cli)
		g.Expect(err).NotTo(gomega.HaveOccurred())
		g.Expect(served).To(gomega.BeFalse())
	})
}

func TestFetchServiceCA(t *testing.T) {
	ctx := context.Background()

	t.Run("returns the CA from the gateway namespace ConfigMap on OpenShift", func(t *testing.T) {
		g := gomega.NewWithT(t)
		setClusterType(t, cluster.ClusterTypeOpenShift)

		cm := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: ServiceCAConfigMapName, Namespace: GetGatewayNamespace()},
			Data:       map[string]string{ServiceCAConfigMapKey: testPEMA},
		}
		cli := setupTestClient().WithObjects(cm).Build()

		ca, err := fetchServiceCA(ctx, cli)
		g.Expect(err).NotTo(gomega.HaveOccurred())
		g.Expect(ca).To(gomega.Equal(testPEMA))
	})

	t.Run("skips (empty) on non-OpenShift clusters", func(t *testing.T) {
		g := gomega.NewWithT(t)
		setClusterType(t, cluster.ClusterTypeKubernetes)

		cli := setupTestClient().Build()

		ca, err := fetchServiceCA(ctx, cli)
		g.Expect(err).NotTo(gomega.HaveOccurred())
		g.Expect(ca).To(gomega.Equal(""))
	})

	t.Run("errors when the ConfigMap is missing on OpenShift", func(t *testing.T) {
		g := gomega.NewWithT(t)
		setClusterType(t, cluster.ClusterTypeOpenShift)

		cli := setupTestClient().Build()

		_, err := fetchServiceCA(ctx, cli)
		g.Expect(err).To(gomega.HaveOccurred())
	})
}

func TestFetchPlatformIssuerCA(t *testing.T) {
	ctx := context.Background()

	clusterIssuer := func(secretName string) *unstructured.Unstructured {
		u := &unstructured.Unstructured{}
		u.SetGroupVersionKind(gvk.CertManagerClusterIssuer)
		u.SetName("opendatahub-ca-issuer")
		_ = unstructured.SetNestedField(u.Object, secretName, "spec", "ca", "secretName")
		return u
	}

	namespacedIssuer := func(secretName string) *unstructured.Unstructured {
		u := &unstructured.Unstructured{}
		u.SetGroupVersionKind(gvk.CertManagerIssuer)
		u.SetNamespace(GetGatewayNamespace())
		u.SetName("gateway-issuer")
		_ = unstructured.SetNestedField(u.Object, secretName, "spec", "ca", "secretName")
		return u
	}

	t.Run("resolves a ClusterIssuer CA secret from the cert-manager namespace", func(t *testing.T) {
		g := gomega.NewWithT(t)
		setClusterType(t, cluster.ClusterTypeOpenShift)

		secret := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "opendatahub-ca", Namespace: "cert-manager"},
			Data:       map[string][]byte{"ca.crt": []byte(testPEMB)},
		}
		cli := setupTestClient().WithObjects(clusterIssuer("opendatahub-ca"), secret).Build()

		ca, err := fetchPlatformIssuerCA(ctx, cli, nil)
		g.Expect(err).NotTo(gomega.HaveOccurred())
		g.Expect(ca).To(gomega.Equal(testPEMB))
	})

	t.Run("resolves a namespaced Issuer CA secret from the gateway namespace", func(t *testing.T) {
		g := gomega.NewWithT(t)
		setClusterType(t, cluster.ClusterTypeKubernetes)

		secret := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "gateway-ca", Namespace: GetGatewayNamespace()},
			Data:       map[string][]byte{"ca.crt": []byte(testPEMA)},
		}
		cli := setupTestClient().WithObjects(namespacedIssuer("gateway-ca"), secret).Build()

		certSpec := &infrav1.CertificateSpec{IssuerRef: &infrav1.IssuerRef{Name: "gateway-issuer", Kind: "Issuer"}}
		ca, err := fetchPlatformIssuerCA(ctx, cli, certSpec)
		g.Expect(err).NotTo(gomega.HaveOccurred())
		g.Expect(ca).To(gomega.Equal(testPEMA))
	})

	t.Run("errors on an unsupported issuerRef kind instead of resolving the wrong issuer", func(t *testing.T) {
		g := gomega.NewWithT(t)
		setClusterType(t, cluster.ClusterTypeOpenShift)

		// RHAI_ISSUER_REF_KIND is unvalidated; a typo must fail the
		// reconcile, not silently read the same-named ClusterIssuer.
		secret := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "opendatahub-ca", Namespace: "cert-manager"},
			Data:       map[string][]byte{"ca.crt": []byte(testPEMB)},
		}
		cli := setupTestClient().WithObjects(clusterIssuer("opendatahub-ca"), secret).Build()

		certSpec := &infrav1.CertificateSpec{IssuerRef: &infrav1.IssuerRef{Name: "opendatahub-ca-issuer", Kind: "issuer"}}
		ca, err := fetchPlatformIssuerCA(ctx, cli, certSpec)
		g.Expect(err).To(gomega.HaveOccurred())
		g.Expect(ca).To(gomega.Equal(""))
	})

	t.Run("skips (empty) when the issuer does not exist", func(t *testing.T) {
		g := gomega.NewWithT(t)
		setClusterType(t, cluster.ClusterTypeOpenShift)

		cli := setupTestClient().Build()

		ca, err := fetchPlatformIssuerCA(ctx, cli, nil)
		g.Expect(err).NotTo(gomega.HaveOccurred())
		g.Expect(ca).To(gomega.Equal(""))
	})

	t.Run("skips (empty) when the CA secret is missing", func(t *testing.T) {
		g := gomega.NewWithT(t)
		setClusterType(t, cluster.ClusterTypeOpenShift)

		cli := setupTestClient().WithObjects(clusterIssuer("opendatahub-ca")).Build()

		ca, err := fetchPlatformIssuerCA(ctx, cli, nil)
		g.Expect(err).NotTo(gomega.HaveOccurred())
		g.Expect(ca).To(gomega.Equal(""))
	})

	t.Run("fails when the CA Secret read errors for another reason", func(t *testing.T) {
		g := gomega.NewWithT(t)
		setClusterType(t, cluster.ClusterTypeOpenShift)

		// A Forbidden or timeout is not "no PKI": returning an empty CA here
		// would deploy a reduced trust bundle.
		cli := setupTestClient().
			WithObjects(clusterIssuer("opendatahub-ca")).
			WithInterceptorFuncs(interceptor.Funcs{
				Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
					if _, ok := obj.(*corev1.Secret); ok {
						return k8serr.NewForbidden(schema.GroupResource{Resource: "secrets"}, "denied", nil)
					}
					return c.Get(ctx, key, obj, opts...)
				},
			}).
			Build()

		ca, err := fetchPlatformIssuerCA(ctx, cli, nil)
		g.Expect(err).To(gomega.HaveOccurred())
		g.Expect(ca).To(gomega.Equal(""))
	})
}

func TestIsPlatformIssuerCASecret(t *testing.T) {
	ctx := context.Background()

	clusterIssuer := func(secretName string) *unstructured.Unstructured {
		u := &unstructured.Unstructured{}
		u.SetGroupVersionKind(gvk.CertManagerClusterIssuer)
		u.SetName("opendatahub-ca-issuer")
		_ = unstructured.SetNestedField(u.Object, secretName, "spec", "ca", "secretName")
		return u
	}

	namespacedIssuer := func(secretName string) *unstructured.Unstructured {
		u := &unstructured.Unstructured{}
		u.SetGroupVersionKind(gvk.CertManagerIssuer)
		u.SetNamespace(GetGatewayNamespace())
		u.SetName("gateway-issuer")
		_ = unstructured.SetNestedField(u.Object, secretName, "spec", "ca", "secretName")
		return u
	}

	gatewayConfigDefault := &serviceApi.GatewayConfig{
		ObjectMeta: metav1.ObjectMeta{Name: serviceApi.GatewayConfigName},
	}
	gatewayConfigNamespacedIssuer := &serviceApi.GatewayConfig{
		ObjectMeta: metav1.ObjectMeta{Name: serviceApi.GatewayConfigName},
		Spec: serviceApi.GatewayConfigSpec{
			Certificate: &infrav1.CertificateSpec{IssuerRef: &infrav1.IssuerRef{Name: "gateway-issuer", Kind: "Issuer"}},
		},
	}

	t.Run("matches the resolved ClusterIssuer CA secret in the cert-manager namespace", func(t *testing.T) {
		g := gomega.NewWithT(t)
		setClusterType(t, cluster.ClusterTypeOpenShift)

		cli := setupTestClient().WithObjects(gatewayConfigDefault, clusterIssuer("opendatahub-ca")).Build()
		secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "opendatahub-ca", Namespace: "cert-manager"}}

		g.Expect(isPlatformIssuerCASecret(ctx, cli, secret)).To(gomega.BeTrue())
	})

	t.Run("matches the resolved namespaced Issuer CA secret in the gateway namespace", func(t *testing.T) {
		g := gomega.NewWithT(t)
		setClusterType(t, cluster.ClusterTypeKubernetes)

		cli := setupTestClient().WithObjects(gatewayConfigNamespacedIssuer, namespacedIssuer("gateway-ca")).Build()
		secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "gateway-ca", Namespace: GetGatewayNamespace()}}

		g.Expect(isPlatformIssuerCASecret(ctx, cli, secret)).To(gomega.BeTrue())
	})

	t.Run("does not match the resolved secret name in the wrong namespace", func(t *testing.T) {
		g := gomega.NewWithT(t)
		setClusterType(t, cluster.ClusterTypeOpenShift)

		cli := setupTestClient().WithObjects(gatewayConfigDefault, clusterIssuer("opendatahub-ca")).Build()
		secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "opendatahub-ca", Namespace: "wrong-ns"}}

		g.Expect(isPlatformIssuerCASecret(ctx, cli, secret)).To(gomega.BeFalse())
	})

	t.Run("does not match an unrelated secret", func(t *testing.T) {
		g := gomega.NewWithT(t)
		setClusterType(t, cluster.ClusterTypeOpenShift)

		cli := setupTestClient().WithObjects(gatewayConfigDefault, clusterIssuer("opendatahub-ca")).Build()
		secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "unrelated-secret", Namespace: "cert-manager"}}

		g.Expect(isPlatformIssuerCASecret(ctx, cli, secret)).To(gomega.BeFalse())
	})

	t.Run("returns false when the issuer does not exist", func(t *testing.T) {
		g := gomega.NewWithT(t)
		setClusterType(t, cluster.ClusterTypeOpenShift)

		cli := setupTestClient().WithObjects(gatewayConfigDefault).Build()
		secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "opendatahub-ca", Namespace: "cert-manager"}}

		g.Expect(isPlatformIssuerCASecret(ctx, cli, secret)).To(gomega.BeFalse())
	})

	t.Run("returns false when no GatewayConfig exists", func(t *testing.T) {
		g := gomega.NewWithT(t)
		setClusterType(t, cluster.ClusterTypeOpenShift)

		cli := setupTestClient().WithObjects(clusterIssuer("opendatahub-ca")).Build()
		secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "opendatahub-ca", Namespace: "cert-manager"}}

		g.Expect(isPlatformIssuerCASecret(ctx, cli, secret)).To(gomega.BeFalse())
	})
}

func TestBackendServicePortsChanged(t *testing.T) {
	// No t.Parallel: setClusterType flips process-global cluster info, which
	// parallel top-level tests would observe mid-flip.
	setClusterType(t, cluster.ClusterTypeOpenShift)

	gatewayNS := GetGatewayNamespace()
	appsNamespace := cluster.GetApplicationNamespace()

	multiPortService := func(namespace string, portNames ...string) *corev1.Service {
		ports := make([]corev1.ServicePort, 0, len(portNames))
		for i, name := range portNames {
			ports = append(ports, corev1.ServicePort{Name: name, Port: int32(8080 + i), Protocol: corev1.ProtocolTCP})
		}
		return &corev1.Service{
			ObjectMeta: metav1.ObjectMeta{Name: "backend-svc", Namespace: namespace},
			Spec:       corev1.ServiceSpec{Ports: ports},
		}
	}

	tests := []struct {
		name      string
		eventFunc func(p predicate.Predicate) bool
		expected  bool
	}{
		{
			name: "update renaming a port fires",
			eventFunc: func(p predicate.Predicate) bool {
				return p.Update(event.UpdateEvent{
					ObjectOld: multiPortService(appsNamespace, "https", "web"),
					ObjectNew: multiPortService(appsNamespace, "web-secure", "web"),
				})
			},
			expected: true,
		},
		{
			name: "update adding a port fires",
			eventFunc: func(p predicate.Predicate) bool {
				return p.Update(event.UpdateEvent{
					ObjectOld: multiPortService(appsNamespace, "https"),
					ObjectNew: multiPortService(appsNamespace, "https", "metrics"),
				})
			},
			expected: true,
		},
		{
			name: "update removing a port fires",
			eventFunc: func(p predicate.Predicate) bool {
				return p.Update(event.UpdateEvent{
					ObjectOld: multiPortService(appsNamespace, "https", "metrics"),
					ObjectNew: multiPortService(appsNamespace, "https"),
				})
			},
			expected: true,
		},
		{
			name: "update changing a port's protocol to non-TCP fires",
			eventFunc: func(p predicate.Predicate) bool {
				oldSvc := multiPortService(gatewayNS, "https")
				newSvc := multiPortService(gatewayNS, "https")
				newSvc.Spec.Ports[0].Protocol = corev1.ProtocolUDP
				return p.Update(event.UpdateEvent{ObjectOld: oldSvc, ObjectNew: newSvc})
			},
			expected: true,
		},
		{
			name: "update crossing the one-port boundary via a non-TCP port fires",
			eventFunc: func(p predicate.Predicate) bool {
				oldSvc := multiPortService(appsNamespace, "https")
				newSvc := multiPortService(appsNamespace, "https")
				newSvc.Spec.Ports = append(newSvc.Spec.Ports, corev1.ServicePort{
					Name:       "udp-metrics",
					Port:       9090,
					Protocol:   corev1.ProtocolUDP,
					TargetPort: intstr.FromInt32(9090),
				})
				return p.Update(event.UpdateEvent{ObjectOld: oldSvc, ObjectNew: newSvc})
			},
			expected: true,
		},
		{
			name: "update adding a non-TCP port to a multi-port Service does not fire",
			eventFunc: func(p predicate.Predicate) bool {
				oldSvc := multiPortService(appsNamespace, "https", "metrics")
				newSvc := multiPortService(appsNamespace, "https", "metrics")
				newSvc.Spec.Ports = append(newSvc.Spec.Ports, corev1.ServicePort{
					Name:       "udp-metrics",
					Port:       9090,
					Protocol:   corev1.ProtocolUDP,
					TargetPort: intstr.FromInt32(9090),
				})
				return p.Update(event.UpdateEvent{ObjectOld: oldSvc, ObjectNew: newSvc})
			},
			expected: false,
		},
		{
			name: "update crossing the one-port boundary downward via a non-TCP port fires",
			eventFunc: func(p predicate.Predicate) bool {
				oldSvc := multiPortService(appsNamespace, "https")
				oldSvc.Spec.Ports = append(oldSvc.Spec.Ports, corev1.ServicePort{
					Name:       "udp-metrics",
					Port:       9090,
					Protocol:   corev1.ProtocolUDP,
					TargetPort: intstr.FromInt32(9090),
				})
				newSvc := multiPortService(appsNamespace, "https")
				return p.Update(event.UpdateEvent{ObjectOld: oldSvc, ObjectNew: newSvc})
			},
			expected: true,
		},
		{
			name: "update changing only a non-port field does not fire",
			eventFunc: func(p predicate.Predicate) bool {
				oldSvc := multiPortService(appsNamespace, "https", "web")
				newSvc := multiPortService(appsNamespace, "https", "web")
				newSvc.Labels = map[string]string{"changed": "true"}
				newSvc.Spec.ClusterIP = "10.10.10.10"
				return p.Update(event.UpdateEvent{ObjectOld: oldSvc, ObjectNew: newSvc})
			},
			expected: false,
		},
		{
			name: "update outside the allowed namespaces does not fire",
			eventFunc: func(p predicate.Predicate) bool {
				return p.Update(event.UpdateEvent{
					ObjectOld: multiPortService("user-namespace", "https"),
					ObjectNew: multiPortService("user-namespace", "web-secure"),
				})
			},
			expected: false,
		},
		{
			name: "create in an allowed namespace fires",
			eventFunc: func(p predicate.Predicate) bool {
				return p.Create(event.CreateEvent{Object: multiPortService(appsNamespace, "https")})
			},
			expected: true,
		},
		{
			name: "delete in an allowed namespace fires",
			eventFunc: func(p predicate.Predicate) bool {
				return p.Delete(event.DeleteEvent{Object: multiPortService(gatewayNS, "https")})
			},
			expected: true,
		},
		{
			name: "create outside the allowed namespaces does not fire",
			eventFunc: func(p predicate.Predicate) bool {
				return p.Create(event.CreateEvent{Object: multiPortService("user-namespace", "https")})
			},
			expected: false,
		},
		{
			name: "unstructured update with a port rename fires",
			eventFunc: func(p predicate.Predicate) bool {
				toUnstructured := func(svc *corev1.Service) *unstructured.Unstructured {
					u := &unstructured.Unstructured{}
					converted, err := runtime.DefaultUnstructuredConverter.ToUnstructured(svc)
					if err != nil {
						panic(err)
					}
					u.Object = converted
					u.SetGroupVersionKind(gvk.Service)
					return u
				}
				return p.Update(event.UpdateEvent{
					ObjectOld: toUnstructured(multiPortService(appsNamespace, "https")),
					ObjectNew: toUnstructured(multiPortService(appsNamespace, "renamed")),
				})
			},
			expected: true,
		},
	}

	// No subtest t.Parallel either: the cases read the cluster-type global
	// flipped above, so they must not interleave with parallel top-level tests.
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			g := gomega.NewWithT(t)

			g.Expect(tc.eventFunc(backendServicePortsChanged())).To(gomega.Equal(tc.expected))
		})
	}
}

func TestEnumerateBackendTLSTargets(t *testing.T) {
	ctx := context.Background()
	defaultGateway := GetDefaultGatewayName()
	appsNamespace := cluster.GetApplicationNamespace()

	t.Run("collects Service backends of operator-owned routes in allowed namespaces", func(t *testing.T) {
		g := gomega.NewWithT(t)

		route := gatewayRoute("dashboard-route", appsNamespace, defaultGateway, appsNamespace, "rhods-dashboard", 8443)
		cli := setupTestClient().WithObjects(route).Build()

		backends, err := enumerateBackendTLSTargets(ctx, cli, []string{defaultGateway})
		g.Expect(err).NotTo(gomega.HaveOccurred())
		g.Expect(backends).To(gomega.HaveLen(1))
		g.Expect(backends[0].Namespace).To(gomega.Equal(appsNamespace))
		g.Expect(backends[0].Name).To(gomega.Equal("rhods-dashboard"))
		g.Expect(backends[0].Ports).To(gomega.ConsistOf(int32(8443)))
	})

	t.Run("collects gateway-namespace backends", func(t *testing.T) {
		g := gomega.NewWithT(t)

		route := gatewayRoute("callback-route", GetGatewayNamespace(), defaultGateway, GetGatewayNamespace(), "kube-auth-proxy", 8443)
		cli := setupTestClient().WithObjects(route).Build()

		backends, err := enumerateBackendTLSTargets(ctx, cli, []string{defaultGateway})
		g.Expect(err).NotTo(gomega.HaveOccurred())
		g.Expect(backends).To(gomega.HaveLen(1))
		g.Expect(backends[0].Namespace).To(gomega.Equal(GetGatewayNamespace()))
		g.Expect(backends[0].Name).To(gomega.Equal("kube-auth-proxy"))
		g.Expect(backends[0].Ports).To(gomega.ConsistOf(int32(8443)))
	})

	t.Run("excludes foreign routes without the platform part-of label", func(t *testing.T) {
		g := gomega.NewWithT(t)

		foreign := gatewayRoute("user-app", appsNamespace, defaultGateway, appsNamespace, "user-svc", 443)
		foreign.Labels = map[string]string{"app": "user"}
		cli := setupTestClient().WithObjects(foreign).Build()

		backends, err := enumerateBackendTLSTargets(ctx, cli, []string{defaultGateway})
		g.Expect(err).NotTo(gomega.HaveOccurred())
		g.Expect(backends).To(gomega.BeEmpty())
	})

	t.Run("excludes labeled routes from namespaces the operator does not manage", func(t *testing.T) {
		g := gomega.NewWithT(t)

		forged := gatewayRoute("forged-route", "user-namespace", defaultGateway, "user-namespace", "user-svc", 443)
		cli := setupTestClient().WithObjects(forged).Build()

		backends, err := enumerateBackendTLSTargets(ctx, cli, []string{defaultGateway})
		g.Expect(err).NotTo(gomega.HaveOccurred())
		g.Expect(backends).To(gomega.BeEmpty())
	})

	t.Run("excludes backends outside the allowed namespaces", func(t *testing.T) {
		g := gomega.NewWithT(t)

		route := gatewayRoute("module-route", appsNamespace, defaultGateway, "rhoai-model-registries", "model-catalog", 8443)
		cli := setupTestClient().WithObjects(route).Build()

		backends, err := enumerateBackendTLSTargets(ctx, cli, []string{defaultGateway})
		g.Expect(err).NotTo(gomega.HaveOccurred())
		g.Expect(backends).To(gomega.BeEmpty())
	})

	t.Run("excludes routes attached to other gateways or non-Gateway kinds", func(t *testing.T) {
		g := gomega.NewWithT(t)

		otherGateway := gatewayRoute("other-gw-route", appsNamespace, "some-other-gateway", appsNamespace, "rhods-dashboard", 8443)
		wrongKind := gatewayRoute("wrong-kind-route", appsNamespace, defaultGateway, appsNamespace, "rhods-dashboard", 8443)
		notGateway := "NotGateway"
		wrongKind.Spec.ParentRefs[0].Kind = (*gwapiv1.Kind)(&notGateway)
		cli := setupTestClient().WithObjects(otherGateway, wrongKind).Build()

		backends, err := enumerateBackendTLSTargets(ctx, cli, []string{defaultGateway})
		g.Expect(err).NotTo(gomega.HaveOccurred())
		g.Expect(backends).To(gomega.BeEmpty())
	})

	t.Run("excludes routes whose parentRef leaves the namespace unset", func(t *testing.T) {
		g := gomega.NewWithT(t)

		// Gateway API resolves an unset parentRef namespace to the route's
		// own namespace: such a route in the applications namespace never
		// attaches to the operator's gateway and must not pull a policy in.
		implicit := gatewayRoute("implicit-ns-route", appsNamespace, defaultGateway, appsNamespace, "implicit-dashboard", 8443)
		implicit.Spec.ParentRefs[0].Namespace = nil
		explicit := gatewayRoute("explicit-ns-route", appsNamespace, defaultGateway, appsNamespace, "rhods-dashboard", 8443)
		cli := setupTestClient().WithObjects(implicit, explicit).Build()

		backends, err := enumerateBackendTLSTargets(ctx, cli, []string{defaultGateway})
		g.Expect(err).NotTo(gomega.HaveOccurred())
		g.Expect(backends).To(gomega.HaveLen(1))
		g.Expect(backends[0].Name).To(gomega.Equal("rhods-dashboard"))
	})

	t.Run("lists only in the allowed namespaces", func(t *testing.T) {
		g := gomega.NewWithT(t)

		route := gatewayRoute("dashboard-route", appsNamespace, defaultGateway, appsNamespace, "rhods-dashboard", 8443)
		var listedNamespaces []string
		cli := setupTestClient().
			WithObjects(route).
			WithInterceptorFuncs(interceptor.Funcs{
				List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
					if _, isRouteList := list.(*gwapiv1.HTTPRouteList); isRouteList {
						listOpts := &client.ListOptions{}
						for _, opt := range opts {
							opt.ApplyToList(listOpts)
						}
						if listOpts.Namespace != "" {
							listedNamespaces = append(listedNamespaces, listOpts.Namespace)
						}
					}
					return c.List(ctx, list, opts...)
				},
			}).
			Build()

		backends, err := enumerateBackendTLSTargets(ctx, cli, []string{defaultGateway})
		g.Expect(err).NotTo(gomega.HaveOccurred())
		g.Expect(backends).To(gomega.HaveLen(1))
		g.Expect(listedNamespaces).To(gomega.ConsistOf(GetGatewayNamespace(), appsNamespace),
			"the read scope must be explicit at the call site, not inherited from the cache configuration")
	})

	t.Run("deduplicates backends referenced by multiple routes and merges ports", func(t *testing.T) {
		g := gomega.NewWithT(t)

		first := gatewayRoute("route-a", GetGatewayNamespace(), defaultGateway, appsNamespace, "rhods-dashboard", 8443)
		second := gatewayRoute("route-b", appsNamespace, defaultGateway, appsNamespace, "rhods-dashboard", 8443)
		third := gatewayRoute("route-c", appsNamespace, defaultGateway, appsNamespace, "rhods-dashboard", 8943)
		cli := setupTestClient().WithObjects(first, second, third).Build()

		backends, err := enumerateBackendTLSTargets(ctx, cli, []string{defaultGateway})
		g.Expect(err).NotTo(gomega.HaveOccurred())
		g.Expect(backends).To(gomega.HaveLen(1))
		g.Expect(backends[0].Ports).To(gomega.ConsistOf(int32(8443), int32(8943)))
	})

	t.Run("excludes non-Service backend references", func(t *testing.T) {
		g := gomega.NewWithT(t)

		route := gatewayRoute("weird-route", appsNamespace, defaultGateway, appsNamespace, "some-backend", 8443)
		otherKind := "ServiceImport"
		route.Spec.Rules[0].BackendRefs[0].Kind = (*gwapiv1.Kind)(&otherKind)
		cli := setupTestClient().WithObjects(route).Build()

		backends, err := enumerateBackendTLSTargets(ctx, cli, []string{defaultGateway})
		g.Expect(err).NotTo(gomega.HaveOccurred())
		g.Expect(backends).To(gomega.BeEmpty())
	})

	t.Run("no routes yields empty without error", func(t *testing.T) {
		g := gomega.NewWithT(t)

		cli := setupTestClient().Build()

		backends, err := enumerateBackendTLSTargets(ctx, cli, []string{defaultGateway})
		g.Expect(err).NotTo(gomega.HaveOccurred())
		g.Expect(backends).To(gomega.BeEmpty())
	})
}

func TestCreateBackendTLSPolicies(t *testing.T) {
	ctx := context.Background()
	defaultGateway := GetDefaultGatewayName()
	appsNamespace := cluster.GetApplicationNamespace()

	newRequest := func(cli client.Client) *odhtypes.ReconciliationRequest {
		return &odhtypes.ReconciliationRequest{
			Client:   cli,
			Instance: &serviceApi.GatewayConfig{ObjectMeta: metav1.ObjectMeta{Name: "default-gateway"}},
		}
	}

	t.Run("skips rendering when the BackendTLSPolicy CRD is not served", func(t *testing.T) {
		g := gomega.NewWithT(t)
		setClusterType(t, cluster.ClusterTypeOpenShift)

		route := gatewayRoute("callback-route", GetGatewayNamespace(), defaultGateway, GetGatewayNamespace(), "kube-auth-proxy", 8443)
		cm := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: ServiceCAConfigMapName, Namespace: GetGatewayNamespace()},
			Data:       map[string]string{ServiceCAConfigMapKey: testPEMA},
		}
		cli := setupTestClient().WithObjects(route, cm).Build()
		rr := newRequest(cli)

		g.Expect(createBackendTLSPolicies(ctx, rr)).To(gomega.Succeed())
		g.Expect(rr.Resources).To(gomega.BeEmpty())
	})

	t.Run("skips rendering when no trust bundle can be assembled", func(t *testing.T) {
		g := gomega.NewWithT(t)
		setClusterType(t, cluster.ClusterTypeKubernetes)

		// Resolve the gateway name for the cluster type and drop the hardcoded
		// parentRef namespace so the route attaches; an unattached route would
		// take the no-backends path and pass vacuously.
		route := gatewayRoute("callback-route", GetGatewayNamespace(), GetDefaultGatewayName(), GetGatewayNamespace(), "kube-auth-proxy", 8443)
		route.Spec.ParentRefs[0].Namespace = nil
		cli := setupTestClient().WithObjects(backendTLSCRD(), route).Build()
		rr := newRequest(cli)

		backends, err := enumerateBackendTLSTargets(ctx, cli, []string{GetDefaultGatewayName()})
		g.Expect(err).NotTo(gomega.HaveOccurred())
		g.Expect(backends).To(gomega.HaveLen(1),
			"the route must be enumerated, so the empty bundle — not an empty backend set — is what skips rendering")

		g.Expect(createBackendTLSPolicies(ctx, rr)).To(gomega.Succeed())
		g.Expect(rr.Resources).To(gomega.BeEmpty())

		artifacts, recorded := backendTLSDesiredArtifacts(rr)
		g.Expect(recorded).To(gomega.BeTrue(),
			"an unusable bundle must record a preservation state so deployed artifacts are not collected")
		g.Expect(artifacts.Preserve).To(gomega.BeTrue(),
			"an unusable bundle preserves the deployed artifacts")
		g.Expect(artifacts.Policies).To(gomega.BeEmpty(),
			"nothing is desired, only preserved")
	})

	t.Run("fails instead of deploying a reduced bundle when the platform CA Secret read fails", func(t *testing.T) {
		g := gomega.NewWithT(t)
		setClusterType(t, cluster.ClusterTypeOpenShift)

		route := gatewayRoute("callback-route", GetGatewayNamespace(), defaultGateway, GetGatewayNamespace(), "kube-auth-proxy", 8443)
		cm := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: ServiceCAConfigMapName, Namespace: GetGatewayNamespace()},
			Data:       map[string]string{ServiceCAConfigMapKey: testPEMA},
		}
		issuer := &unstructured.Unstructured{}
		issuer.SetGroupVersionKind(gvk.CertManagerIssuer)
		issuer.SetNamespace(GetGatewayNamespace())
		issuer.SetName("gateway-issuer")
		_ = unstructured.SetNestedField(issuer.Object, "gateway-ca", "spec", "ca", "secretName")
		cli := setupTestClient().
			WithObjects(backendTLSCRD(), route, cm, issuer).
			WithInterceptorFuncs(interceptor.Funcs{
				Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
					if _, ok := obj.(*corev1.Secret); ok {
						return k8serr.NewForbidden(schema.GroupResource{Resource: "secrets"}, "denied", nil)
					}
					return c.Get(ctx, key, obj, opts...)
				},
			}).
			Build()
		rr := newRequest(cli)
		gatewayConfig, ok := rr.Instance.(*serviceApi.GatewayConfig)
		g.Expect(ok).To(gomega.BeTrue())
		gatewayConfig.Spec.Certificate = &infrav1.CertificateSpec{
			IssuerRef: &infrav1.IssuerRef{Name: "gateway-issuer", Kind: "Issuer"},
		}

		// The service CA alone would assemble a bundle; deploying it without
		// the platform issuer CA would stop trusting platform-signed backends.
		err := createBackendTLSPolicies(ctx, rr)
		g.Expect(err).To(gomega.HaveOccurred())
		g.Expect(rr.Resources).To(gomega.BeEmpty(), "no reduced bundle may be deployed on a failed platform CA read")
	})

	t.Run("renders a shared bundle ConfigMap and per-port policies for multi-port services", func(t *testing.T) {
		g := gomega.NewWithT(t)
		setClusterType(t, cluster.ClusterTypeOpenShift)

		route := gatewayRoute("callback-route", GetGatewayNamespace(), defaultGateway, GetGatewayNamespace(), "kube-auth-proxy", 8443)
		cm := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: ServiceCAConfigMapName, Namespace: GetGatewayNamespace()},
			Data:       map[string]string{ServiceCAConfigMapKey: testPEMA},
		}
		service := &corev1.Service{
			ObjectMeta: metav1.ObjectMeta{Name: "kube-auth-proxy", Namespace: GetGatewayNamespace()},
			Spec: corev1.ServiceSpec{
				Ports: []corev1.ServicePort{
					{Name: "https", Port: 8443},
					{Name: "metrics", Port: 9000},
				},
			},
		}
		cli := setupTestClient().WithObjects(backendTLSCRD(), route, cm, service).Build()
		rr := newRequest(cli)

		g.Expect(createBackendTLSPolicies(ctx, rr)).To(gomega.Succeed())
		g.Expect(rr.Resources).To(gomega.HaveLen(2))

		bundle := &corev1.ConfigMap{}
		g.Expect(rr.Resources[0].GetKind()).To(gomega.Equal("ConfigMap"))
		g.Expect(runtime.DefaultUnstructuredConverter.FromUnstructured(rr.Resources[0].Object, bundle)).To(gomega.Succeed())
		g.Expect(bundle.Name).To(gomega.Equal(BackendTLSCABundleConfigMapName))
		g.Expect(bundle.Namespace).To(gomega.Equal(GetGatewayNamespace()))
		g.Expect(bundle.Data).To(gomega.HaveKeyWithValue(BackendTLSCABundleConfigMapKey, testPEMA))

		policy := &gwapiv1.BackendTLSPolicy{}
		g.Expect(runtime.DefaultUnstructuredConverter.FromUnstructured(rr.Resources[1].Object, policy)).To(gomega.Succeed())
		g.Expect(policy.Name).To(gomega.Equal("kube-auth-proxy.https"))
		g.Expect(policy.Spec.TargetRefs).To(gomega.HaveLen(1))
		g.Expect(policy.Spec.TargetRefs[0].SectionName).NotTo(gomega.BeNil())
		g.Expect(string(*policy.Spec.TargetRefs[0].SectionName)).To(gomega.Equal("https"))
		g.Expect(string(policy.Spec.Validation.CACertificateRefs[0].Name)).To(gomega.Equal(BackendTLSCABundleConfigMapName))

		// Ownership is applied by the deploy action for owned GVKs.
		g.Expect(bundle.GetOwnerReferences()).To(gomega.BeEmpty())
		g.Expect(policy.GetOwnerReferences()).To(gomega.BeEmpty())
	})

	t.Run("renders one service-wide policy for single-port services across namespaces", func(t *testing.T) {
		g := gomega.NewWithT(t)
		setClusterType(t, cluster.ClusterTypeOpenShift)

		gatewayRouteObj := gatewayRoute("callback-route", GetGatewayNamespace(), defaultGateway, GetGatewayNamespace(), "kube-auth-proxy", 8443)
		dashboardRoute := gatewayRoute("dashboard-route", appsNamespace, defaultGateway, appsNamespace, "rhods-dashboard", 8443)
		cm := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: ServiceCAConfigMapName, Namespace: GetGatewayNamespace()},
			Data:       map[string]string{ServiceCAConfigMapKey: testPEMA},
		}
		dashboardService := &corev1.Service{
			ObjectMeta: metav1.ObjectMeta{Name: "rhods-dashboard", Namespace: appsNamespace},
			Spec:       corev1.ServiceSpec{Ports: []corev1.ServicePort{{Name: "https", Port: 8443}}},
		}
		cli := setupTestClient().WithObjects(backendTLSCRD(), gatewayRouteObj, dashboardRoute, cm, dashboardService).Build()
		rr := newRequest(cli)

		g.Expect(createBackendTLSPolicies(ctx, rr)).To(gomega.Succeed())
		// Two bundle ConfigMaps (one per namespace) + two policies.
		g.Expect(rr.Resources).To(gomega.HaveLen(4))

		names := make([]string, 0, 4)
		for _, res := range rr.Resources {
			names = append(names, res.GetNamespace()+"/"+res.GetName())
		}
		g.Expect(names).To(gomega.ConsistOf(
			GetGatewayNamespace()+"/"+BackendTLSCABundleConfigMapName,
			appsNamespace+"/"+BackendTLSCABundleConfigMapName,
			GetGatewayNamespace()+"/kube-auth-proxy",
			appsNamespace+"/rhods-dashboard",
		))
	})

	t.Run("includes additional ingress gateways in the enumeration", func(t *testing.T) {
		g := gomega.NewWithT(t)
		setClusterType(t, cluster.ClusterTypeOpenShift)

		route := gatewayRoute("ingress-route", GetGatewayNamespace(), "extra-ingress", GetGatewayNamespace(), "extra-proxy", 8443)
		cm := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: ServiceCAConfigMapName, Namespace: GetGatewayNamespace()},
			Data:       map[string]string{ServiceCAConfigMapKey: testPEMA},
		}
		cli := setupTestClient().WithObjects(backendTLSCRD(), route, cm).Build()
		rr := newRequest(cli)
		gatewayConfig, ok := rr.Instance.(*serviceApi.GatewayConfig)
		g.Expect(ok).To(gomega.BeTrue())
		gatewayConfig.Spec.AdditionalIngresses = []serviceApi.AdditionalIngress{
			{Name: "extra-ingress", Hostname: "extra.example.com"},
		}

		g.Expect(createBackendTLSPolicies(ctx, rr)).To(gomega.Succeed())
		g.Expect(rr.Resources).To(gomega.HaveLen(2))
		g.Expect(rr.Resources[1].GetName()).To(gomega.Equal("extra-proxy"))
	})
}

// TestBackendTLSArtifactCollection covers the backend TLS action and the
// garbage collector: artifacts the latest reconcile no longer renders must
// become collectable without a GatewayConfig generation bump.
func TestBackendTLSArtifactCollection(t *testing.T) {
	ctx := context.Background()
	defaultGateway := GetDefaultGatewayName()

	artifact := func(kind schema.GroupVersionKind, namespace, name string) unstructured.Unstructured {
		obj := unstructured.Unstructured{}
		obj.SetGroupVersionKind(kind)
		obj.SetNamespace(namespace)
		obj.SetName(name)

		return obj
	}

	t.Run("keeps rendered artifacts and collects the rest", func(t *testing.T) {
		g := gomega.NewWithT(t)
		setClusterType(t, cluster.ClusterTypeOpenShift)

		route := gatewayRoute("callback-route", GetGatewayNamespace(), defaultGateway, GetGatewayNamespace(), "kube-auth-proxy", 8443)
		cm := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: ServiceCAConfigMapName, Namespace: GetGatewayNamespace()},
			Data:       map[string]string{ServiceCAConfigMapKey: testPEMA},
		}
		service := &corev1.Service{
			ObjectMeta: metav1.ObjectMeta{Name: "kube-auth-proxy", Namespace: GetGatewayNamespace()},
			Spec:       corev1.ServiceSpec{Ports: []corev1.ServicePort{{Name: "https", Port: 8443}}},
		}
		cli := setupTestClient().WithObjects(backendTLSCRD(), route, cm, service).Build()
		rr := &odhtypes.ReconciliationRequest{
			Client:   cli,
			Instance: &serviceApi.GatewayConfig{ObjectMeta: metav1.ObjectMeta{Name: "default-gateway"}},
		}

		g.Expect(createBackendTLSPolicies(ctx, rr)).To(gomega.Succeed())

		for _, test := range []struct {
			name        string
			kind        schema.GroupVersionKind
			namespace   string
			artifact    string
			collectable bool
			reason      string
		}{
			{
				name: "rendered policy", kind: gvk.BackendTLSPolicy, namespace: GetGatewayNamespace(),
				artifact: "kube-auth-proxy", collectable: false, reason: "a policy the latest route enumeration still implies must survive",
			},
			{
				name: "policy of a removed route", kind: gvk.BackendTLSPolicy, namespace: cluster.GetApplicationNamespace(),
				artifact: "backend-tls-trusted", collectable: true, reason: "no route references this backend any more",
			},
			{
				name: "rendered bundle", kind: gvk.ConfigMap, namespace: GetGatewayNamespace(),
				artifact: BackendTLSCABundleConfigMapName, collectable: false, reason: "the bundle backs a rendered policy",
			},
			{
				name: "bundle of a namespace without backends", kind: gvk.ConfigMap, namespace: cluster.GetApplicationNamespace(),
				artifact: BackendTLSCABundleConfigMapName, collectable: true, reason: "no policy in that namespace references it",
			},
			{
				name: "unrelated ConfigMap", kind: gvk.ConfigMap, namespace: GetGatewayNamespace(),
				artifact: ServiceCAConfigMapName, collectable: false, reason: "the action must not touch ConfigMaps it does not own",
			},
		} {
			t.Run(test.name, func(t *testing.T) {
				g := gomega.NewWithT(t)
				collectable, err := gatewayResourceCollectable(rr, artifact(test.kind, test.namespace, test.artifact))
				g.Expect(err).NotTo(gomega.HaveOccurred())
				g.Expect(collectable).To(gomega.Equal(test.collectable), test.reason)
			})
		}
	})

	t.Run("collects every artifact when no route is left", func(t *testing.T) {
		g := gomega.NewWithT(t)
		setClusterType(t, cluster.ClusterTypeOpenShift)

		cli := setupTestClient().WithObjects(backendTLSCRD()).Build()
		rr := &odhtypes.ReconciliationRequest{
			Client:   cli,
			Instance: &serviceApi.GatewayConfig{ObjectMeta: metav1.ObjectMeta{Name: "default-gateway"}},
		}

		g.Expect(createBackendTLSPolicies(ctx, rr)).To(gomega.Succeed())
		g.Expect(rr.Resources).To(gomega.BeEmpty())

		for _, obj := range []unstructured.Unstructured{
			artifact(gvk.BackendTLSPolicy, cluster.GetApplicationNamespace(), "backend-tls-trusted"),
			artifact(gvk.ConfigMap, cluster.GetApplicationNamespace(), BackendTLSCABundleConfigMapName),
		} {
			collectable, err := gatewayResourceCollectable(rr, obj)
			g.Expect(err).NotTo(gomega.HaveOccurred())
			g.Expect(collectable).To(gomega.BeTrue(), obj.GetName())
		}
	})

	t.Run("preserves deployed artifacts when the bundle is unavailable", func(t *testing.T) {
		g := gomega.NewWithT(t)
		// The service CA ConfigMap carries no usable PEM block, so no bundle
		// can be assembled: the action must keep what is deployed — even
		// across a GatewayConfig generation change, which the default
		// generation-based collector would treat as collectable.
		setClusterType(t, cluster.ClusterTypeOpenShift)

		route := gatewayRoute("callback-route", GetGatewayNamespace(), defaultGateway, GetGatewayNamespace(), "kube-auth-proxy", 8443)
		cm := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: ServiceCAConfigMapName, Namespace: GetGatewayNamespace()},
			Data:       map[string]string{ServiceCAConfigMapKey: "not-a-certificate"},
		}
		cli := setupTestClient().WithObjects(backendTLSCRD(), route, cm).Build()
		rr := &odhtypes.ReconciliationRequest{
			Client:   cli,
			Instance: &serviceApi.GatewayConfig{ObjectMeta: metav1.ObjectMeta{Name: "default-gateway", UID: "config"}},
			Release:  common.Release{Name: cluster.OpenDataHub},
		}

		g.Expect(createBackendTLSPolicies(ctx, rr)).To(gomega.Succeed())
		g.Expect(rr.Resources).To(gomega.BeEmpty())

		_, recorded := backendTLSDesiredArtifacts(rr)
		g.Expect(recorded).To(gomega.BeTrue(), "the empty-bundle path must record a preservation state")

		for _, obj := range []unstructured.Unstructured{
			artifact(gvk.BackendTLSPolicy, GetGatewayNamespace(), "kube-auth-proxy"),
			artifact(gvk.ConfigMap, GetGatewayNamespace(), BackendTLSCABundleConfigMapName),
		} {
			// Generation annotations deliberately stale: preservation must not
			// depend on them.
			obj.SetAnnotations(map[string]string{
				"platform.opendatahub.io/version":             "0.0.0",
				"platform.opendatahub.io/type":                string(cluster.OpenDataHub),
				"platform.opendatahub.io/instance.uid":        "config",
				"platform.opendatahub.io/instance.generation": "0",
			})
			collectable, err := gatewayResourceCollectable(rr, obj)
			g.Expect(err).NotTo(gomega.HaveOccurred())
			g.Expect(collectable).To(gomega.BeFalse(), "deployed artifacts survive an unavailable bundle")
		}
	})
}
