package upgradeauth

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/opendatahub-io/opendatahub-operator/v2/api/common"
	serviceApi "github.com/opendatahub-io/opendatahub-operator/v2/api/services/v1alpha1"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/fakeclient"
)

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
	RequireSecretKeyPresent(recorder, data, "missing-key", "test-ns", "test-secret")

	require.NotEmpty(t, recorder.failures, "a missing key must fail the check")
	rendered := strings.Join(recorder.failures, "\n")
	require.Contains(t, rendered, "missing-key")
	require.Contains(t, rendered, "client-secret", "key names are safe to render")
	// A rendered Data map leaks the values in either form: as the ASCII
	// string (fmt %s/%v of a string conversion) or as the hex byte
	// sequence %#v produces for []byte (0x52, 0x41, ... — the raw value,
	// merely encoded). Neither may appear.
	require.NotContains(t, rendered, "RAW-CLIENT-SECRET-VALUE")
	require.NotContains(t, rendered, "RAW-COOKIE-SECRET-VALUE")
	require.NotContains(t, rendered, "[]uint8{", "the Data map itself must never be rendered")

	t.Run("present key passes without failing", func(t *testing.T) {
		recorder := &failureRecorder{}
		RequireSecretKeyPresent(recorder, data, "cookie-secret", "test-ns", "test-secret")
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
			require.Equal(t, tt.want, DeploymentRolledOut(tt.d))
		})
	}

	t.Run("nil replicas defaults to one", func(t *testing.T) {
		d := deployment(1, 1, 1, 1, 1)
		d.Spec.Replicas = nil
		require.True(t, DeploymentRolledOut(d))
	})

	t.Run("scaled deployment requires the full count with no surplus", func(t *testing.T) {
		replicas := int32(3)
		d := deployment(2, 2, 3, 3, 4)
		d.Spec.Replicas = &replicas
		require.False(t, DeploymentRolledOut(d))
		d.Status.Replicas = 3
		require.True(t, DeploymentRolledOut(d))
	})

	t.Run("zero-scaled deployment is not rolled out", func(t *testing.T) {
		replicas := int32(0)
		d := deployment(2, 2, 0, 0, 0)
		d.Spec.Replicas = &replicas
		require.False(t, DeploymentRolledOut(d),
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

	require.True(t, GatewayAcceptedAndProgrammed(gateway(3, 3, 3)),
		"current-generation True conditions must read as ready")
	require.False(t, GatewayAcceptedAndProgrammed(gateway(4, 3, 4)),
		"an Accepted condition from an older generation must not read as ready")
	require.False(t, GatewayAcceptedAndProgrammed(gateway(4, 4, 3)),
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

// TestGatewayConfigReady pins the GatewayConfig readiness predicate: the
// aggregate Ready condition must be True AND observe the GatewayConfig's
// current generation, so a condition left over from an older generation —
// a spec edit the reconciler has not processed yet — cannot read as ready
// and the caller's Eventually keeps polling. The operator's own ingress
// status logic treats a mismatching ObservedGeneration as stale the same
// way. No cluster access.
func TestGatewayConfigReady(t *testing.T) {
	gatewayConfig := func(generation, observed int64, status metav1.ConditionStatus) *serviceApi.GatewayConfig {
		return &serviceApi.GatewayConfig{
			ObjectMeta: metav1.ObjectMeta{Generation: generation},
			Status: serviceApi.GatewayConfigStatus{
				Status: common.Status{
					Conditions: []common.Condition{{
						Type:               "Ready",
						Status:             status,
						ObservedGeneration: observed,
					}},
				},
			},
		}
	}

	require.True(t, GatewayConfigReady(gatewayConfig(3, 3, metav1.ConditionTrue)),
		"a True Ready condition observing the current generation must read as ready")
	require.False(t, GatewayConfigReady(gatewayConfig(4, 3, metav1.ConditionTrue)),
		"a True Ready condition from an older generation must not read as ready: the captured spec is not applied yet")
	require.False(t, GatewayConfigReady(gatewayConfig(3, 3, metav1.ConditionFalse)),
		"a False Ready condition must not read as ready")
	require.False(t, GatewayConfigReady(&serviceApi.GatewayConfig{}),
		"no Ready condition must not read as ready")
}

// TestAuthProviderMode pins the provider-mode rendering for the baseline
// entry: the two modes map to stable strings, so the PostUpgrade phase can
// compare the captured mode against the live one and detect a provider
// switch independently of the OAuthClient's existence. No cluster access.
func TestAuthProviderMode(t *testing.T) {
	require.Equal(t, "oidc", AuthProviderMode(true),
		"a kube-auth-proxy running --provider=oidc renders the oidc mode")
	require.Equal(t, "openshift", AuthProviderMode(false),
		"a kube-auth-proxy running --provider=openshift renders the openshift mode")
}

// TestAuthProviderIsOIDC pins the provider-mode reader behind the BYOIDC
// skip decisions: a successful read reports the container's provider flag,
// while a failed read (missing Deployment, missing container) surfaces as
// an error callers must retry or fail on — never a silent not-OIDC, which
// would send a BYOIDC cluster down the integrated-OAuth probe path. No
// cluster access: reads run against a fake client.
func TestAuthProviderIsOIDC(t *testing.T) {
	oidcDeployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: UpgradeAuthProxyName, Namespace: UpgradeAuthNamespace},
		Spec: appsv1.DeploymentSpec{
			Template: corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{Name: UpgradeAuthProxyName, Args: []string{"--provider=oidc", "--other-flag"}},
					},
				},
			},
		},
	}
	openshiftDeployment := oidcDeployment.DeepCopy()
	openshiftDeployment.Spec.Template.Spec.Containers[0].Args = []string{"--provider=openshift"}

	cli, err := fakeclient.New(fakeclient.WithObjects(oidcDeployment))
	require.NoError(t, err)
	usesOIDC, err := AuthProviderIsOIDC(t.Context(), cli)
	require.NoError(t, err)
	require.True(t, usesOIDC, "the kube-auth-proxy container carries --provider=oidc")

	cli, err = fakeclient.New(fakeclient.WithObjects(openshiftDeployment))
	require.NoError(t, err)
	usesOIDC, err = AuthProviderIsOIDC(t.Context(), cli)
	require.NoError(t, err)
	require.False(t, usesOIDC, "the kube-auth-proxy container carries --provider=openshift")

	cli, err = fakeclient.New()
	require.NoError(t, err)
	_, err = AuthProviderIsOIDC(t.Context(), cli)
	require.Error(t, err, "a missing Deployment must surface as a read error, not a not-OIDC answer")

	noProxyContainer := oidcDeployment.DeepCopy()
	noProxyContainer.Spec.Template.Spec.Containers[0].Name = "some-other-container"
	cli, err = fakeclient.New(fakeclient.WithObjects(noProxyContainer))
	require.NoError(t, err)
	_, err = AuthProviderIsOIDC(t.Context(), cli)
	require.Error(t, err, "a Deployment without the proxy container must surface as a read error")
}
