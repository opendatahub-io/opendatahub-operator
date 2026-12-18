package upgradeauth

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestOAuthRedirectError pins the redirect validation behind the OAuth
// continuity probe: only a 3xx redirect whose Location is an absolute URL
// targeting the cluster OAuth authorize path and carrying exactly one
// client_id equal to the platform OAuth client id passes. Substring
// matching would accept client_id=data-science-evil; the authority is
// deliberately not pinned because the OAuth server URL is customizable
// via the cluster OAuth CR. No cluster access.
func TestOAuthRedirectError(t *testing.T) {
	const oauthLocation = "https://oauth-openshift.apps.example.com/oauth/authorize" +
		"?approval_prompt=force&client_id=data-science&redirect_uri=https%3A%2F%2Frh-ai.apps.example.com%2Foauth2%2Fcallback"

	cases := []struct {
		name       string
		statusCode int
		location   string
		wantFails  bool
	}{
		{
			name:       "302 to the cluster OAuth authorize endpoint with the platform client id",
			statusCode: http.StatusFound,
			location:   oauthLocation,
		},
		{
			name:       "307 redirect with the same properties passes",
			statusCode: http.StatusTemporaryRedirect,
			location:   oauthLocation,
		},
		{
			name:       "200 is not a redirect",
			statusCode: http.StatusOK,
			location:   "",
			wantFails:  true,
		},
		{
			name:       "302 to a different endpoint",
			statusCode: http.StatusFound,
			location:   "https://rh-ai.apps.example.com/",
			wantFails:  true,
		},
		{
			name:       "302 to OAuth with a prefix-similar client id",
			statusCode: http.StatusFound,
			location:   "https://oauth-openshift.apps.example.com/oauth/authorize?client_id=data-science-evil",
			wantFails:  true,
		},
		{
			name:       "302 to OAuth with a different client id",
			statusCode: http.StatusFound,
			location:   "https://oauth-openshift.apps.example.com/oauth/authorize?client_id=other",
			wantFails:  true,
		},
		{
			name:       "302 to OAuth with two client_id values",
			statusCode: http.StatusFound,
			location:   "https://oauth-openshift.apps.example.com/oauth/authorize?client_id=data-science&client_id=other",
			wantFails:  true,
		},
		{
			name:       "302 to a wrong path under a similar host",
			statusCode: http.StatusFound,
			location:   "https://oauth-openshift.apps.example.com/oauth2/authorize?client_id=data-science",
			wantFails:  true,
		},
		{
			name:       "302 without a Location header",
			statusCode: http.StatusFound,
			location:   "",
			wantFails:  true,
		},
		{
			name:       "302 with a relative Location",
			statusCode: http.StatusFound,
			location:   "/oauth/authorize?client_id=data-science",
			wantFails:  true,
		},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			err := OAuthRedirectError(tt.statusCode, tt.location)
			if tt.wantFails {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
		})
	}
}

// TestProbeOAuthRedirect pins the probe's HTTP mechanics against a local
// TLS test server with an untrusted certificate: the client must accept the
// certificate, return the redirect's status and Location, and never follow
// the redirect (a followed redirect would report the target's response
// instead of the auth redirect itself). No cluster access.
func TestProbeOAuthRedirect(t *testing.T) {
	const location = "https://oauth-openshift.apps.example.com/oauth/authorize?client_id=data-science"
	followed := false
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth2/callback" {
			followed = true
			w.WriteHeader(http.StatusOK)
			return
		}
		w.Header().Set("Location", location)
		w.WriteHeader(http.StatusFound)
	}))
	defer server.Close()

	statusCode, gotLocation, err := ProbeOAuthRedirect(t.Context(), OAuthProbeClient(), server.URL+"/")
	require.NoError(t, err, "the probe must accept the server's untrusted certificate")
	require.Equal(t, http.StatusFound, statusCode)
	require.Equal(t, location, gotLocation)
	require.False(t, followed, "the probe client must not follow redirects")

	_, _, err = ProbeOAuthRedirect(t.Context(), OAuthProbeClient(), "http://127.0.0.1:1/")
	require.Error(t, err, "a refused connection must surface as an error, not a silent pass")
}
