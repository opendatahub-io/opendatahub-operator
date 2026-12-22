// Package upgradeauth holds the cluster-free helpers of the platform-auth
// upgrade e2e suite: digest and secret-safe rendering of the captured state,
// readiness predicates, the baseline ConfigMap store, the subset-semantics
// comparison and the OAuth-redirect probe. The helpers live in a regular
// package rather than in a tests/e2e _test.go file so their unit tests run
// under the ordinary unit-test targets (TEST_SRC covers ./pkg/...), while the
// PreUpgrade/PostUpgrade phase tests — which need E2E_TEST_TAG and a live
// cluster — stay in tests/e2e and call into this package.
package upgradeauth
