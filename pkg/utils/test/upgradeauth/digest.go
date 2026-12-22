package upgradeauth

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"

	"github.com/stretchr/testify/require"
)

// transportTLSArgs is the set of transport-level TLS argument flags whose
// values are unordered lists allowed to evolve between versions (cipher
// suite and curve hardening); authentication-relevant args must not change
// across an upgrade.
var transportTLSArgs = map[string]struct{}{
	"--tls-cipher-suite":      {},
	"--tls-curve-preferences": {},
}

// secretLikeArgFlags are argument flags that may carry credential material.
// ArgDigestEntries refuses to process any arg starting with one of these:
// secret-bearing args must never enter the upgrade baseline, not even as a
// digest (a low-entropy secret could be brute-forced from it).
var secretLikeArgFlags = []string{"--cookie-secret", "--client-secret"}

// sha256Hex returns the hex-encoded SHA-256 digest of value. The value itself
// is never stored or logged; only the digest is.
func sha256Hex(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

// SecretKeyNames returns the sorted key names of a Secret's Data map — names
// only, never values, so they are safe to render in failure messages.
func SecretKeyNames(data map[string][]byte) []string {
	keys := make([]string, 0, len(data))
	for key := range data {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

// RequireSecretKeyPresent asserts data carries key WITHOUT ever passing data
// itself to testify: assertion helpers render their arguments on failure,
// and rendering a Secret's Data map would print every raw value into the
// test log (CWE-532). The failure message names the wanted key and the
// actual key names only.
func RequireSecretKeyPresent(t require.TestingT, data map[string][]byte, key, namespace, name string) {
	_, present := data[key]
	require.True(t, present,
		"Secret %s/%s should carry key %s; actual keys: %v",
		namespace, name, key, SecretKeyNames(data))
}

// isTransportTLSArg reports whether flag is in the transport-TLS exemption
// set: exact set membership only. The two members carry unordered cipher and
// curve lists that may evolve between versions; every other arg — including
// other --tls-* args such as --tls-cert-file or --tls-min-version — must not
// change across an upgrade, so it is compared, never dropped.
func isTransportTLSArg(flag string) bool {
	_, ok := transportTLSArgs[flag]
	return ok
}

// normalizedArg normalizes a container argument for stable comparison: the
// flag name is lowercased and split from its value on the first "=". Values
// are returned verbatim. Transport/TLS args are dropped (ok=false) — they are
// allowed to evolve between versions, while authentication-relevant args are
// not. Stripping the value of secret-like flags is deliberately NOT done
// here; ArgDigestEntries refuses such args outright.
func normalizedArg(arg string) (string, bool) {
	flag, value, hasValue := strings.Cut(arg, "=")
	flag = strings.ToLower(flag)
	if isTransportTLSArg(flag) {
		return "", false
	}
	if hasValue {
		return flag + "=" + value, true
	}
	return flag, true
}

// bareFlagMarker replaces the value of a flag occurrence that carries no "="
// separator, so a bare flag never digests identically to an explicit empty
// assignment. The NUL prefix cannot start a real flag value.
const bareFlagMarker = "\x00bare"

// ArgDigestEntries maps each non-transport container arg to a SHA-256 digest
// of its value, keyed by normalized flag name. A flag occurring more than
// once digests the sorted multiset of its values joined with a NUL
// separator, so dropping or adding one occurrence of a multi-value flag —
// e.g. --skip-auth-route, whose values carve auth-bypass paths — changes
// the entry, while occurrence order alone does not. A flag occurring once
// digests its value alone, and a bare flag digests bareFlagMarker so it
// stays distinct from an explicit empty assignment. Values are hashed,
// never stored or logged in clear text, so an arg that evolves to carry
// credentials cannot leak through the
// baseline ConfigMap or failure messages. It returns an error if any arg
// starts with a secret-like flag (--cookie-secret, --client-secret):
// secret-bearing args are refused, not fingerprinted. The error names the
// flag only, never the value.
func ArgDigestEntries(args []string) (map[string]string, error) {
	for _, arg := range args {
		lowerArg := strings.ToLower(arg)
		for _, secretFlag := range secretLikeArgFlags {
			if strings.HasPrefix(lowerArg, secretFlag) {
				return nil, fmt.Errorf(
					"refusing to digest secret-like arg flag %q: secret-bearing args must not enter the upgrade baseline",
					secretFlag,
				)
			}
		}
	}

	valuesByFlag := make(map[string][]string, len(args))
	for _, arg := range args {
		normalized, ok := normalizedArg(arg)
		if !ok {
			continue
		}
		flag, value, hasValue := strings.Cut(normalized, "=")
		if !hasValue {
			value = bareFlagMarker
		}
		valuesByFlag[flag] = append(valuesByFlag[flag], value)
	}

	entries := make(map[string]string, len(valuesByFlag))
	for flag, values := range valuesByFlag {
		if len(values) == 1 {
			entries[flag] = sha256Hex(values[0])
			continue
		}
		sorted := slices.Clone(values)
		slices.Sort(sorted)
		entries[flag] = sha256Hex(strings.Join(sorted, "\x00"))
	}
	return entries, nil
}
