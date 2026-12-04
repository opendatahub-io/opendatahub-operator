package upgradeauth

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	oauthv1 "github.com/openshift/api/oauth/v1"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	k8serr "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	serviceApi "github.com/opendatahub-io/opendatahub-operator/v2/api/services/v1alpha1"
)

// The baseline store persists digest entries into an in-cluster ConfigMap
// that survives the operator upgrade: the PreUpgrade phase saves it, the
// PostUpgrade phase loads it and compares. Every saved baseline also carries
// provenance entries stamped by the store: a schema version (checked
// strictly by the PostUpgrade phase) and the capture timestamp
// (informational only).
const (
	// UpgradeBaselineNamespace hosts the baseline ConfigMap.
	UpgradeBaselineNamespace = "upgrade-platform-auth"
	// UpgradeBaselineCMName is the baseline ConfigMap's name.
	UpgradeBaselineCMName = "upgrade-platform-auth-baseline"
	// baselineKeySchemaVersion is the provenance entry holding the baseline
	// schema version of the suite that captured it.
	baselineKeySchemaVersion = "baseline.schemaVersion"
	// baselineKeyCapturedAt is the provenance entry holding the RFC3339
	// capture timestamp. Informational: the PostUpgrade phase never asserts
	// on it.
	baselineKeyCapturedAt = "baseline.capturedAt"
)

// platformAuthBaselineSchemaVersion is the baseline schema this suite
// version writes and compares. Bump it whenever the set of captured entries
// or the comparison semantics change in a way an older baseline could
// silently satisfy: the PostUpgrade phase refuses a baseline whose schema
// version differs, so a stale baseline fails loudly instead of comparing
// against the wrong schema.
const platformAuthBaselineSchemaVersion = "1"

const (
	// upgradeBaselineManagedByLabel marks the baseline ConfigMap as owned by
	// this test suite. It is a label only — never an owner reference — so the
	// baseline survives operator uninstall and everything else except
	// explicit deletion.
	upgradeBaselineManagedByLabel = "app.kubernetes.io/managed-by"
	// upgradeBaselineManagedByValue is the managed-by label's value.
	upgradeBaselineManagedByValue = "platform-auth-upgrade-tests"
)

// Baseline entry keys. The PostUpgrade tests compare against these exact
// keys, so they must not drift.
const (
	// BaselineKeyPrefixGatewayConfig prefixes per-field GatewayConfig entries.
	BaselineKeyPrefixGatewayConfig = "gatewayconfig."
	// BaselineKeyGatewayIdentity holds the default Gateway's routing identity.
	BaselineKeyGatewayIdentity = "gateway.identity"
	// BaselineKeyGatewayUID holds the default Gateway's metadata UID, so the
	// PostUpgrade phase can detect a delete-and-recreate during the upgrade.
	BaselineKeyGatewayUID = "gateway.uid"
	// BaselineKeyOAuthRedirectURIs holds the sorted, comma-joined redirect URIs.
	BaselineKeyOAuthRedirectURIs = "oauthclient.redirectURIs"
	// BaselineKeyOAuthSecretDigest holds the SHA-256 digest of the OAuthClient secret.
	// #nosec G101 -- baseline ConfigMap entry key name, not a credential
	BaselineKeyOAuthSecretDigest = "oauthclient.secretDigest"
	// BaselineKeyOAuthWWWChallenge holds the respondWithChallenges flag.
	BaselineKeyOAuthWWWChallenge = "oauthclient.wwwChallenge"
	// BaselineKeyOAuthTokenMaxAge holds the accessTokenMaxAgeSeconds override.
	// #nosec G101 -- baseline ConfigMap entry key name, not a credential
	BaselineKeyOAuthTokenMaxAge = "oauthclient.tokenMaxAge"
	// BaselineKeyOAuthGrantMethod holds the OAuthClient's grantMethod, so the
	// PostUpgrade phase can detect a registration change during the upgrade.
	BaselineKeyOAuthGrantMethod = "oauthclient.grantMethod"
	// BaselineKeyAuthProviderMode holds the kube-auth-proxy provider mode
	// captured before the upgrade ("oidc" or "openshift"), so the PostUpgrade
	// phase can detect a provider-mode switch independently of the
	// OAuthClient's existence: a BYOIDC cluster may legitimately carry a
	// leftover platform OAuthClient, and its capture must not be mistaken
	// for integrated-OAuth mode.
	BaselineKeyAuthProviderMode = "authprovider.mode"
	// AuthProviderModeOIDC marks external-OIDC (BYOIDC) clusters.
	AuthProviderModeOIDC = "oidc"
	// AuthProviderModeOpenShift marks integrated-OpenShift-OAuth clusters.
	AuthProviderModeOpenShift = "openshift"

	// BaselineKeyPrefixCredsSecret prefixes per-key credentials-Secret digests.
	BaselineKeyPrefixCredsSecret = "credssecret."
	// BaselineKeyPrefixAuthProxyArgs prefixes per-flag kube-auth-proxy arg digests.
	BaselineKeyPrefixAuthProxyArgs = "kubeauthproxy.args."
	// BaselineKeyAuthProxyImage holds the kube-auth-proxy container image.
	BaselineKeyAuthProxyImage = "kubeauthproxy.image"
	// BaselineKeyAuthProxyUID holds the kube-auth-proxy Deployment's metadata
	// UID, so the PostUpgrade phase can detect a delete-and-recreate during
	// the upgrade.
	BaselineKeyAuthProxyUID = "kubeauthproxy.uid"

	// baselineUnset marks an absent optional field, so an explicitly-set zero
	// value stays distinguishable from a field an upgrade dropped entirely.
	baselineUnset = "unset"
)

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

// effectiveAuthProxyTimeout resolves the auth timeout the gateway controller
// applies: the deprecated authTimeout string wins over authProxyTimeout,
// with 5s as the default and a nil config falling back to the default — the
// same resolution order as getGatewayAuthProxyTimeout in
// internal/controller/services/gateway. One deliberate divergence: the
// controller returns the legacy authTimeout string verbatim, while this
// helper normalizes it through time.Duration.String() ("60s" → "1m0s"), so
// a legacy value and an equivalent migrated authProxyTimeout capture the
// same effective timeout and remain comparable across the upgrade.
func effectiveAuthProxyTimeout(config *serviceApi.GatewayConfig) string {
	if config == nil {
		return "5s"
	}
	if config.Spec.AuthTimeout != "" {
		// Normalize through time.Duration.String() so a legacy "60s" and a
		// migrated authProxyTimeout of 1m capture the same effective timeout.
		if d, err := time.ParseDuration(config.Spec.AuthTimeout); err == nil {
			return d.String()
		}
		return config.Spec.AuthTimeout
	}
	if config.Spec.AuthProxyTimeout.Duration != 0 {
		return config.Spec.AuthProxyTimeout.Duration.String()
	}
	return "5s"
}

// GatewayConfigBaselineEntries renders the auth-relevant GatewayConfig spec
// fields as baseline entries: the OIDC provider configuration, session cookie
// lifetimes, the effective auth-proxy timeout and capacity, provider
// certificate verification, service-account token validation and its
// TokenReview tuning. Non-auth fields (domain, certificate, ingress
// exposure, additional ingresses) are deliberately not captured. The
// deprecated authTimeout field is captured only through the effective
// timeout: it shadows authProxyTimeout, and recording the resolved value
// keeps a same-duration legacy-to-modern migration comparable.
func GatewayConfigBaselineEntries(config *serviceApi.GatewayConfig) (map[string]string, error) {
	oidc, err := marshalOptionalJSON(config.Spec.OIDC)
	if err != nil {
		return nil, fmt.Errorf("serialize GatewayConfig oidc: %w", err)
	}
	tokenReview, err := marshalOptionalJSON(config.Spec.TokenReview)
	if err != nil {
		return nil, fmt.Errorf("serialize GatewayConfig tokenReview: %w", err)
	}

	return map[string]string{
		BaselineKeyPrefixGatewayConfig + "oidc":                      oidc,
		BaselineKeyPrefixGatewayConfig + "cookieExpire":              config.Spec.Cookie.Expire.Duration.String(),
		BaselineKeyPrefixGatewayConfig + "cookieRefresh":             config.Spec.Cookie.Refresh.Duration.String(),
		BaselineKeyPrefixGatewayConfig + "authProxyTimeout":          effectiveAuthProxyTimeout(config),
		BaselineKeyPrefixGatewayConfig + "authProxyMaxReplicas":      formatOptionalInt32(config.Spec.AuthProxyMaxReplicas),
		BaselineKeyPrefixGatewayConfig + "providerCASecretName":      config.Spec.ProviderCASecretName,
		BaselineKeyPrefixGatewayConfig + "verifyProviderCertificate": formatOptionalBool(config.Spec.VerifyProviderCertificate),
		BaselineKeyPrefixGatewayConfig + "enableK8sTokenValidation":  formatOptionalBool(config.Spec.EnableK8sTokenValidation),
		BaselineKeyPrefixGatewayConfig + "tokenReview":               tokenReview,
	}, nil
}

// GatewayIdentity renders the default Gateway's stable routing identity:
// gateway class plus listener names and ports, sorted by listener name so a
// benign listener reordering still compares equal. The PostUpgrade test
// re-renders the live Gateway and compares the strings.
func GatewayIdentity(defaultGateway *gwapiv1.Gateway) string {
	listeners := make([]string, 0, len(defaultGateway.Spec.Listeners))
	for _, listener := range defaultGateway.Spec.Listeners {
		listeners = append(listeners, fmt.Sprintf("%s:%d", listener.Name, listener.Port))
	}
	slices.Sort(listeners)
	return fmt.Sprintf("gatewayClass=%s;listeners=%s",
		defaultGateway.Spec.GatewayClassName, strings.Join(listeners, ","))
}

// OAuthClientBaselineEntries renders the OAuthClient registration as baseline
// entries. Redirect URIs are public URLs, sorted and comma-joined for an
// order-insensitive comparison. The client secret is the credential
// kube-auth-proxy presents to the cluster OAuth server; only its SHA-256
// digest enters the baseline, never the value (CWE-532). wwwChallenge maps to
// the API's respondWithChallenges bool and tokenMaxAge to its optional
// accessTokenMaxAgeSeconds override. grantMethod is captured verbatim so the
// PostUpgrade phase can detect a registration change during the upgrade.
func OAuthClientBaselineEntries(oauthClient *oauthv1.OAuthClient) map[string]string {
	redirectURIs := slices.Clone(oauthClient.RedirectURIs)
	slices.Sort(redirectURIs)

	return map[string]string{
		BaselineKeyOAuthRedirectURIs: strings.Join(redirectURIs, ","),
		BaselineKeyOAuthSecretDigest: sha256Hex(oauthClient.Secret),
		BaselineKeyOAuthWWWChallenge: strconv.FormatBool(oauthClient.RespondWithChallenges),
		BaselineKeyOAuthTokenMaxAge:  formatOptionalInt32(oauthClient.AccessTokenMaxAgeSeconds),
		BaselineKeyOAuthGrantMethod:  string(oauthClient.GrantMethod),
	}
}

// CredentialsSecretBaselineEntries renders the kube-auth-proxy credentials
// Secret as baseline entries: EVERY key's value as a SHA-256 digest —
// required and extra keys alike, so the rotation of an extra key cannot
// hide behind the required-key set — plus the sorted key-name list the
// key-set comparison uses. The required keys are always digested, even
// when absent at capture (empty value), so the completeness schema
// derived from an empty Secret keeps requiring them; the PreUpgrade test
// asserts the required keys are present and non-empty beforehand, so a
// captured empty digest means something already failed loudly. Digests
// only; raw values never enter the baseline or failure messages.
func CredentialsSecretBaselineEntries(credentialsSecret *corev1.Secret) map[string]string {
	entries := make(map[string]string, len(credentialsSecret.Data)+1)
	for key, value := range credentialsSecret.Data {
		entries[BaselineKeyPrefixCredsSecret+key+"Digest"] = sha256Hex(string(value))
	}
	for _, key := range UpgradeCredentialsSecretKeys {
		entryKey := BaselineKeyPrefixCredsSecret + key + "Digest"
		if _, captured := entries[entryKey]; !captured {
			entries[entryKey] = sha256Hex("")
		}
	}
	entries[BaselineKeyPrefixCredsSecret+"keyNames"] = strings.Join(SecretKeyNames(credentialsSecret.Data), ",")
	return entries
}

// HasOAuthClientRegistration reports whether the baseline carries captured
// OAuthClient registration entries. The PostUpgrade OAuthClient test uses
// it to keep a captured registration from vanishing silently: the skip on a
// missing OAuthClient is licensed only when nothing was captured — the
// OAuthClient existed before the upgrade on any provider mode, so its
// removal is a change the qualification must surface. The key set is
// derived from the entry builder itself, so a newly added registration
// field joins the guard automatically.
func HasOAuthClientRegistration(baseline map[string]string) bool {
	registration := OAuthClientBaselineEntries(&oauthv1.OAuthClient{})
	for key := range registration {
		if _, captured := baseline[key]; captured {
			return true
		}
	}
	return false
}

// CredentialsSecretDigestEntryKeys returns the baseline digest-entry keys
// the PostUpgrade value comparison requires for a captured key-name list.
// Requiring them up front keeps a partially restored baseline — key names
// kept, a digest entry lost — from silently narrowing the comparison: the
// key-set test still passes, but the missing digest fails loudly here
// before any rotation can hide behind it. Newly added live keys are not in
// the captured list and stay allowed as introductions.
func CredentialsSecretDigestEntryKeys(keyNames string) []string {
	if keyNames == "" {
		return nil
	}
	keys := strings.Split(keyNames, ",")
	entryKeys := make([]string, 0, len(keys))
	for _, key := range keys {
		entryKeys = append(entryKeys, BaselineKeyPrefixCredsSecret+key+"Digest")
	}
	return entryKeys
}

// KubeAuthProxyBaselineEntries renders the kube-auth-proxy Deployment's
// identity, container args and image as baseline entries: the Deployment's
// metadata UID (so a delete-and-recreate during the upgrade is detectable),
// the container's args as flag-keyed value digests via ArgDigestEntries —
// which refuses secret-like flags outright — and the image reference as-is,
// so digest-pinned references keep their digest and tag references keep
// their tag.
func KubeAuthProxyBaselineEntries(deployment *appsv1.Deployment) (map[string]string, error) {
	container := AuthProxyContainer(deployment)
	if container == nil {
		return nil, fmt.Errorf("deployment %s/%s has no %s container", deployment.Namespace, deployment.Name, UpgradeAuthProxyName)
	}

	argEntries, err := ArgDigestEntries(container.Args)
	if err != nil {
		return nil, fmt.Errorf("kube-auth-proxy container %s: %w", container.Name, err)
	}

	entries := make(map[string]string, len(argEntries)+2)
	for flag, digest := range argEntries {
		entries[BaselineKeyPrefixAuthProxyArgs+flag] = digest
	}
	entries[BaselineKeyAuthProxyImage] = container.Image
	entries[BaselineKeyAuthProxyUID] = string(deployment.UID)
	return entries, nil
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
	BaselineKeyPrefixGatewayConfig + "oidc":        {},
	BaselineKeyPrefixGatewayConfig + "tokenReview": {},
}

// RequireSettingsEntriesPreserved asserts that every baseline GatewayConfig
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
// *testing.T) is what lets the unit tests pin the failure branches
// through failureRecorder without a cluster.
func RequireSettingsEntriesPreserved(t require.TestingT, resource string, baseline, current map[string]string) {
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
// these keys honor the unset-marker skip in RequireSettingsEntriesPreserved:
// a raw-string field (e.g. providerCASecretName) whose value happens to
// equal the marker — a CA Secret literally named "unset" — must compare
// exactly, or a changed value would silently pass.
func gatewayConfigMarkerEncodedKeys() (map[string]struct{}, error) {
	entries, err := GatewayConfigBaselineEntries(&serviceApi.GatewayConfig{})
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

// RequireBaselineSchemaVersion fails unless the loaded baseline was captured
// by this suite's baseline schema: an old baseline (different or missing
// schema version) must never silently compare against the wrong schema —
// the documented same-suite-version contract, enforced at load time. The
// failure guidance never suggests re-running the PreUpgrade phase against
// the already-upgraded cluster: that would overwrite the original baseline
// and void the comparison. The only sound recoveries are re-running this
// PostUpgrade phase with the suite version that captured the baseline, or
// restarting the upgrade qualification from the pre-upgrade state.
func RequireBaselineSchemaVersion(t require.TestingT, baseline map[string]string) {
	version, exists := baseline[baselineKeySchemaVersion]
	require.True(t, exists,
		"baseline entry %q is missing from ConfigMap %s/%s: the baseline predates baseline provenance "+
			"or the PreUpgrade capture is incomplete; re-run this PostUpgrade phase with the test-suite "+
			"version that captured the baseline, or restart the upgrade qualification from the "+
			"pre-upgrade state (re-running PreUpgrade now would overwrite the original baseline)",
		baselineKeySchemaVersion, UpgradeBaselineNamespace, UpgradeBaselineCMName)
	require.Equal(t, platformAuthBaselineSchemaVersion, version,
		"baseline in ConfigMap %s/%s was captured by suite schema version %q but this PostUpgrade run "+
			"implements %q: the baseline schema and the comparison code can skew; re-run this PostUpgrade "+
			"phase with the test-suite version that captured the baseline, or restart the upgrade "+
			"qualification from the pre-upgrade state (re-running PreUpgrade now would overwrite the "+
			"original baseline)",
		UpgradeBaselineNamespace, UpgradeBaselineCMName, version, platformAuthBaselineSchemaVersion)
}

// SaveUpgradeBaseline persists entries (digests only — never raw secret
// values) into the baseline ConfigMap, creating the namespace and the
// ConfigMap if absent. Saving always fully replaces the previous Data, so
// pre-phase re-runs are idempotent and cannot leave stale entries behind.
// Provenance entries are stamped on every save: the suite's baseline schema
// version (checked strictly at load time) and the capture timestamp.
func SaveUpgradeBaseline(ctx context.Context, c client.Client, entries map[string]string) error {
	stamped := make(map[string]string, len(entries)+2)
	maps.Copy(stamped, entries)
	stamped[baselineKeySchemaVersion] = platformAuthBaselineSchemaVersion
	stamped[baselineKeyCapturedAt] = time.Now().UTC().Format(time.RFC3339)
	entries = stamped

	// Create the namespace if absent; AlreadyExists from a concurrent writer
	// is fine.
	if err := c.Get(ctx, types.NamespacedName{Name: UpgradeBaselineNamespace}, &corev1.Namespace{}); err != nil {
		if !k8serr.IsNotFound(err) {
			return fmt.Errorf("get baseline namespace %s: %w", UpgradeBaselineNamespace, err)
		}
		namespace := &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{Name: UpgradeBaselineNamespace},
		}
		if err := c.Create(ctx, namespace); err != nil && !k8serr.IsAlreadyExists(err) {
			return fmt.Errorf("create baseline namespace %s: %w", UpgradeBaselineNamespace, err)
		}
	}

	baseline := &corev1.ConfigMap{}
	err := c.Get(ctx, types.NamespacedName{Namespace: UpgradeBaselineNamespace, Name: UpgradeBaselineCMName}, baseline)
	switch {
	case k8serr.IsNotFound(err):
		baseline = &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Name:      UpgradeBaselineCMName,
				Namespace: UpgradeBaselineNamespace,
				Labels:    map[string]string{upgradeBaselineManagedByLabel: upgradeBaselineManagedByValue},
			},
			Data: entries,
		}
		if err := c.Create(ctx, baseline); err != nil {
			return fmt.Errorf("create baseline ConfigMap %s/%s: %w", UpgradeBaselineNamespace, UpgradeBaselineCMName, err)
		}
	case err != nil:
		return fmt.Errorf("get baseline ConfigMap %s/%s: %w", UpgradeBaselineNamespace, UpgradeBaselineCMName, err)
	default:
		// Replace Data wholesale so re-runs overwrite the previous baseline.
		baseline.Data = entries
		if baseline.Labels == nil {
			baseline.Labels = map[string]string{}
		}
		baseline.Labels[upgradeBaselineManagedByLabel] = upgradeBaselineManagedByValue
		if err := c.Update(ctx, baseline); err != nil {
			return fmt.Errorf("update baseline ConfigMap %s/%s: %w", UpgradeBaselineNamespace, UpgradeBaselineCMName, err)
		}
	}

	return nil
}

// LoadUpgradeBaseline returns the digest entries persisted by the PreUpgrade
// phase. It fails with a distinct error when the baseline is missing (either
// the namespace or the ConfigMap is absent — a ConfigMap Get in a missing
// namespace is also NotFound), so a PostUpgrade run without its PreUpgrade
// counterpart cannot be mistaken for a transient glitch. The error names only
// resource identifiers, never entry values.
func LoadUpgradeBaseline(ctx context.Context, c client.Client) (map[string]string, error) {
	baseline := &corev1.ConfigMap{}
	err := c.Get(ctx, types.NamespacedName{Namespace: UpgradeBaselineNamespace, Name: UpgradeBaselineCMName}, baseline)
	if err != nil {
		if k8serr.IsNotFound(err) {
			return nil, fmt.Errorf(
				"no baseline found — was the PreUpgrade phase run before the upgrade? (ConfigMap %s/%s): %w",
				UpgradeBaselineNamespace, UpgradeBaselineCMName, err,
			)
		}
		return nil, fmt.Errorf("get baseline ConfigMap %s/%s: %w", UpgradeBaselineNamespace, UpgradeBaselineCMName, err)
	}

	return baseline.Data, nil
}
