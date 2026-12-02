//nolint:testpackage // Exercises package-private prerequisite gating directly.
package modules

import (
	"bytes"
	"context"
	"strconv"
	"strings"
	"testing"

	semver "github.com/blang/semver/v4"
	engineTypes "github.com/k8s-manifest-kit/engine/pkg/types"
	operatorv1 "github.com/openshift/api/operator/v1"
	ofversion "github.com/operator-framework/api/pkg/lib/version"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	"github.com/opendatahub-io/opendatahub-operator/v2/api/common"
	configApi "github.com/opendatahub-io/opendatahub-operator/v2/api/config/v1alpha2"
	dscApi "github.com/opendatahub-io/opendatahub-operator/v2/api/datasciencecluster/v3"
	dsciv2 "github.com/opendatahub-io/opendatahub-operator/v2/api/dscinitialization/v2"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/status"
	conditionstest "github.com/opendatahub-io/opendatahub-operator/v2/internal/testutil/conditions"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/actions/deploy"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/actions/gc"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/conditions"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/dag"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/monitor"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/provision"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/types"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/metadata/annotations"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/metadata/labels"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/envt"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/fakeclient"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/mocks"
)

// prereqModuleStub is a provisioningModuleStub that also declares cross-operator
// prerequisites via the ModulePrerequisite interface.
type prereqModuleStub struct {
	provisioningModuleStub

	requiredAPIs []monitor.RequiredAPI
	helmCharts   []types.HelmChartInfo
}

func (s prereqModuleStub) GetRequiredAPIs() []monitor.RequiredAPI { return s.requiredAPIs }

func (s prereqModuleStub) GetOperatorManifests(platform *PlatformContext) OperatorManifests {
	if s.helmCharts != nil {
		return OperatorManifests{HelmCharts: s.helmCharts}
	}
	return s.provisioningModuleStub.GetOperatorManifests(platform)
}

// establishedCRD returns a CRD object that CheckRequiredAPIs treats as usable:
// it serves v1 and reports Established=True.
func establishedCRD(name string) *apiextensionsv1.CustomResourceDefinition {
	return &apiextensionsv1.CustomResourceDefinition{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec: apiextensionsv1.CustomResourceDefinitionSpec{
			Group:    "cert-manager.io",
			Versions: []apiextensionsv1.CustomResourceDefinitionVersion{{Name: "v1", Served: true}},
		},
		Status: apiextensionsv1.CustomResourceDefinitionStatus{
			Conditions: []apiextensionsv1.CustomResourceDefinitionCondition{{
				Type:   apiextensionsv1.Established,
				Status: apiextensionsv1.ConditionTrue,
			}},
		},
	}
}

func certManagerRequiredAPIs() []monitor.RequiredAPI {
	return []monitor.RequiredAPI{
		{CRDName: gvk.CertManagerIssuerCRDName, GVK: gvk.CertManagerIssuer},
		{CRDName: gvk.CertManagerCertificateCRDName, GVK: gvk.CertManagerCertificate},
	}
}

// TestProvisionModulesSkipsModuleWhenPrerequisiteMissing verifies that a module
// declaring a missing prerequisite is not provisioned: no operator manifests and
// no env injection are appended, so the deploy action never creates resources
// that reference the absent API (e.g. a webhook Deployment mounting a Secret that
// cert-manager can never issue).
func TestProvisionModulesSkipsModuleWhenPrerequisiteMissing(t *testing.T) {
	withTestRegistry(t)

	handler := prereqModuleStub{
		provisioningModuleStub: provisioningModuleStub{moduleName: testProvisioningModuleName, enabled: true},
		requiredAPIs:           certManagerRequiredAPIs(),
	}
	DefaultRegistry().Add(handler, WithRunlevel(dag.RL(20)))
	provision.Add(handler.GetName(), provision.KindModule, dag.RL(20))

	dsc := &dscApi.DataScienceCluster{ObjectMeta: metav1.ObjectMeta{Name: testDSCName, UID: "uid-1"}}
	dsci := &dsciv2.DSCInitialization{ObjectMeta: metav1.ObjectMeta{Name: testDSCIName}}
	dsci.Spec.ApplicationsNamespace = testApplicationsNamespace

	// No cert-manager CRDs registered on the cluster.
	cli, err := fakeclient.New(fakeclient.WithObjects(dsc, dsci))
	if err != nil {
		t.Fatalf("create fake client: %v", err)
	}

	rr := &types.ReconciliationRequest{
		Client:     cli,
		Instance:   dsc,
		Release:    common.Release{Name: common.Platform("Open Data Hub"), Version: ofversion.OperatorVersion{Version: semver.MustParse(testProvisioningVersion)}},
		Conditions: conditionstest.NewManager(dsc, status.ConditionTypeModulesReady),
	}

	if err := provisionModules(context.Background(), rr); err != nil {
		t.Fatalf("provision modules: %v", err)
	}

	if len(rr.Manifests) != 0 {
		t.Fatalf("expected no module manifests when prerequisite missing, got %d", len(rr.Manifests))
	}
	if len(rr.HelmCharts) != 0 {
		t.Fatalf("expected no helm charts when prerequisite missing, got %d", len(rr.HelmCharts))
	}
	if mei := types.GetModuleEnvInjection(rr); mei != nil && len(mei.PerModuleImages) != 0 {
		t.Fatalf("expected no module env injection when prerequisite missing, got %#v", mei)
	}
}

// TestProvisionModulesKeepsExistingDeploymentWhenPrerequisiteMissing verifies
// that a module whose operator Deployment is already running is still rendered
// when its prerequisite disappears. GC deletes owned objects whose annotations
// were not refreshed, so skipping here would uninstall a running stack.
func TestProvisionModulesKeepsExistingDeploymentWhenPrerequisiteMissing(t *testing.T) {
	withTestRegistry(t)

	handler := prereqModuleStub{
		provisioningModuleStub: provisioningModuleStub{moduleName: testProvisioningModuleName, enabled: true},
		requiredAPIs:           certManagerRequiredAPIs(),
		helmCharts:             []types.HelmChartInfo{{}},
	}
	DefaultRegistry().Add(handler, WithRunlevel(dag.RL(20)))
	provision.Add(handler.GetName(), provision.KindModule, dag.RL(20))

	dsc := &dscApi.DataScienceCluster{ObjectMeta: metav1.ObjectMeta{Name: testDSCName, UID: "uid-1"}}
	dsci := &dsciv2.DSCInitialization{ObjectMeta: metav1.ObjectMeta{Name: testDSCIName}}
	dsci.Spec.ApplicationsNamespace = testApplicationsNamespace

	deploy := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{
		Name:      handler.GetDeploymentName(),
		Namespace: testApplicationsNamespace,
	}}

	cli, err := fakeclient.New(fakeclient.WithObjects(dsc, dsci, deploy))
	if err != nil {
		t.Fatalf("create fake client: %v", err)
	}

	rr := &types.ReconciliationRequest{
		Client:     cli,
		Instance:   dsc,
		Release:    common.Release{Name: common.Platform("Open Data Hub"), Version: ofversion.OperatorVersion{Version: semver.MustParse(testProvisioningVersion)}},
		Conditions: conditionstest.NewManager(dsc, status.ConditionTypeModulesReady),
	}

	if err := provisionModules(context.Background(), rr); err != nil {
		t.Fatalf("provision modules: %v", err)
	}

	if len(rr.HelmCharts) != 1 || len(rr.HelmCharts[0].PostRenderers) != 1 || rr.HelmCharts[0].Values == nil {
		t.Fatalf("expected the existing chart to drop prerequisite APIs, got %#v", rr.HelmCharts)
	}
	vals, err := rr.HelmCharts[0].Values(context.Background())
	if err != nil {
		t.Fatalf("chart values: %v", err)
	}
	if vals[prerequisiteAPIsOmittedHelmKey] != true {
		t.Fatalf("expected %s in chart values so the helm cache key changes, got %#v", prerequisiteAPIsOmittedHelmKey, vals)
	}

	issuer := unstructured.Unstructured{}
	issuer.SetGroupVersionKind(gvk.CertManagerIssuer)
	issuer.SetName("odh-observability-selfsigned")
	certificate := unstructured.Unstructured{}
	certificate.SetGroupVersionKind(gvk.CertManagerCertificate)
	certificate.SetName("odh-observability-webhook-cert")
	deployment := unstructured.Unstructured{}
	deployment.SetGroupVersionKind(gvk.Deployment)
	deployment.SetName(handler.GetDeploymentName())

	kept, err := rr.HelmCharts[0].PostRenderers[0](context.Background(), []unstructured.Unstructured{issuer, deployment, certificate})
	if err != nil {
		t.Fatalf("post-renderer: %v", err)
	}
	if len(kept) != 1 || kept[0].GetKind() != gvk.Deployment.Kind {
		t.Fatalf("expected only the Deployment to remain, got %#v", kept)
	}
}

// TestExistingDeploymentSurvivesGCWhenPrerequisiteMissing verifies the reason
// the omit post-renderer exists. A running Deployment is owned by the Platform
// CR and carries its generation. Bumping that generation makes GC delete the
// Deployment unless this reconcile renders it again and deploy refreshes the
// annotation. Cert-manager is absent, so the render keeps the Deployment and
// drops the Issuer and Certificate.
func TestExistingDeploymentSurvivesGCWhenPrerequisiteMissing(t *testing.T) {
	withTestRegistry(t)

	envTest, err := envt.New()
	if err != nil {
		t.Fatalf("start envtest: %v", err)
	}
	t.Cleanup(func() { _ = envTest.Stop() })

	ctx := context.Background()
	cli := envTest.Client()

	handler := prereqModuleStub{
		provisioningModuleStub: provisioningModuleStub{moduleName: testProvisioningModuleName, enabled: true},
		requiredAPIs:           certManagerRequiredAPIs(),
		helmCharts:             []types.HelmChartInfo{{}},
	}
	DefaultRegistry().Add(handler, WithRunlevel(dag.RL(20)))
	provision.Add(handler.GetName(), provision.KindModule, dag.RL(20))

	if err := cli.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: testApplicationsNamespace}}); err != nil {
		t.Fatalf("create namespace: %v", err)
	}

	dsci := &dsciv2.DSCInitialization{ObjectMeta: metav1.ObjectMeta{Name: testDSCIName}}
	dsci.Spec.ApplicationsNamespace = testApplicationsNamespace
	if err := cli.Create(ctx, dsci); err != nil {
		t.Fatalf("create DSCI: %v", err)
	}

	platform := &configApi.Platform{ObjectMeta: metav1.ObjectMeta{Name: configApi.PlatformInstanceName}}
	if err := cli.Create(ctx, platform); err != nil {
		t.Fatalf("create Platform: %v", err)
	}

	release := common.Release{
		Name:    common.Platform("Open Data Hub"),
		Version: ofversion.OperatorVersion{Version: semver.MustParse(testProvisioningVersion)},
	}
	existing := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      handler.GetDeploymentName(),
			Namespace: testApplicationsNamespace,
			Labels:    map[string]string{labels.PlatformPartOf: labels.Platform},
			Annotations: map[string]string{
				annotations.InstanceGeneration: strconv.FormatInt(platform.Generation, 10),
				annotations.InstanceUID:        string(platform.UID),
				annotations.PlatformType:       string(release.Name),
				annotations.PlatformVersion:    release.Version.String(),
			},
		},
		Spec: prerequisiteDeploymentSpec(),
	}
	if err := controllerutil.SetControllerReference(platform, existing, envTest.Scheme()); err != nil {
		t.Fatalf("set owner reference: %v", err)
	}
	if err := cli.Create(ctx, existing); err != nil {
		t.Fatalf("create deployment: %v", err)
	}

	platform.Spec.Modules.Monitoring.ManagementState = operatorv1.Managed
	if err := cli.Update(ctx, platform); err != nil {
		t.Fatalf("bump Platform generation: %v", err)
	}
	if platform.Generation < 2 {
		t.Fatalf("expected Platform generation to bump, got %d", platform.Generation)
	}

	rr := &types.ReconciliationRequest{
		Client:     cli,
		Instance:   platform,
		Release:    release,
		Conditions: conditionstest.NewManager(platform, status.ConditionTypeModulesReady),
		Controller: mocks.NewMockController(func(m *mocks.MockController) {
			m.On("Owns", gvk.Deployment).Return(true)
			m.On("GetDiscoveryClient").Return(envTest.DiscoveryClient())
			m.On("GetDynamicClient").Return(envTest.DynamicClient())
		}),
	}

	if err := provisionModules(ctx, rr); err != nil {
		t.Fatalf("provision modules: %v", err)
	}
	if len(rr.HelmCharts) != 1 || len(rr.HelmCharts[0].PostRenderers) != 1 {
		t.Fatalf("expected the omit post-renderer on the existing chart, got %#v", rr.HelmCharts)
	}

	kept, err := rr.HelmCharts[0].PostRenderers[0](ctx, []unstructured.Unstructured{
		prerequisiteAPIObject(gvk.CertManagerIssuer, "odh-observability-selfsigned"),
		prerequisiteDeploymentObject(handler.GetDeploymentName()),
		prerequisiteAPIObject(gvk.CertManagerCertificate, "odh-observability-webhook-cert"),
	})
	if err != nil {
		t.Fatalf("post-renderer: %v", err)
	}
	if len(kept) != 1 || kept[0].GetKind() != gvk.Deployment.Kind {
		t.Fatalf("expected only the Deployment to be deployed, got %#v", kept)
	}

	// Helm render sets Generated when it produces objects. GC returns
	// immediately when it is false, which would hide a stale annotation.
	rr.Resources = kept
	rr.Generated = true

	if err := deploy.NewAction()(ctx, rr); err != nil {
		t.Fatalf("deploy: %v", err)
	}
	if err := gc.NewAction(
		gc.InNamespace(testApplicationsNamespace),
		gc.WithTypePredicate(func(request *types.ReconciliationRequest, objGVK schema.GroupVersionKind) (bool, error) {
			return request.Controller.Owns(objGVK), nil
		}),
	)(ctx, rr); err != nil {
		t.Fatalf("gc: %v", err)
	}

	got := &appsv1.Deployment{}
	if err := cli.Get(ctx, client.ObjectKeyFromObject(existing), got); err != nil {
		t.Fatalf("GC collected the deployment while cert-manager is missing: %v", err)
	}
	if got.DeletionTimestamp != nil {
		t.Fatal("deployment is terminating")
	}
	wantGeneration := strconv.FormatInt(platform.Generation, 10)
	if got.Annotations[annotations.InstanceGeneration] != wantGeneration {
		t.Fatalf("generation annotation = %q, want refreshed value %q", got.Annotations[annotations.InstanceGeneration], wantGeneration)
	}
}

func prerequisiteDeploymentSpec() appsv1.DeploymentSpec {
	return appsv1.DeploymentSpec{
		Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "test"}},
		Template: corev1.PodTemplateSpec{
			ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": "test"}},
			Spec: corev1.PodSpec{Containers: []corev1.Container{{
				Name:  "manager",
				Image: "example.com/manager:latest",
			}}},
		},
	}
}

func prerequisiteDeploymentObject(name string) unstructured.Unstructured {
	obj := unstructured.Unstructured{}
	obj.SetGroupVersionKind(gvk.Deployment)
	obj.SetNamespace(testApplicationsNamespace)
	obj.SetName(name)
	obj.Object["spec"] = map[string]any{
		"selector": map[string]any{"matchLabels": map[string]any{"app": "test"}},
		"template": map[string]any{
			"metadata": map[string]any{"labels": map[string]any{"app": "test"}},
			"spec": map[string]any{
				"containers": []any{map[string]any{
					"name":  "manager",
					"image": "example.com/manager:latest",
				}},
			},
		},
	}
	return obj
}

func prerequisiteAPIObject(kind schema.GroupVersionKind, name string) unstructured.Unstructured {
	obj := unstructured.Unstructured{}
	obj.SetGroupVersionKind(kind)
	obj.SetName(name)
	return obj
}

// TestProvisionModulesProvisionsModuleWhenPrerequisiteMet verifies that once the
// declared prerequisites are present (CRDs served and Established), the module is
// provisioned normally.
func TestProvisionModulesProvisionsModuleWhenPrerequisiteMet(t *testing.T) {
	withTestRegistry(t)

	handler := prereqModuleStub{
		provisioningModuleStub: provisioningModuleStub{moduleName: testProvisioningModuleName, enabled: true},
		requiredAPIs:           certManagerRequiredAPIs(),
	}
	DefaultRegistry().Add(handler, WithRunlevel(dag.RL(20)))
	provision.Add(handler.GetName(), provision.KindModule, dag.RL(20))

	dsc := &dscApi.DataScienceCluster{ObjectMeta: metav1.ObjectMeta{Name: testDSCName, UID: "uid-1"}}
	dsci := &dsciv2.DSCInitialization{ObjectMeta: metav1.ObjectMeta{Name: testDSCIName}}
	dsci.Spec.ApplicationsNamespace = testApplicationsNamespace

	cli, err := fakeclient.New(fakeclient.WithObjects(
		dsc, dsci,
		establishedCRD(gvk.CertManagerIssuerCRDName),
		establishedCRD(gvk.CertManagerCertificateCRDName),
	))
	if err != nil {
		t.Fatalf("create fake client: %v", err)
	}

	rr := &types.ReconciliationRequest{
		Client:     cli,
		Instance:   dsc,
		Release:    common.Release{Name: common.Platform("Open Data Hub"), Version: ofversion.OperatorVersion{Version: semver.MustParse(testProvisioningVersion)}},
		Conditions: conditionstest.NewManager(dsc, status.ConditionTypeModulesReady),
	}

	if err := provisionModules(context.Background(), rr); err != nil {
		t.Fatalf("provision modules: %v", err)
	}

	if len(rr.Manifests) != 1 {
		t.Fatalf("expected one module manifest when prerequisite met, got %d", len(rr.Manifests))
	}
}

// TestComputeModulesStatusReportsDependenciesNotReady verifies the status path
// reports an enabled module with a missing prerequisite as NotReady with the
// DependenciesNotReady reason, and marks the aggregate ModulesReady False — so
// the failure is visible rather than a vague "has not reported Ready yet".
func TestComputeModulesStatusReportsDependenciesNotReady(t *testing.T) {
	withTestRegistry(t)

	handler := prereqModuleStub{
		provisioningModuleStub: provisioningModuleStub{moduleName: testProvisioningModuleName, enabled: true},
		requiredAPIs:           certManagerRequiredAPIs(),
	}
	DefaultRegistry().Add(handler, WithRunlevel(dag.RL(20)))

	dsc := &dscApi.DataScienceCluster{ObjectMeta: metav1.ObjectMeta{Name: testDSCName}}
	dsci := &dsciv2.DSCInitialization{ObjectMeta: metav1.ObjectMeta{Name: testDSCIName}}
	dsci.Spec.ApplicationsNamespace = testApplicationsNamespace

	cli, err := fakeclient.New(fakeclient.WithObjects(dsc, dsci))
	if err != nil {
		t.Fatalf("create fake client: %v", err)
	}

	rr := &types.ReconciliationRequest{
		Client:     cli,
		Instance:   dsc,
		Release:    common.Release{Name: common.Platform("Open Data Hub"), Version: ofversion.OperatorVersion{Version: semver.MustParse(testProvisioningVersion)}},
		Conditions: conditionstest.NewManager(dsc, status.ConditionTypeModulesReady),
	}

	if err := ComputeModulesStatusDetailed(context.Background(), rr); err != nil {
		t.Fatalf("compute modules status: %v", err)
	}

	moduleCond := conditions.FindStatusCondition(dsc.GetStatus(), readyConditionTypeFor(handler))
	if moduleCond == nil {
		t.Fatalf("expected per-module condition %q to be set", readyConditionTypeFor(handler))
	}
	if moduleCond.Status != metav1.ConditionFalse || moduleCond.Reason != status.DependenciesNotReadyReason {
		t.Fatalf("expected module condition False/%q, got %#v", status.DependenciesNotReadyReason, moduleCond)
	}

	ready := conditions.FindStatusCondition(dsc.GetStatus(), status.ConditionTypeModulesReady)
	if ready == nil || ready.Status != metav1.ConditionFalse {
		t.Fatalf("expected ModulesReady=False, got %#v", ready)
	}
	// When the only not-ready module is prerequisite-blocked, the aggregate
	// reason must surface DependenciesNotReady (visible on the Platform CR).
	if ready.Reason != status.DependenciesNotReadyReason {
		t.Fatalf("expected aggregate ModulesReady reason %q, got %q", status.DependenciesNotReadyReason, ready.Reason)
	}
}

// TestComputeModulesStatusMixedNotReadyUsesGenericReason documents the aggregate
// reason precedence: when a prerequisite-blocked module coexists with another
// module that is not ready for a different cause, the aggregate ModulesReady
// keeps the generic NotReady reason (not DependenciesNotReady).
func TestComputeModulesStatusMixedNotReadyUsesGenericReason(t *testing.T) {
	withTestRegistry(t)

	prereqBlocked := prereqModuleStub{
		provisioningModuleStub: provisioningModuleStub{moduleName: "prereq-module", enabled: true},
		requiredAPIs:           certManagerRequiredAPIs(),
	}
	// No status reported → not ready for an ordinary reason (no prerequisites).
	otherNotReady := provisioningModuleStub{moduleName: "notready-module", enabled: true}

	DefaultRegistry().Add(prereqBlocked, WithRunlevel(dag.RL(20)))
	DefaultRegistry().Add(otherNotReady, WithRunlevel(dag.RL(20)))

	dsc := &dscApi.DataScienceCluster{ObjectMeta: metav1.ObjectMeta{Name: testDSCName}}
	dsci := &dsciv2.DSCInitialization{ObjectMeta: metav1.ObjectMeta{Name: testDSCIName}}
	dsci.Spec.ApplicationsNamespace = testApplicationsNamespace

	cli, err := fakeclient.New(fakeclient.WithObjects(dsc, dsci))
	if err != nil {
		t.Fatalf("create fake client: %v", err)
	}

	rr := &types.ReconciliationRequest{
		Client:     cli,
		Instance:   dsc,
		Release:    common.Release{Name: common.Platform("Open Data Hub"), Version: ofversion.OperatorVersion{Version: semver.MustParse(testProvisioningVersion)}},
		Conditions: conditionstest.NewManager(dsc, status.ConditionTypeModulesReady),
	}

	if err := ComputeModulesStatusDetailed(context.Background(), rr); err != nil {
		t.Fatalf("compute modules status: %v", err)
	}

	ready := conditions.FindStatusCondition(dsc.GetStatus(), status.ConditionTypeModulesReady)
	if ready == nil || ready.Status != metav1.ConditionFalse {
		t.Fatalf("expected ModulesReady=False, got %#v", ready)
	}
	if ready.Reason != status.NotReadyReason {
		t.Fatalf("expected mixed not-ready aggregate reason %q, got %q", status.NotReadyReason, ready.Reason)
	}
	if !strings.Contains(ready.Message, "waiting on prerequisites: prereq-module") {
		t.Fatalf("expected the prerequisite subset in the aggregate message, got %q", ready.Message)
	}
}

// TestCheckModulePrerequisitesNoInterface verifies handlers that do not declare
// prerequisites are always considered satisfied.
func TestCheckModulePrerequisitesNoInterface(t *testing.T) {
	cli, err := fakeclient.New()
	if err != nil {
		t.Fatalf("create fake client: %v", err)
	}

	met, condStatus, reason, err := checkModulePrerequisites(context.Background(), cli,
		provisioningModuleStub{moduleName: testProvisioningModuleName, enabled: true})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !met || condStatus != metav1.ConditionTrue || reason != "" {
		t.Fatalf("expected handler without prerequisites to be satisfied, got met=%v status=%q reason=%q", met, condStatus, reason)
	}
}

// TestComputeModulesStatusReportsUnknownWhenPrerequisiteNotEstablished verifies
// a CRD that exists but is not yet Established is Unknown/NotReady, matching
// the DSCI cert-manager condition, rather than a confirmed DependenciesNotReady.
func TestComputeModulesStatusReportsUnknownWhenPrerequisiteNotEstablished(t *testing.T) {
	withTestRegistry(t)

	handler := prereqModuleStub{
		provisioningModuleStub: provisioningModuleStub{moduleName: testProvisioningModuleName, enabled: true},
		requiredAPIs:           certManagerRequiredAPIs(),
	}
	DefaultRegistry().Add(handler, WithRunlevel(dag.RL(20)))

	dsc := &dscApi.DataScienceCluster{ObjectMeta: metav1.ObjectMeta{Name: testDSCName}}
	dsci := &dsciv2.DSCInitialization{ObjectMeta: metav1.ObjectMeta{Name: testDSCIName}}
	dsci.Spec.ApplicationsNamespace = testApplicationsNamespace

	cli, err := fakeclient.New(fakeclient.WithObjects(
		dsc, dsci,
		unestablishedCRD(gvk.CertManagerIssuerCRDName),
		unestablishedCRD(gvk.CertManagerCertificateCRDName),
	))
	if err != nil {
		t.Fatalf("create fake client: %v", err)
	}

	rr := &types.ReconciliationRequest{
		Client:     cli,
		Instance:   dsc,
		Release:    common.Release{Name: common.Platform("Open Data Hub"), Version: ofversion.OperatorVersion{Version: semver.MustParse(testProvisioningVersion)}},
		Conditions: conditionstest.NewManager(dsc, status.ConditionTypeModulesReady),
	}

	if err := ComputeModulesStatusDetailed(context.Background(), rr); err != nil {
		t.Fatalf("compute modules status: %v", err)
	}

	moduleCond := conditions.FindStatusCondition(dsc.GetStatus(), readyConditionTypeFor(handler))
	if moduleCond == nil {
		t.Fatalf("expected per-module condition %q to be set", readyConditionTypeFor(handler))
	}
	if moduleCond.Status != metav1.ConditionUnknown || moduleCond.Reason != status.NotReadyReason {
		t.Fatalf("expected module condition Unknown/%q, got %#v", status.NotReadyReason, moduleCond)
	}
	if !strings.Contains(moduleCond.Message, "not established") {
		t.Fatalf("expected the not-established diagnostic, got %q", moduleCond.Message)
	}

	ready := conditions.FindStatusCondition(dsc.GetStatus(), status.ConditionTypeModulesReady)
	if ready == nil || ready.Status != metav1.ConditionFalse || ready.Reason != status.NotReadyReason {
		t.Fatalf("expected aggregate ModulesReady False/%q, got %#v", status.NotReadyReason, ready)
	}
}

func unestablishedCRD(name string) *apiextensionsv1.CustomResourceDefinition {
	return &apiextensionsv1.CustomResourceDefinition{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec: apiextensionsv1.CustomResourceDefinitionSpec{
			Group:    "cert-manager.io",
			Versions: []apiextensionsv1.CustomResourceDefinitionVersion{{Name: "v1", Served: true}},
		},
	}
}

// TestPrerequisiteOmittedValuesChangeHelmCacheKey verifies the marker hashed by
// the Helm render cache differs from the chart's normal values. PostRenderers
// are not part of that key.
func TestPrerequisiteOmittedValuesChangeHelmCacheKey(t *testing.T) {
	baseValues := func(context.Context) (engineTypes.Values, error) {
		return engineTypes.Values{"operatorNamespace": testApplicationsNamespace}, nil
	}
	plain := types.HelmChartInfo{}
	plain.Chart = "odh-observability"
	plain.ReleaseName = "odh-observability"
	plain.Values = baseValues

	omitted := plain
	omitted.Values = withPrerequisiteAPIsOmitted(baseValues)

	dsc := &dscApi.DataScienceCluster{ObjectMeta: metav1.ObjectMeta{Name: testDSCName, UID: "uid-1"}}
	release := common.Release{Name: common.Platform("Open Data Hub"), Version: ofversion.OperatorVersion{Version: semver.MustParse(testProvisioningVersion)}}

	plainHash, err := types.Hash(&types.ReconciliationRequest{Instance: dsc, Release: release, HelmCharts: []types.HelmChartInfo{plain}})
	if err != nil {
		t.Fatalf("hash plain chart: %v", err)
	}
	omittedHash, err := types.Hash(&types.ReconciliationRequest{Instance: dsc, Release: release, HelmCharts: []types.HelmChartInfo{omitted}})
	if err != nil {
		t.Fatalf("hash omitted chart: %v", err)
	}
	if bytes.Equal(plainHash, omittedHash) {
		t.Fatal("expected the omit marker to change the helm render cache key")
	}
}
