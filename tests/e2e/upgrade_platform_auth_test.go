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
// Tests run sequentially in source order (no t.Parallel): each records its
// entries into the package-level platformAuthBaseline map and the final
// test (TestPreUpgradeKubeAuthProxyAvailable) persists the complete map
// once, after requireCompletePlatformAuthBaseline refuses a partial
// capture. Run the phase as a whole:
//
//	E2E_TEST_TAG=PreUpgrade go test ./tests/e2e/ -run 'TestPreUpgrade' -v -count=1

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	oauthv1 "github.com/openshift/api/oauth/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	k8serr "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	serviceApi "github.com/opendatahub-io/opendatahub-operator/v2/api/services/v1alpha1"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/services/gateway"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/fakeclient"

	. "github.com/onsi/gomega"
)

// Platform-auth stack resource names, aliased from the operator's exported
// constants so the tests and the reconciler share a single source of truth.
// The kube-auth-proxy Deployment's container is named after the proxy itself
// (see the operator's kube-auth-proxy deployment templates), so
// gateway.KubeAuthProxyName pins both the Deployment and the container name.
const (
	// upgradeAuthNamespace hosts the platform default-auth stack.
	upgradeAuthNamespace = gateway.GatewayNamespace
	// upgradeGatewayConfigName is the GatewayConfig singleton's name.
	upgradeGatewayConfigName = serviceApi.GatewayConfigName
	// upgradeDefaultGatewayName is the default Gateway's name.
	upgradeDefaultGatewayName = gateway.DefaultGatewayName
	// upgradeOAuthClientName is the platform OAuthClient's name.
	upgradeOAuthClientName = gateway.AuthClientID
	// upgradeCredentialsSecretName is the kube-auth-proxy credentials Secret's name.
	upgradeCredentialsSecretName = gateway.KubeAuthProxySecretsName
	// upgradeAuthProxyName is the kube-auth-proxy Deployment (and container) name.
	upgradeAuthProxyName = gateway.KubeAuthProxyName
)

// upgradeCredentialsSecretKeys are the credentials Secret's expected keys.
var upgradeCredentialsSecretKeys = []string{
	gateway.EnvClientID,
	gateway.EnvClientSecret,
	gateway.EnvCookieSecret,
}

// Baseline entry keys. The PostUpgrade tests compare against these exact
// keys, so they must not drift.
const (
	// baselineKeyPrefixGatewayConfig prefixes per-field GatewayConfig entries.
	baselineKeyPrefixGatewayConfig = "gatewayconfig."
	// baselineKeyGatewayIdentity holds the default Gateway's routing identity.
	baselineKeyGatewayIdentity = "gateway.identity"
	// baselineKeyGatewayUID holds the default Gateway's metadata UID, so the
	// PostUpgrade phase can detect a delete-and-recreate during the upgrade.
	baselineKeyGatewayUID = "gateway.uid"
	// baselineKeyOAuthRedirectURIs holds the sorted, comma-joined redirect URIs.
	baselineKeyOAuthRedirectURIs = "oauthclient.redirectURIs"
	// baselineKeyOAuthSecretDigest holds the SHA-256 digest of the OAuthClient secret.
	baselineKeyOAuthSecretDigest = "oauthclient.secretDigest"
	// baselineKeyOAuthWWWChallenge holds the respondWithChallenges flag.
	baselineKeyOAuthWWWChallenge = "oauthclient.wwwChallenge"
	// baselineKeyOAuthTokenMaxAge holds the accessTokenMaxAgeSeconds override.
	baselineKeyOAuthTokenMaxAge = "oauthclient.tokenMaxAge"
	// baselineKeyOAuthGrantMethod holds the OAuthClient's grantMethod, so the
	// PostUpgrade phase can detect a registration change during the upgrade.
	baselineKeyOAuthGrantMethod = "oauthclient.grantMethod"
	// baselineKeyOAuthOIDCAbsent marks a BYOIDC capture: no platform
	// OAuthClient existed before the upgrade. It is the only license for
	// the PostUpgrade OAuthClient test to skip on a missing OAuthClient.
	baselineKeyOAuthOIDCAbsent = "oauthclient.oidcAbsent"
	// baselineKeyPrefixCredsSecret prefixes per-key credentials-Secret digests.
	baselineKeyPrefixCredsSecret = "credssecret."
	// baselineKeyPrefixAuthProxyArgs prefixes per-flag kube-auth-proxy arg digests.
	baselineKeyPrefixAuthProxyArgs = "kubeauthproxy.args."
	// baselineKeyAuthProxyImage holds the kube-auth-proxy container image.
	baselineKeyAuthProxyImage = "kubeauthproxy.image"
	// baselineKeyAuthProxyUID holds the kube-auth-proxy Deployment's metadata
	// UID, so the PostUpgrade phase can detect a delete-and-recreate during
	// the upgrade.
	baselineKeyAuthProxyUID = "kubeauthproxy.uid"

	// baselineUnset marks an absent optional field, so an explicitly-set zero
	// value stays distinguishable from a field an upgrade dropped entirely.
	baselineUnset = "unset"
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
	gatewayConfigEntries, err := gatewayConfigBaselineEntries(&serviceApi.GatewayConfig{})
	if err != nil {
		return nil, fmt.Errorf("derive GatewayConfig baseline keys: %w", err)
	}
	credentialsEntries := credentialsSecretBaselineEntries(&corev1.Secret{})
	oauthClientEntries := oauthClientBaselineEntries(&oauthv1.OAuthClient{})

	expected := make([]string, 0,
		len(gatewayConfigEntries)+len(credentialsEntries)+len(oauthClientEntries)+4)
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
		baselineKeyGatewayIdentity,
		baselineKeyGatewayUID,
		baselineKeyAuthProxyImage,
		baselineKeyAuthProxyUID,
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
		if strings.HasPrefix(key, baselineKeyPrefixAuthProxyArgs) {
			argEntries++
		}
	}
	require.NotZero(t, argEntries,
		"refusing to capture an incomplete platform-auth baseline: no %s* entries were captured",
		baselineKeyPrefixAuthProxyArgs)
}

// formatOptionalBool renders an optional bool ("unset" when nil).
func formatOptionalBool(value *bool) string {
	if value == nil {
		return baselineUnset
	}
	return strconv.FormatBool(*value)
}

// formatOptionalInt32 renders an optional int32 ("unset" when nil).
func formatOptionalInt32(value *int32) string {
	if value == nil {
		return baselineUnset
	}
	return strconv.Itoa(int(*value))
}

// marshalOptionalJSON renders an optional struct as deterministic JSON
// ("unset" when nil). encoding/json emits struct fields in declaration order,
// so the same API type always renders to the same string. The GatewayConfig's
// oidc and tokenReview stanzas carry only configuration and secret
// references (names and keys), never secret values.
func marshalOptionalJSON[T any](value *T) (string, error) {
	if value == nil {
		return baselineUnset, nil
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("marshal baseline entry: %w", err)
	}
	return string(encoded), nil
}

// gatewayConfigBaselineEntries renders the auth-relevant GatewayConfig spec
// fields as baseline entries: the OIDC provider configuration, session cookie
// lifetimes, the effective auth-proxy timeout and capacity, provider
// certificate verification, service-account token validation and its
// TokenReview tuning. Non-auth fields (domain, certificate, ingress
// exposure, additional ingresses) are deliberately not captured. The
// deprecated authTimeout field is captured only through the effective
// timeout: it shadows authProxyTimeout, and recording the resolved value
// keeps a same-duration legacy-to-modern migration comparable.
func gatewayConfigBaselineEntries(config *serviceApi.GatewayConfig) (map[string]string, error) {
	oidc, err := marshalOptionalJSON(config.Spec.OIDC)
	if err != nil {
		return nil, fmt.Errorf("serialize GatewayConfig oidc: %w", err)
	}
	tokenReview, err := marshalOptionalJSON(config.Spec.TokenReview)
	if err != nil {
		return nil, fmt.Errorf("serialize GatewayConfig tokenReview: %w", err)
	}

	return map[string]string{
		baselineKeyPrefixGatewayConfig + "oidc":                      oidc,
		baselineKeyPrefixGatewayConfig + "cookieExpire":              config.Spec.Cookie.Expire.Duration.String(),
		baselineKeyPrefixGatewayConfig + "cookieRefresh":             config.Spec.Cookie.Refresh.Duration.String(),
		baselineKeyPrefixGatewayConfig + "authProxyTimeout":          effectiveAuthProxyTimeout(config),
		baselineKeyPrefixGatewayConfig + "authProxyMaxReplicas":      formatOptionalInt32(config.Spec.AuthProxyMaxReplicas),
		baselineKeyPrefixGatewayConfig + "providerCASecretName":      config.Spec.ProviderCASecretName,
		baselineKeyPrefixGatewayConfig + "verifyProviderCertificate": formatOptionalBool(config.Spec.VerifyProviderCertificate),
		baselineKeyPrefixGatewayConfig + "enableK8sTokenValidation":  formatOptionalBool(config.Spec.EnableK8sTokenValidation),
		baselineKeyPrefixGatewayConfig + "tokenReview":               tokenReview,
	}, nil
}

// gatewayIdentity renders the default Gateway's stable routing identity:
// gateway class plus listener names and ports, sorted by listener name so a
// benign listener reordering still compares equal. The PostUpgrade test
// re-renders the live Gateway and compares the strings.
func gatewayIdentity(defaultGateway *gwapiv1.Gateway) string {
	listeners := make([]string, 0, len(defaultGateway.Spec.Listeners))
	for _, listener := range defaultGateway.Spec.Listeners {
		listeners = append(listeners, fmt.Sprintf("%s:%d", listener.Name, listener.Port))
	}
	slices.Sort(listeners)
	return fmt.Sprintf("gatewayClass=%s;listeners=%s",
		defaultGateway.Spec.GatewayClassName, strings.Join(listeners, ","))
}

// oauthClientBaselineEntries renders the OAuthClient registration as baseline
// entries. Redirect URIs are public URLs, sorted and comma-joined for an
// order-insensitive comparison. The client secret is the credential
// kube-auth-proxy presents to the cluster OAuth server; only its SHA-256
// digest enters the baseline, never the value (CWE-532). wwwChallenge maps to
// the API's respondWithChallenges bool and tokenMaxAge to its optional
// accessTokenMaxAgeSeconds override. grantMethod is captured verbatim so the
// PostUpgrade phase can detect a registration change during the upgrade.
func oauthClientBaselineEntries(oauthClient *oauthv1.OAuthClient) map[string]string {
	redirectURIs := slices.Clone(oauthClient.RedirectURIs)
	slices.Sort(redirectURIs)

	return map[string]string{
		baselineKeyOAuthRedirectURIs: strings.Join(redirectURIs, ","),
		baselineKeyOAuthSecretDigest: sha256Hex(oauthClient.Secret),
		baselineKeyOAuthWWWChallenge: strconv.FormatBool(oauthClient.RespondWithChallenges),
		baselineKeyOAuthTokenMaxAge:  formatOptionalInt32(oauthClient.AccessTokenMaxAgeSeconds),
		baselineKeyOAuthGrantMethod:  string(oauthClient.GrantMethod),
	}
}

// credentialsSecretBaselineEntries renders the kube-auth-proxy credentials
// Secret as baseline entries: EVERY key's value as a SHA-256 digest —
// required and extra keys alike, so the rotation of an extra key cannot
// hide behind the required-key set — plus the sorted key-name list the
// key-set comparison uses. The required keys are always digested, even
// when absent at capture (empty value), so the completeness schema
// derived from an empty Secret keeps requiring them; the PreUpgrade test
// asserts the required keys are present and non-empty beforehand, so a
// captured empty digest means something already failed loudly. Digests
// only; raw values never enter the baseline or failure messages.
func credentialsSecretBaselineEntries(credentialsSecret *corev1.Secret) map[string]string {
	entries := make(map[string]string, len(credentialsSecret.Data)+1)
	for key, value := range credentialsSecret.Data {
		entries[baselineKeyPrefixCredsSecret+key+"Digest"] = sha256Hex(string(value))
	}
	for _, key := range upgradeCredentialsSecretKeys {
		entryKey := baselineKeyPrefixCredsSecret + key + "Digest"
		if _, captured := entries[entryKey]; !captured {
			entries[entryKey] = sha256Hex("")
		}
	}
	entries[baselineKeyPrefixCredsSecret+"keyNames"] = strings.Join(secretKeyNames(credentialsSecret.Data), ",")
	return entries
}

// kubeAuthProxyBaselineEntries renders the kube-auth-proxy Deployment's
// identity, container args and image as baseline entries: the Deployment's
// metadata UID (so a delete-and-recreate during the upgrade is detectable),
// the container's args as flag-keyed value digests via argDigestEntries —
// which refuses secret-like flags outright — and the image reference as-is,
// so digest-pinned references keep their digest and tag references keep
// their tag.
func kubeAuthProxyBaselineEntries(deployment *appsv1.Deployment) (map[string]string, error) {
	container := authProxyContainer(deployment)
	if container == nil {
		return nil, fmt.Errorf("deployment %s/%s has no %s container", deployment.Namespace, deployment.Name, upgradeAuthProxyName)
	}

	argEntries, err := argDigestEntries(container.Args)
	if err != nil {
		return nil, fmt.Errorf("kube-auth-proxy container %s: %w", container.Name, err)
	}

	entries := make(map[string]string, len(argEntries)+2)
	for flag, digest := range argEntries {
		entries[baselineKeyPrefixAuthProxyArgs+flag] = digest
	}
	entries[baselineKeyAuthProxyImage] = container.Image
	entries[baselineKeyAuthProxyUID] = string(deployment.UID)
	return entries, nil
}

// gatewayConfigReady reports whether the GatewayConfig's aggregate Ready
// condition is True ("Ready" is the top-level condition type; the
// service-specific GatewayConfigReady condition is folded into it).
func gatewayConfigReady(config *serviceApi.GatewayConfig) bool {
	for _, condition := range config.GetConditions() {
		if condition.Type == "Ready" {
			return condition.Status == metav1.ConditionTrue
		}
	}
	return false
}

// gatewayAcceptedAndProgrammed reports whether the Gateway reports both
// Gateway API v1 readiness conditions True. Gateway API has no literal Ready
// condition; Accepted plus Programmed is the ready state the suite's other
// Gateway specs assert.
func gatewayAcceptedAndProgrammed(defaultGateway *gwapiv1.Gateway) bool {
	accepted, programmed := false, false
	for _, condition := range defaultGateway.Status.Conditions {
		if condition.ObservedGeneration != defaultGateway.Generation {
			// Stale conditions from an older generation must not read as ready.
			continue
		}
		switch condition.Type {
		case string(gwapiv1.GatewayConditionAccepted):
			accepted = condition.Status == metav1.ConditionTrue
		case string(gwapiv1.GatewayConditionProgrammed):
			programmed = condition.Status == metav1.ConditionTrue
		}
	}
	return accepted && programmed
}

// deploymentAvailable reports whether the Deployment's Available condition is True.
func deploymentAvailable(deployment *appsv1.Deployment) bool {
	for _, condition := range deployment.Status.Conditions {
		if condition.Type == appsv1.DeploymentAvailable {
			return condition.Status == corev1.ConditionTrue
		}
	}
	return false
}

// deploymentRolledOut reports whether the Deployment's current generation
// has fully rolled out: the status observes the generation, every desired
// replica runs the updated template, all desired replicas are available,
// and no replicas beyond the desired count remain. The last condition is
// what rejects a stalled surge rollout: updated and available counts can
// both sit at the desired value while a surplus old pod — the pre-upgrade
// proxy — is still the one serving and the updated pod never becomes ready.
// AvailableReplicas never exceeds total Replicas, so together the available
// and total checks pin the serving pods at exactly the desired, updated
// count, the same convergence kubectl rollout status waits for.
func deploymentRolledOut(deployment *appsv1.Deployment) bool {
	desired := int32(1)
	if deployment.Spec.Replicas != nil {
		desired = *deployment.Spec.Replicas
	}
	if desired <= 0 {
		// A zero-scaled Deployment reports Available at minimum
		// availability zero: no proxy is serving.
		return false
	}
	return deployment.Status.ObservedGeneration == deployment.Generation &&
		deployment.Status.UpdatedReplicas == desired &&
		deployment.Status.AvailableReplicas == desired &&
		deployment.Status.Replicas == desired
}

// authProxyContainer returns the kube-auth-proxy container of the Deployment,
// or nil when absent. The container is named after the proxy itself; see the
// upgradeAuthProxyName comment.
func authProxyContainer(deployment *appsv1.Deployment) *corev1.Container {
	for index := range deployment.Spec.Template.Spec.Containers {
		if deployment.Spec.Template.Spec.Containers[index].Name == upgradeAuthProxyName {
			return &deployment.Spec.Template.Spec.Containers[index]
		}
	}
	return nil
}

// authProviderIsOIDC reads the kube-auth-proxy provider mode from the
// Deployment's container args, distinguishing a failed read from a
// successful one. Skip decisions must retry on error: a transient read
// failure on a BYOIDC cluster must not read as integrated-OAuth and send
// the probe down the wrong path.
func authProviderIsOIDC(ctx context.Context, c client.Client) (bool, error) {
	deployment := &appsv1.Deployment{}
	if err := c.Get(ctx, types.NamespacedName{Name: upgradeAuthProxyName, Namespace: upgradeAuthNamespace}, deployment); err != nil {
		return false, fmt.Errorf("get Deployment %s/%s: %w", upgradeAuthNamespace, upgradeAuthProxyName, err)
	}
	container := authProxyContainer(deployment)
	if container == nil {
		return false, fmt.Errorf("Deployment %s/%s has no %s container", upgradeAuthNamespace, upgradeAuthProxyName, upgradeAuthProxyName)
	}
	return slices.Contains(container.Args, "--provider=oidc"), nil
}

// clusterAuthUsesOIDC reports whether the platform auth stack runs in
// external-OIDC mode: the kube-auth-proxy container carries the
// --provider=oidc arg. It backs the OAuthClient test's OIDC skip; on
// integrated-OAuth clusters the proxy runs --provider=openshift and the
// OAuthClient must exist. Read failures are logged and treated as
// not-OIDC — the safe direction for that caller, whose subsequent
// OAuthClient Get then fails loudly instead of silently passing. Callers
// that branch on the mode to skip work (rather than to keep asserting)
// must use authProviderIsOIDC with retries instead.
func clusterAuthUsesOIDC(t *testing.T, ctx context.Context, c client.Client) bool {
	t.Helper()

	usesOIDC, err := authProviderIsOIDC(ctx, c)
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
		g.Expect(tc.Client().Get(ctx, types.NamespacedName{Name: upgradeGatewayConfigName}, gatewayConfig)).To(Succeed(),
			"GatewayConfig %s should exist before the upgrade", upgradeGatewayConfigName)
		g.Expect(gatewayConfigReady(gatewayConfig)).To(BeTrue(),
			"GatewayConfig %s should be Ready before the upgrade", upgradeGatewayConfigName)
		captured = gatewayConfig
	}, tc.TestTimeouts.authGatewayTimeout, 2*time.Second).Should(Succeed())

	require.NotNil(t, captured)
	entries, err := gatewayConfigBaselineEntries(captured)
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

	gatewayKey := types.NamespacedName{Name: upgradeDefaultGatewayName, Namespace: upgradeAuthNamespace}
	g := NewWithT(t)
	// Capture the object that passed readiness, consistent with the other
	// PreUpgrade tests: readiness conditions can lag a spec change, so a
	// single-shot read could observe a stale generation and hard-fail.
	var captured *gwapiv1.Gateway
	g.Eventually(func(g Gomega) {
		defaultGateway := &gwapiv1.Gateway{}
		g.Expect(tc.Client().Get(ctx, gatewayKey, defaultGateway)).To(Succeed(),
			"Gateway %s/%s should exist before the upgrade", upgradeAuthNamespace, upgradeDefaultGatewayName)
		g.Expect(gatewayAcceptedAndProgrammed(defaultGateway)).To(BeTrue(),
			"Gateway %s/%s should be Accepted and Programmed before the upgrade", upgradeAuthNamespace, upgradeDefaultGatewayName)
		captured = defaultGateway
	}, tc.TestTimeouts.authGatewayTimeout, 2*time.Second).Should(Succeed())

	require.NotNil(t, captured)
	require.NotEmpty(t, captured.UID,
		"Gateway %s/%s should have a UID before the upgrade", upgradeAuthNamespace, upgradeDefaultGatewayName)

	recordPlatformAuthBaseline(t, map[string]string{
		baselineKeyGatewayIdentity: gatewayIdentity(captured),
		baselineKeyGatewayUID:      string(captured.UID),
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

	oauthClient := &oauthv1.OAuthClient{}
	err = tc.Client().Get(ctx, types.NamespacedName{Name: upgradeOAuthClientName}, oauthClient)
	if k8serr.IsNotFound(err) && clusterAuthUsesOIDC(t, ctx, tc.Client()) {
		// Record the legitimate absence in the baseline: the PostUpgrade
		// OAuthClient test skips on a missing OAuthClient only when this
		// marker is present — a registration that existed before the
		// upgrade and vanished is a failure, not a skip.
		recordPlatformAuthBaseline(t, map[string]string{baselineKeyOAuthOIDCAbsent: "true"})
		platformAuthOIDCSkipped = true
		t.Skipf(
			"OAuthClient %s not found and kube-auth-proxy runs --provider=oidc: "+
				"this cluster authenticates via an external OIDC provider instead of the "+
				"integrated OpenShift OAuth server, so there is no platform OAuthClient to "+
				"capture before the upgrade (expected skip on BYOIDC clusters; the "+
				"PostUpgrade OAuthClient test skips the same way)",
			upgradeOAuthClientName,
		)
	}
	require.NoError(t, err, "OAuthClient %s should exist before the upgrade", upgradeOAuthClientName)

	// The secret is asserted non-empty but never rendered: only its digest
	// enters the baseline (CWE-532).
	require.NotEmpty(t, oauthClient.Secret,
		"OAuthClient %s should have a non-empty secret before the upgrade", upgradeOAuthClientName)
	require.NotEmpty(t, oauthClient.RedirectURIs,
		"OAuthClient %s should have redirect URIs before the upgrade", upgradeOAuthClientName)
	for _, uri := range oauthClient.RedirectURIs {
		require.True(t, strings.HasSuffix(uri, gateway.OAuthCallbackPath),
			"OAuthClient %s redirect URIs should end with the oauth2 callback path %s (got %s)",
			upgradeOAuthClientName, gateway.OAuthCallbackPath, uri)
	}
	require.NotEmpty(t, oauthClient.GrantMethod,
		"OAuthClient %s should have a non-empty grantMethod before the upgrade", upgradeOAuthClientName)

	recordPlatformAuthBaseline(t, oauthClientBaselineEntries(oauthClient))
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
	secretKey := types.NamespacedName{Name: upgradeCredentialsSecretName, Namespace: upgradeAuthNamespace}
	require.NoError(t, tc.Client().Get(ctx, secretKey, credentialsSecret),
		"credentials Secret %s/%s should exist before the upgrade", upgradeAuthNamespace, upgradeCredentialsSecretName)

	// secretDataDigests panics on a nil secret, so the digest step relies on
	// this invariant. The check is defense in depth: the pointer cannot
	// actually be nil here (a Go zero value is non-nil and a typed Get cannot
	// nil it), but the explicit assertion documents the invariant and fails
	// loudly should a refactor ever break it.
	require.NotNil(t, credentialsSecret)

	// Key names and emptiness only: values are compared as digests and must
	// never reach a failure message (CWE-532). requireSecretKeyPresent
	// never hands the Data map itself to testify, which would render the
	// raw values on failure.
	for _, key := range upgradeCredentialsSecretKeys {
		requireSecretKeyPresent(t, credentialsSecret.Data, key, upgradeAuthNamespace, upgradeCredentialsSecretName)
		require.NotEmpty(t, credentialsSecret.Data[key],
			"credentials Secret %s/%s key %s should be non-empty", upgradeAuthNamespace, upgradeCredentialsSecretName, key)
	}

	recordPlatformAuthBaseline(t, credentialsSecretBaselineEntries(credentialsSecret))
}

// TestPreUpgradeKubeAuthProxyAvailable verifies that the kube-auth-proxy
// Deployment is Available with all desired replicas ready before the upgrade,
// captures its identity (UID), container arg digests and image into the
// baseline, and — as the final PreUpgrade test — persists the complete
// accumulated baseline via saveUpgradeBaseline (see the file comment for the
// assembly design).
func TestPreUpgradeKubeAuthProxyAvailable(t *testing.T) {
	skipUnlessUpgradePhase(t, PreUpgrade)

	tc, err := NewTestContext(t)
	require.NoError(t, err)
	ctx := tc.Context()

	deploymentKey := types.NamespacedName{Name: upgradeAuthProxyName, Namespace: upgradeAuthNamespace}
	g := NewWithT(t)
	// Capture the object that passed readiness: a second read could pick up
	// a newer template revision whose pods were never verified.
	var captured *appsv1.Deployment
	g.Eventually(func(g Gomega) {
		deployment := &appsv1.Deployment{}
		g.Expect(tc.Client().Get(ctx, deploymentKey, deployment)).To(Succeed(),
			"Deployment %s/%s should exist before the upgrade", upgradeAuthNamespace, upgradeAuthProxyName)
		g.Expect(deploymentRolledOut(deployment)).To(BeTrue(),
			"Deployment %s/%s should be fully rolled out before the upgrade (current generation observed, "+
				"not scaled to zero, all desired replicas updated and available)",
			upgradeAuthNamespace, upgradeAuthProxyName)
		captured = deployment
	}, tc.TestTimeouts.authGatewayTimeout, 2*time.Second).Should(Succeed())

	require.NotNil(t, captured)
	require.NotEmpty(t, captured.UID,
		"Deployment %s/%s should have a UID before the upgrade", upgradeAuthNamespace, upgradeAuthProxyName)

	// argDigestEntries refuses secret-like args; a live cluster legitimately
	// carrying one must fail here rather than leak into the baseline.
	entries, err := kubeAuthProxyBaselineEntries(captured)
	require.NoError(t, err,
		"should capture kube-auth-proxy baseline entries; secret-like args are refused outright")
	recordPlatformAuthBaseline(t, entries)

	// Completeness guard: refuse to persist a partial baseline. An earlier
	// failed test or a -run filter would otherwise leave holes that the
	// PostUpgrade key iteration would silently skip.
	requireCompletePlatformAuthBaseline(t, platformAuthBaseline)

	// Final assembly: persist the complete baseline exactly once.
	require.NoError(t, saveUpgradeBaseline(ctx, tc.Client(), platformAuthBaseline),
		"should save the platform-auth baseline ConfigMap %s/%s", upgradeBaselineNamespace, upgradeBaselineCMName)
	t.Logf("captured %d platform-auth baseline entries into ConfigMap %s/%s",
		len(platformAuthBaseline), upgradeBaselineNamespace, upgradeBaselineCMName)
}

// failureRecorder captures testify failure output instead of writing it to
// the real test log, so a unit test can assert on what would have been
// rendered without leaking anything itself.
type failureRecorder struct {
	failures []string
}

func (r *failureRecorder) Errorf(format string, args ...any) {
	r.failures = append(r.failures, fmt.Sprintf(format, args...))
}

func (r *failureRecorder) FailNow() {}

// secretKeyNames returns the sorted key names of a Secret's Data map — names
// only, never values, so they are safe to render in failure messages.
func secretKeyNames(data map[string][]byte) []string {
	keys := make([]string, 0, len(data))
	for key := range data {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

// requireSecretKeyPresent asserts data carries key WITHOUT ever passing data
// itself to testify: assertion helpers render their arguments on failure,
// and rendering a Secret's Data map would print every raw value into the
// test log (CWE-532). The failure message names the wanted key and the
// actual key names only.
func requireSecretKeyPresent(t require.TestingT, data map[string][]byte, key, namespace, name string) {
	_, present := data[key]
	require.True(t, present,
		"Secret %s/%s should carry key %s; actual keys: %v",
		namespace, name, key, secretKeyNames(data))
}

// TestRequireSecretKeyPresentDoesNotLeakValues pins the CWE-532 guard of the
// credentials-Secret key check: on a missing key the failure must render the
// wanted key and the actual key names, and must never contain any value
// bytes from the Secret's Data. The bug it guards against: require.Contains
// renders its map argument on failure, printing raw secret values.
func TestRequireSecretKeyPresentDoesNotLeakValues(t *testing.T) {
	data := map[string][]byte{
		"client-secret": []byte("RAW-CLIENT-SECRET-VALUE"),
		"cookie-secret": []byte("RAW-COOKIE-SECRET-VALUE"),
	}

	recorder := &failureRecorder{}
	requireSecretKeyPresent(recorder, data, "missing-key", "test-ns", "test-secret")

	require.NotEmpty(t, recorder.failures, "a missing key must fail the check")
	rendered := strings.Join(recorder.failures, "\n")
	require.Contains(t, rendered, "missing-key")
	require.Contains(t, rendered, "client-secret", "key names are safe to render")
	// A rendered Data map leaks the values in either form: as the ASCII
	// string (fmt %%s/%%v of a string conversion) or as the hex byte
	// sequence %#v produces for []byte (0x52, 0x41, ... — the raw value,
	// merely encoded). Neither may appear.
	require.NotContains(t, rendered, "RAW-CLIENT-SECRET-VALUE")
	require.NotContains(t, rendered, "RAW-COOKIE-SECRET-VALUE")
	require.NotContains(t, rendered, "[]uint8{", "the Data map itself must never be rendered")

	t.Run("present key passes without failing", func(t *testing.T) {
		recorder := &failureRecorder{}
		requireSecretKeyPresent(recorder, data, "cookie-secret", "test-ns", "test-secret")
		require.Empty(t, recorder.failures)
	})
}

// TestDeploymentRolledOut pins the rollout-completeness predicate, above all
// the stalled-surge case: updated and available counts can both sit at the
// desired value while a surplus old pod — the pre-upgrade proxy — is still
// the one serving and the updated pod never becomes ready. Total replicas
// beyond the desired count must reject the rollout as incomplete, the same
// condition kubectl rollout status waits for. No cluster access.
func TestDeploymentRolledOut(t *testing.T) {
	deployment := func(generation, observed int64, updated, available, total int32) *appsv1.Deployment {
		desired := int32(1)
		return &appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{Generation: generation},
			Spec:       appsv1.DeploymentSpec{Replicas: &desired},
			Status: appsv1.DeploymentStatus{
				ObservedGeneration: observed,
				UpdatedReplicas:    updated,
				AvailableReplicas:  available,
				Replicas:           total,
			},
		}
	}

	tests := []struct {
		name string
		d    *appsv1.Deployment
		want bool
	}{
		{name: "completed rollout", d: deployment(2, 2, 1, 1, 1), want: true},
		{name: "stalled surge keeps a surplus old pod serving", d: deployment(2, 2, 1, 1, 2), want: false},
		{name: "status does not observe the current generation", d: deployment(2, 1, 1, 1, 1), want: false},
		{name: "updated pod not yet available", d: deployment(2, 2, 1, 0, 1), want: false},
		{name: "old template still in place", d: deployment(2, 2, 0, 1, 1), want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, deploymentRolledOut(tt.d))
		})
	}

	t.Run("nil replicas defaults to one", func(t *testing.T) {
		d := deployment(1, 1, 1, 1, 1)
		d.Spec.Replicas = nil
		require.True(t, deploymentRolledOut(d))
	})

	t.Run("scaled deployment requires the full count with no surplus", func(t *testing.T) {
		replicas := int32(3)
		d := deployment(2, 2, 3, 3, 4)
		d.Spec.Replicas = &replicas
		require.False(t, deploymentRolledOut(d))
		d.Status.Replicas = 3
		require.True(t, deploymentRolledOut(d))
	})

	t.Run("zero-scaled deployment is not rolled out", func(t *testing.T) {
		replicas := int32(0)
		d := deployment(2, 2, 0, 0, 0)
		d.Spec.Replicas = &replicas
		require.False(t, deploymentRolledOut(d),
			"a zero-scaled proxy reports Available at minimum availability zero and must not read as serving")
	})
}

// TestGatewayAcceptedAndProgrammed pins the Gateway readiness predicate:
// Accepted and Programmed must both be True and observe the Gateway's
// current generation, so conditions left over from an older generation
// cannot read as ready. No cluster access.
func TestGatewayAcceptedAndProgrammed(t *testing.T) {
	gateway := func(generation, acceptedObserved, programmedObserved int64) *gwapiv1.Gateway {
		return &gwapiv1.Gateway{
			ObjectMeta: metav1.ObjectMeta{Generation: generation},
			Status: gwapiv1.GatewayStatus{
				Conditions: []metav1.Condition{
					{
						Type:               string(gwapiv1.GatewayConditionAccepted),
						Status:             metav1.ConditionTrue,
						ObservedGeneration: acceptedObserved,
					},
					{
						Type:               string(gwapiv1.GatewayConditionProgrammed),
						Status:             metav1.ConditionTrue,
						ObservedGeneration: programmedObserved,
					},
				},
			},
		}
	}

	require.True(t, gatewayAcceptedAndProgrammed(gateway(3, 3, 3)),
		"current-generation True conditions must read as ready")
	require.False(t, gatewayAcceptedAndProgrammed(gateway(4, 3, 4)),
		"an Accepted condition from an older generation must not read as ready")
	require.False(t, gatewayAcceptedAndProgrammed(gateway(4, 4, 3)),
		"a Programmed condition from an older generation must not read as ready")
}

// TestEffectiveAuthProxyTimeout pins the timeout resolution the gateway
// controller applies: the deprecated authTimeout field takes precedence over
// authProxyTimeout, and the default is 5s. The resolved value is normalized
// through time.Duration.String() so a legacy "60s" and a migrated
// authProxyTimeout of 1m capture the same effective timeout, while dropping
// a larger legacy timeout registers as the change it is. A legacy value that
// does not parse as a duration is captured verbatim.
func TestEffectiveAuthProxyTimeout(t *testing.T) {
	tests := []struct {
		name   string
		config *serviceApi.GatewayConfig
		want   string
	}{
		{
			name: "deprecated field wins over the modern field",
			config: &serviceApi.GatewayConfig{Spec: serviceApi.GatewayConfigSpec{
				AuthTimeout:      "20s",
				AuthProxyTimeout: metav1.Duration{Duration: 5 * time.Second},
			}},
			want: "20s",
		},
		{
			name: "legacy value normalizes to the modern representation",
			config: &serviceApi.GatewayConfig{Spec: serviceApi.GatewayConfigSpec{
				AuthTimeout: "60s",
			}},
			want: "1m0s",
		},
		{
			name: "modern equivalent of the normalized legacy value",
			config: &serviceApi.GatewayConfig{Spec: serviceApi.GatewayConfigSpec{
				AuthProxyTimeout: metav1.Duration{Duration: time.Minute},
			}},
			want: "1m0s",
		},
		{
			name: "unparseable legacy value is captured verbatim",
			config: &serviceApi.GatewayConfig{Spec: serviceApi.GatewayConfigSpec{
				AuthTimeout: "not-a-duration",
			}},
			want: "not-a-duration",
		},
		{
			name: "modern field alone",
			config: &serviceApi.GatewayConfig{Spec: serviceApi.GatewayConfigSpec{
				AuthProxyTimeout: metav1.Duration{Duration: 10 * time.Second},
			}},
			want: "10s",
		},
		{
			name:   "neither field set falls back to the default",
			config: &serviceApi.GatewayConfig{},
			want:   "5s",
		},
		{
			name:   "nil config falls back to the default",
			config: nil,
			want:   "5s",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, effectiveAuthProxyTimeout(tt.config))
		})
	}
}

// TestGatewayConfigBaselineEntriesEffectiveTimeout pins that the baseline
// records the effective timeout: with a legacy authTimeout of 20s shadowing
// a modern authProxyTimeout of 5s, the entry must hold 20s, so removing the
// legacy field during an upgrade cannot silently shorten the timeout.
func TestGatewayConfigBaselineEntriesEffectiveTimeout(t *testing.T) {
	config := &serviceApi.GatewayConfig{Spec: serviceApi.GatewayConfigSpec{
		AuthTimeout:      "20s",
		AuthProxyTimeout: metav1.Duration{Duration: 5 * time.Second},
	}}
	entries, err := gatewayConfigBaselineEntries(config)
	require.NoError(t, err)
	require.Equal(t, "20s", entries[baselineKeyPrefixGatewayConfig+"authProxyTimeout"],
		"the baseline must record the effective timeout, not the shadowed modern field")
}

// TestCredentialsSecretBaselineEntriesKeyNames pins that the baseline
// captures the Secret's full sorted key-name set, so a key added or dropped
// by the upgrade compares against what was actually captured — not a
// hardcoded key list that would false-fail on an extra key or miss a
// dropped one.
func TestCredentialsSecretBaselineEntriesKeyNames(t *testing.T) {
	secret := &corev1.Secret{Data: map[string][]byte{
		gateway.EnvClientID:     []byte("id"),
		gateway.EnvClientSecret: []byte("secret"),
		gateway.EnvCookieSecret: []byte("cookie"),
		"extra-key":             []byte("extra"),
	}}
	entries := credentialsSecretBaselineEntries(secret)
	require.Equal(t,
		strings.Join(secretKeyNames(secret.Data), ","),
		entries[baselineKeyPrefixCredsSecret+"keyNames"])
	// Every key's value is digested — extras included, so an extra key's
	// rotation cannot hide behind the required-key set.
	for key, value := range secret.Data {
		require.Equal(t, sha256Hex(string(value)),
			entries[baselineKeyPrefixCredsSecret+key+"Digest"],
			"key %q must be digest-captured", key)
	}
	require.Len(t, entries, len(secret.Data)+1,
		"one digest per key plus the key-name list, nothing else")

	// The required keys are digested even when absent at capture, so the
	// completeness schema derived from an empty Secret keeps requiring
	// them — an absent required key digests the empty string and any
	// post-upgrade materialization then fails loudly.
	empty := credentialsSecretBaselineEntries(&corev1.Secret{})
	for _, key := range upgradeCredentialsSecretKeys {
		require.Equal(t, sha256Hex(""), empty[baselineKeyPrefixCredsSecret+key+"Digest"],
			"required key %q must always produce a digest entry", key)
	}
	require.Empty(t, empty[baselineKeyPrefixCredsSecret+"keyNames"])
}

// PostUpgrade phase: the seven preservation tests. Each loads the baseline
// ConfigMap captured by the PreUpgrade phase and compares the live auth
// stack against it. A real upgrade legitimately advances the kube-auth-proxy
// image digest or tag, so the image is compared repository-to-repository
// (imageRepository below). The Gateway, OAuthClient and kube-auth-proxy
// Deployment UIDs are compared too, so a delete-and-recreate during the
// upgrade fails loudly, and the kube-auth-proxy args are compared as an
// exact map (both directions): a flag added post-upgrade fails just like a
// removed one, and every occurrence of a repeated flag enters its entry. Failure messages name resources, flags and baseline keys;
// digests may appear in diffs, raw secret values never.

// requirePostUpgradeBaseline loads the baseline ConfigMap captured by the
// PreUpgrade phase, surfacing loadUpgradeBaseline's distinct "no baseline
// found — was the PreUpgrade phase run" error as a hard failure: a
// PostUpgrade run without its PreUpgrade counterpart must fail loudly,
// never pass or skip.
func requirePostUpgradeBaseline(t *testing.T, ctx context.Context, c client.Client) map[string]string {
	t.Helper()
	baseline, err := loadUpgradeBaseline(ctx, c)
	require.NoError(t, err,
		"should load the platform-auth baseline ConfigMap %s/%s captured by the PreUpgrade phase",
		upgradeBaselineNamespace, upgradeBaselineCMName)
	requireBaselineSchemaVersion(t, baseline)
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
		key, upgradeBaselineNamespace, upgradeBaselineCMName)
	return value
}

// imageRepository returns the repository component of an image reference,
// stripping any digest (everything after "@") and any tag (a colon after
// the last slash, so registry ports such as registry:5000/repo keep their
// port). A real upgrade legitimately advances the image digest or tag, so
// the PostUpgrade image comparison is repository-to-repository; the
// baseline's full kubeauthproxy.image reference (digest or tag included) is
// parsed on both sides.
func imageRepository(image string) string {
	repository, _, _ := strings.Cut(image, "@")
	if colonIndex := strings.LastIndex(repository, ":"); colonIndex > strings.LastIndex(repository, "/") {
		repository = repository[:colonIndex]
	}
	return repository
}

// assertSettingsSubset recursively asserts that baseline settings survive in
// current: mappings are compared as subsets (fields newly introduced by an
// upgrade are allowed inside existing settings), scalars and lists must
// match exactly. Failure messages name the setting path and the missing
// keys, never values.
func assertSettingsSubset(t require.TestingT, resource, settingPath string, baseline, current any) {
	baselineMap, baselineIsMap := baseline.(map[string]any)
	if !baselineIsMap {
		require.Equal(t, baseline, current, "%s setting %q changed after the upgrade", resource, settingPath)
		return
	}
	currentMap, currentIsMap := current.(map[string]any)
	require.True(t, currentIsMap,
		"%s setting %q changed shape after the upgrade: expected a mapping", resource, settingPath)

	missing := make([]string, 0)
	for key := range baselineMap {
		if _, exists := currentMap[key]; !exists {
			missing = append(missing, key)
		}
	}
	slices.Sort(missing)
	require.Empty(t, missing, "%s lost settings after the upgrade at %q: %v", resource, settingPath, missing)

	for key, baselineValue := range baselineMap {
		assertSettingsSubset(t, resource, settingPath+"."+key, baselineValue, currentMap[key])
	}
}

// requireJSONSettingPreserved compares a JSON-serialized baseline entry with
// the current rendering under subset semantics, aligned with the flat-entry
// rules: a baseline carrying the "unset" marker may take ANY current value
// (the nested setting was nil at capture, and the upgrade materializing it
// is an introduction, not a change), while a concrete baseline value that
// the current rendering reports absent is a removed setting — a failure.
// Otherwise both sides must unmarshal and assertSettingsSubset applies the
// recursive subset comparison (new nested fields introduced by the upgrade
// are allowed, dropped or changed ones are not).
func requireJSONSettingPreserved(t require.TestingT, resource, key, baselineValue, currentValue string) {
	if baselineValue == baselineUnset {
		return
	}
	// A concrete baseline value may not become unset: this is the
	// JSON-comparison's removed-setting branch, kept as one unconditional
	// check instead of an if-block around a constant-failing assertion.
	require.NotEqual(t, baselineUnset, currentValue,
		"%s setting %q was removed after the upgrade", resource, key)
	var baselineJSON, currentJSON any
	require.NoError(t, json.Unmarshal([]byte(baselineValue), &baselineJSON),
		"baseline entry %q should be valid JSON or %q", key, baselineUnset)
	require.NoError(t, json.Unmarshal([]byte(currentValue), &currentJSON),
		"%s setting %q should render as valid JSON", resource, key)
	assertSettingsSubset(t, resource, key, baselineJSON, currentJSON)
}

// gatewayConfigJSONBaselineKeys are the GatewayConfig baseline entries whose
// values are serialized JSON compared under recursive subset semantics
// rather than as flat scalars.
var gatewayConfigJSONBaselineKeys = map[string]struct{}{
	baselineKeyPrefixGatewayConfig + "oidc":        {},
	baselineKeyPrefixGatewayConfig + "tokenReview": {},
}

// requireSettingsEntriesPreserved asserts that every baseline GatewayConfig
// entry survives the upgrade under subset semantics:
//
//   - iteration is over the BASELINE entries, so current-only entries —
//     fields the current rendering knows that the baseline lacks — are
//     allowed as newly introduced;
//   - a baseline entry carrying the "unset" marker may take ANY current
//     value: the field was nil at capture, and an upgrade materializing a
//     computed default for it (e.g. authProxyMaxReplicas: 10) is an
//     introduction, not a change;
//   - a baseline entry with a concrete value must still exist in the
//     current rendering (a removed setting fails, named) and match
//     exactly;
//   - the JSON-serialized entries (oidc, tokenReview) route through
//     requireJSONSettingPreserved, which applies the same allowance inside
//     nested settings.
//
// The capture-time completeness guard guarantees a same-version baseline
// carries the full schema, so baseline-side iteration does not weaken the
// missing-baseline-entry hard-fail rule. The TestingT parameter (not
// *testing.T) is what lets the unit tests below pin the failure branches
// through failureRecorder without a cluster.
func requireSettingsEntriesPreserved(t require.TestingT, resource string, baseline, current map[string]string) {
	markerKeys, err := gatewayConfigMarkerEncodedKeys()
	require.NoError(t, err, "should derive the GatewayConfig marker-encoded keys")
	for key, baselineValue := range baseline {
		if _, isJSON := gatewayConfigJSONBaselineKeys[key]; isJSON {
			requireJSONSettingPreserved(t, resource, key, baselineValue, current[key])
			continue
		}
		if _, isMarkerKey := markerKeys[key]; baselineValue == baselineUnset && isMarkerKey {
			// The field was nil at capture: the upgrade introducing a
			// value for it is allowed (the newly-introduced-field
			// allowance above), so any current value passes. Only
			// marker-encoded keys earn this skip — see
			// gatewayConfigMarkerEncodedKeys.
			continue
		}
		currentValue, exists := current[key]
		require.True(t, exists, "%s setting %q was removed after the upgrade", resource, key)
		require.Equal(t, baselineValue, currentValue,
			"%s setting %q changed after the upgrade", resource, key)
	}
}

// gatewayConfigMarkerEncodedKeys returns the GatewayConfig baseline keys
// whose encoders emit baselineUnset for an absent field. The set is
// derived by rendering an all-absent GatewayConfig, so a newly added
// optional field joins it automatically instead of relying on a
// hand-maintained list that a schema change could silently desync. Only
// these keys honor the unset-marker skip in requireSettingsEntriesPreserved:
// a raw-string field (e.g. providerCASecretName) whose value happens to
// equal the marker — a CA Secret literally named "unset" — must compare
// exactly, or a changed value would silently pass.
func gatewayConfigMarkerEncodedKeys() (map[string]struct{}, error) {
	entries, err := gatewayConfigBaselineEntries(&serviceApi.GatewayConfig{})
	if err != nil {
		return nil, fmt.Errorf("render all-absent GatewayConfig baseline: %w", err)
	}
	markerKeys := make(map[string]struct{}, len(entries))
	for key, value := range entries {
		if value == baselineUnset {
			markerKeys[key] = struct{}{}
		}
	}
	return markerKeys, nil
}

// settingsComparisonFails reports whether requireSettingsEntriesPreserved
// fails on the given maps, without failing the caller's test: the
// comparison runs against a failureRecorder, which implements
// require.TestingT, collects the failure messages and never terminates the
// test. This pins the comparison's failure branches in unit tests that
// never touch a cluster.
func settingsComparisonFails(baseline, current map[string]string) bool {
	recorder := &failureRecorder{}
	requireSettingsEntriesPreserved(recorder, "GatewayConfig default-gateway", baseline, current)
	return len(recorder.failures) > 0
}

// TestRequireSettingsEntriesPreserved pins the subset semantics of the
// GatewayConfig PostUpgrade comparison: an upgraded operator may materialize
// computed defaults (e.g. authProxyMaxReplicas: 10) into spec fields the
// baseline captured as nil — an introduction, allowed — while changed,
// removed and lost settings still fail. No cluster access.
func TestRequireSettingsEntriesPreserved(t *testing.T) {
	resource := "GatewayConfig default-gateway"

	passCases := []struct {
		name     string
		baseline map[string]string
		current  map[string]string
	}{
		{
			name:     "unset baseline may take a materialized current value (authProxyMaxReplicas default)",
			baseline: map[string]string{"gatewayconfig.authProxyMaxReplicas": baselineUnset},
			current:  map[string]string{"gatewayconfig.authProxyMaxReplicas": "10"},
		},
		{
			name:     "unset baseline may stay unset",
			baseline: map[string]string{"gatewayconfig.authProxyMaxReplicas": baselineUnset},
			current:  map[string]string{"gatewayconfig.authProxyMaxReplicas": baselineUnset},
		},
		{
			name:     "concrete baseline value is preserved unchanged",
			baseline: map[string]string{"gatewayconfig.cookieExpire": "4h0m0s"},
			current:  map[string]string{"gatewayconfig.cookieExpire": "4h0m0s"},
		},
		{
			name:     "current-only entry (field newly introduced by the upgrade) is allowed",
			baseline: map[string]string{"gatewayconfig.cookieExpire": "4h0m0s"},
			current: map[string]string{
				"gatewayconfig.cookieExpire":         "4h0m0s",
				"gatewayconfig.someNewFutureSetting": "introduced-by-upgrade",
			},
		},
		{
			name:     "nested JSON setting unset at capture may become an object",
			baseline: map[string]string{"gatewayconfig.tokenReview": baselineUnset},
			current:  map[string]string{"gatewayconfig.tokenReview": `{"auditIntervalSeconds":300}`},
		},
		{
			name:     "nested JSON setting may gain fields inside existing settings",
			baseline: map[string]string{"gatewayconfig.oidc": `{"issuer":"https://sso.example.com"}`},
			current:  map[string]string{"gatewayconfig.oidc": `{"issuer":"https://sso.example.com","newField":true}`},
		},
		{
			// providerCASecretName is captured as the raw string with no
			// absence encoding, so a CA Secret literally named "unset" must
			// still compare exactly — only marker-encoded keys may skip.
			name:     "raw-string field whose value collides with the unset marker compares exactly when unchanged",
			baseline: map[string]string{"gatewayconfig.providerCASecretName": baselineUnset},
			current:  map[string]string{"gatewayconfig.providerCASecretName": baselineUnset},
		},
	}

	for _, tt := range passCases {
		t.Run(tt.name, func(t *testing.T) {
			requireSettingsEntriesPreserved(t, resource, tt.baseline, tt.current)
		})
	}

	failCases := []struct {
		name     string
		baseline map[string]string
		current  map[string]string
	}{
		{
			name:     "concrete baseline value changed",
			baseline: map[string]string{"gatewayconfig.cookieExpire": "4h0m0s"},
			current:  map[string]string{"gatewayconfig.cookieExpire": "2h0m0s"},
		},
		{
			name:     "concrete baseline entry removed from the current rendering",
			baseline: map[string]string{"gatewayconfig.providerCASecretName": "custom-ca"},
			current:  map[string]string{},
		},
		{
			name:     "nested JSON setting carried a concrete value that the current rendering dropped",
			baseline: map[string]string{"gatewayconfig.oidc": `{"issuer":"https://sso.example.com"}`},
			current:  map[string]string{"gatewayconfig.oidc": baselineUnset},
		},
		{
			name:     "nested JSON setting lost a baseline key",
			baseline: map[string]string{"gatewayconfig.oidc": `{"issuer":"https://sso.example.com"}`},
			current:  map[string]string{"gatewayconfig.oidc": `{}`},
		},
		{
			name:     "nested JSON scalar setting changed",
			baseline: map[string]string{"gatewayconfig.oidc": `{"issuer":"https://old.example.com"}`},
			current:  map[string]string{"gatewayconfig.oidc": `{"issuer":"https://new.example.com"}`},
		},
		{
			// The mirror of the pass case above: a CA Secret named "unset"
			// changing to another secret must fail, not silently skip.
			name:     "raw-string field whose value collides with the unset marker fails when changed",
			baseline: map[string]string{"gatewayconfig.providerCASecretName": baselineUnset},
			current:  map[string]string{"gatewayconfig.providerCASecretName": "other-ca"},
		},
	}

	for _, tt := range failCases {
		t.Run(tt.name, func(t *testing.T) {
			require.True(t, settingsComparisonFails(tt.baseline, tt.current),
				"the comparison should fail: baseline %v, current %v", tt.baseline, tt.current)
		})
	}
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
	require.NoError(t, tc.Client().Get(ctx, types.NamespacedName{Name: upgradeGatewayConfigName}, gatewayConfig),
		"GatewayConfig %s should still exist after the upgrade", upgradeGatewayConfigName)

	currentEntries, err := gatewayConfigBaselineEntries(gatewayConfig)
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
		if strings.HasPrefix(key, baselineKeyPrefixGatewayConfig) {
			baselineEntries[key] = value
		}
	}
	// A partially restored baseline must not silently narrow the subset
	// comparison: require every schema key this suite version writes, so a
	// lost entry (e.g. gatewayconfig.cookieExpire) fails here instead of
	// never being compared.
	schemaEntries, err := gatewayConfigBaselineEntries(&serviceApi.GatewayConfig{})
	require.NoError(t, err, "should derive the GatewayConfig baseline schema keys")
	for key := range schemaEntries {
		require.Contains(t, baselineEntries, key,
			"baseline ConfigMap %s/%s is missing %s: the PreUpgrade capture or the baseline "+
				"restore is incomplete; re-run the full PreUpgrade phase before the PostUpgrade phase",
			upgradeBaselineNamespace, upgradeBaselineCMName, key)
	}

	requireSettingsEntriesPreserved(t, "GatewayConfig "+upgradeGatewayConfigName, baselineEntries, currentEntries)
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
	gatewayKey := types.NamespacedName{Name: upgradeDefaultGatewayName, Namespace: upgradeAuthNamespace}
	require.NoError(t, tc.Client().Get(ctx, gatewayKey, defaultGateway),
		"Gateway %s/%s should still exist after the upgrade", upgradeAuthNamespace, upgradeDefaultGatewayName)

	require.Equal(t, requireBaselineEntry(t, baseline, baselineKeyGatewayIdentity), gatewayIdentity(defaultGateway),
		"Gateway %s/%s routing identity (gateway class, listeners) changed after the upgrade",
		upgradeAuthNamespace, upgradeDefaultGatewayName)
	require.Equal(t, requireBaselineEntry(t, baseline, baselineKeyGatewayUID), string(defaultGateway.UID),
		"Gateway %s/%s was recreated during the upgrade: its UID changed",
		upgradeAuthNamespace, upgradeDefaultGatewayName)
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
	err = tc.Client().Get(ctx, types.NamespacedName{Name: upgradeOAuthClientName}, oauthClient)
	if k8serr.IsNotFound(err) {
		// The skip is licensed only by a recorded absence: an OAuthClient
		// that existed before the upgrade and is now gone is a regression.
		_, absentAtCapture := baseline[baselineKeyOAuthOIDCAbsent]
		require.True(t, absentAtCapture,
			"OAuthClient %s is missing after the upgrade but the baseline carries its registration: "+
				"the upgrade removed the platform OAuthClient", upgradeOAuthClientName)
		require.True(t, clusterAuthUsesOIDC(t, ctx, tc.Client()),
			"OAuthClient %s is missing after the upgrade and kube-auth-proxy no longer runs "+
				"--provider=oidc: the auth stack changed provider mode", upgradeOAuthClientName)
		t.Skipf(
			"OAuthClient %s not found and kube-auth-proxy runs --provider=oidc: "+
				"this cluster authenticates via an external OIDC provider instead of the "+
				"integrated OpenShift OAuth server, and the PreUpgrade phase recorded the "+
				"absence (expected skip on BYOIDC clusters)",
			upgradeOAuthClientName,
		)
	}
	require.NoError(t, err, "OAuthClient %s should still exist after the upgrade", upgradeOAuthClientName)

	currentEntries := oauthClientBaselineEntries(oauthClient)
	comparisons := []struct {
		key string
		msg string
	}{
		{baselineKeyOAuthGrantMethod, "grantMethod changed after the upgrade (registration changed)"},
		{baselineKeyOAuthRedirectURIs, "redirectURIs changed after the upgrade"},
		{baselineKeyOAuthSecretDigest, "secret was rotated during the upgrade (sha256 digest mismatch)"},
		{baselineKeyOAuthWWWChallenge, "respondWithChallenges changed after the upgrade"},
		{baselineKeyOAuthTokenMaxAge, "accessTokenMaxAgeSeconds changed after the upgrade"},
	}
	for _, comparison := range comparisons {
		require.Equal(t, requireBaselineEntry(t, baseline, comparison.key), currentEntries[comparison.key],
			"OAuthClient %s %s", upgradeOAuthClientName, comparison.msg)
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
		mode, err := authProviderIsOIDC(ctx, tc.Client())
		g.Expect(err).NotTo(HaveOccurred(), "reading the kube-auth-proxy provider mode")
		usesOIDC = mode
	}, tc.TestTimeouts.authGatewayTimeout, 2*time.Second).Should(Succeed())

	// On BYOIDC clusters the redirect targets the external identity
	// provider, not the integrated OpenShift OAuth server, so the probe
	// cannot assert on oauth/authorize. The skip is licensed only by a
	// recorded absence, mirroring TestPostUpgradeOAuthClientRegistration
	// Preserved: a provider switch from OpenShift OAuth to oidc during the
	// upgrade is a default-ingress auth regression, not a skip.
	if usesOIDC {
		_, absentAtCapture := baseline[baselineKeyOAuthOIDCAbsent]
		require.True(t, absentAtCapture,
			"kube-auth-proxy runs --provider=oidc after the upgrade but the baseline carries an "+
				"OpenShift OAuth capture: the upgrade switched the default ingress off the integrated "+
				"OAuth server")
		t.Skipf(
			"kube-auth-proxy runs --provider=oidc and the PreUpgrade phase recorded the absence: " +
				"this cluster authenticates via an external OIDC provider instead of the integrated " +
				"OpenShift OAuth server, so the redirect targets the identity provider (expected " +
				"skip on BYOIDC clusters)",
		)
	}

	gatewayConfig := &serviceApi.GatewayConfig{}
	require.NoError(t, tc.Client().Get(ctx, types.NamespacedName{Name: upgradeGatewayConfigName}, gatewayConfig),
		"GatewayConfig %s should still exist after the upgrade", upgradeGatewayConfigName)
	hostname, err := gateway.GetFQDN(ctx, tc.Client(), gatewayConfig)
	require.NoError(t, err, "should resolve the default ingress hostname from GatewayConfig %s", upgradeGatewayConfigName)
	probeURL := "https://" + hostname + "/"

	probe := oauthProbeClient()
	// EventuallyWithT collects the last attempt's assertion failures, so a
	// timeout reports the actual probe result — status, Location validation
	// or transport error — instead of a bare "never became true".
	require.EventuallyWithT(t, func(ct *assert.CollectT) {
		// The router or Envoy can briefly serve errors right after the
		// operator upgrade while backends settle; each attempt gets its own
		// bounded context so one hung connection cannot stall the probe.
		probeCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		statusCode, location, err := probeOAuthRedirect(probeCtx, probe, probeURL)
		if err != nil {
			assert.NoError(ct, err, "probe attempt failed")
			return
		}
		assert.NoError(ct, oauthRedirectError(statusCode, location), "redirect validation failed")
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
	secretKey := types.NamespacedName{Name: upgradeCredentialsSecretName, Namespace: upgradeAuthNamespace}
	require.NoError(t, tc.Client().Get(ctx, secretKey, credentialsSecret),
		"credentials Secret %s/%s should still exist after the upgrade", upgradeAuthNamespace, upgradeCredentialsSecretName)

	// Key names only: values are compared as digests elsewhere and must
	// never reach a failure message (CWE-532).
	currentKeys := secretKeyNames(credentialsSecret.Data)

	// The three required keys must still be captured: their digests are
	// static schema entries, so a baseline without them is an incomplete
	// capture, not a legitimately smaller secret.
	for _, key := range upgradeCredentialsSecretKeys {
		requireBaselineEntry(t, baseline, baselineKeyPrefixCredsSecret+key+"Digest")
	}
	capturedKeyNames := requireBaselineEntry(t, baseline, baselineKeyPrefixCredsSecret+"keyNames")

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
			upgradeAuthNamespace, upgradeCredentialsSecretName, captured, currentKeys, capturedKeys)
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
	secretKey := types.NamespacedName{Name: upgradeCredentialsSecretName, Namespace: upgradeAuthNamespace}
	require.NoError(t, tc.Client().Get(ctx, secretKey, credentialsSecret),
		"credentials Secret %s/%s should still exist after the upgrade", upgradeAuthNamespace, upgradeCredentialsSecretName)

	// Iterate the BASELINE digest entries, not the current rendering: a key
	// the upgrade introduced has no baseline entry (allowed), while every
	// captured key — required or extra — must keep its digest. A key whose
	// current digest is missing entirely (removed) also lands here; the
	// key-set test names removals precisely.
	currentDigests := credentialsSecretBaselineEntries(credentialsSecret)
	rotatedKeys := make([]string, 0)
	for entryKey, baselineDigest := range baseline {
		if !strings.HasPrefix(entryKey, baselineKeyPrefixCredsSecret) || !strings.HasSuffix(entryKey, "Digest") {
			continue
		}
		if currentDigests[entryKey] != baselineDigest {
			rotatedKeys = append(rotatedKeys,
				strings.TrimSuffix(strings.TrimPrefix(entryKey, baselineKeyPrefixCredsSecret), "Digest"))
		}
	}
	slices.Sort(rotatedKeys)
	require.Empty(t, rotatedKeys,
		"credentials Secret %s/%s values were rotated (or a captured key removed) during the upgrade "+
			"(sha256 digest mismatch; keys affected: %v)",
		upgradeAuthNamespace, upgradeCredentialsSecretName, rotatedKeys)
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
	deploymentKey := types.NamespacedName{Name: upgradeAuthProxyName, Namespace: upgradeAuthNamespace}
	require.NoError(t, tc.Client().Get(ctx, deploymentKey, deployment),
		"Deployment %s/%s should still exist after the upgrade", upgradeAuthNamespace, upgradeAuthProxyName)

	require.Equal(t, requireBaselineEntry(t, baseline, baselineKeyAuthProxyUID), string(deployment.UID),
		"Deployment %s/%s was recreated during the upgrade: its UID changed",
		upgradeAuthNamespace, upgradeAuthProxyName)

	container := authProxyContainer(deployment)
	require.NotNil(t, container,
		"Deployment %s/%s should still have a %s container after the upgrade",
		upgradeAuthNamespace, upgradeAuthProxyName, upgradeAuthProxyName)

	// Repository-to-repository: a real upgrade advances the image digest or
	// tag; the repository must not change. The failure names both
	// repositories so the operator's image swap is immediately visible.
	baselineImage := requireBaselineEntry(t, baseline, baselineKeyAuthProxyImage)
	baselineRepository := imageRepository(baselineImage)
	currentRepository := imageRepository(container.Image)
	require.Equal(t, baselineRepository, currentRepository,
		"Deployment %s/%s container %s image repository changed after the upgrade: "+
			"current %q != baseline %q (the digest or tag may advance with the upgrade, the repository may not)",
		upgradeAuthNamespace, upgradeAuthProxyName, upgradeAuthProxyName, currentRepository, baselineRepository)

	// argDigestEntries refuses secret-like args; a live cluster legitimately
	// carrying one must fail here rather than be compared.
	currentArgEntries, err := argDigestEntries(container.Args)
	require.NoError(t, err,
		"should digest the current kube-auth-proxy args; secret-like args are refused outright")

	// Assemble the baseline arg map from the kubeauthproxy.args.* entries;
	// a baseline carrying none is an incomplete capture, a failure.
	baselineArgEntries := make(map[string]string)
	for key, value := range baseline {
		if flag, ok := strings.CutPrefix(key, baselineKeyPrefixAuthProxyArgs); ok {
			baselineArgEntries[flag] = value
		}
	}
	require.NotEmpty(t, baselineArgEntries,
		"baseline ConfigMap %s/%s carries no %s* entries: the PreUpgrade capture is incomplete; "+
			"re-run the full PreUpgrade phase before the PostUpgrade phase",
		upgradeBaselineNamespace, upgradeBaselineCMName, baselineKeyPrefixAuthProxyArgs)

	// Exact map equality compares both directions at once: a flag removed
	// by the upgrade and a flag added by it fail equally, and so does a
	// change in a repeated flag's occurrence set. The diff carries
	// flag names and value digests only, never raw values.
	require.Equal(t, baselineArgEntries, currentArgEntries,
		"Deployment %s/%s container %s args changed after the upgrade "+
			"(exact comparison of flag-to-digest entries, both directions)",
		upgradeAuthNamespace, upgradeAuthProxyName, upgradeAuthProxyName)
}

// TestPostUpgradeKubeAuthProxyAvailableAfterUpgrade verifies that the
// upgraded kube-auth-proxy rollout completed: the Deployment reports
// Available and deploymentRolledOut holds — the status observes the current
// generation, all desired replicas are updated and available, and no
// replicas beyond the desired count remain. Available=True alone can be
// satisfied by old pods during a failed rollout, and so can the updated and
// available counts during a stalled surge; see deploymentRolledOut.
func TestPostUpgradeKubeAuthProxyAvailableAfterUpgrade(t *testing.T) {
	skipUnlessUpgradePhase(t, PostUpgrade)

	tc, err := NewTestContext(t)
	require.NoError(t, err)
	ctx := tc.Context()

	deploymentKey := types.NamespacedName{Name: upgradeAuthProxyName, Namespace: upgradeAuthNamespace}
	g := NewWithT(t)
	g.Eventually(func(g Gomega) {
		deployment := &appsv1.Deployment{}
		g.Expect(tc.Client().Get(ctx, deploymentKey, deployment)).To(Succeed(),
			"Deployment %s/%s should still exist after the upgrade", upgradeAuthNamespace, upgradeAuthProxyName)
		g.Expect(deploymentAvailable(deployment)).To(BeTrue(),
			"Deployment %s/%s should be Available after the upgrade; the upgraded auth proxy is not serving",
			upgradeAuthNamespace, upgradeAuthProxyName)
		desiredReplicas := int32(1)
		if deployment.Spec.Replicas != nil {
			desiredReplicas = *deployment.Spec.Replicas
		}
		g.Expect(deploymentRolledOut(deployment)).To(BeTrue(),
			"Deployment %s/%s should be fully rolled out after the upgrade: generation %d observed %d, "+
				"%d updated, %d available, %d total, %d desired — total beyond desired means "+
				"pre-upgrade pods are still the ones serving",
			upgradeAuthNamespace, upgradeAuthProxyName,
			deployment.Generation, deployment.Status.ObservedGeneration,
			deployment.Status.UpdatedReplicas, deployment.Status.AvailableReplicas,
			deployment.Status.Replicas, desiredReplicas)
	}, tc.TestTimeouts.authGatewayTimeout, 2*time.Second).Should(Succeed())
}

// TestAuthProviderIsOIDC pins the provider-mode reader behind the BYOIDC
// skip decisions: a successful read reports the container's provider flag,
// while a failed read (missing Deployment, missing container) surfaces as
// an error callers must retry or fail on — never a silent not-OIDC, which
// would send a BYOIDC cluster down the integrated-OAuth probe path. No
// cluster access: reads run against a fake client.
func TestAuthProviderIsOIDC(t *testing.T) {
	oidcDeployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: upgradeAuthProxyName, Namespace: upgradeAuthNamespace},
		Spec: appsv1.DeploymentSpec{
			Template: corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{Name: upgradeAuthProxyName, Args: []string{"--provider=oidc", "--other-flag"}},
					},
				},
			},
		},
	}
	openshiftDeployment := oidcDeployment.DeepCopy()
	openshiftDeployment.Spec.Template.Spec.Containers[0].Args = []string{"--provider=openshift"}

	cli, err := fakeclient.New(fakeclient.WithObjects(oidcDeployment))
	require.NoError(t, err)
	usesOIDC, err := authProviderIsOIDC(t.Context(), cli)
	require.NoError(t, err)
	require.True(t, usesOIDC, "the kube-auth-proxy container carries --provider=oidc")

	cli, err = fakeclient.New(fakeclient.WithObjects(openshiftDeployment))
	require.NoError(t, err)
	usesOIDC, err = authProviderIsOIDC(t.Context(), cli)
	require.NoError(t, err)
	require.False(t, usesOIDC, "the kube-auth-proxy container carries --provider=openshift")

	cli, err = fakeclient.New()
	require.NoError(t, err)
	_, err = authProviderIsOIDC(t.Context(), cli)
	require.Error(t, err, "a missing Deployment must surface as a read error, not a not-OIDC answer")

	noProxyContainer := oidcDeployment.DeepCopy()
	noProxyContainer.Spec.Template.Spec.Containers[0].Name = "some-other-container"
	cli, err = fakeclient.New(fakeclient.WithObjects(noProxyContainer))
	require.NoError(t, err)
	_, err = authProviderIsOIDC(t.Context(), cli)
	require.Error(t, err, "a Deployment without the proxy container must surface as a read error")
}
