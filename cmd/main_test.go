package main

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	configv1 "github.com/openshift/api/config/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8slabels "k8s.io/apimachinery/pkg/labels"
	k8sruntime "k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
	"sigs.k8s.io/yaml"

	"github.com/opendatahub-io/opendatahub-operator/pkg/scoperules"
	componentApi "github.com/opendatahub-io/opendatahub-operator/v2/api/components/v1alpha1"
	serviceApi "github.com/opendatahub-io/opendatahub-operator/v2/api/services/v1alpha1"
	modulebuiltin "github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules/builtin"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/services/gateway"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/actions/dependency/certmanager"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/dag"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/operatorconfig"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/fakeclient"
)

// repoRoot resolves the repository root regardless of the test binary's
// working directory (`go test` runs with cwd set to the package directory,
// not the repo root), using this file's own location via runtime.Caller.
// Walks up looking for .git rather than hardcoding a directory depth, so
// moving this file doesn't silently break the constant.
func repoRoot(t *testing.T) string {
	t.Helper()

	_, thisFile, _, ok := runtime.Caller(0)
	require.True(t, ok, "runtime.Caller failed to resolve this test file's path")

	dir := filepath.Dir(thisFile)
	for {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		require.NotEqual(t, parent, dir, "no .git found above %s", thisFile)
		dir = parent
	}
}

func hasBuiltinModule(name string) bool {
	return slices.Contains(modulebuiltin.Names(), name)
}

func TestAllComponentsHaveExplicitRunlevel(t *testing.T) {
	t.Parallel()

	for name := range existingComponents {
		_, ok := componentRunlevels[name]
		assert.True(t, ok, "component %q is registered but has no entry in componentRunlevels — add an explicit runlevel assignment", name)
	}
}

func TestAllModulesHaveExplicitRunlevel(t *testing.T) {
	t.Parallel()

	for _, registration := range modulebuiltin.Registrations() {
		name := registration.Handler.GetName()
		assert.NotEqual(t, dag.RL(99), registration.Runlevel,
			"module %q uses Runlevel99 — assign an explicit runlevel", name)
		ok := hasBuiltinModule(name)
		assert.True(t, ok, "module registration %q has no matching handler", name)
	}
}

// TestRHAIISuppressionFlags keeps both XKS deployment variants aligned with
// registrations, including components and services that migrate to modules.
func TestRHAIISuppressionFlags(t *testing.T) {
	t.Parallel()

	wantDisabled := map[string]bool{
		"RHAI_DISABLE_DSC_RESOURCE":  true,
		"RHAI_DISABLE_DSCI_RESOURCE": true,
	}
	for name := range existingComponents {
		wantDisabled["RHAI_DISABLE_"+strings.ToUpper(name)+"_COMPONENT"] = true
	}
	for _, name := range modulebuiltin.Names() {
		wantDisabled["RHAI_DISABLE_"+strings.ToUpper(name)+"_MODULE"] = !slices.Contains([]string{
			componentApi.KserveComponentName,
			componentApi.AIGatewayComponentName,
		}, name)
	}
	for name := range existingServices {
		wantDisabled["RHAI_DISABLE_"+strings.ToUpper(name)+"_SERVICE"] = name != serviceApi.GatewayServiceName
	}

	root := repoRoot(t)
	for _, patchPath := range []string{
		"config/rhaii/odh-operator/manager_patch.yaml",
		"config/rhaii/rhoai/operator/manager_patch.yaml",
	} {
		t.Run(patchPath, func(t *testing.T) {
			t.Parallel()

			data, err := os.ReadFile(filepath.Join(root, patchPath))
			require.NoError(t, err)

			var deployment appsv1.Deployment
			require.NoError(t, yaml.Unmarshal(data, &deployment))
			require.Len(t, deployment.Spec.Template.Spec.Containers, 1)

			suppressionEnv := make(map[string]string)
			for _, env := range deployment.Spec.Template.Spec.Containers[0].Env {
				if !strings.HasPrefix(env.Name, "RHAI_DISABLE_") {
					continue
				}
				assert.Contains(t, wantDisabled, env.Name, "unregistered suppression flag")
				require.NotContains(t, suppressionEnv, env.Name, "duplicate suppression flag")
				suppressionEnv[env.Name] = env.Value
			}

			for name, disabled := range wantDisabled {
				if disabled {
					assert.Equal(t, "true", suppressionEnv[name], "%s must be suppressed", name)
				} else if value, present := suppressionEnv[name]; present {
					assert.Equal(t, "false", value, "%s must remain enabled", name)
				}
			}
		})
	}
}

func TestComponentRunlevelsOnlyReferenceRegisteredComponents(t *testing.T) {
	t.Parallel()

	for name := range componentRunlevels {
		_, ok := existingComponents[name]
		assert.True(t, ok, "componentRunlevels has entry %q but no matching handler in existingComponents — stale entry?", name)
	}
}

func TestNoComponentUsesRunlevelDefault(t *testing.T) {
	t.Parallel()

	for name, rl := range componentRunlevels {
		assert.NotEqual(t, dag.RL(99), rl,
			"component %q uses Runlevel99 — assign an explicit runlevel", name)
	}
}

const e2eScopeRulesPath = scoperules.DefaultPath

func loadE2EScopeRules(t *testing.T) *scoperules.Rules {
	t.Helper()

	rules, err := scoperules.Load(filepath.Join(repoRoot(t), e2eScopeRulesPath))
	require.NoError(t, err, "loading %s", e2eScopeRulesPath)

	return rules
}

// TestAllComponentsAndModulesHaveScopeRulesEntry checks that
// tests/e2e/scripts/e2e-scope-rules.yaml stays in sync with the real
// component/module registry. Every registered name needs an entry, even
// an empty one, so the resolver never meets a name it can't classify.
// Component-modules live under components.<name>; a modularized service
// (handler in builtin registrations, e2e coverage in the Services TestGroup)
// may live under services.<name> instead.
func TestAllComponentsAndModulesHaveScopeRulesEntry(t *testing.T) {
	t.Parallel()

	rules := loadE2EScopeRules(t)

	for name := range existingComponents {
		_, ok := rules.Components[name]
		assert.True(t, ok, "component %q is registered but has no components.%s entry in %s", name, name, e2eScopeRulesPath)
	}
	for _, name := range modulebuiltin.Names() {
		_, inComponents := rules.Components[name]
		_, inServices := rules.Services[name]
		assert.True(t, inComponents || inServices,
			"module %q is registered but has no components.%s or services.%s entry in %s",
			name, name, name, e2eScopeRulesPath)
	}
}

// TestAllServicesHaveScopeRulesEntry is the services-side equivalent of
// TestAllComponentsAndModulesHaveScopeRulesEntry.
func TestAllServicesHaveScopeRulesEntry(t *testing.T) {
	t.Parallel()

	rules := loadE2EScopeRules(t)

	for name := range existingServices {
		_, ok := rules.Services[name]
		assert.True(t, ok, "service %q is registered but has no services.%s entry in %s", name, name, e2eScopeRulesPath)
	}
}

// depsTargetsOfRegisteredEntries is every name in the deps list of a
// components.<name> entry that itself maps to a real cmd/main.go component
// or module. It lets a deps-only name (e.g. "kserve-modelcache", an e2e
// scenario reached only via kserve's deps, never registered on its own in
// cmd/main.go) count as legitimate without its own registration. It still
// has to be a documented dependency of a real entry; separately,
// TestScopeRulesComponentsMatchRealTestGroup in
// tests/e2e/e2e_scope_rules_registry_test.go checks it's an actual
// selectable e2e TestGroup name.
func depsTargetsOfRegisteredEntries(components map[string]scoperules.Entry) map[string]bool {
	registered := map[string]scoperules.Entry{}
	for name, entry := range components {
		_, isComponent := existingComponents[name]
		isModule := hasBuiltinModule(name)
		if isComponent || isModule {
			registered[name] = entry
		}
	}
	return scoperules.DepsTargets(registered)
}

// TestScopeRulesComponentsReferenceRegisteredHandlers is the reverse of
// TestAllComponentsAndModulesHaveScopeRulesEntry: it catches a stale
// components.<name> entry left behind after a component/module is
// deregistered. Without this check, that entry would only surface in
// production, the first time something resolved to it, by hard-failing
// the e2e job at TestGroup.Validate().
func TestScopeRulesComponentsReferenceRegisteredHandlers(t *testing.T) {
	t.Parallel()

	rules := loadE2EScopeRules(t)
	vouchedFor := depsTargetsOfRegisteredEntries(rules.Components)

	for name := range rules.Components {
		_, isComponent := existingComponents[name]
		isModule := hasBuiltinModule(name)
		assert.True(t, isComponent || isModule || vouchedFor[name],
			"%s has components.%s but no matching handler in existingComponents or built-in modules, "+
				"and it isn't a dependency of any entry that does — stale entry?", e2eScopeRulesPath, name)
	}
}

// TestScopeRulesServicesReferenceRegisteredHandlers is the reverse of
// TestAllServicesHaveScopeRulesEntry: it catches a stale services.<name>
// entry left behind after a service is deregistered. Modularized services
// (registered in built-in modules rather than existingServices) are also
// valid here.
func TestScopeRulesServicesReferenceRegisteredHandlers(t *testing.T) {
	t.Parallel()

	rules := loadE2EScopeRules(t)

	for name := range rules.Services {
		_, isService := existingServices[name]
		isModule := hasBuiltinModule(name)
		assert.True(t, isService || isModule,
			"%s has services.%s but no matching handler in existingServices or built-in modules — stale entry?",
			e2eScopeRulesPath, name)
	}
}

// TestScopeRulesPatternsCaptureRegisteredNames closes a gap the entry-
// completeness tests above don't: they only check that a config entry
// exists for each real name, not that any path pattern actually resolves
// to it. A new directory convention with no matching pattern would
// silently fall through to "shared" forever. This test compiles each
// configured pattern and checks it against each component/module/
// service's real, on-disk directory.
func TestScopeRulesPatternsCaptureRegisteredNames(t *testing.T) {
	t.Parallel()

	rules := loadE2EScopeRules(t)
	root := repoRoot(t)

	patterns, err := rules.CompilePatterns()
	require.NoError(t, err, "compiling patterns from %s", e2eScopeRulesPath)

	for name := range existingComponents {
		assertNameIsCapturable(t, root, patterns.Components, "internal/controller/components", name, rules.Components[name].Aliases)
	}
	for _, name := range modulebuiltin.Names() {
		aliases := rules.Components[name].Aliases
		if len(aliases) == 0 {
			aliases = rules.Services[name].Aliases
		}
		assertNameIsCapturable(t, root, patterns.Components, "internal/controller/modules", name, aliases)
	}
	for name := range existingServices {
		assertNameIsCapturable(t, root, patterns.Services, "internal/controller/services", name, rules.Services[name].Aliases)
	}
}

// assertNameIsCapturable checks that a registered name is reachable by some
// pattern, either through its own directory or through an alias's
// directory (a separate alias-redirection step maps that back to the
// registered name; see e2e-scope-rules.yaml's aliases fields). The
// registered name and its directory name aren't always the same string --
// e.g. the "setupcontroller" service lives under
// internal/controller/services/setup/ -- so this doesn't assume they match.
//
// It matches against the directory path with a trailing slash and no
// filename, since every directory-based pattern anchors up to that slash
// and doesn't care what follows.
func assertNameIsCapturable(t *testing.T, root string, patterns []*regexp.Regexp, dirPrefix, registeredName string, aliases []string) {
	t.Helper()

	candidates := append([]string{registeredName}, aliases...)
	for _, candidate := range candidates {
		dir := filepath.Join(dirPrefix, candidate)
		if _, err := os.Stat(filepath.Join(root, dir)); err != nil {
			continue
		}
		if patternCaptures(patterns, dir+"/", candidate) {
			return
		}
		t.Errorf("no pattern in %s captures %q from %s/ (registered name %q)", e2eScopeRulesPath, candidate, dir, registeredName)
		return
	}
	t.Errorf("registered name %q (aliases: %v) has no matching directory under %s — checked %v", registeredName, aliases, dirPrefix, candidates)
}

func patternCaptures(patterns []*regexp.Regexp, path, wantCapture string) bool {
	for _, re := range patterns {
		if m := re.FindStringSubmatch(path); len(m) > 1 && m[1] == wantCapture {
			return true
		}
	}
	return false
}

// TestCreateSecretCacheConfigIncludesCertManagerNamespace pins the Secret
// cache contract for the platform issuer CA: a ClusterIssuer's CA Secret lives
// in the cert-manager namespace, so that namespace must be cached or the
// cached client cannot read it.
func TestCreateSecretCacheConfigIncludesCertManagerNamespace(t *testing.T) {
	// Pin the env override end to end: both the cache setup and the CA read
	// resolve the namespace through DefaultBootstrapConfig, and drift between
	// them would break the cached read again.
	t.Setenv("RHAI_CA_SECRET_NAMESPACE", "custom-cert-manager-ns")
	t.Setenv("CI", "true")

	cli, err := fakeclient.New(fakeclient.WithObjects(&configv1.ClusterVersion{
		ObjectMeta: metav1.ObjectMeta{Name: cluster.OpenShiftVersionObj},
		Status: configv1.ClusterVersionStatus{
			History: []configv1.UpdateHistory{{Version: "4.20.0", State: configv1.CompletedUpdate}},
		},
	}))
	require.NoError(t, err)

	require.NoError(t, cluster.Init(t.Context(), cli, operatorconfig.OperatorSettings{
		OperatorNamespace: "test-operator-ns",
		PlatformType:      "OpenDataHub",
	}))

	cfg, err := createSecretCacheConfig()
	require.NoError(t, err)

	cmNamespace := certmanager.DefaultBootstrapConfig().CertManagerNamespace
	require.NotEmpty(t, cmNamespace)
	_, cached := cfg[cmNamespace]
	assert.True(t, cached,
		"secret cache must include the cert-manager namespace %q so ClusterIssuer CA Secrets are readable through the cached client",
		cmNamespace)
}

// TestCreateCacheOptionsLeavesHTTPRouteToGuardedRegistration pins the
// HTTPRoute cache wiring: the entry is not registered unconditionally (an
// eager informer for an unserved kind fails manager startup on vanilla
// Kubernetes without the Gateway API CRDs); addCacheIfAvailable registers
// it only when the API is served, scoped to the gateway and application
// namespaces where the operator-managed routes live (the listener's
// allowedRoutes).
func TestCreateCacheOptionsLeavesHTTPRouteToGuardedRegistration(t *testing.T) {
	t.Setenv("CI", "true")

	servingCli, err := fakeclient.New(fakeclient.WithObjects(&configv1.ClusterVersion{
		ObjectMeta: metav1.ObjectMeta{Name: cluster.OpenShiftVersionObj},
		Status: configv1.ClusterVersionStatus{
			History: []configv1.UpdateHistory{{Version: "4.20.0", State: configv1.CompletedUpdate}},
		},
	}))
	require.NoError(t, err)

	require.NoError(t, cluster.Init(t.Context(), servingCli, operatorconfig.OperatorSettings{
		OperatorNamespace: "test-operator-ns",
		PlatformType:      "OpenDataHub",
	}))

	byObject := createCacheOptions(k8sruntime.NewScheme(), nil, nil).ByObject
	for obj := range byObject {
		_, isHTTPRoute := obj.(*gwapiv1.HTTPRoute)
		require.False(t, isHTTPRoute,
			"HTTPRoute must not be registered unconditionally; an eager informer without the Gateway API CRDs fails manager startup")
	}

	httpRouteEntry := func(byObject map[client.Object]cache.ByObject) (cache.ByObject, bool) {
		for obj, cfg := range byObject {
			if _, ok := obj.(*gwapiv1.HTTPRoute); ok {
				return cfg, true
			}
		}
		return cache.ByObject{}, false
	}

	addCacheIfAvailable(servingCli, byObject, &gwapiv1.HTTPRoute{}, gvk.HTTPRoute, httpRouteCacheOptions())
	entry, found := httpRouteEntry(byObject)
	require.True(t, found, "HTTPRoute must be cache-registered when the Gateway API CRDs are served")
	require.Len(t, entry.Namespaces, 2)
	require.Contains(t, entry.Namespaces, gateway.GetGatewayNamespace())
	require.Contains(t, entry.Namespaces, cluster.GetApplicationNamespace())

	// A cluster that does not serve Gateway API v1 must not get the entry:
	// the fake REST mapper resolves exactly the scheme's kinds.
	unservedScheme := k8sruntime.NewScheme()
	require.NoError(t, configv1.Install(unservedScheme))
	unservedCli, err := fakeclient.New(
		fakeclient.WithScheme(unservedScheme),
		fakeclient.WithObjects(&configv1.ClusterVersion{
			ObjectMeta: metav1.ObjectMeta{Name: cluster.OpenShiftVersionObj},
			Status: configv1.ClusterVersionStatus{
				History: []configv1.UpdateHistory{{Version: "4.20.0", State: configv1.CompletedUpdate}},
			},
		}))
	require.NoError(t, err)

	byObject = createCacheOptions(k8sruntime.NewScheme(), nil, nil).ByObject
	addCacheIfAvailable(unservedCli, byObject, &gwapiv1.HTTPRoute{}, gvk.HTTPRoute, httpRouteCacheOptions())
	_, found = httpRouteEntry(byObject)
	require.False(t, found, "HTTPRoute must not be cache-registered when the Gateway API CRDs are absent")
}

func TestRBACCacheConfigWatchesDashboardSecretGrants(t *testing.T) {
	oDHCache := map[string]cache.Config{"redhat-ods-applications": {}}
	namespaces := rbacCacheConfig(oDHCache)

	require.NotContains(t, oDHCache, cache.AllNamespaces, "the shared namespace map must not change")
	require.Contains(t, namespaces, "redhat-ods-applications")
	require.Nil(t, namespaces["redhat-ods-applications"].LabelSelector, "operator namespaces keep caching all RBAC")

	selector := namespaces[cache.AllNamespaces].LabelSelector
	require.NotNil(t, selector)
	assert.True(t, selector.Matches(k8slabels.Set{"dashboard.opendatahub.io/secret-rbac-scope": "notebooks"}))
	assert.False(t, selector.Matches(k8slabels.Set{"app": "other"}))
}
