package e2e_test

// RHOAIENG-101897: pre-upgrade capture of the platform default-ingress auth
// stack. The five PreUpgrade tests assert the stack is healthy before the
// cluster upgrade and capture its state into the baseline ConfigMap the
// PostUpgrade tests compare against: the default-gateway GatewayConfig spec,
// the Gateway's identity and UID, the data-science OAuthClient, the
// kube-auth-proxy credentials Secret (key set, SHA-256 digests) and the
// kube-auth-proxy Deployment (args, image, UID). Raw secret values never
// enter the baseline or the logs (CWE-532); secret-like args are refused
// outright.
//
// Out of scope are the artifacts the operator renders from that state —
// the EnvoyFilter (data-science-authn-filter), the proxy container env and
// secret refs, the TLS cert/key Secret and the HTTPRoutes: they carry no
// source-of-truth config of their own, so an upgrade changing them while
// the captured state is unchanged is a controller regression covered by the
// ordinary e2e suite; the PostUpgrade identity, rollout and OAuth-redirect
// checks verify the rendered stack still serves the auth flow.
//
// The cluster-free helpers behind these tests — digest rendering, baseline
// store, comparison semantics, readiness predicates and the OAuth-redirect
// probe — live in pkg/utils/test/upgradeauth, where their unit tests run
// under the ordinary unit-test targets.
//
// Tests run sequentially in source order (no t.Parallel): each records its
// entries into the package-level platformAuthBaseline map and the final
// test (TestPreUpgradeKubeAuthProxyAvailable) persists the complete map
// once, after requireCompletePlatformAuthBaseline refuses a partial
// capture. Run the phase as a whole:
//
//	E2E_TEST_TAG=PreUpgrade go test ./tests/e2e/ -run 'TestPreUpgrade' -v -count=1

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	oauthv1 "github.com/openshift/api/oauth/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	k8serr "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	serviceApi "github.com/opendatahub-io/opendatahub-operator/v2/api/services/v1alpha1"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/services/gateway"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/upgradeauth"

	. "github.com/onsi/gomega"
)

// platformAuthBaseline accumulates the entries recorded by the PreUpgrade
// tests; see the file comment for the assembly design.
var platformAuthBaseline = map[string]string{}

// platformAuthOIDCSkipped records that the OAuthClient test took the OIDC
// skip path: the oauthclient.* entries are then legitimately absent, so the
// completeness guard must not demand them.
var platformAuthOIDCSkipped bool

// recordPlatformAuthBaseline merges entries into the accumulated baseline,
// failing on a duplicate key: a collision would mean two subjects claim the
// same baseline entry, which would silently drop one of them from the map.
func recordPlatformAuthBaseline(t *testing.T, entries map[string]string) {
	t.Helper()
	for key, value := range entries {
		_, exists := platformAuthBaseline[key]
		require.False(t, exists, "duplicate platform-auth baseline entry key %q", key)
		platformAuthBaseline[key] = value
	}
}

// expectedPlatformAuthBaselineKeys returns the static schema keys a complete
// baseline must carry. The per-subject key sets are derived from the entry
// builders themselves — invoked on zero objects, purely for their key sets,
// no cluster access — so a key added to a builder is enforced here
// automatically; only the composite identity, UID and image keys are listed
// explicitly. The dynamic kubeauthproxy.args.* entries are checked separately
// by count in requireCompletePlatformAuthBaseline.
func expectedPlatformAuthBaselineKeys() ([]string, error) {
	gatewayConfigEntries, err := upgradeauth.GatewayConfigBaselineEntries(&serviceApi.GatewayConfig{})
	if err != nil {
		return nil, fmt.Errorf("derive GatewayConfig baseline keys: %w", err)
	}
	credentialsEntries := upgradeauth.CredentialsSecretBaselineEntries(&corev1.Secret{})
	oauthClientEntries := upgradeauth.OAuthClientBaselineEntries(&oauthv1.OAuthClient{})

	expected := make([]string, 0,
		len(gatewayConfigEntries)+len(credentialsEntries)+len(oauthClientEntries)+5)
	for key := range gatewayConfigEntries {
		expected = append(expected, key)
	}
	for key := range credentialsEntries {
		expected = append(expected, key)
	}
	if !platformAuthOIDCSkipped {
		for key := range oauthClientEntries {
			expected = append(expected, key)
		}
	}
	return append(expected,
		upgradeauth.BaselineKeyGatewayIdentity,
		upgradeauth.BaselineKeyGatewayUID,
		upgradeauth.BaselineKeyAuthProxyImage,
		upgradeauth.BaselineKeyAuthProxyUID,
		upgradeauth.BaselineKeyAuthProviderMode,
	), nil
}

// requireCompletePlatformAuthBaseline refuses to persist a partial baseline:
// every static schema key must be present (except the oauthclient.* keys when
// the OAuthClient test took the OIDC skip) and at least one
// kubeauthproxy.args.* entry must exist. Without this guard, a failed earlier
// test — Go keeps running the remaining tests after a require failure — or a
// -run filter selecting only the final test would save a partial map whose
// missing entries the PostUpgrade iteration would silently skip, producing a
// misleading PASS on a broken baseline. The failure names missing keys only,
// never values.
func requireCompletePlatformAuthBaseline(t *testing.T, entries map[string]string) {
	t.Helper()

	expected, err := expectedPlatformAuthBaselineKeys()
	require.NoError(t, err, "should derive the expected platform-auth baseline key set")

	missing := make([]string, 0)
	for _, key := range expected {
		if _, exists := entries[key]; !exists {
			missing = append(missing, key)
		}
	}
	if len(missing) > 0 {
		slices.Sort(missing)
		require.Empty(t, missing,
			"refusing to capture an incomplete platform-auth baseline: missing keys %v "+
				"(an earlier PreUpgrade test failed or was filtered out; re-run the full "+
				"PreUpgrade phase before the upgrade)", missing)
	}

	argEntries := 0
	for key := range entries {
		if strings.HasPrefix(key, upgradeauth.BaselineKeyPrefixAuthProxyArgs) {
			argEntries++
		}
	}
	require.NotZero(t, argEntries,
		"refusing to capture an incomplete platform-auth baseline: no %s* entries were captured",
		upgradeauth.BaselineKeyPrefixAuthProxyArgs)
}

// clusterAuthUsesOIDC reports whether the platform auth stack runs in
// external-OIDC mode: the kube-auth-proxy container carries the
// --provider=oidc arg. It backs the OAuthClient test's OIDC skip; on
// integrated-OAuth clusters the proxy runs --provider=openshift and the
// OAuthClient must exist. Read failures are logged and treated as
// not-OIDC — the safe direction for that caller, whose subsequent
// OAuthClient Get then fails loudly instead of silently passing. Callers
// that branch on the mode to skip work (rather than to keep asserting)
// must use upgradeauth.AuthProviderIsOIDC with retries instead.
func clusterAuthUsesOIDC(t *testing.T, ctx context.Context, c client.Client) bool {
	t.Helper()

	usesOIDC, err := upgradeauth.AuthProviderIsOIDC(ctx, c)
	if err != nil {
		t.Logf("OIDC probe: %v", err)
		return false
	}
	return usesOIDC
}

// TestPreUpgradeGatewayConfigExists verifies that the GatewayConfig driving
// the platform default-ingress auth stack exists and is Ready before the
// upgrade, and captures its auth-relevant spec fields into the baseline.
func TestPreUpgradeGatewayConfigExists(t *testing.T) {
	skipUnlessUpgradePhase(t, PreUpgrade)

	tc, err := NewTestContext(t)
	require.NoError(t, err)
	ctx := tc.Context()

	g := NewWithT(t)
	// Capture the object that passed readiness: a second read could pick up
	// settings the readiness check never verified.
	var captured *serviceApi.GatewayConfig
	g.Eventually(func(g Gomega) {
		gatewayConfig := &serviceApi.GatewayConfig{}
		g.Expect(tc.Client().Get(ctx, types.NamespacedName{Name: upgradeauth.UpgradeGatewayConfigName}, gatewayConfig)).To(Succeed(),
			"GatewayConfig %s should exist before the upgrade", upgradeauth.UpgradeGatewayConfigName)
		g.Expect(upgradeauth.GatewayConfigReady(gatewayConfig)).To(BeTrue(),
			"GatewayConfig %s should be Ready before the upgrade", upgradeauth.UpgradeGatewayConfigName)
		captured = gatewayConfig
	}, tc.TestTimeouts.authGatewayTimeout, 2*time.Second).Should(Succeed())

	require.NotNil(t, captured)
	entries, err := upgradeauth.GatewayConfigBaselineEntries(captured)
	require.NoError(t, err)
	recordPlatformAuthBaseline(t, entries)
}

// TestPreUpgradeDefaultGatewayExists verifies that the default Gateway exists
// with a stable identity and is ready to route traffic before the upgrade,
// and captures its routing identity (gateway class, listener names and ports)
// and its UID into the baseline, so the PostUpgrade phase can detect a
// delete-and-recreate during the upgrade.
func TestPreUpgradeDefaultGatewayExists(t *testing.T) {
	skipUnlessUpgradePhase(t, PreUpgrade)

	tc, err := NewTestContext(t)
	require.NoError(t, err)
	ctx := tc.Context()

	gatewayKey := types.NamespacedName{Name: upgradeauth.UpgradeDefaultGatewayName, Namespace: upgradeauth.UpgradeAuthNamespace}
	g := NewWithT(t)
	// Capture the object that passed readiness, consistent with the other
	// PreUpgrade tests: readiness conditions can lag a spec change, so a
	// single-shot read could observe a stale generation and hard-fail.
	var captured *gwapiv1.Gateway
	g.Eventually(func(g Gomega) {
		defaultGateway := &gwapiv1.Gateway{}
		g.Expect(tc.Client().Get(ctx, gatewayKey, defaultGateway)).To(Succeed(),
			"Gateway %s/%s should exist before the upgrade", upgradeauth.UpgradeAuthNamespace, upgradeauth.UpgradeDefaultGatewayName)
		g.Expect(upgradeauth.GatewayAcceptedAndProgrammed(defaultGateway)).To(BeTrue(),
			"Gateway %s/%s should be Accepted and Programmed before the upgrade", upgradeauth.UpgradeAuthNamespace, upgradeauth.UpgradeDefaultGatewayName)
		captured = defaultGateway
	}, tc.TestTimeouts.authGatewayTimeout, 2*time.Second).Should(Succeed())

	require.NotNil(t, captured)
	require.NotEmpty(t, captured.UID,
		"Gateway %s/%s should have a UID before the upgrade", upgradeauth.UpgradeAuthNamespace, upgradeauth.UpgradeDefaultGatewayName)

	recordPlatformAuthBaseline(t, map[string]string{
		upgradeauth.BaselineKeyGatewayIdentity: upgradeauth.GatewayIdentity(captured),
		upgradeauth.BaselineKeyGatewayUID:      string(captured.UID),
	})
}

// TestPreUpgradeOAuthClientExists verifies that the platform OAuthClient
// registration exists with a non-empty secret, a non-empty grant method and
// the oauth2 callback redirect before the upgrade, and captures its
// registration entries (including grantMethod) into the baseline. On BYOIDC
// clusters (no OAuthClient and kube-auth-proxy running --provider=oidc) the
// test skips with an explanatory message: there is no platform OAuthClient to
// capture, and a silent pass would hide the skip from pipeline readers.
func TestPreUpgradeOAuthClientExists(t *testing.T) {
	skipUnlessUpgradePhase(t, PreUpgrade)

	tc, err := NewTestContext(t)
	require.NoError(t, err)
	ctx := tc.Context()

	// Capture the provider mode with retries, independently of the
	// OAuthClient's existence: a BYOIDC cluster may legitimately carry a
	// leftover platform OAuthClient, and capturing its registration must
	// not be mistaken for integrated-OAuth mode. The PostUpgrade phase
	// compares against this captured mode to license skips and to reject a
	// provider switch across the upgrade.
	var usesOIDC bool
	g := NewWithT(t)
	g.Eventually(func(g Gomega) {
		mode, err := upgradeauth.AuthProviderIsOIDC(ctx, tc.Client())
		g.Expect(err).NotTo(HaveOccurred(), "reading the kube-auth-proxy provider mode before the upgrade")
		usesOIDC = mode
	}, tc.TestTimeouts.authGatewayTimeout, 2*time.Second).Should(Succeed())

	recordPlatformAuthBaseline(t, map[string]string{
		upgradeauth.BaselineKeyAuthProviderMode: upgradeauth.AuthProviderMode(usesOIDC),
	})

	oauthClient := &oauthv1.OAuthClient{}
	err = tc.Client().Get(ctx, types.NamespacedName{Name: upgradeauth.UpgradeOAuthClientName}, oauthClient)
	if k8serr.IsNotFound(err) && usesOIDC {
		// No platform OAuthClient to capture on a BYOIDC cluster; the
		// PostUpgrade OAuthClient test skips the same way, licensed by the
		// captured provider mode. On an integrated-OAuth cluster a missing
		// OAuthClient fails below.
		platformAuthOIDCSkipped = true
		t.Skipf(
			"OAuthClient %s not found and kube-auth-proxy runs --provider=oidc: "+
				"this cluster authenticates via an external OIDC provider instead of the "+
				"integrated OpenShift OAuth server, so there is no platform OAuthClient to "+
				"capture before the upgrade (expected skip on BYOIDC clusters; the "+
				"PostUpgrade OAuthClient test skips the same way)",
			upgradeauth.UpgradeOAuthClientName,
		)
	}
	require.NoError(t, err, "OAuthClient %s should exist before the upgrade", upgradeauth.UpgradeOAuthClientName)

	// The secret is asserted non-empty but never rendered: only its digest
	// enters the baseline (CWE-532).
	require.NotEmpty(t, oauthClient.Secret,
		"OAuthClient %s should have a non-empty secret before the upgrade", upgradeauth.UpgradeOAuthClientName)
	require.NotEmpty(t, oauthClient.RedirectURIs,
		"OAuthClient %s should have redirect URIs before the upgrade", upgradeauth.UpgradeOAuthClientName)
	for _, uri := range oauthClient.RedirectURIs {
		require.True(t, strings.HasSuffix(uri, gateway.OAuthCallbackPath),
			"OAuthClient %s redirect URIs should end with the oauth2 callback path %s (got %s)",
			upgradeauth.UpgradeOAuthClientName, gateway.OAuthCallbackPath, uri)
	}
	require.NotEmpty(t, oauthClient.GrantMethod,
		"OAuthClient %s should have a non-empty grantMethod before the upgrade", upgradeauth.UpgradeOAuthClientName)

	recordPlatformAuthBaseline(t, upgradeauth.OAuthClientBaselineEntries(oauthClient))
}

// TestPreUpgradeCredentialsSecretExists verifies that the kube-auth-proxy
// credentials Secret exists with all three keys (client ID, client secret,
// cookie secret) before the upgrade, and captures the per-key value digests
// into the baseline.
func TestPreUpgradeCredentialsSecretExists(t *testing.T) {
	skipUnlessUpgradePhase(t, PreUpgrade)

	tc, err := NewTestContext(t)
	require.NoError(t, err)
	ctx := tc.Context()

	credentialsSecret := &corev1.Secret{}
	secretKey := types.NamespacedName{Name: upgradeauth.UpgradeCredentialsSecretName, Namespace: upgradeauth.UpgradeAuthNamespace}
	require.NoError(t, tc.Client().Get(ctx, secretKey, credentialsSecret),
		"credentials Secret %s/%s should exist before the upgrade", upgradeauth.UpgradeAuthNamespace, upgradeauth.UpgradeCredentialsSecretName)

	// secretDataDigests panics on a nil secret, so the digest step relies on
	// this invariant. The check is defense in depth: the pointer cannot
	// actually be nil here (a Go zero value is non-nil and a typed Get cannot
	// nil it), but the explicit assertion documents the invariant and fails
	// loudly should a refactor ever break it.
	require.NotNil(t, credentialsSecret)

	// Key names and emptiness only: values are compared as digests and must
	// never reach a failure message (CWE-532). RequireSecretKeyPresent
	// never hands the Data map itself to testify, which would render the
	// raw values on failure.
	for _, key := range upgradeauth.UpgradeCredentialsSecretKeys {
		upgradeauth.RequireSecretKeyPresent(t, credentialsSecret.Data, key, upgradeauth.UpgradeAuthNamespace, upgradeauth.UpgradeCredentialsSecretName)
		require.NotEmpty(t, credentialsSecret.Data[key],
			"credentials Secret %s/%s key %s should be non-empty", upgradeauth.UpgradeAuthNamespace, upgradeauth.UpgradeCredentialsSecretName, key)
	}

	recordPlatformAuthBaseline(t, upgradeauth.CredentialsSecretBaselineEntries(credentialsSecret))
}

// TestPreUpgradeKubeAuthProxyAvailable verifies that the kube-auth-proxy
// Deployment is Available with all desired replicas ready before the upgrade,
// captures its identity (UID), container arg digests and image into the
// baseline, and — as the final PreUpgrade test — persists the complete
// accumulated baseline via SaveUpgradeBaseline (see the file comment for the
// assembly design).
func TestPreUpgradeKubeAuthProxyAvailable(t *testing.T) {
	skipUnlessUpgradePhase(t, PreUpgrade)

	tc, err := NewTestContext(t)
	require.NoError(t, err)
	ctx := tc.Context()

	deploymentKey := types.NamespacedName{Name: upgradeauth.UpgradeAuthProxyName, Namespace: upgradeauth.UpgradeAuthNamespace}
	g := NewWithT(t)
	// Capture the object that passed readiness: a second read could pick up
	// a newer template revision whose pods were never verified.
	var captured *appsv1.Deployment
	g.Eventually(func(g Gomega) {
		deployment := &appsv1.Deployment{}
		g.Expect(tc.Client().Get(ctx, deploymentKey, deployment)).To(Succeed(),
			"Deployment %s/%s should exist before the upgrade", upgradeauth.UpgradeAuthNamespace, upgradeauth.UpgradeAuthProxyName)
		g.Expect(upgradeauth.DeploymentRolledOut(deployment)).To(BeTrue(),
			"Deployment %s/%s should be fully rolled out before the upgrade (current generation observed, "+
				"not scaled to zero, all desired replicas updated and available)",
			upgradeauth.UpgradeAuthNamespace, upgradeauth.UpgradeAuthProxyName)
		captured = deployment
	}, tc.TestTimeouts.authGatewayTimeout, 2*time.Second).Should(Succeed())

	require.NotNil(t, captured)
	require.NotEmpty(t, captured.UID,
		"Deployment %s/%s should have a UID before the upgrade", upgradeauth.UpgradeAuthNamespace, upgradeauth.UpgradeAuthProxyName)

	// ArgDigestEntries refuses secret-like args; a live cluster legitimately
	// carrying one must fail here rather than leak into the baseline.
	entries, err := upgradeauth.KubeAuthProxyBaselineEntries(captured)
	require.NoError(t, err,
		"should capture kube-auth-proxy baseline entries; secret-like args are refused outright")
	recordPlatformAuthBaseline(t, entries)

	// Completeness guard: refuse to persist a partial baseline. An earlier
	// failed test or a -run filter would otherwise leave holes that the
	// PostUpgrade key iteration would silently skip.
	requireCompletePlatformAuthBaseline(t, platformAuthBaseline)

	// Final assembly: persist the complete baseline exactly once.
	require.NoError(t, upgradeauth.SaveUpgradeBaseline(ctx, tc.Client(), platformAuthBaseline),
		"should save the platform-auth baseline ConfigMap %s/%s", upgradeauth.UpgradeBaselineNamespace, upgradeauth.UpgradeBaselineCMName)
	t.Logf("captured %d platform-auth baseline entries into ConfigMap %s/%s",
		len(platformAuthBaseline), upgradeauth.UpgradeBaselineNamespace, upgradeauth.UpgradeBaselineCMName)
}

// PostUpgrade phase: the seven preservation tests. Each loads the baseline
// ConfigMap captured by the PreUpgrade phase and compares the live auth
// stack against it. A real upgrade legitimately advances the kube-auth-proxy
// image digest or tag, so the image is compared repository-to-repository
// (ImageRepository below). The Gateway, OAuthClient and kube-auth-proxy
// Deployment UIDs are compared too, so a delete-and-recreate during the
// upgrade fails loudly, and the kube-auth-proxy args are compared as an
// exact map (both directions): a flag added post-upgrade fails just like a
// removed one, and every occurrence of a repeated flag enters its entry. Failure messages name resources, flags and baseline keys;
// digests may appear in diffs, raw secret values never.

// requirePostUpgradeBaseline loads the baseline ConfigMap captured by the
// PreUpgrade phase, surfacing LoadUpgradeBaseline's distinct "no baseline
// found — was the PreUpgrade phase run" error as a hard failure: a
// PostUpgrade run without its PreUpgrade counterpart must fail loudly,
// never pass or skip.
func requirePostUpgradeBaseline(t *testing.T, ctx context.Context, c client.Client) map[string]string {
	t.Helper()
	baseline, err := upgradeauth.LoadUpgradeBaseline(ctx, c)
	require.NoError(t, err,
		"should load the platform-auth baseline ConfigMap %s/%s captured by the PreUpgrade phase",
		upgradeauth.UpgradeBaselineNamespace, upgradeauth.UpgradeBaselineCMName)
	upgradeauth.RequireBaselineSchemaVersion(t, baseline)
	return baseline
}

// requireBaselineEntry returns baseline[key], hard-failing when the entry is
// absent: a PostUpgrade comparison must never silently skip a subject whose
// baseline entry is missing — an incomplete PreUpgrade capture is a failure,
// not a pass. The guidance deliberately avoids telling the operator to
// re-run the PreUpgrade phase: on the already-upgraded cluster that would
// overwrite the original baseline, so the only sound recovery is
// restarting the qualification from the pre-upgrade state.
func requireBaselineEntry(t *testing.T, baseline map[string]string, key string) string {
	t.Helper()
	value, exists := baseline[key]
	require.True(t, exists,
		"baseline entry %q is missing from ConfigMap %s/%s: the PreUpgrade capture is incomplete; "+
			"restart the upgrade qualification from the pre-upgrade state (re-running PreUpgrade now "+
			"would overwrite the original baseline on the already-upgraded cluster)",
		key, upgradeauth.UpgradeBaselineNamespace, upgradeauth.UpgradeBaselineCMName)
	return value
}

// TestPostUpgradeGatewayConfigSettingsPreserved verifies that every
// auth-relevant GatewayConfig setting captured before the upgrade is
// unchanged after it. Fields newly introduced by the upgraded version are
// allowed, including inside existing nested settings (oidc, tokenReview)
// and including a nil-at-capture field the upgrade materializes a computed
// default into.
func TestPostUpgradeGatewayConfigSettingsPreserved(t *testing.T) {
	skipUnlessUpgradePhase(t, PostUpgrade)

	tc, err := NewTestContext(t)
	require.NoError(t, err)
	ctx := tc.Context()
	baseline := requirePostUpgradeBaseline(t, ctx, tc.Client())

	gatewayConfig := &serviceApi.GatewayConfig{}
	require.NoError(t, tc.Client().Get(ctx, types.NamespacedName{Name: upgradeauth.UpgradeGatewayConfigName}, gatewayConfig),
		"GatewayConfig %s should still exist after the upgrade", upgradeauth.UpgradeGatewayConfigName)

	currentEntries, err := upgradeauth.GatewayConfigBaselineEntries(gatewayConfig)
	require.NoError(t, err, "should render the current GatewayConfig baseline entries")

	// Subset semantics: the comparison iterates the baseline entries, so
	// fields newly introduced by the upgrade (absent from the baseline,
	// like a materialized authProxyMaxReplicas default) are allowed, while
	// every captured setting must survive. The capture-time completeness
	// guard guarantees a same-version baseline carries the full schema, so
	// a baseline with no gatewayconfig.* entries at all is an incomplete
	// capture, not a legitimate empty subject.
	baselineEntries := make(map[string]string)
	for key, value := range baseline {
		if strings.HasPrefix(key, upgradeauth.BaselineKeyPrefixGatewayConfig) {
			baselineEntries[key] = value
		}
	}
	// A partially restored baseline must not silently narrow the subset
	// comparison: require every schema key this suite version writes, so a
	// lost entry (e.g. gatewayconfig.cookieExpire) fails here instead of
	// never being compared.
	schemaEntries, err := upgradeauth.GatewayConfigBaselineEntries(&serviceApi.GatewayConfig{})
	require.NoError(t, err, "should derive the GatewayConfig baseline schema keys")
	for key := range schemaEntries {
		require.Contains(t, baselineEntries, key,
			"baseline ConfigMap %s/%s is missing %s: the PreUpgrade capture or the baseline "+
				"restore is incomplete; restore the original baseline ConfigMap or restart the "+
				"upgrade qualification from the pre-upgrade state (re-running PreUpgrade now "+
				"would overwrite the original baseline on the already-upgraded cluster)",
			upgradeauth.UpgradeBaselineNamespace, upgradeauth.UpgradeBaselineCMName, key)
	}

	upgradeauth.RequireSettingsEntriesPreserved(t, "GatewayConfig "+upgradeauth.UpgradeGatewayConfigName, baselineEntries, currentEntries)
}

// TestPostUpgradeDefaultGatewayIdentityPreserved verifies that the default
// Gateway kept its routing identity (gateway class, listener names and
// ports) and its UID across the upgrade: a changed UID means the Gateway
// was deleted and recreated, which would drop its status and addresses.
func TestPostUpgradeDefaultGatewayIdentityPreserved(t *testing.T) {
	skipUnlessUpgradePhase(t, PostUpgrade)

	tc, err := NewTestContext(t)
	require.NoError(t, err)
	ctx := tc.Context()
	baseline := requirePostUpgradeBaseline(t, ctx, tc.Client())

	defaultGateway := &gwapiv1.Gateway{}
	gatewayKey := types.NamespacedName{Name: upgradeauth.UpgradeDefaultGatewayName, Namespace: upgradeauth.UpgradeAuthNamespace}
	require.NoError(t, tc.Client().Get(ctx, gatewayKey, defaultGateway),
		"Gateway %s/%s should still exist after the upgrade", upgradeauth.UpgradeAuthNamespace, upgradeauth.UpgradeDefaultGatewayName)

	require.Equal(t, requireBaselineEntry(t, baseline, upgradeauth.BaselineKeyGatewayIdentity), upgradeauth.GatewayIdentity(defaultGateway),
		"Gateway %s/%s routing identity (gateway class, listeners) changed after the upgrade",
		upgradeauth.UpgradeAuthNamespace, upgradeauth.UpgradeDefaultGatewayName)
	require.Equal(t, requireBaselineEntry(t, baseline, upgradeauth.BaselineKeyGatewayUID), string(defaultGateway.UID),
		"Gateway %s/%s was recreated during the upgrade: its UID changed",
		upgradeauth.UpgradeAuthNamespace, upgradeauth.UpgradeDefaultGatewayName)
}

// TestPostUpgradeOAuthClientRegistrationPreserved verifies that the platform
// OAuthClient registration survived the upgrade: grant method, redirect
// URIs, the secret digest, wwwChallenge and tokenMaxAge all equal their
// baseline entries. On BYOIDC clusters (no OAuthClient and kube-auth-proxy
// running --provider=oidc) the test skips the same way its PreUpgrade
// counterpart does: there is no platform OAuthClient to compare, and a
// silent pass would hide the skip from pipeline readers.
func TestPostUpgradeOAuthClientRegistrationPreserved(t *testing.T) {
	skipUnlessUpgradePhase(t, PostUpgrade)

	tc, err := NewTestContext(t)
	require.NoError(t, err)
	ctx := tc.Context()
	baseline := requirePostUpgradeBaseline(t, ctx, tc.Client())

	oauthClient := &oauthv1.OAuthClient{}
	err = tc.Client().Get(ctx, types.NamespacedName{Name: upgradeauth.UpgradeOAuthClientName}, oauthClient)
	if k8serr.IsNotFound(err) {
		// The skip is licensed only by an empty capture and the captured
		// provider mode: a captured registration must not vanish silently —
		// on any provider mode, an OAuthClient that existed before the
		// upgrade and is now gone is a change the qualification must
		// surface, not a skip.
		require.False(t, upgradeauth.HasOAuthClientRegistration(baseline),
			"OAuthClient %s is missing after the upgrade but the PreUpgrade phase captured its "+
				"registration: the upgrade removed the platform OAuthClient",
			upgradeauth.UpgradeOAuthClientName)
		// The captured provider mode licenses what remains: on a BYOIDC
		// cluster with nothing captured there is no platform OAuthClient to
		// compare, and a captured openshift mode means the registration was
		// captured too — unreachable past the guard above, kept as defense
		// in depth against a hand-crafted baseline.
		capturedMode := requireBaselineEntry(t, baseline, upgradeauth.BaselineKeyAuthProviderMode)
		require.Equal(t, upgradeauth.AuthProviderModeOIDC, capturedMode,
			"OAuthClient %s is missing after the upgrade but the PreUpgrade phase captured the "+
				"openshift provider mode: the upgrade removed the platform OAuthClient",
			upgradeauth.UpgradeOAuthClientName)
		require.True(t, clusterAuthUsesOIDC(t, ctx, tc.Client()),
			"OAuthClient %s is missing after the upgrade and kube-auth-proxy no longer runs "+
				"--provider=oidc: the auth stack changed provider mode", upgradeauth.UpgradeOAuthClientName)
		t.Skipf(
			"OAuthClient %s not found and kube-auth-proxy runs --provider=oidc: "+
				"this cluster authenticates via an external OIDC provider instead of the "+
				"integrated OpenShift OAuth server, and the PreUpgrade phase recorded the oidc "+
				"provider mode (expected skip on BYOIDC clusters)",
			upgradeauth.UpgradeOAuthClientName,
		)
	}
	require.NoError(t, err, "OAuthClient %s should still exist after the upgrade", upgradeauth.UpgradeOAuthClientName)

	currentEntries := upgradeauth.OAuthClientBaselineEntries(oauthClient)
	comparisons := []struct {
		key string
		msg string
	}{
		{upgradeauth.BaselineKeyOAuthGrantMethod, "grantMethod changed after the upgrade (registration changed)"},
		{upgradeauth.BaselineKeyOAuthRedirectURIs, "redirectURIs changed after the upgrade"},
		{upgradeauth.BaselineKeyOAuthSecretDigest, "secret was rotated during the upgrade (sha256 digest mismatch)"},
		{upgradeauth.BaselineKeyOAuthWWWChallenge, "respondWithChallenges changed after the upgrade"},
		{upgradeauth.BaselineKeyOAuthTokenMaxAge, "accessTokenMaxAgeSeconds changed after the upgrade"},
	}
	for _, comparison := range comparisons {
		require.Equal(t, requireBaselineEntry(t, baseline, comparison.key), currentEntries[comparison.key],
			"OAuthClient %s %s", upgradeauth.UpgradeOAuthClientName, comparison.msg)
	}
}

// TestPostUpgradeOAuthRedirectContinuity probes the upgrade's actual
// user-facing behavior instead of another captured object: a GET on the default
// ingress must still redirect to the cluster OAuth server's authorize
// endpoint with the platform OAuth client id. Every other PostUpgrade test
// compares digests of captured objects; this one proves those objects still
// add up to a working default-ingress authentication flow — if the upgrade
// broke routing, the TLS secret wiring or the OAuth client registration in
// a way digests cannot see, the browser never reaches a login page.
func TestPostUpgradeOAuthRedirectContinuity(t *testing.T) {
	skipUnlessUpgradePhase(t, PostUpgrade)

	tc, err := NewTestContext(t)
	require.NoError(t, err)
	ctx := tc.Context()
	baseline := requirePostUpgradeBaseline(t, ctx, tc.Client())

	// Determine the provider mode with retries: a transient Deployment read
	// must not read as integrated-OAuth and send a BYOIDC cluster down the
	// probe path — the read error surfaces instead.
	var usesOIDC bool
	g := NewWithT(t)
	g.Eventually(func(g Gomega) {
		mode, err := upgradeauth.AuthProviderIsOIDC(ctx, tc.Client())
		g.Expect(err).NotTo(HaveOccurred(), "reading the kube-auth-proxy provider mode")
		usesOIDC = mode
	}, tc.TestTimeouts.authGatewayTimeout, 2*time.Second).Should(Succeed())

	// On BYOIDC clusters the redirect targets the external identity
	// provider, not the integrated OpenShift OAuth server, so the probe
	// cannot assert on oauth/authorize. The skip is licensed only by the
	// captured provider mode, and the mode is pinned across the upgrade:
	// a switch in either direction — the upgrade moving the default
	// ingress onto or off the integrated OAuth server — is a default-ingress
	// auth regression, not a skip.
	capturedMode := requireBaselineEntry(t, baseline, upgradeauth.BaselineKeyAuthProviderMode)
	require.Equal(t, capturedMode, upgradeauth.AuthProviderMode(usesOIDC),
		"kube-auth-proxy provider mode changed during the upgrade: captured %q, current %q "+
			"(the default ingress must not switch authentication provider across an upgrade)",
		capturedMode, upgradeauth.AuthProviderMode(usesOIDC))
	if usesOIDC {
		t.Skipf(
			"kube-auth-proxy runs --provider=oidc and the PreUpgrade phase recorded the oidc " +
				"provider mode: this cluster authenticates via an external OIDC provider instead " +
				"of the integrated OpenShift OAuth server, so the redirect targets the identity " +
				"provider (expected skip on BYOIDC clusters)",
		)
	}

	gatewayConfig := &serviceApi.GatewayConfig{}
	require.NoError(t, tc.Client().Get(ctx, types.NamespacedName{Name: upgradeauth.UpgradeGatewayConfigName}, gatewayConfig),
		"GatewayConfig %s should still exist after the upgrade", upgradeauth.UpgradeGatewayConfigName)
	hostname, err := gateway.GetFQDN(ctx, tc.Client(), gatewayConfig)
	require.NoError(t, err, "should resolve the default ingress hostname from GatewayConfig %s", upgradeauth.UpgradeGatewayConfigName)
	probeURL := "https://" + hostname + "/"

	probe := upgradeauth.OAuthProbeClient()
	// EventuallyWithT collects the last attempt's assertion failures, so a
	// timeout reports the actual probe result — status, Location validation
	// or transport error — instead of a bare "never became true".
	require.EventuallyWithT(t, func(ct *assert.CollectT) {
		// The router or Envoy can briefly serve errors right after the
		// operator upgrade while backends settle; each attempt gets its own
		// bounded context so one hung connection cannot stall the probe.
		probeCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		statusCode, location, err := upgradeauth.ProbeOAuthRedirect(probeCtx, probe, probeURL)
		if err != nil {
			assert.NoError(ct, err, "probe attempt failed")
			return
		}
		assert.NoError(ct, upgradeauth.OAuthRedirectError(statusCode, location), "redirect validation failed")
	}, 5*time.Minute, 10*time.Second,
		"GET %s must redirect to the cluster OAuth server with the platform OAuth client id; "+
			"the default ingress authentication flow is broken after the upgrade", probeURL)
}

// TestPostUpgradeCredentialsSecretKeysPreserved verifies that the
// kube-auth-proxy credentials Secret still exists and that every key
// captured before the upgrade (client ID, client secret, cookie secret and
// any extras) is still present: key additions are allowed as introductions,
// removals fail, and values are digest-compared separately.
func TestPostUpgradeCredentialsSecretKeysPreserved(t *testing.T) {
	skipUnlessUpgradePhase(t, PostUpgrade)

	tc, err := NewTestContext(t)
	require.NoError(t, err)
	ctx := tc.Context()
	baseline := requirePostUpgradeBaseline(t, ctx, tc.Client())

	credentialsSecret := &corev1.Secret{}
	secretKey := types.NamespacedName{Name: upgradeauth.UpgradeCredentialsSecretName, Namespace: upgradeauth.UpgradeAuthNamespace}
	require.NoError(t, tc.Client().Get(ctx, secretKey, credentialsSecret),
		"credentials Secret %s/%s should still exist after the upgrade", upgradeauth.UpgradeAuthNamespace, upgradeauth.UpgradeCredentialsSecretName)

	// Key names only: values are compared as digests elsewhere and must
	// never reach a failure message (CWE-532).
	currentKeys := upgradeauth.SecretKeyNames(credentialsSecret.Data)

	// The three required keys must still be captured: their digests are
	// static schema entries, so a baseline without them is an incomplete
	// capture, not a legitimately smaller secret.
	for _, key := range upgradeauth.UpgradeCredentialsSecretKeys {
		requireBaselineEntry(t, baseline, upgradeauth.BaselineKeyPrefixCredsSecret+key+"Digest")
	}
	capturedKeyNames := requireBaselineEntry(t, baseline, upgradeauth.BaselineKeyPrefixCredsSecret+"keyNames")

	// Subset semantics, mirroring the suite's newly-introduced-field
	// allowance: the upgrade may add keys (captured ⊆ current), but a
	// captured key that disappeared fails — additions are not rotations,
	// and the added keys' values are digest-compared separately by
	// TestPostUpgradeCookieSecretNotRotated.
	var capturedKeys []string
	if capturedKeyNames != "" {
		capturedKeys = strings.Split(capturedKeyNames, ",")
	}
	for _, captured := range capturedKeys {
		require.Contains(t, currentKeys, captured,
			"credentials Secret %s/%s key %q was removed after the upgrade: current keys %v, captured keys %v",
			upgradeauth.UpgradeAuthNamespace, upgradeauth.UpgradeCredentialsSecretName, captured, currentKeys, capturedKeys)
	}
}

// TestPostUpgradeCookieSecretNotRotated verifies that the credentials
// Secret's values — including OAUTH2_PROXY_COOKIE_SECRET, whose rotation
// would force every user to re-login — were not rotated during the upgrade.
// Every per-key digest is compared against its baseline entry; the failure
// names the affected keys, never the values or their digests.
func TestPostUpgradeCookieSecretNotRotated(t *testing.T) {
	skipUnlessUpgradePhase(t, PostUpgrade)

	tc, err := NewTestContext(t)
	require.NoError(t, err)
	ctx := tc.Context()
	baseline := requirePostUpgradeBaseline(t, ctx, tc.Client())

	credentialsSecret := &corev1.Secret{}
	secretKey := types.NamespacedName{Name: upgradeauth.UpgradeCredentialsSecretName, Namespace: upgradeauth.UpgradeAuthNamespace}
	require.NoError(t, tc.Client().Get(ctx, secretKey, credentialsSecret),
		"credentials Secret %s/%s should still exist after the upgrade", upgradeauth.UpgradeAuthNamespace, upgradeauth.UpgradeCredentialsSecretName)

	// A partially restored baseline must not silently narrow the value
	// comparison: every captured key needs its digest entry present, so a
	// lost digest fails loudly here instead of the key escaping the
	// rotation comparison below.
	capturedKeyNames := requireBaselineEntry(t, baseline, upgradeauth.BaselineKeyPrefixCredsSecret+"keyNames")
	for _, entryKey := range upgradeauth.CredentialsSecretDigestEntryKeys(capturedKeyNames) {
		requireBaselineEntry(t, baseline, entryKey)
	}

	// Iterate the BASELINE digest entries, not the current rendering: a key
	// the upgrade introduced has no baseline entry (allowed), while every
	// captured key — required or extra — must keep its digest. A key whose
	// current digest is missing entirely (removed) also lands here; the
	// key-set test names removals precisely.
	currentDigests := upgradeauth.CredentialsSecretBaselineEntries(credentialsSecret)
	rotatedKeys := make([]string, 0)
	for entryKey, baselineDigest := range baseline {
		if !strings.HasPrefix(entryKey, upgradeauth.BaselineKeyPrefixCredsSecret) || !strings.HasSuffix(entryKey, "Digest") {
			continue
		}
		if currentDigests[entryKey] != baselineDigest {
			rotatedKeys = append(rotatedKeys,
				strings.TrimSuffix(strings.TrimPrefix(entryKey, upgradeauth.BaselineKeyPrefixCredsSecret), "Digest"))
		}
	}
	slices.Sort(rotatedKeys)
	require.Empty(t, rotatedKeys,
		"credentials Secret %s/%s values were rotated (or a captured key removed) during the upgrade "+
			"(sha256 digest mismatch; keys affected: %v)",
		upgradeauth.UpgradeAuthNamespace, upgradeauth.UpgradeCredentialsSecretName, rotatedKeys)
}

// TestPostUpgradeKubeAuthProxyIdentityPreserved verifies that the
// kube-auth-proxy Deployment kept its identity across the upgrade: same UID
// (a change means delete-and-recreate), same image repository (the digest
// or tag may legitimately advance with the upgrade, the repository may not
// change) and the exact same flag-digested arg map — a flag added
// post-upgrade fails just like a removed one, in both directions.
func TestPostUpgradeKubeAuthProxyIdentityPreserved(t *testing.T) {
	skipUnlessUpgradePhase(t, PostUpgrade)

	tc, err := NewTestContext(t)
	require.NoError(t, err)
	ctx := tc.Context()
	baseline := requirePostUpgradeBaseline(t, ctx, tc.Client())

	deployment := &appsv1.Deployment{}
	deploymentKey := types.NamespacedName{Name: upgradeauth.UpgradeAuthProxyName, Namespace: upgradeauth.UpgradeAuthNamespace}
	require.NoError(t, tc.Client().Get(ctx, deploymentKey, deployment),
		"Deployment %s/%s should still exist after the upgrade", upgradeauth.UpgradeAuthNamespace, upgradeauth.UpgradeAuthProxyName)

	require.Equal(t, requireBaselineEntry(t, baseline, upgradeauth.BaselineKeyAuthProxyUID), string(deployment.UID),
		"Deployment %s/%s was recreated during the upgrade: its UID changed",
		upgradeauth.UpgradeAuthNamespace, upgradeauth.UpgradeAuthProxyName)

	container := upgradeauth.AuthProxyContainer(deployment)
	require.NotNil(t, container,
		"Deployment %s/%s should still have a %s container after the upgrade",
		upgradeauth.UpgradeAuthNamespace, upgradeauth.UpgradeAuthProxyName, upgradeauth.UpgradeAuthProxyName)

	// Repository-to-repository: a real upgrade advances the image digest or
	// tag; the repository must not change. The failure names both
	// repositories so the operator's image swap is immediately visible.
	baselineImage := requireBaselineEntry(t, baseline, upgradeauth.BaselineKeyAuthProxyImage)
	baselineRepository := upgradeauth.ImageRepository(baselineImage)
	currentRepository := upgradeauth.ImageRepository(container.Image)
	require.Equal(t, baselineRepository, currentRepository,
		"Deployment %s/%s container %s image repository changed after the upgrade: "+
			"current %q != baseline %q (the digest or tag may advance with the upgrade, the repository may not)",
		upgradeauth.UpgradeAuthNamespace, upgradeauth.UpgradeAuthProxyName, upgradeauth.UpgradeAuthProxyName, currentRepository, baselineRepository)

	// ArgDigestEntries refuses secret-like args; a live cluster legitimately
	// carrying one must fail here rather than be compared.
	currentArgEntries, err := upgradeauth.ArgDigestEntries(container.Args)
	require.NoError(t, err,
		"should digest the current kube-auth-proxy args; secret-like args are refused outright")

	// Assemble the baseline arg map from the kubeauthproxy.args.* entries;
	// a baseline carrying none is an incomplete capture, a failure.
	baselineArgEntries := make(map[string]string)
	for key, value := range baseline {
		if flag, ok := strings.CutPrefix(key, upgradeauth.BaselineKeyPrefixAuthProxyArgs); ok {
			baselineArgEntries[flag] = value
		}
	}
	require.NotEmpty(t, baselineArgEntries,
		"baseline ConfigMap %s/%s carries no %s* entries: the PreUpgrade capture or the baseline "+
			"restore is incomplete; restore the original baseline ConfigMap or restart the upgrade "+
			"qualification from the pre-upgrade state (re-running PreUpgrade now would overwrite "+
			"the original baseline on the already-upgraded cluster)",
		upgradeauth.UpgradeBaselineNamespace, upgradeauth.UpgradeBaselineCMName, upgradeauth.BaselineKeyPrefixAuthProxyArgs)

	// Exact map equality compares both directions at once: a flag removed
	// by the upgrade and a flag added by it fail equally, and so does a
	// change in a repeated flag's occurrence set. The diff carries
	// flag names and value digests only, never raw values.
	require.Equal(t, baselineArgEntries, currentArgEntries,
		"Deployment %s/%s container %s args changed after the upgrade "+
			"(exact comparison of flag-to-digest entries, both directions)",
		upgradeauth.UpgradeAuthNamespace, upgradeauth.UpgradeAuthProxyName, upgradeauth.UpgradeAuthProxyName)
}

// TestPostUpgradeKubeAuthProxyAvailableAfterUpgrade verifies that the
// upgraded kube-auth-proxy rollout completed: the Deployment reports
// Available and DeploymentRolledOut holds — the status observes the current
// generation, all desired replicas are updated and available, and no
// replicas beyond the desired count remain. Available=True alone can be
// satisfied by old pods during a failed rollout, and so can the updated and
// available counts during a stalled surge; see DeploymentRolledOut.
func TestPostUpgradeKubeAuthProxyAvailableAfterUpgrade(t *testing.T) {
	skipUnlessUpgradePhase(t, PostUpgrade)

	tc, err := NewTestContext(t)
	require.NoError(t, err)
	ctx := tc.Context()

	deploymentKey := types.NamespacedName{Name: upgradeauth.UpgradeAuthProxyName, Namespace: upgradeauth.UpgradeAuthNamespace}
	g := NewWithT(t)
	g.Eventually(func(g Gomega) {
		deployment := &appsv1.Deployment{}
		g.Expect(tc.Client().Get(ctx, deploymentKey, deployment)).To(Succeed(),
			"Deployment %s/%s should still exist after the upgrade", upgradeauth.UpgradeAuthNamespace, upgradeauth.UpgradeAuthProxyName)
		g.Expect(upgradeauth.DeploymentAvailable(deployment)).To(BeTrue(),
			"Deployment %s/%s should be Available after the upgrade; the upgraded auth proxy is not serving",
			upgradeauth.UpgradeAuthNamespace, upgradeauth.UpgradeAuthProxyName)
		desiredReplicas := int32(1)
		if deployment.Spec.Replicas != nil {
			desiredReplicas = *deployment.Spec.Replicas
		}
		g.Expect(upgradeauth.DeploymentRolledOut(deployment)).To(BeTrue(),
			"Deployment %s/%s should be fully rolled out after the upgrade: generation %d observed %d, "+
				"%d updated, %d available, %d total, %d desired — total beyond desired means "+
				"pre-upgrade pods are still the ones serving",
			upgradeauth.UpgradeAuthNamespace, upgradeauth.UpgradeAuthProxyName,
			deployment.Generation, deployment.Status.ObservedGeneration,
			deployment.Status.UpdatedReplicas, deployment.Status.AvailableReplicas,
			deployment.Status.Replicas, desiredReplicas)
	}, tc.TestTimeouts.authGatewayTimeout, 2*time.Second).Should(Succeed())
}
