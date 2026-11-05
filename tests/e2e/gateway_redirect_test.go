package e2e_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"

	serviceApi "github.com/opendatahub-io/opendatahub-operator/v2/api/services/v1alpha1"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/metadata/labels"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/matchers/jq"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/testf"

	. "github.com/onsi/gomega"
)

const (
	dashboardRedirectName           = "dashboard-redirect"
	dashboardRedirectConfigName     = "dashboard-redirect-config"
	dashboardRedirectHashAnnotation = "opendatahub.io/redirect-config-hash"
	dashboardRedirectsAnnotation    = "platform.opendatahub.io/dashboard-redirects"
	dashboardRedirectsDisabledValue = "disabled"
	dashboardRouteNameODH           = "odh-dashboard"
	dashboardRouteNameRHOAI         = "rhods-dashboard"
	legacyGatewaySubdomain          = "data-science-gateway"
	dashboardPartOf                 = "dashboard"
)

func (tc *GatewayTestCtx) DashboardRedirectTestSuite(t *testing.T) {
	t.Helper()

	skipUnless(t, Tier1)

	// Skip all tests if not in OcpRoute mode
	if !tc.isOcpRouteMode(t) {
		t.Skip("Dashboard redirects are only created in OcpRoute ingress mode")
	}
	if !tc.dashboardCRDSupportsLegacyRedirects(t) {
		t.Skip("Dashboard redirects are not supported by the installed Dashboard CRD")
	}

	// Dashboard CR must exist for its controller to create redirect resources.
	tc.ensureDashboardCRExists(t)

	testCases := []TestCase{
		{"Validate dashboard redirect ConfigMap", tc.ValidateDashboardRedirectConfigMap},
		{"Validate dashboard redirect NetworkPolicy", tc.ValidateDashboardRedirectNetworkPolicy},
		{"Validate DSCI default policy excludes redirect pods", tc.ValidateDSCIDefaultPolicyExcludesRedirectPods},
		{"Validate dashboard redirect Deployment", tc.ValidateDashboardRedirectDeployment},
		{"Validate dashboard redirect configuration rollout", tc.ValidateDashboardRedirectRollout},
		{"Validate dashboard redirect Service", tc.ValidateDashboardRedirectService},
		{"Validate dashboard redirect Routes", tc.ValidateDashboardRedirectRoutes},
		{"Validate dashboard redirect HTTP functionality", tc.ValidateDashboardRedirectHTTP},
		{"Validate dashboard redirect NetworkPolicy self-healing", tc.ValidateDashboardRedirectNetworkPolicySelfHealing},
		{"Validate dashboard redirect NetworkPolicy traffic isolation", tc.ValidateDashboardRedirectNetworkPolicyTraffic},
		{"Validate dashboard redirect annotation opt-out", tc.ValidateDashboardRedirectAnnotationOptOut},
	}

	RunTestCases(t, testCases)
}

func (tc *GatewayTestCtx) dashboardCRDSupportsLegacyRedirects(t *testing.T) bool {
	t.Helper()

	crd := &apiextensionsv1.CustomResourceDefinition{}
	require.NoError(t, tc.Client().Get(tc.Context(), types.NamespacedName{
		Name: "dashboards.components.platform.opendatahub.io",
	}, crd))

	for _, version := range crd.Spec.Versions {
		if version.Name != gvk.Dashboard.Version || !version.Served || version.Schema == nil || version.Schema.OpenAPIV3Schema == nil {
			continue
		}
		specSchema, found := version.Schema.OpenAPIV3Schema.Properties["spec"]
		if !found {
			return false
		}
		_, found = specSchema.Properties["legacyRedirects"]
		return found
	}

	return false
}

// ensureDashboardCRExists sets Dashboard to Managed in the DSC and waits for the
// Dashboard CR to be created. Unlike UpdateComponentStateInDataScienceClusterWithKind,
// this does NOT wait for DashboardReady=True (full deployment), only for the CR to exist.
func (tc *GatewayTestCtx) ensureDashboardCRExists(t *testing.T) {
	t.Helper()

	tc.EventuallyResourcePatched(
		WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
		WithMutateFunc(testf.Transform(`.spec.components.dashboard.standard.managementState = "Managed"`)),
		WithCondition(jq.Match(`.spec.components.dashboard.standard.managementState == "Managed"`)),
	)

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Dashboard, types.NamespacedName{Name: "default-dashboard"}),
	)
	t.Logf("Dashboard CR exists; redirect resources can now be created by the Dashboard controller")
}

// ValidateDashboardRedirectConfigMap validates the nginx configuration for redirects.
func (tc *GatewayTestCtx) ValidateDashboardRedirectConfigMap(t *testing.T) {
	t.Helper()
	t.Log("Validating dashboard redirect ConfigMap")

	skipUnless(t, Tier1)

	appNamespace := tc.AppsNamespace
	expectedGatewayHostname := tc.getExpectedGatewayHostname(t)

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.ConfigMap, types.NamespacedName{
			Name:      dashboardRedirectConfigName,
			Namespace: appNamespace,
		}),
		WithCondition(And(
			// Labels
			jq.Match(`.metadata.labels.app == "%s"`, dashboardRedirectName),
			jq.Match(`.metadata.labels["%s"] == "%s"`, labels.PlatformPartOf, dashboardPartOf),

			// Owner reference to Dashboard
			jq.Match(`.metadata.ownerReferences | length > 0`),
			jq.Match(`.metadata.ownerReferences[] | select(.kind == "Dashboard") | .controller == true`),

			// Nginx config content
			jq.Match(`.data."redirect.conf" != null`),
			jq.Match(`.data."redirect.conf" | contains("location /")`),
			jq.Match(`.data."redirect.conf" | contains("text/html")`),
			jq.Match(`.data."deprecation.html" | contains("<html lang=\"en\">")`),
			jq.Match(`.data."redirect.conf" | contains("return 301 https://%s")`, expectedGatewayHostname),
			jq.Match(`.data."redirect.conf" | contains("$request_uri")`),

			// Should NOT contain server block (location block only)
			jq.Match(`.data."redirect.conf" | contains("server {") | not`),
		)),
		WithCustomErrorMsg("dashboard-redirect ConfigMap should exist with correct nginx location block redirecting to %s", expectedGatewayHostname),
	)

	t.Log("Dashboard redirect ConfigMap validation completed")
}

// ValidateDashboardRedirectDeployment validates the nginx deployment configuration.
//
// This test verifies critical deployment details discovered during implementation:
// - S2I command is required for UBI nginx image
// - ConfigMap must be mounted at specific path for nginx.default.d
// - 2 replicas for high availability
// - Proper security context and resource limits.
func (tc *GatewayTestCtx) ValidateDashboardRedirectDeployment(t *testing.T) {
	t.Helper()
	skipUnless(t, Tier1)
	t.Log("Validating dashboard redirect Deployment")

	appNamespace := tc.AppsNamespace
	configMap := &corev1.ConfigMap{}
	require.NoError(t, tc.Client().Get(tc.Context(), types.NamespacedName{
		Name: dashboardRedirectConfigName, Namespace: appNamespace,
	}, configMap))
	expectedConfigHash := dashboardRedirectConfigHash(configMap.Data)
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Deployment, types.NamespacedName{
			Name:      dashboardRedirectName,
			Namespace: appNamespace,
		}),
		WithCondition(And(
			// Basic deployment config
			jq.Match(`.spec.replicas == 2`),
			jq.Match(`.spec.selector.matchLabels.app == "%s"`, dashboardRedirectName),

			// Labels
			jq.Match(`.metadata.labels.app == "%s"`, dashboardRedirectName),
			jq.Match(`.metadata.labels["%s"] == "%s"`, labels.PlatformPartOf, dashboardPartOf),
			jq.Match(`.spec.template.metadata.labels.app == "%s"`, dashboardRedirectName),
			jq.Match(`.spec.template.metadata.annotations["%s"] == "%s"`, dashboardRedirectHashAnnotation, expectedConfigHash),

			// Owner reference
			jq.Match(`.metadata.ownerReferences[] | select(.kind == "Dashboard") | .controller == true`),

			// Container config
			jq.Match(`.spec.template.spec.containers | length == 1`),
			jq.Match(`.spec.template.spec.containers[0].name == "nginx"`),
			jq.Match(`.spec.template.spec.containers[0].image | contains("nginx-126")`),

			// Critical: S2I command must be present
			jq.Match(`.spec.template.spec.containers[0].command | length == 1`),
			jq.Match(`.spec.template.spec.containers[0].command[0] == "/usr/libexec/s2i/run"`),

			// Ports
			jq.Match(`.spec.template.spec.containers[0].ports[] | select(.name == "http") | .containerPort == 8080`),

			// Volume mounts - ConfigMap must be mounted at specific paths
			jq.Match(`.spec.template.spec.containers[0].volumeMounts[] | select(.name == "redirect-config" and .subPath == "nginx.conf") | .mountPath == "/etc/nginx/nginx.conf"`),
			jq.Match(`.spec.template.spec.containers[0].volumeMounts[] | select(.name == "redirect-config" and .subPath == "redirect.conf")`+
				` | .mountPath == "/opt/app-root/etc/nginx.default.d/redirect.conf"`),
			jq.Match(`.spec.template.spec.containers[0].volumeMounts[] | select(.name == "redirect-config" and .subPath == "deprecation.html")`+
				` | .mountPath == "/opt/app-root/src/deprecation.html"`),

			// Volumes
			jq.Match(`.spec.template.spec.volumes[] | select(.name == "redirect-config") | .configMap.name == "%s"`, dashboardRedirectConfigName),

			// Resources
			jq.Match(`.spec.template.spec.containers[0].resources.requests.cpu == "50m"`),
			jq.Match(`.spec.template.spec.containers[0].resources.requests.memory == "64Mi"`),
			jq.Match(`.spec.template.spec.containers[0].resources.limits.cpu == "200m"`),
			jq.Match(`.spec.template.spec.containers[0].resources.limits.memory == "128Mi"`),

			// Security context
			jq.Match(`.spec.template.spec.containers[0].securityContext.allowPrivilegeEscalation == false`),
			jq.Match(`.spec.template.spec.containers[0].securityContext.runAsNonRoot == true`),
			jq.Match(`.spec.template.spec.containers[0].securityContext.capabilities.drop | any(. == "ALL")`),
			jq.Match(`.spec.template.spec.containers[0].securityContext.seccompProfile.type == "RuntimeDefault"`),
		)),
		WithCustomErrorMsg("dashboard-redirect Deployment should exist with correct nginx S2I configuration"),
	)

	// Wait for deployment readiness using EnsureResourceExists (polls via Eventually)
	// rather than EnsureDeploymentReady (point-in-time) to avoid a race with pod rollout.
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Deployment, types.NamespacedName{Name: dashboardRedirectName, Namespace: appNamespace}),
		WithCondition(And(
			jq.Match(`.status.readyReplicas == 2`),
			jq.Match(`.status.updatedReplicas == 2`),
			jq.Match(`.status.observedGeneration >= .metadata.generation`),
			jq.Match(`.status.conditions[] | select(.type == "Available") | .status == "True"`),
		)),
		WithCustomErrorMsg("dashboard-redirect Deployment should have 2 ready replicas and Available condition"),
	)

	t.Log("Dashboard redirect Deployment validation completed")
}

// ValidateDashboardRedirectRollout changes the desired gateway hostname and verifies
// the resulting ConfigMap content is bound to a completed Deployment rollout.
func (tc *GatewayTestCtx) ValidateDashboardRedirectRollout(t *testing.T) {
	t.Helper()
	skipUnless(t, Tier1)
	t.Log("Validating dashboard redirect configuration rollout")

	ctx := tc.Context()
	configKey := types.NamespacedName{Name: dashboardRedirectConfigName, Namespace: tc.AppsNamespace}
	deploymentKey := types.NamespacedName{Name: dashboardRedirectName, Namespace: tc.AppsNamespace}
	gatewayConfigKey := types.NamespacedName{Name: gatewayConfigName}

	originalConfigMap := &corev1.ConfigMap{}
	require.NoError(t, tc.Client().Get(ctx, configKey, originalConfigMap))
	originalHash := dashboardRedirectConfigHash(originalConfigMap.Data)
	originalDeployment := &appsv1.Deployment{}
	require.NoError(t, tc.Client().Get(ctx, deploymentKey, originalDeployment))
	require.Equal(t, originalHash, originalDeployment.Spec.Template.Annotations[dashboardRedirectHashAnnotation])

	originalGatewayConfig := &serviceApi.GatewayConfig{}
	require.NoError(t, tc.Client().Get(ctx, gatewayConfigKey, originalGatewayConfig))
	originalSubdomain := originalGatewayConfig.Spec.Subdomain
	changedSubdomain := "redirect-rollout"
	if originalSubdomain == changedSubdomain {
		changedSubdomain = "redirect-rollout-alt"
	}

	setSubdomain := func(subdomain string) {
		mutation := testf.Transform(`del(.spec.subdomain)`)
		condition := jq.Match(`.spec.subdomain == null`)
		if subdomain != "" {
			mutation = testf.Transform(`.spec.subdomain = "%s"`, subdomain)
			condition = jq.Match(`.spec.subdomain == "%s"`, subdomain)
		}
		tc.EventuallyResourcePatched(
			WithMinimalObject(gvk.GatewayConfig, gatewayConfigKey),
			WithMutateFunc(mutation),
			WithCondition(condition),
		)
	}

	var changedHash string
	var changedGeneration int64
	t.Cleanup(func() {
		setSubdomain(originalSubdomain)
		tc.g.Eventually(func(g Gomega) {
			configMap := &corev1.ConfigMap{}
			g.Expect(tc.Client().Get(ctx, configKey, configMap)).To(Succeed())
			g.Expect(dashboardRedirectConfigHash(configMap.Data)).To(Equal(originalHash))

			deployment := &appsv1.Deployment{}
			g.Expect(tc.Client().Get(ctx, deploymentKey, deployment)).To(Succeed())
			g.Expect(deployment.Spec.Template.Annotations[dashboardRedirectHashAnnotation]).To(Equal(originalHash))
			g.Expect(deployment.Generation).To(BeNumerically(">", changedGeneration))
			g.Expect(deployment.Status.ObservedGeneration).To(BeNumerically(">=", deployment.Generation))
			g.Expect(deployment.Status.UpdatedReplicas).To(Equal(int32(2)))
			g.Expect(deployment.Status.ReadyReplicas).To(Equal(int32(2)))
		}, tc.TestTimeouts.longEventuallyTimeout, 2*time.Second).Should(Succeed(),
			"redirect Deployment should roll back to the original configuration")
	})

	setSubdomain(changedSubdomain)
	tc.g.Eventually(func(g Gomega) {
		configMap := &corev1.ConfigMap{}
		g.Expect(tc.Client().Get(ctx, configKey, configMap)).To(Succeed())
		currentHash := dashboardRedirectConfigHash(configMap.Data)
		g.Expect(currentHash).NotTo(Equal(originalHash))

		deployment := &appsv1.Deployment{}
		g.Expect(tc.Client().Get(ctx, deploymentKey, deployment)).To(Succeed())
		g.Expect(deployment.Spec.Template.Annotations[dashboardRedirectHashAnnotation]).To(Equal(currentHash))
		g.Expect(deployment.Generation).To(BeNumerically(">", originalDeployment.Generation))
		g.Expect(deployment.Status.ObservedGeneration).To(BeNumerically(">=", deployment.Generation))
		g.Expect(deployment.Status.UpdatedReplicas).To(Equal(int32(2)))
		g.Expect(deployment.Status.ReadyReplicas).To(Equal(int32(2)))
		changedHash = currentHash
		changedGeneration = deployment.Generation
	}, tc.TestTimeouts.longEventuallyTimeout, 2*time.Second).Should(Succeed(),
		"redirect Deployment should roll out when the redirect configuration changes")
	require.NotEqual(t, originalHash, changedHash)

	t.Log("Dashboard redirect configuration rollout validation completed")
}

func dashboardRedirectConfigHash(data map[string]string) string {
	hash := sha256.New()
	for _, key := range []string{"nginx.conf", "redirect.conf", "deprecation.html"} {
		_, _ = hash.Write([]byte(key))
		_, _ = hash.Write([]byte{0})
		_, _ = hash.Write([]byte(data[key]))
		_, _ = hash.Write([]byte{0})
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func TestDashboardRedirectConfigHashTracksContent(t *testing.T) {
	config := map[string]string{
		"nginx.conf":       "nginx",
		"redirect.conf":    "return 301 https://one.example.com$request_uri;",
		"deprecation.html": "<a href=\"https://one.example.com/\">",
	}
	original := dashboardRedirectConfigHash(config)
	require.Len(t, original, sha256.Size*2)

	config["redirect.conf"] = "return 301 https://two.example.com$request_uri;"
	require.NotEqual(t, original, dashboardRedirectConfigHash(config))
}

// ValidateDashboardRedirectService validates the redirect service configuration.
func (tc *GatewayTestCtx) ValidateDashboardRedirectService(t *testing.T) {
	t.Helper()
	skipUnless(t, Tier1)
	t.Log("Validating dashboard redirect Service")

	appNamespace := tc.AppsNamespace

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Service, types.NamespacedName{
			Name:      dashboardRedirectName,
			Namespace: appNamespace,
		}),
		WithCondition(And(
			// Service type
			jq.Match(`.spec.type == "ClusterIP"`),

			// Labels
			jq.Match(`.metadata.labels.app == "%s"`, dashboardRedirectName),
			jq.Match(`.metadata.labels["%s"] == "%s"`, labels.PlatformPartOf, dashboardPartOf),

			// Owner reference
			jq.Match(`.metadata.ownerReferences[] | select(.kind == "Dashboard") | .controller == true`),

			// Selector
			jq.Match(`.spec.selector.app == "%s"`, dashboardRedirectName),

			// Ports
			jq.Match(`.spec.ports | length == 1`),
			jq.Match(`.spec.ports[0].name == "http"`),
			jq.Match(`.spec.ports[0].port == 8080`),
			jq.Match(`.spec.ports[0].targetPort == 8080`),
			jq.Match(`.spec.ports[0].protocol == "TCP"`),
		)),
		WithCustomErrorMsg("dashboard-redirect Service should exist with correct configuration"),
	)

	t.Log("Dashboard redirect Service validation completed")
}

// ValidateDashboardRedirectRoutes validates both dashboard and legacy gateway redirect routes.
//
// This test verifies:
// - Dashboard route exists with platform-specific name (odh-dashboard or rhods-dashboard)
// - Legacy gateway route exists conditionally (only when current subdomain != data-science-gateway)
// - Routes point to dashboard-redirect service
// - Routes have proper TLS configuration
// - Routes have Dashboard owner references (verifies SSA ownership takeover).
func (tc *GatewayTestCtx) ValidateDashboardRedirectRoutes(t *testing.T) {
	t.Helper()
	skipUnless(t, Tier1)
	t.Log("Validating dashboard redirect Routes")

	appNamespace := tc.AppsNamespace
	dashboardRouteName := getDashboardRouteNameByPlatform(tc.FetchPlatformRelease())

	// Validate platform-specific dashboard route
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Route, types.NamespacedName{
			Name:      dashboardRouteName,
			Namespace: appNamespace,
		}),
		WithCondition(And(
			// Route target
			jq.Match(`.spec.to.kind == "Service"`),
			jq.Match(`.spec.to.name == "%s"`, dashboardRedirectName),
			jq.Match(`.spec.to.weight == 100`),

			// Port
			jq.Match(`.spec.port.targetPort == "http"`),

			// TLS configuration
			jq.Match(`.spec.tls.termination == "edge"`),
			jq.Match(`.spec.tls.insecureEdgeTerminationPolicy == "Redirect"`),

			// Owner reference - verifies SSA ownership takeover from the Gateway controller
			jq.Match(`.metadata.ownerReferences | length > 0`),
			jq.Match(`.metadata.ownerReferences[] | select(.kind == "Dashboard") | .controller == true`),
			jq.Match(`.metadata.ownerReferences[] | select(.kind == "Dashboard") | .blockOwnerDeletion == true`),

			// Labels
			jq.Match(`.metadata.labels.app == "%s"`, dashboardRedirectName),
			jq.Match(`.metadata.labels["%s"] == "%s"`, labels.PlatformPartOf, dashboardPartOf),

			// HSTS header annotation
			jq.Match(`.metadata.annotations."haproxy.router.openshift.io/hsts_header" != null`),
		)),
		WithCustomErrorMsg("Dashboard route %s should exist and point to dashboard-redirect service with Dashboard ownership", dashboardRouteName),
	)

	// Validate legacy gateway route (conditional based on current subdomain)
	// Only created when current subdomain != "data-science-gateway"
	currentSubdomain := gatewaySubdomain
	if currentSubdomain != legacyGatewaySubdomain {
		t.Logf("Current gateway subdomain is %s, expecting legacy gateway redirect route to exist", currentSubdomain)
		dashboard := tc.EnsureResourceExists(
			WithMinimalObject(gvk.Dashboard, types.NamespacedName{Name: "default-dashboard"}),
		)
		expectedLegacyHostname := ExtractAndExpectValue[string](tc.g, dashboard, ".spec.legacyRedirects.legacyHostname", Not(BeEmpty()))

		tc.EnsureResourceExists(
			WithMinimalObject(gvk.Route, types.NamespacedName{
				Name:      legacyGatewaySubdomain,
				Namespace: appNamespace,
			}),
			WithCondition(And(
				// The platform operator projects the actual compatibility endpoint
				// instead of asking the Dashboard operator to derive it from the
				// potentially unrelated current gateway DNS suffix.
				jq.Match(`.spec.host == "%s"`, expectedLegacyHostname),

				// Route target
				jq.Match(`.spec.to.kind == "Service"`),
				jq.Match(`.spec.to.name == "%s"`, dashboardRedirectName),

				// Port
				jq.Match(`.spec.port.targetPort == "http"`),

				// TLS configuration
				jq.Match(`.spec.tls.termination == "edge"`),
				jq.Match(`.spec.tls.insecureEdgeTerminationPolicy == "Redirect"`),

				// Owner reference
				jq.Match(`.metadata.ownerReferences[] | select(.kind == "Dashboard") | .controller == true`),

				// Labels
				jq.Match(`.metadata.labels["%s"] == "%s"`, labels.PlatformPartOf, dashboardPartOf),
			)),
			WithCustomErrorMsg("Legacy gateway route %s should exist when current subdomain is %s", legacyGatewaySubdomain, currentSubdomain),
		)
	} else {
		t.Logf("Current gateway subdomain is %s, legacy gateway redirect route should NOT be created", currentSubdomain)
	}

	t.Log("Dashboard redirect Routes validation completed")
}

// ValidateDashboardRedirectHTTP checks text/html and non-HTML responses on both legacy Routes.
func (tc *GatewayTestCtx) ValidateDashboardRedirectHTTP(t *testing.T) {
	t.Helper()
	skipUnless(t, Tier1)
	t.Log("Validating dashboard redirect HTTP functionality")

	platformRelease := tc.FetchPlatformRelease()
	dashboardRouteName := getDashboardRouteNameByPlatform(platformRelease)
	productName := "Open Data Hub"
	if platformRelease == cluster.SelfManagedRhoai {
		productName = "OpenShift AI"
	}
	appNamespace := tc.AppsNamespace
	routeNames := []string{dashboardRouteName}
	if gatewaySubdomain != legacyGatewaySubdomain {
		routeNames = append(routeNames, legacyGatewaySubdomain)
	}
	expectedGatewayHostname := tc.getExpectedGatewayHostname(t)
	httpClient := tc.createHTTPClient()

	for _, routeName := range routeNames {
		routeObj := tc.EnsureResourceExists(
			WithMinimalObject(gvk.Route, types.NamespacedName{Name: routeName, Namespace: appNamespace}),
			WithCustomErrorMsg("Dashboard redirect route %s should exist", routeName),
		)
		routeHost := ExtractAndExpectValue[string](tc.g, routeObj, ".spec.host", Not(BeEmpty()))
		baseURL := "https://" + routeHost

		t.Run(routeName+" non-browser", func(t *testing.T) {
			g := NewWithT(t)
			for _, requestURI := range []string{
				"/some/test/path?tab=models&next=https%3A%2F%2Fevil.example",
				"/deprecation.html?tab=models",
			} {
				func() {
					// The router can briefly return 503 after the redirect
					// Service endpoints first become ready, until it absorbs
					// the new backends. Retry until the redirect is served.
					g.Eventually(func(g Gomega) {
						ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
						defer cancel()
						req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+requestURI, nil)
						g.Expect(err).NotTo(HaveOccurred())
						req.Header.Set("Accept", "application/json")
						resp, err := httpClient.Do(req)
						g.Expect(err).NotTo(HaveOccurred())
						defer resp.Body.Close()

						g.Expect(resp.StatusCode).To(Equal(http.StatusMovedPermanently))
						g.Expect(resp.Header.Get("Location")).To(Equal("https://" + expectedGatewayHostname + requestURI))
						g.Expect(resp.Header.Get("Cache-Control")).To(ContainSubstring("no-store"))
					}, tc.TestTimeouts.authGatewayTimeout, 2*time.Second).Should(Succeed())
				}()
			}
		})

		t.Run(routeName+" text/html", func(t *testing.T) {
			g := NewWithT(t)
			requestURI := "/%3Cscript%3Ealert(1)%3C%2Fscript%3E?next=https%3A%2F%2Fevil.example"
			g.Eventually(func(g Gomega) {
				ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
				defer cancel()
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+requestURI, nil)
				g.Expect(err).NotTo(HaveOccurred())
				req.Header.Set("Accept", "text/html,application/xhtml+xml")
				resp, err := httpClient.Do(req)
				g.Expect(err).NotTo(HaveOccurred())
				defer resp.Body.Close()

				g.Expect(resp.StatusCode).To(Equal(http.StatusOK))
				g.Expect(resp.Header.Get("Content-Type")).To(ContainSubstring("text/html"))
				g.Expect(resp.Header.Get("Cache-Control")).To(ContainSubstring("no-store"))
				g.Expect(resp.Header.Get("Location")).To(BeEmpty())
				const maxPageBytes = 64 << 10
				body, err := io.ReadAll(io.LimitReader(resp.Body, maxPageBytes+1))
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(len(body)).To(BeNumerically("<=", maxPageBytes))
				g.Expect(string(body)).To(ContainSubstring(productName + " has a new address"))
				g.Expect(string(body)).To(ContainSubstring(`href="https://` + expectedGatewayHostname + `/"`))
				g.Expect(string(body)).To(ContainSubstring("destination.hash = window.location.hash"))
				g.Expect(string(body)).NotTo(ContainSubstring("alert(1)"), "request data must not appear in the HTML page")
			}, tc.TestTimeouts.authGatewayTimeout, 2*time.Second).Should(Succeed())
		})
	}
	t.Log("Dashboard redirect HTTP functionality validation completed")
}

// ValidateDashboardRedirectAnnotationOptOut verifies that the GatewayConfig annotation
// dynamically removes redirect resources and that removing it recreates them.
func (tc *GatewayTestCtx) ValidateDashboardRedirectAnnotationOptOut(t *testing.T) {
	t.Helper()
	skipUnless(t, Tier1)
	t.Log("Validating dashboard redirect annotation opt-out")

	appNamespace := tc.AppsNamespace
	dashboardRouteName := getDashboardRouteNameByPlatform(tc.FetchPlatformRelease())
	type redirectResource struct {
		resourceGVK schema.GroupVersionKind
		nn          types.NamespacedName
	}
	redirectResources := []redirectResource{
		{resourceGVK: gvk.Deployment, nn: types.NamespacedName{Name: gateway.DashboardRedirectName, Namespace: appNamespace}},
		{resourceGVK: gvk.Service, nn: types.NamespacedName{Name: gateway.DashboardRedirectName, Namespace: appNamespace}},
		{resourceGVK: gvk.ConfigMap, nn: types.NamespacedName{Name: gateway.DashboardRedirectConfigName, Namespace: appNamespace}},
		{resourceGVK: gvk.Route, nn: types.NamespacedName{Name: dashboardRouteName, Namespace: appNamespace}},
	}
	if gatewaySubdomain != legacyGatewaySubdomain {
		redirectResources = append(redirectResources, redirectResource{
			resourceGVK: gvk.Route,
			nn:          types.NamespacedName{Name: legacyGatewaySubdomain, Namespace: appNamespace},
		})
	}

	setAnnotation := func(disabled bool) {
		mutation := testf.Transform(`del(.metadata.annotations["%s"])`, dashboardRedirectsAnnotation)
		condition := jq.Match(`.metadata.annotations["%s"] == null`, dashboardRedirectsAnnotation)
		if disabled {
			mutation = testf.Transform(
				`(.metadata.annotations //= {}) | .metadata.annotations["%s"] = "%s"`,
				dashboardRedirectsAnnotation,
				dashboardRedirectsDisabledValue,
			)
			condition = jq.Match(
				`.metadata.annotations["%s"] == "%s"`,
				dashboardRedirectsAnnotation,
				dashboardRedirectsDisabledValue,
			)
		}

		tc.EventuallyResourcePatched(
			WithMinimalObject(gvk.GatewayConfig, types.NamespacedName{Name: gatewayConfigName}),
			WithMutateFunc(mutation),
			WithCondition(condition),
		)
	}

	t.Cleanup(func() { setAnnotation(false) })
	setAnnotation(true)

	for _, resource := range redirectResources {
		tc.EnsureResourceGone(
			WithMinimalObject(resource.resourceGVK, resource.nn),
			WithEventuallyTimeout(tc.TestTimeouts.longEventuallyTimeout),
			WithCustomErrorMsg("redirect resource %s/%s should be removed when redirects are disabled", resource.resourceGVK.Kind, resource.nn.Name),
		)
	}

	setAnnotation(false)

	for _, resource := range redirectResources {
		tc.EnsureResourceExists(
			WithMinimalObject(resource.resourceGVK, resource.nn),
			WithEventuallyTimeout(tc.TestTimeouts.longEventuallyTimeout),
			WithCustomErrorMsg("redirect resource %s/%s should be recreated when the annotation is removed", resource.resourceGVK.Kind, resource.nn.Name),
		)
	}

	t.Log("Dashboard redirect annotation opt-out validation completed")
}
