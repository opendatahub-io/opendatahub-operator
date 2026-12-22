//go:build integration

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

// Backend TLS watch wiring: these tests prove that the three
// event classes render-impacting BackendTLSPolicy artifacts actually reach
// the reconciler through the live watch pipeline — envtest runs the real
// manager with real informers, so a pass means event → predicate → reconcile
// → re-render all fired. The predicates themselves are auth-mode-independent,
// so the scenarios run in OAuth mode only.
package gateway_test

import (
	"context"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	k8serr "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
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

// quiescenceWindow must exceed the additional-ingress requeue period: a
// requeue timer armed before the readiness fake can fire up to that long
// after it and absorb a mutation the test attributes to its watch.
const quiescenceWindow = 35 * time.Second

// cascadeSettleWindow covers the spec-update reconcile cascade only; the
// default-gateway paths arm no requeue timers, so a short settle suffices.
const cascadeSettleWindow = 10 * time.Second

// waitForGatewayConfigQuiescence blocks until the current GatewayConfig
// generation is observed and GatewayConfig plus rendered backend TLS artifacts
// stay unchanged across window.
func waitForGatewayConfigQuiescence(g Gomega, ctx context.Context, cli client.Client, window time.Duration, timeout time.Duration) {
	snapshot := func(g Gomega) map[string]string {
		gc := &serviceApi.GatewayConfig{}
		g.Expect(cli.Get(ctx, types.NamespacedName{Name: serviceApi.GatewayConfigName}, gc)).To(Succeed())
		g.Expect(gc.Generation).To(BeNumerically(">", 0))
		g.Expect(gc.Status.ObservedGeneration).To(Equal(gc.Generation),
			"GatewayConfig current generation must be reconciled before measuring quiescence")

		versions := map[string]string{
			"GatewayConfig/" + gc.Name: gc.ResourceVersion,
		}
		for _, ns := range gateway.BackendTLSNamespaces() {
			policies := &gwapiv1.BackendTLSPolicyList{}
			g.Expect(cli.List(ctx, policies, client.InNamespace(ns))).To(Succeed())
			for i := range policies.Items {
				item := &policies.Items[i]
				versions["BackendTLSPolicy/"+ns+"/"+item.Name] = item.ResourceVersion
			}

			bundle := &corev1.ConfigMap{}
			err := cli.Get(ctx, types.NamespacedName{Name: gateway.BackendTLSCABundleConfigMapName, Namespace: ns}, bundle)
			if err == nil {
				versions["ConfigMap/"+ns+"/"+bundle.Name] = bundle.ResourceVersion
			} else {
				g.Expect(k8serr.IsNotFound(err)).To(BeTrue(), "unexpected error reading bundle ConfigMap in %s: %v", ns, err)
			}
		}
		return versions
	}

	g.Eventually(func(g Gomega) {
		before := snapshot(g)
		time.Sleep(window)
		after := snapshot(g)
		g.Expect(after).To(Equal(before),
			"GatewayConfig and backend TLS artifacts must stop changing before the next step")
	}, timeout, TestInterval).Should(Succeed())
}

// backendTLSService builds a Service the operator does not own (no
// ownerReferences), as foreign component backends are in production.
func backendTLSService(namespace, name string, ports ...corev1.ServicePort) *corev1.Service {
	return &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Spec:       corev1.ServiceSpec{Ports: ports},
	}
}

// backendTLSRoute builds an operator-owned (part-of label) HTTPRoute
// referencing the given backend Service on one of the operator's gateways.
func backendTLSRoute(namespace, name, gatewayName, backendNamespace, backendName string, backendPort int32) *gwapiv1.HTTPRoute {
	gatewayNamespace := gateway.GetGatewayNamespace()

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
					Namespace: (*gwapiv1.Namespace)(&gatewayNamespace),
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

// assertBackendTLSPolicy waits for a rendered BackendTLSPolicy and pins the
// shape the render path produces for a section-scoped backend.
func assertBackendTLSPolicy(t *testing.T, tc *TestEnvContext, namespace, name, backendName, sectionName string) {
	t.Helper()
	g := NewWithT(t)

	policy := &gwapiv1.BackendTLSPolicy{}
	g.Eventually(func() error {
		return tc.K8sClient.Get(tc.Ctx, types.NamespacedName{Name: name, Namespace: namespace}, policy)
	}, TestTimeout, TestInterval).Should(Succeed())
	assertOwnedByGatewayConfig(g, policy)

	g.Expect(policy.Spec.TargetRefs).To(HaveLen(1))
	g.Expect(string(policy.Spec.TargetRefs[0].Name)).To(Equal(backendName))
	g.Expect(policy.Spec.TargetRefs[0].SectionName).NotTo(BeNil())
	g.Expect(string(*policy.Spec.TargetRefs[0].SectionName)).To(Equal(sectionName))
	g.Expect(string(policy.Spec.Validation.Hostname)).To(Equal(
		backendName + "." + namespace + ".svc.cluster.local"))
	g.Expect(policy.Spec.Validation.CACertificateRefs).To(HaveLen(1))
	g.Expect(string(policy.Spec.Validation.CACertificateRefs[0].Name)).To(Equal(gateway.BackendTLSCABundleConfigMapName))
}

// RunAdditionalIngressBackendTLSPolicyTest covers the additional-ingress watch: a
// route created on an additional ingress gateway must render its backend's
// policy without an unrelated reconcile, and detaching it must collect the
// policy again. On the pre-change code the route create never wakes the
// controller, so the first assertion times out.
func RunAdditionalIngressBackendTLSPolicyTest(t *testing.T, setup TestSetup) {
	t.Helper()
	g := NewWithT(t)
	defer setup.Setup(t)()

	ctx, cli := setup.TC.Ctx, setup.TC.K8sClient
	gatewayNamespace := gateway.GetGatewayNamespace()

	g.Eventually(func() error {
		gw := &gwapiv1.Gateway{}
		return cli.Get(ctx, types.NamespacedName{Name: gateway.GetDefaultGatewayName(), Namespace: gatewayNamespace}, gw)
	}, TestTimeout, TestInterval).Should(Succeed())

	alpha := serviceApi.AdditionalIngress{
		Name:                  "alpha",
		Hostname:              "alpha.example.com",
		IngressControllerName: "shard-alpha",
		RouteLabels:           map[string]string{"example.com/ingress": "alpha"},
	}
	spec := setup.Spec
	spec.IngressMode = serviceApi.IngressModeOcpRoute
	spec.AdditionalIngresses = serviceApi.AdditionalIngresses{alpha}
	UpdateGatewayConfig(t, ctx, cli, spec)

	g.Eventually(func() error {
		gw := &gwapiv1.Gateway{}
		return cli.Get(ctx, types.NamespacedName{Name: alpha.Name, Namespace: gatewayNamespace}, gw)
	}, TestTimeout, TestInterval).Should(Succeed())

	// Fake what envtest lacks — the Gateway API provider that sets Accepted,
	// and kubelet that makes Deployments available. Without a fully-ready
	// state the controller keeps requeueing on degraded conditions with
	// growing backoff, and a backoff reconcile would absorb the route create
	// on the pre-change code, turning this into a false pass.
	g.Eventually(func(g Gomega) {
		gw := &gwapiv1.Gateway{}
		g.Expect(cli.Get(ctx, types.NamespacedName{Name: alpha.Name, Namespace: gatewayNamespace}, gw)).To(Succeed())
		gw.Status.Conditions = []metav1.Condition{{
			Type:               string(gwapiv1.GatewayConditionAccepted),
			Status:             metav1.ConditionTrue,
			ObservedGeneration: gw.Generation,
			LastTransitionTime: metav1.Now(),
			Reason:             "TestAcceptance",
		}}
		g.Expect(cli.Status().Update(ctx, gw)).To(Succeed())
	}, TestTimeout, TestInterval).Should(Succeed())

	g.Eventually(func(g Gomega) {
		proxy := &appsv1.Deployment{}
		g.Expect(cli.Get(ctx, types.NamespacedName{
			Name:      gateway.KubeAuthProxyName + "-" + alpha.Name,
			Namespace: gatewayNamespace,
		}, proxy)).To(Succeed())
		replicas := int32(1)
		if proxy.Spec.Replicas != nil {
			replicas = *proxy.Spec.Replicas
		}
		proxy.Status.ObservedGeneration = proxy.Generation
		proxy.Status.Replicas = replicas
		proxy.Status.ReadyReplicas = replicas
		proxy.Status.AvailableReplicas = replicas
		g.Expect(cli.Status().Update(ctx, proxy)).To(Succeed())
	}, TestTimeout, TestInterval).Should(Succeed())

	// The backend Service is created before the gate: its own create-event
	// reconcile settles inside the window, so the later route create is
	// attributable to the HTTPRoute watch alone.
	backend := backendTLSService(gatewayNamespace, "alpha-backend",
		corev1.ServicePort{Name: "https", Port: 8443, Protocol: corev1.ProtocolTCP},
		corev1.ServicePort{Name: "metrics", Port: 9090, Protocol: corev1.ProtocolTCP},
	)
	g.Expect(cli.Create(ctx, backend)).To(Succeed())
	// Defer, not t.Cleanup, so fixture teardown runs while GatewayConfig still exists.
	defer func() {
		g := NewWithT(t)
		g.Expect(client.IgnoreNotFound(cli.Delete(ctx, backend))).To(Succeed())
		waitForGatewayResourcesRemoved(t, setup.TC, &gwapiv1.BackendTLSPolicy{
			ObjectMeta: metav1.ObjectMeta{Name: backend.Name + ".https", Namespace: gatewayNamespace},
		})
	}()

	// Only the route-create watch may respond from here on.
	waitForGatewayConfigQuiescence(g, ctx, cli, quiescenceWindow, 2*TestTimeout)

	route := backendTLSRoute(gatewayNamespace, "alpha-extra-route", alpha.Name, gatewayNamespace, backend.Name, 8443)
	g.Expect(cli.Create(ctx, route)).To(Succeed())
	defer func() {
		g := NewWithT(t)
		g.Expect(client.IgnoreNotFound(cli.Delete(ctx, route))).To(Succeed())
	}()

	assertBackendTLSPolicy(t, setup.TC, gatewayNamespace, backend.Name+".https", backend.Name, "https")

	// The removal must be attributable to the detach event, not to the
	// initial render's trailing status writes. The 35s window, not the
	// cascade one: this is the additional-ingress path, where a degraded
	// readiness sub-check arms 30s requeue timers.
	waitForGatewayConfigQuiescence(g, ctx, cli, quiescenceWindow, 2*TestTimeout)

	// Detach: point the route at a gateway the operator does not configure.
	g.Eventually(func(g Gomega) {
		current := &gwapiv1.HTTPRoute{}
		g.Expect(cli.Get(ctx, client.ObjectKeyFromObject(route), current)).To(Succeed())
		current.Spec.ParentRefs[0].Name = gwapiv1.ObjectName("some-other-gateway")
		g.Expect(cli.Update(ctx, current)).To(Succeed())
	}, TestTimeout, TestInterval).Should(Succeed())

	waitForGatewayResourcesRemoved(t, setup.TC, &gwapiv1.BackendTLSPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: backend.Name + ".https", Namespace: gatewayNamespace},
	})
}

// RunBackendTLSPortRenameTest covers the backend Service port watch: renaming a port on
// a foreign multi-port backend Service must rebuild its section-pinned policy
// under the new port name. The initial render happens on the pre-change code
// too (the route rides the default gateway, which the old watch covered);
// only the rename step requires the new Service watch.
func RunBackendTLSPortRenameTest(t *testing.T, setup TestSetup) {
	t.Helper()
	g := NewWithT(t)
	defer setup.Setup(t)()

	ctx, cli := setup.TC.Ctx, setup.TC.K8sClient
	appsNamespace := cluster.GetApplicationNamespace()

	backend := backendTLSService(appsNamespace, "rename-backend",
		corev1.ServicePort{Name: "https", Port: 8443, Protocol: corev1.ProtocolTCP},
		corev1.ServicePort{Name: "metrics", Port: 9090, Protocol: corev1.ProtocolTCP},
	)
	g.Expect(cli.Create(ctx, backend)).To(Succeed())
	defer func() {
		g := NewWithT(t)
		g.Expect(client.IgnoreNotFound(cli.Delete(ctx, backend))).To(Succeed())
		waitForGatewayResourcesRemoved(t, setup.TC,
			&gwapiv1.BackendTLSPolicy{ObjectMeta: metav1.ObjectMeta{Name: backend.Name + ".https", Namespace: appsNamespace}},
			&gwapiv1.BackendTLSPolicy{ObjectMeta: metav1.ObjectMeta{Name: backend.Name + ".websecure", Namespace: appsNamespace}},
		)
	}()

	route := backendTLSRoute(appsNamespace, "rename-route", gateway.GetDefaultGatewayName(), appsNamespace, backend.Name, 8443)
	g.Expect(cli.Create(ctx, route)).To(Succeed())
	defer func() {
		g := NewWithT(t)
		g.Expect(client.IgnoreNotFound(cli.Delete(ctx, route))).To(Succeed())
	}()

	// The initial render is expected on the pre-change code too (the route
	// rides the default gateway); only the rename needs the Service watch.
	assertBackendTLSPolicy(t, setup.TC, appsNamespace, backend.Name+".https", backend.Name, "https")

	// The rename must be attributable to the Service watch, not to the
	// initial render's trailing status writes.
	waitForGatewayConfigQuiescence(g, ctx, cli, cascadeSettleWindow, TestTimeout)

	// Rename the routed port; the number stays, only the pinned sectionName changes.
	g.Eventually(func(g Gomega) {
		current := &corev1.Service{}
		g.Expect(cli.Get(ctx, client.ObjectKeyFromObject(backend), current)).To(Succeed())
		current.Spec.Ports[0].Name = "websecure"
		g.Expect(cli.Update(ctx, current)).To(Succeed())
	}, TestTimeout, TestInterval).Should(Succeed())

	assertBackendTLSPolicy(t, setup.TC, appsNamespace, backend.Name+".websecure", backend.Name, "websecure")
	waitForGatewayResourcesRemoved(t, setup.TC, &gwapiv1.BackendTLSPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: backend.Name + ".https", Namespace: appsNamespace},
	})
}

// RunPlatformIssuerCARotationTest covers the issuer CA Secret watch: creating and
// then rotating the platform issuer's CA Secret must flow into the backend
// TLS trust bundle without an unrelated reconcile. Both steps need the new
// Secret watch — on the pre-change code the bundle keeps its previous
// contents and both assertions time out.
func RunPlatformIssuerCARotationTest(t *testing.T, setup TestSetup) {
	t.Helper()
	g := NewWithT(t)
	defer setup.Setup(t)()

	ctx, cli := setup.TC.Ctx, setup.TC.K8sClient
	gatewayNamespace := gateway.GetGatewayNamespace()
	certManagerNamespace := certmanager.DefaultBootstrapConfig().CertManagerNamespace

	// The CA Secret create must be attributable to the Secret watch, not to
	// the setup reconcile's trailing status writes.
	waitForGatewayConfigQuiescence(g, ctx, cli, cascadeSettleWindow, TestTimeout)

	const (
		issuerCAOne = `-----BEGIN CERTIFICATE-----
ISSUERONE
-----END CERTIFICATE-----
`
		issuerCATwo = `-----BEGIN CERTIFICATE-----
ISSUERTWO
-----END CERTIFICATE-----
`
	)

	// envtest runs no namespace lifecycle controller: a deleted namespace
	// stays Terminating forever, so reuse it instead of deleting it. Only
	// its contents are state that can pollute later tests.
	err := cli.Create(ctx, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: certManagerNamespace},
	})
	g.Expect(client.IgnoreAlreadyExists(err)).To(Succeed())

	bundleData := func() (string, error) {
		bundle := &corev1.ConfigMap{}
		if err := cli.Get(ctx, types.NamespacedName{
			Name:      gateway.BackendTLSCABundleConfigMapName,
			Namespace: gatewayNamespace,
		}, bundle); err != nil {
			return "", err
		}
		return bundle.Data[gateway.BackendTLSCABundleConfigMapKey], nil
	}

	bootstrapConfig := certmanager.DefaultBootstrapConfig()
	issuer := &unstructured.Unstructured{}
	issuer.SetGroupVersionKind(gvk.CertManagerClusterIssuer)
	issuer.SetName(bootstrapConfig.CAIssuerName)
	g.Expect(unstructured.SetNestedField(issuer.Object, "opendatahub-ca", "spec", "ca", "secretName")).To(Succeed())
	g.Expect(cli.Create(ctx, issuer)).To(Succeed())
	defer func() {
		g := NewWithT(t)
		g.Expect(client.IgnoreNotFound(cli.Delete(ctx, issuer))).To(Succeed())
	}()

	caSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "opendatahub-ca", Namespace: certManagerNamespace},
		Data:       map[string][]byte{"ca.crt": []byte(issuerCAOne)},
	}
	g.Expect(cli.Create(ctx, caSecret)).To(Succeed())
	defer func() {
		g := NewWithT(t)
		g.Expect(client.IgnoreNotFound(cli.Delete(ctx, caSecret))).To(Succeed())
		// Wait while issuer still exists so isPlatformIssuerCASecret accepts the delete event.
		g.Eventually(func(g Gomega) {
			data, err := bundleData()
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(data).NotTo(ContainSubstring("ISSUER"))
		}, TestTimeout, TestInterval).Should(Succeed())
	}()

	// The Secret create must reach the reconciler and add the issuer CA.
	g.Eventually(func(g Gomega) {
		data, err := bundleData()
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(data).To(ContainSubstring("ISSUERONE"))
	}, TestTimeout, TestInterval).Should(Succeed())

	waitForGatewayConfigQuiescence(g, ctx, cli, cascadeSettleWindow, TestTimeout)

	// Rotate the CA; the bundle must follow without any other trigger.
	g.Eventually(func(g Gomega) {
		current := &corev1.Secret{}
		g.Expect(cli.Get(ctx, client.ObjectKeyFromObject(caSecret), current)).To(Succeed())
		current.Data["ca.crt"] = []byte(issuerCATwo)
		g.Expect(cli.Update(ctx, current)).To(Succeed())
	}, TestTimeout, TestInterval).Should(Succeed())

	g.Eventually(func(g Gomega) {
		data, err := bundleData()
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(data).To(ContainSubstring("ISSUERTWO"))
		g.Expect(data).NotTo(ContainSubstring("ISSUERONE"))
	}, TestTimeout, TestInterval).Should(Succeed())
}
