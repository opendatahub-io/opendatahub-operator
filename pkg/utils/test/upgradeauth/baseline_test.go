package upgradeauth

import (
	"strings"
	"testing"
	"time"

	oauthv1 "github.com/openshift/api/oauth/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	serviceApi "github.com/opendatahub-io/opendatahub-operator/v2/api/services/v1alpha1"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/services/gateway"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/fakeclient"
)

// TestGatewayConfigBaselineEntriesEffectiveTimeout pins that the baseline
// records the effective timeout: with a legacy authTimeout of 20s shadowing
// a modern authProxyTimeout of 5s, the entry must hold 20s, so removing the
// legacy field during an upgrade cannot silently shorten the timeout.
func TestGatewayConfigBaselineEntriesEffectiveTimeout(t *testing.T) {
	config := &serviceApi.GatewayConfig{Spec: serviceApi.GatewayConfigSpec{
		AuthTimeout:      "20s",
		AuthProxyTimeout: metav1.Duration{Duration: 5 * time.Second},
	}}
	entries, err := GatewayConfigBaselineEntries(config)
	require.NoError(t, err)
	require.Equal(t, "20s", entries[BaselineKeyPrefixGatewayConfig+"authProxyTimeout"],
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
	entries := CredentialsSecretBaselineEntries(secret)
	require.Equal(t,
		strings.Join(SecretKeyNames(secret.Data), ","),
		entries[BaselineKeyPrefixCredsSecret+"keyNames"])
	// Every key's value is digested — extras included, so an extra key's
	// rotation cannot hide behind the required-key set.
	for key, value := range secret.Data {
		require.Equal(t, sha256Hex(string(value)),
			entries[BaselineKeyPrefixCredsSecret+key+"Digest"],
			"key %q must be digest-captured", key)
	}
	require.Len(t, entries, len(secret.Data)+1,
		"one digest per key plus the key-name list, nothing else")

	// The required keys are digested even when absent at capture, so the
	// completeness schema derived from an empty Secret keeps requiring
	// them — an absent required key digests the empty string and any
	// post-upgrade materialization then fails loudly.
	empty := CredentialsSecretBaselineEntries(&corev1.Secret{})
	for _, key := range UpgradeCredentialsSecretKeys {
		require.Equal(t, sha256Hex(""), empty[BaselineKeyPrefixCredsSecret+key+"Digest"],
			"required key %q must always produce a digest entry", key)
	}
	require.Empty(t, empty[BaselineKeyPrefixCredsSecret+"keyNames"])
}

// TestHasOAuthClientRegistration pins the skip guard of the PostUpgrade
// OAuthClient test: the skip on a missing OAuthClient is licensed only
// when nothing was captured — a baseline carrying registration entries
// means the OAuthClient existed before the upgrade, so its removal is a
// change the qualification must surface, not skip, on any provider mode.
// The key set is derived from the entry builder on a zero OAuthClient, so
// a newly added registration field joins the guard automatically. No
// cluster access.
func TestHasOAuthClientRegistration(t *testing.T) {
	registration := OAuthClientBaselineEntries(&oauthv1.OAuthClient{})
	require.NotEmpty(t, registration)

	// A baseline carrying any registration entry reports a capture.
	for key := range registration {
		require.True(t, HasOAuthClientRegistration(map[string]string{key: "captured"}),
			"a baseline carrying registration entry %q must report a captured registration", key)
	}

	require.False(t, HasOAuthClientRegistration(nil),
		"an empty baseline carries no registration")
	require.False(t, HasOAuthClientRegistration(map[string]string{
		BaselineKeyAuthProviderMode: AuthProviderModeOIDC,
		BaselineKeyAuthProxyImage:   "registry.example.com/repo@sha256:abc",
	}), "a baseline without oauthclient.* entries carries no registration")
}

// TestCredentialsSecretDigestEntryKeys pins the derivation of the required
// digest-entry keys from a captured key-name list: the PostUpgrade value
// comparison requires every captured key's digest entry, so a partially
// restored baseline (key names kept, digest entry lost) fails loudly
// instead of silently narrowing the comparison. No cluster access.
func TestCredentialsSecretDigestEntryKeys(t *testing.T) {
	require.Empty(t, CredentialsSecretDigestEntryKeys(""),
		"an empty captured key-name list requires no digest entries")
	require.Equal(t,
		[]string{
			BaselineKeyPrefixCredsSecret + "client-idDigest",
			BaselineKeyPrefixCredsSecret + "cookie-secretDigest",
		},
		CredentialsSecretDigestEntryKeys("client-id,cookie-secret"))
}

// settingsComparisonFails reports whether RequireSettingsEntriesPreserved
// fails on the given maps, without failing the caller's test: the
// comparison runs against a failureRecorder, which implements
// require.TestingT, collects the failure messages and never terminates the
// test. This pins the comparison's failure branches in unit tests that
// never touch a cluster.
func settingsComparisonFails(baseline, current map[string]string) bool {
	recorder := &failureRecorder{}
	RequireSettingsEntriesPreserved(recorder, "GatewayConfig default-gateway", baseline, current)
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
			RequireSettingsEntriesPreserved(t, resource, tt.baseline, tt.current)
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

// TestRequireBaselineSchemaVersion pins the provenance check the PostUpgrade
// phase applies to every loaded baseline: a baseline captured by the same
// schema version passes, while a different or missing schema version fails
// loudly — an old baseline must never silently mis-compare. No cluster
// access: failure modes run against the failureRecorder.
func TestRequireBaselineSchemaVersion(t *testing.T) {
	cases := []struct {
		name      string
		baseline  map[string]string
		wantFails bool
	}{
		{
			name:      "current schema version passes",
			baseline:  map[string]string{baselineKeySchemaVersion: platformAuthBaselineSchemaVersion},
			wantFails: false,
		},
		{
			name:      "older schema version fails",
			baseline:  map[string]string{baselineKeySchemaVersion: "0"},
			wantFails: true,
		},
		{
			name:      "newer schema version fails",
			baseline:  map[string]string{baselineKeySchemaVersion: "2"},
			wantFails: true,
		},
		{
			name:      "missing schema version fails",
			baseline:  map[string]string{"--cookie-name": sha256Hex("x")},
			wantFails: true,
		},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			recorder := &failureRecorder{}
			RequireBaselineSchemaVersion(recorder, tt.baseline)
			if tt.wantFails {
				require.NotEmpty(t, recorder.failures, "the check must fail on %s", tt.name)
				return
			}
			require.Empty(t, recorder.failures, "the check must pass on %s", tt.name)
		})
	}
}

// TestSaveAndLoadUpgradeBaseline proves the store round-trips digest entries
// through the in-cluster ConfigMap: save creates the namespace and the labeled
// ConfigMap, and load returns exactly the saved entries. The ConfigMap must
// carry no owner references — it has to survive operator uninstall and every
// other upgrade-side churn except explicit deletion.
func TestSaveAndLoadUpgradeBaseline(t *testing.T) {
	cli, err := fakeclient.New()
	require.NoError(t, err)

	entries := map[string]string{
		"--cookie-name":          sha256Hex("_oauth2_proxy"),
		"OAUTH2_PROXY_CLIENT_ID": sha256Hex("data-science"),
	}

	require.NoError(t, SaveUpgradeBaseline(t.Context(), cli, entries))

	namespaceObject := &corev1.Namespace{}
	require.NoError(t, cli.Get(t.Context(), types.NamespacedName{Name: UpgradeBaselineNamespace}, namespaceObject),
		"save must create the baseline namespace when absent")

	baseline := &corev1.ConfigMap{}
	require.NoError(t, cli.Get(t.Context(),
		types.NamespacedName{Namespace: UpgradeBaselineNamespace, Name: UpgradeBaselineCMName}, baseline))
	require.Equal(t, "platform-auth-upgrade-tests", baseline.Labels["app.kubernetes.io/managed-by"])
	require.Empty(t, baseline.OwnerReferences, "no owner references: the baseline must survive everything except explicit deletion")
	require.Equal(t, platformAuthBaselineSchemaVersion, baseline.Data[baselineKeySchemaVersion],
		"save must stamp the suite's baseline schema version")
	_, err = time.Parse(time.RFC3339, baseline.Data[baselineKeyCapturedAt])
	require.NoError(t, err, "save must stamp an RFC3339 capture timestamp")
	for key, value := range entries {
		require.Equal(t, value, baseline.Data[key], "entry %q must persist unchanged", key)
	}

	loaded, err := LoadUpgradeBaseline(t.Context(), cli)
	require.NoError(t, err)
	require.Equal(t, baseline.Data, loaded)
}

// TestLoadUpgradeBaselineMissing verifies that loading before the PreUpgrade
// phase ran (namespace and/or ConfigMap absent) fails with the distinct
// "no baseline found" error pointing at the missing phase, not with a bare
// NotFound the caller could mistake for a transient glitch.
func TestLoadUpgradeBaselineMissing(t *testing.T) {
	cli, err := fakeclient.New()
	require.NoError(t, err)

	loaded, err := LoadUpgradeBaseline(t.Context(), cli)
	require.Error(t, err)
	assert.Nil(t, loaded)
	assert.Contains(t, err.Error(), "no baseline found")
	assert.Contains(t, err.Error(), "PreUpgrade")
}

// TestSaveUpgradeBaselineOverwrites proves pre-phase re-runs are idempotent:
// saving again fully replaces the previous baseline instead of merging into
// it, so entries dropped by a newer run cannot linger as stale evidence.
func TestSaveUpgradeBaselineOverwrites(t *testing.T) {
	cli, err := fakeclient.New()
	require.NoError(t, err)

	first := map[string]string{
		"--cookie-name": sha256Hex("old-cookie-name"),
		"--upstream":    sha256Hex("http://old-upstream"),
	}
	second := map[string]string{
		"--cookie-name": sha256Hex("new-cookie-name"),
	}

	require.NoError(t, SaveUpgradeBaseline(t.Context(), cli, first))
	require.NoError(t, SaveUpgradeBaseline(t.Context(), cli, second))

	loaded, err := LoadUpgradeBaseline(t.Context(), cli)
	require.NoError(t, err)
	require.Equal(t, platformAuthBaselineSchemaVersion, loaded[baselineKeySchemaVersion],
		"re-running the capture must refresh the provenance entries too")
	withoutProvenance := make(map[string]string, len(loaded)-2)
	for key, value := range loaded {
		if key != baselineKeySchemaVersion && key != baselineKeyCapturedAt {
			withoutProvenance[key] = value
		}
	}
	require.Equal(t, second, withoutProvenance, "a pre-phase re-run must fully overwrite the previous baseline's captured entries")
}
