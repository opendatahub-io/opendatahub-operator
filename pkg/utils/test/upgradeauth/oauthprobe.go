package upgradeauth

import (
	"context"
	"crypto/tls"
	"fmt"
	"net/http"
	"net/url"

	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/services/gateway"
)

// OAuthProbeClient builds the HTTP client for the OAuth continuity probe.
// TLS verification is skipped deliberately: the probe asserts the redirect
// shape (status, authorize path, client id), not the server's identity, and
// the route certificate is the cluster ingress's own, not something the
// test trusts — the same posture as the suite's other HTTP probes (see
// createHTTPClient in gateway_test.go). Loading the cluster ingress CA
// instead would couple the helper to cluster-specific CA discovery and
// forfeit the cluster-free unit coverage of the probe's HTTP mechanics.
// Redirects are not followed, so the probe can inspect the redirect's
// Location header directly.
func OAuthProbeClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				// #nosec G402 -- e2e probe of a cluster ingress route with its own self-signed certificate
				InsecureSkipVerify: true,
			},
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// ProbeOAuthRedirect performs a GET against url and returns the response
// status and Location header without following the redirect. The caller
// bounds the probe with the context.
func ProbeOAuthRedirect(ctx context.Context, client *http.Client, url string) (int, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, "", fmt.Errorf("build probe request for %s: %w", url, err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, "", fmt.Errorf("probe %s: %w", url, err)
	}
	defer resp.Body.Close()
	return resp.StatusCode, resp.Header.Get("Location"), nil
}

// OAuthRedirectError reports why a probe response is not the expected
// integrated-OAuth redirect, or nil when it is: a 3xx redirect whose
// Location is an absolute URL on the cluster OAuth authorize path and
// carries exactly one client_id equal to the platform OAuth client id.
// The Location is parsed rather than substring-matched so a
// client_id=data-science-evil or a duplicate client_id fails; the
// authority is deliberately not pinned to a derived cluster host because
// the OAuth server URL is customizable via the cluster OAuth CR. On
// external-OIDC clusters the redirect targets the identity provider
// instead; callers skip the probe there rather than relax this check.
func OAuthRedirectError(statusCode int, location string) error {
	if statusCode < 300 || statusCode > 399 {
		return fmt.Errorf("expected a 3xx redirect to the cluster OAuth server, got status %d", statusCode)
	}
	parsed, err := url.Parse(location)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return fmt.Errorf("redirect Location %q is not an absolute URL", location)
	}
	if parsed.Path != "/oauth/authorize" {
		return fmt.Errorf("redirect Location %q does not target the cluster OAuth authorize endpoint", location)
	}
	clientIDs := parsed.Query()["client_id"]
	if len(clientIDs) != 1 {
		return fmt.Errorf("redirect Location %q must carry exactly one client_id, got %d", location, len(clientIDs))
	}
	if clientIDs[0] != gateway.AuthClientID {
		return fmt.Errorf("redirect Location carries client_id %q, want the platform OAuth client id %q",
			clientIDs[0], gateway.AuthClientID)
	}
	return nil
}
