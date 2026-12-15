package e2e_test

import (
	"context"
	"io"
	"net/http"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/types"

	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/services/gateway"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/metadata/annotations"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/matchers/jq"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/testf"

	. "github.com/onsi/gomega"
)

const (
	dashboardRedirectsDisabledValue = "disabled"
	dashboardRouteNameODH           = "odh-dashboard"
	dashboardRouteNameRHOAI         = "rhods-dashboard"
)

func (tc *GatewayTestCtx) DashboardRedirectTestSuite(t *testing.T) {
	t.Helper()

	skipUnless(t, Tier1)

	// Skip all tests if not in OcpRoute mode
	if !tc.isOcpRouteMode(t) {
		t.Skip("Dashboard redirects are only created in OcpRoute ingress mode")
	}

	// Dashboard CR must exist for its controller to create redirect resources.
	tc.ensureDashboardCRExists(t)

	testCases := []TestCase{
		{"Validate Dashboard CR redirect settings", tc.ValidateDashboardRedirectProjection},
		{"Validate dashboard redirect HTTP functionality", tc.ValidateDashboardRedirectHTTP},
		{"Validate dashboard redirect annotation opt-out", tc.ValidateDashboardRedirectAnnotationOptOut},
	}

	RunTestCases(t, testCases)
}

// ValidateDashboardRedirectProjection verifies the platform-to-Dashboard API contract.
func (tc *GatewayTestCtx) ValidateDashboardRedirectProjection(t *testing.T) {
	t.Helper()

	hostname := tc.getExpectedGatewayHostname(t)
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Dashboard, types.NamespacedName{Name: "default-dashboard"}),
		WithCondition(And(
			jq.Match(`.spec.gateway.domain == "%s"`, hostname),
			jq.Match(`.spec.legacyRedirects.managementState == "Managed"`),
		)),
		WithCustomErrorMsg("the Dashboard CR must contain the Gateway domain and legacy redirect settings"),
	)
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
	if gatewaySubdomain != gateway.LegacyGatewaySubdomain {
		routeNames = append(routeNames, gateway.LegacyGatewaySubdomain)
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
// projects Removed and that clearing the annotation restores Managed.
func (tc *GatewayTestCtx) ValidateDashboardRedirectAnnotationOptOut(t *testing.T) {
	t.Helper()
	skipUnless(t, Tier1)
	t.Log("Validating dashboard redirect annotation opt-out")

	setAnnotation := func(disabled bool) {
		mutation := testf.Transform(`del(.metadata.annotations["%s"])`, annotations.DashboardRedirects)
		condition := jq.Match(`.metadata.annotations["%s"] == null`, annotations.DashboardRedirects)
		if disabled {
			mutation = testf.Transform(
				`(.metadata.annotations //= {}) | .metadata.annotations["%s"] = "%s"`,
				annotations.DashboardRedirects,
				dashboardRedirectsDisabledValue,
			)
			condition = jq.Match(
				`.metadata.annotations["%s"] == "%s"`,
				annotations.DashboardRedirects,
				dashboardRedirectsDisabledValue,
			)
		}

		tc.EventuallyResourcePatched(
			WithMinimalObject(gvk.GatewayConfig, types.NamespacedName{Name: gatewayConfigName}),
			WithMutateFunc(mutation),
			WithCondition(condition),
		)
	}

	assertProjectedState := func(state string) {
		tc.EnsureResourceExists(
			WithMinimalObject(gvk.Dashboard, types.NamespacedName{Name: "default-dashboard"}),
			WithCondition(jq.Match(`.spec.legacyRedirects.managementState == "%s"`, state)),
			WithCustomErrorMsg("the Dashboard CR must project legacy redirects as %s", state),
		)
	}

	t.Cleanup(func() { setAnnotation(false) })
	setAnnotation(true)
	assertProjectedState("Removed")
	setAnnotation(false)
	assertProjectedState("Managed")
}
