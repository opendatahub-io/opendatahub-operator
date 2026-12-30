package azure_test

import (
	"context"
	"io"
	"strconv"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	k8serr "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"

	ccmv1alpha1 "github.com/opendatahub-io/opendatahub-operator/v2/api/cloudmanager/azure/v1alpha1"
	ccmcommon "github.com/opendatahub-io/opendatahub-operator/v2/api/cloudmanager/common"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/cloudmanager/azure"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/metadata/annotations"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/metadata/labels"
	ccmtest "github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/cloudmanager"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/envt"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/matchers/jq"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/testf"

	. "github.com/onsi/gomega"
)

var azureCfg = ccmtest.ControllerTestConfig{
	CRDSubdir:     "azure",
	NewReconciler: azure.NewReconciler,
	NewCR: func(deps ccmcommon.Dependencies) client.Object {
		return &ccmv1alpha1.AzureKubernetesEngine{
			ObjectMeta: metav1.ObjectMeta{
				Name: ccmv1alpha1.AzureKubernetesEngineInstanceName,
			},
			Spec: ccmv1alpha1.AzureKubernetesEngineSpec{
				Dependencies: deps,
			},
		}
	},
	InstanceName: ccmv1alpha1.AzureKubernetesEngineInstanceName,
	InfraLabel:   "azurekubernetesengine",
	GVK:          gvk.AzureKubernetesEngine,
}

func TestAzureKubernetesEngine(t *testing.T) {
	ccmtest.RequireCharts(t)

	t.Run("namespaces do not have owner references", func(t *testing.T) {
		wt := tc.NewWithT(t)

		ccmtest.CreateCR(t, wt, azureCfg, ccmcommon.Dependencies{
			LWS: ccmcommon.LWSDependency{ManagementPolicy: ccmcommon.Managed},
		})

		wt.Get(gvk.Namespace, types.NamespacedName{Name: "openshift-lws-operator"}).
			Eventually().Should(
			jq.Match(`.metadata.ownerReferences == null or (.metadata.ownerReferences | length == 0)`),
		)
	})

	t.Run("deploys managed dependencies", func(t *testing.T) {
		wt := tc.NewWithT(t)

		ccmtest.CreateCR(t, wt, azureCfg, ccmcommon.Dependencies{
			GatewayAPI:   ccmcommon.GatewayAPIDependency{ManagementPolicy: ccmcommon.Managed},
			LWS:          ccmcommon.LWSDependency{ManagementPolicy: ccmcommon.Managed},
			SailOperator: ccmcommon.SailOperatorDependency{ManagementPolicy: ccmcommon.Managed},
		})

		wt.Get(gvk.Deployment, types.NamespacedName{
			Name: "openshift-lws-operator", Namespace: "openshift-lws-operator",
		}).Eventually().Should(Not(BeNil()))

		wt.Get(gvk.Deployment, types.NamespacedName{
			Name: "servicemesh-operator3", Namespace: "istio-system",
		}).Eventually().Should(Not(BeNil()))
	})

	t.Run("sets infrastructure label on deployed resources", func(t *testing.T) {
		wt := tc.NewWithT(t)

		ccmtest.CreateCR(t, wt, azureCfg, ccmcommon.Dependencies{
			LWS: ccmcommon.LWSDependency{ManagementPolicy: ccmcommon.Managed},
		})

		wt.Get(gvk.Deployment, types.NamespacedName{
			Name: "openshift-lws-operator", Namespace: "openshift-lws-operator",
		}).Eventually().Should(
			jq.Match(`.metadata.labels."%s" == "azurekubernetesengine"`, labels.InfrastructurePartOf),
		)
	})

	t.Run("creates PKI bootstrap resources when cert-manager is installed", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		et, wtC := ccmtest.StartIsolatedController(t, ctx, azureCfg)
		t.Cleanup(cancel) // stop the manager before the test environment (registered after et.Stop, so it runs first)

		_, err := et.RegisterCertManagerCRDs(ctx, envt.WithPermissiveSchema())
		wtC.Expect(err).NotTo(HaveOccurred())

		ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "cert-manager"}}
		if err := et.Client().Create(ctx, ns); err != nil && !k8serr.IsAlreadyExists(err) {
			wtC.Expect(err).NotTo(HaveOccurred())
		}

		ccmtest.CreateCR(t, wtC, azureCfg, ccmcommon.Dependencies{
			LWS:          ccmcommon.LWSDependency{ManagementPolicy: ccmcommon.Managed},
			SailOperator: ccmcommon.SailOperatorDependency{ManagementPolicy: ccmcommon.Managed},
		})

		nn := types.NamespacedName{Name: ccmv1alpha1.AzureKubernetesEngineInstanceName}

		wtC.Get(gvk.CertManagerClusterIssuer, types.NamespacedName{Name: "opendatahub-selfsigned-issuer"}).
			Eventually().ShouldNot(BeNil())
		wtC.Get(gvk.CertManagerCertificate, types.NamespacedName{Name: "opendatahub-ca", Namespace: "cert-manager"}).
			Eventually().ShouldNot(BeNil())
		wtC.Get(gvk.CertManagerClusterIssuer, types.NamespacedName{Name: "opendatahub-ca-issuer"}).
			Eventually().ShouldNot(BeNil())

		// cert-manager is not running in envtest, so the test reports the root CA
		// Certificate as issued, which is the signal the dependency check consumes.
		ccmtest.ReportCACertificate(wtC, metav1.ConditionTrue, "Ready", "Certificate is up to date")

		wtC.Get(gvk.AzureKubernetesEngine, nn).Eventually().Should(
			jq.Match(`.status.conditions[] | select(.type == "DependenciesAvailable") | .status == "True"`),
		)

		// OpenShift adds a cert-manager operator CRD. From that point the
		// singleton health CR is required, not silently skipped.
		_, err = et.RegisterCRD(ctx, gvk.CertManagerV1Alpha1, "certmanagers", "certmanager",
			apiextensionsv1.ClusterScoped, envt.WithPermissiveSchema())
		wtC.Expect(err).NotTo(HaveOccurred())
		wtC.Get(gvk.AzureKubernetesEngine, nn).Eventually().Should(
			jq.Match(`.status.conditions[] | select(.type == "DependenciesAvailable") | .status == "False"`),
		)

		healthCR := testf.NewUnstructuredCR("cluster", "", gvk.CertManagerV1Alpha1)
		wtC.Expect(testf.SetTypedConditions(healthCR, []metav1.Condition{
			{Type: "cert-manager-controller-deploymentAvailable", Status: metav1.ConditionTrue, Reason: "AsExpected", LastTransitionTime: metav1.Now()},
			{Type: "cert-manager-cainjector-deploymentAvailable", Status: metav1.ConditionTrue, Reason: "AsExpected", LastTransitionTime: metav1.Now()},
			{Type: "cert-manager-webhook-deploymentAvailable", Status: metav1.ConditionTrue, Reason: "AsExpected", LastTransitionTime: metav1.Now()},
			{Type: "cert-manager-controller-deploymentDegraded", Status: metav1.ConditionFalse, Reason: "AsExpected", LastTransitionTime: metav1.Now()},
			{Type: "cert-manager-cainjector-deploymentDegraded", Status: metav1.ConditionFalse, Reason: "AsExpected", LastTransitionTime: metav1.Now()},
			{Type: "cert-manager-webhook-deploymentDegraded", Status: metav1.ConditionFalse, Reason: "AsExpected", LastTransitionTime: metav1.Now()},
		})).NotTo(HaveOccurred())
		wtC.Expect(testf.CreateAndUpdateStatus(ctx, et.Client(), healthCR)).NotTo(HaveOccurred())
		t.Cleanup(func() { _ = et.Client().Delete(ctx, healthCR) })

		wtC.Get(gvk.AzureKubernetesEngine, nn).Eventually().Should(
			jq.Match(`.status.conditions[] | select(.type == "DependenciesAvailable") | .status == "True"`),
		)
	})
}

// TestAzureKubernetesEngineGC tests garbage collection behavior. All subtests share a
// single isolated envtest to reduce startup overhead. They run sequentially and each
// creates/deletes its own CR via CreateCR cleanup. The "protected resources" subtest
// must be last because it permanently registers cert-manager CRDs.
func TestAzureKubernetesEngineGC(t *testing.T) {
	ccmtest.RequireCharts(t)

	ctx, cancel := context.WithCancel(context.Background())
	et, _ := ccmtest.StartIsolatedController(t, ctx, azureCfg)
	t.Cleanup(cancel)
	gcTC, err := ccmtest.NewTestContext(ctx, et)
	NewWithT(t).Expect(err).NotTo(HaveOccurred())

	t.Run("deletes resources of dependency that transitions to Unmanaged", func(t *testing.T) {
		t.Skip("two-phase cleanup requires real GC and dynamic watch infrastructure unavailable in envtest")
	})

	t.Run("GC deletes stale resources with mismatched generation", func(t *testing.T) {
		wt := gcTC.NewWithT(t)

		// Create the AKE CR — after the first reconcile, the CR gets a real UID and generation.
		ccmtest.CreateCR(t, wt, azureCfg, ccmcommon.Dependencies{
			LWS:        ccmcommon.LWSDependency{ManagementPolicy: ccmcommon.Managed},
			GatewayAPI: ccmcommon.GatewayAPIDependency{ManagementPolicy: ccmcommon.Unmanaged},
		})

		// Wait for the CR to be reconciled (LWS deployment appears, which means
		// the reconcile ran and the CR has a non-zero UID and generation).
		wt.Get(gvk.Deployment, types.NamespacedName{
			Name: "openshift-lws-operator", Namespace: "openshift-lws-operator",
		}).Eventually().Should(Not(BeNil()))

		// Fetch the AKE CR to obtain its UID.
		ake := &ccmv1alpha1.AzureKubernetesEngine{}
		wt.Expect(wt.Client().Get(wt.Context(),
			types.NamespacedName{Name: ccmv1alpha1.AzureKubernetesEngineInstanceName}, ake)).To(Succeed())

		// Create a ConfigMap that looks like a stale owned CCM resource (wrong generation).
		// GC only processes owned resources, so the ConfigMap must have an owner reference
		// matching the AKE CR's GVK.
		staleCM := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "stale-ccm-resource",
				Namespace: "openshift-lws-operator",
				Labels: map[string]string{
					labels.InfrastructurePartOf: "azurekubernetesengine",
				},
				Annotations: map[string]string{
					labels.ODHInfrastructurePrefix + annotations.SuffixInstanceUID: string(ake.GetUID()),
					// A generation far in the past — will never match the current CR generation.
					labels.ODHInfrastructurePrefix + annotations.SuffixInstanceGeneration: strconv.FormatInt(-1, 10),
				},
				OwnerReferences: []metav1.OwnerReference{{
					APIVersion: gvk.AzureKubernetesEngine.GroupVersion().String(),
					Kind:       gvk.AzureKubernetesEngine.Kind,
					Name:       ake.GetName(),
					UID:        ake.GetUID(),
				}},
			},
		}
		wt.Expect(wt.Client().Create(wt.Context(), staleCM)).To(Succeed())
		t.Cleanup(func() {
			_ = wt.Client().Delete(wt.Context(), staleCM)
		})

		// Enable a dependency to change the render; Update retries concurrent status writes.
		wt.Update(gvk.AzureKubernetesEngine, client.ObjectKeyFromObject(ake), func(obj *unstructured.Unstructured) error {
			return unstructured.SetNestedField(obj.Object, string(ccmcommon.Managed), "spec", "dependencies", "gatewayAPI", "managementPolicy")
		}).Eventually().Should(Succeed())

		// GC should delete the stale resource. In envtest there is no garbage collector
		// process, so Foreground deletion marks the object with a deletionTimestamp but
		// does not remove it. Either outcome (gone or marked for deletion) confirms the
		// GC predicate fired correctly.
		wt.Get(gvk.ConfigMap, client.ObjectKeyFromObject(staleCM)).Eventually().Should(
			Or(BeNil(), jq.Match(`.metadata.deletionTimestamp != null`)),
		)
	})

	t.Run("GC keeps protected resources regardless of generation mismatch", func(t *testing.T) {
		wt := gcTC.NewWithT(t)

		ccmtest.CreateCR(t, wt, azureCfg, ccmcommon.Dependencies{
			LWS:        ccmcommon.LWSDependency{ManagementPolicy: ccmcommon.Managed},
			GatewayAPI: ccmcommon.GatewayAPIDependency{ManagementPolicy: ccmcommon.Unmanaged},
		})

		wt.Get(gvk.Deployment, types.NamespacedName{
			Name: "openshift-lws-operator", Namespace: "openshift-lws-operator",
		}).Eventually().Should(Not(BeNil()))

		// Register cert-manager CRDs so we can create actual ClusterIssuer resources.
		_, err := et.RegisterCertManagerCRDs(wt.Context(), envt.WithPermissiveSchema())
		wt.Expect(err).NotTo(HaveOccurred())

		ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "cert-manager"}}
		if err := wt.Client().Create(wt.Context(), ns); err != nil && !k8serr.IsAlreadyExists(err) {
			wt.Expect(err).NotTo(HaveOccurred())
		}

		// Wait for the bootstrap PKI resources to be created.
		wt.Get(gvk.CertManagerClusterIssuer, types.NamespacedName{Name: "opendatahub-selfsigned-issuer"}).
			Eventually().ShouldNot(BeNil())

		// Enable a dependency to change the render; Update retries concurrent status writes.
		updated := wt.Update(gvk.AzureKubernetesEngine, types.NamespacedName{Name: ccmv1alpha1.AzureKubernetesEngineInstanceName}, func(obj *unstructured.Unstructured) error {
			return unstructured.SetNestedField(obj.Object, string(ccmcommon.Managed), "spec", "dependencies", "gatewayAPI", "managementPolicy")
		}).Eventually().Should(Succeed())

		// ProvisioningSucceeded is written after all actions, including GC, complete.
		// Overall readiness is not required: dependency workloads do not run in envtest.
		wt.Get(gvk.AzureKubernetesEngine, client.ObjectKeyFromObject(updated)).Eventually().Should(
			jq.Match(`.status.conditions[] | select(.type == "ProvisioningSucceeded") | .status == "True" and .observedGeneration == %d`, updated.GetGeneration()),
		)

		// Foreground deletion leaves objects present in envtest, so also check that
		// GC has not marked any protected PKI resource for deletion.
		wt.Get(gvk.CertManagerClusterIssuer, types.NamespacedName{Name: "opendatahub-selfsigned-issuer"}).
			Consistently().WithTimeout(5 * time.Second).WithPolling(250 * time.Millisecond).Should(
			And(Not(BeNil()), jq.Match(`.metadata.deletionTimestamp == null`)),
		)

		wt.Get(gvk.CertManagerCertificate, types.NamespacedName{Name: "opendatahub-ca", Namespace: "cert-manager"}).
			Consistently().WithTimeout(5 * time.Second).WithPolling(250 * time.Millisecond).Should(
			And(Not(BeNil()), jq.Match(`.metadata.deletionTimestamp == null`)),
		)

		wt.Get(gvk.CertManagerClusterIssuer, types.NamespacedName{Name: "opendatahub-ca-issuer"}).
			Consistently().WithTimeout(5 * time.Second).WithPolling(250 * time.Millisecond).Should(
			And(Not(BeNil()), jq.Match(`.metadata.deletionTimestamp == null`)),
		)
	})
}

// TestAzureKubernetesEngineWithoutCertManager tests cert-manager CRD absence and dynamic
// registration. Each sub-test uses an isolated envtest to start with zero cert-manager CRDs.
func TestAzureKubernetesEngineWithoutCertManager(t *testing.T) {
	ccmtest.RequireCharts(t)

	logf.SetLogger(zap.New(zap.WriteTo(io.Discard), zap.UseDevMode(true)))

	t.Run("reports DependenciesAvailable=False and Ready=False when cert-manager CRDs absent", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		_, wtC := ccmtest.StartIsolatedController(t, ctx, azureCfg)
		t.Cleanup(cancel) // stop the manager before the test environment (registered after et.Stop, so it runs first)

		nn := types.NamespacedName{Name: ccmv1alpha1.AzureKubernetesEngineInstanceName}
		ccmtest.CreateCR(t, wtC, azureCfg, ccmcommon.Dependencies{})

		wtC.Get(gvk.AzureKubernetesEngine, nn).Eventually().Should(
			jq.Match(`.status.conditions[] | select(.type == "DependenciesAvailable") | .status == "False"`),
		)
		wtC.Get(gvk.AzureKubernetesEngine, nn).Eventually().Should(
			jq.Match(`.status.conditions[] | select(.type == "Ready") | .status == "False"`),
		)
	})

	t.Run("reconciles PKI resources after cert-manager CRDs appear", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		et, wtC := ccmtest.StartIsolatedController(t, ctx, azureCfg)
		t.Cleanup(cancel) // stop the manager before the test environment (registered after et.Stop, so it runs first)
		nn := types.NamespacedName{Name: ccmv1alpha1.AzureKubernetesEngineInstanceName}

		ccmtest.CreateCR(t, wtC, azureCfg, ccmcommon.Dependencies{})

		wtC.Get(gvk.AzureKubernetesEngine, nn).Eventually().Should(
			jq.Match(`.status.conditions[] | select(.type == "DependenciesAvailable") | .status == "False"`),
		)

		_, err := et.RegisterCertManagerCRDs(ctx, envt.WithPermissiveSchema())
		wtC.Expect(err).NotTo(HaveOccurred())

		ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "cert-manager"}}
		if err := et.Client().Create(ctx, ns); err != nil && !k8serr.IsAlreadyExists(err) {
			wtC.Expect(err).NotTo(HaveOccurred())
		}

		wtC.Get(gvk.AzureKubernetesEngine, nn).Eventually().Should(
			jq.Match(`.status.conditions[] | select(.type == "DependenciesAvailable") | .status == "Unknown"`),
		)
		wtC.Get(gvk.CertManagerClusterIssuer, types.NamespacedName{Name: "opendatahub-selfsigned-issuer"}).
			Eventually().ShouldNot(BeNil())
		wtC.Get(gvk.CertManagerCertificate, types.NamespacedName{Name: "opendatahub-ca", Namespace: "cert-manager"}).
			Eventually().ShouldNot(BeNil())
		wtC.Get(gvk.CertManagerClusterIssuer, types.NamespacedName{Name: "opendatahub-ca-issuer"}).
			Eventually().ShouldNot(BeNil())

		ccmtest.ReportCACertificate(wtC, metav1.ConditionTrue, "Ready", "Certificate is up to date")

		wtC.Get(gvk.AzureKubernetesEngine, nn).Eventually().Should(
			jq.Match(`.status.conditions[] | select(.type == "DependenciesAvailable") | .status == "True"`),
		)
	})
}

// TestAzureKubernetesEngineCleanupAction verifies that the cleanup finalizer action
// deletes dependency operator CRs (Istio/default) before cascade deletion is
// released, allowing each operator to process its own finalizers while still running.
func TestAzureKubernetesEngineCleanupAction(t *testing.T) {
	ccmtest.RequireCharts(t)

	ctx, cancel := context.WithCancel(context.Background())
	et, wt := ccmtest.StartIsolatedController(t, ctx, azureCfg)
	t.Cleanup(cancel)

	t.Run("cleanup action deletes Istio/default before cascade", func(t *testing.T) {
		// Register operator CRDs so dependency CRs can be created.
		_, err := et.RegisterCRD(wt.Context(),
			gvk.Istio,
			"istios", "istio",
			apiextensionsv1.ClusterScoped,
		)
		wt.Expect(err).NotTo(HaveOccurred())

		// Create the AKE CR. The controller adds the platform finalizer after the first reconcile.
		ccmtest.CreateCR(t, wt, azureCfg, ccmcommon.Dependencies{
			SailOperator: ccmcommon.SailOperatorDependency{ManagementPolicy: ccmcommon.Managed},
		})

		nn := types.NamespacedName{Name: ccmv1alpha1.AzureKubernetesEngineInstanceName}

		// Wait for the platform finalizer to be set, confirming the finalizer action is wired.
		wt.Get(gvk.AzureKubernetesEngine, nn).Eventually().Should(
			jq.Match(`.metadata.finalizers | index("platform.opendatahub.io/finalizer") != null`),
		)

		// Fetch the AKE CR to obtain its UID for the OwnerReference.
		ake := &ccmv1alpha1.AzureKubernetesEngine{}
		wt.Expect(wt.Client().Get(wt.Context(), nn, ake)).To(Succeed())

		akeOwnerRef := metav1.OwnerReference{
			APIVersion: gvk.AzureKubernetesEngine.GroupVersion().String(),
			Kind:       gvk.AzureKubernetesEngine.Kind,
			Name:       ake.GetName(),
			UID:        ake.GetUID(),
		}

		type depCR struct {
			gvk       schema.GroupVersionKind
			name      string
			finalizer string
			spec      map[string]any
		}

		deps := []depCR{
			{gvk: gvk.Istio, name: "default", finalizer: "sailoperator.io/test-hold", spec: map[string]any{"version": "v1.24.3"}},
		}

		for _, d := range deps {
			obj := &unstructured.Unstructured{}
			obj.SetGroupVersionKind(d.gvk)
			obj.SetName(d.name)
			obj.SetOwnerReferences([]metav1.OwnerReference{akeOwnerRef})
			obj.SetFinalizers([]string{d.finalizer})
			obj.Object["spec"] = d.spec
			wt.Expect(wt.Client().Create(wt.Context(), obj)).To(Succeed())
		}

		// Delete the AKE CR. The cleanup action holds the platform finalizer until
		// all dependency CRs are fully gone.
		wt.Expect(wt.Client().Delete(wt.Context(), ake)).To(Succeed())

		// For each dependency CR: verify the cleanup action triggered deletion,
		// simulate the operator completing its finalizer processing, then confirm
		// the CR is fully removed. If any assertion fails, the finalizer action is
		// not targeting that CR — AKE deletion would hang because the operator's
		// finalizers can't process after the operator pod is gone (RHOAIENG-60496).
		for _, d := range deps {
			objNN := types.NamespacedName{Name: d.name}

			wt.Get(d.gvk, objNN).Eventually().Should(jq.Match(`.metadata.deletionTimestamp != null`))

			got := &unstructured.Unstructured{}
			got.SetGroupVersionKind(d.gvk)
			wt.Expect(wt.Client().Get(wt.Context(), objNN, got)).To(Succeed())
			got.SetFinalizers(nil)
			wt.Expect(wt.Client().Update(wt.Context(), got)).To(Succeed())

			wt.Get(d.gvk, objNN).Eventually().Should(BeNil())
		}

		// With all dependency CRs gone, the cleanup action returns nil, the reconciler
		// removes the platform finalizer, and the AKE CR is fully deleted.
		wt.Get(gvk.AzureKubernetesEngine, nn).Eventually().Should(BeNil())
	})
}

// envtest has no cert-manager, so this test writes the Certificate's status
// by hand. With only the CRDs present, the DependenciesAvailable condition
// must stay Unknown. When issuance fails, the condition must turn False with
// cert-manager's own reason. Once the CA is ready again, the Certificate watch
// must bring the condition back to True.
func TestAzureKubernetesEngineCertManagerCertificateReadiness(t *testing.T) {
	ccmtest.RequireCharts(t)

	logf.SetLogger(zap.New(zap.WriteTo(io.Discard), zap.UseDevMode(true)))

	ctx, cancel := context.WithCancel(context.Background())
	et, wtC := ccmtest.StartIsolatedController(t, ctx, azureCfg)
	t.Cleanup(cancel) // stop the manager before the test environment (registered after et.Stop, so it runs first)

	_, err := et.RegisterCertManagerCRDs(ctx, envt.WithPermissiveSchema())
	wtC.Expect(err).NotTo(HaveOccurred())

	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "cert-manager"}}
	if err := et.Client().Create(ctx, ns); err != nil && !k8serr.IsAlreadyExists(err) {
		wtC.Expect(err).NotTo(HaveOccurred())
	}

	nn := types.NamespacedName{Name: ccmv1alpha1.AzureKubernetesEngineInstanceName}
	ccmtest.CreateCR(t, wtC, azureCfg, ccmcommon.Dependencies{})

	// The deploy action applies the PKI resources even while the condition is
	// Unknown. They just sit there until cert-manager processes them.
	wtC.Get(gvk.CertManagerCertificate, types.NamespacedName{Name: "opendatahub-ca", Namespace: "cert-manager"}).
		Eventually().ShouldNot(BeNil())

	wtC.Get(gvk.AzureKubernetesEngine, nn).Eventually().Should(
		jq.Match(`.status.conditions[] | select(.type == "DependenciesAvailable") | .status == "Unknown"`),
	)

	ccmtest.ReportCACertificate(wtC, metav1.ConditionFalse, "DoesNotExist", "Expected a secret to be created but none was found")

	wtC.Get(gvk.AzureKubernetesEngine, nn).Eventually().Should(And(
		jq.Match(`.status.conditions[] | select(.type == "DependenciesAvailable") | .status == "False"`),
		jq.Match(`.status.conditions[] | select(.type == "DependenciesAvailable") | .message | contains("DoesNotExist")`),
	))

	ccmtest.ReportCACertificate(wtC, metav1.ConditionTrue, "Ready", "Certificate is up to date")

	wtC.Get(gvk.AzureKubernetesEngine, nn).Eventually().Should(
		jq.Match(`.status.conditions[] | select(.type == "DependenciesAvailable") | .status == "True"`),
	)
}
