//nolint:testpackage // Exercises the package-private provisioning and staging actions.
package platformmodules

import (
	"context"
	"errors"
	"testing"
	"time"

	operatorv1 "github.com/openshift/api/operator/v1"
	corev1 "k8s.io/api/core/v1"
	k8serr "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/opendatahub-io/opendatahub-operator/v2/api/common"
	configApi "github.com/opendatahub-io/opendatahub-operator/v2/api/config/v1alpha2"
	dscApi "github.com/opendatahub-io/opendatahub-operator/v2/api/datasciencecluster/v3"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules/dashboard"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	odherrors "github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/actions/errors"
	odhtype "github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/types"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/fakeclient"

	. "github.com/onsi/gomega"
)

type recordingOperatorStager struct {
	modules.ModuleHandler
	modules.DSCOperatorValuesProvider

	stagedValues map[string]string
	stagedClient client.Client
	stageCalls   int
}

func (s *recordingOperatorStager) StageOperatorResources(
	_ context.Context, cli client.Client, values map[string]string, _ []unstructured.Unstructured, _ func([]unstructured.Unstructured) error,
) error {
	s.stageCalls++
	s.stagedValues = values
	s.stagedClient = cli
	return nil
}

func TestDashboardOperatorDSCReadBeforeRenderAndStaging(t *testing.T) {
	withCleanRegistries(t)
	handler := dashboard.NewHandler()
	stager := &recordingOperatorStager{ModuleHandler: handler, DSCOperatorValuesProvider: handler}
	modules.Add(stager)

	for _, tt := range []struct {
		name    string
		listErr error
	}{
		{name: "absent DSC supplies explicit empty values"},
		{
			name: "forbidden DSC list stops deployment",
			listErr: k8serr.NewForbidden(
				schema.GroupResource{Group: dscApi.GroupVersion.Group, Resource: "datascienceclusters"},
				"", errors.New("list denied"),
			),
		},
		{
			name:    "unavailable DSC list stops deployment",
			listErr: k8serr.NewServiceUnavailable("temporary DSC API outage"),
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g := NewWithT(t)
			ctx := t.Context()
			stager.stageCalls = 0
			stager.stagedValues = nil

			var dscReads int
			cli, err := fakeclient.New(fakeclient.WithObjects(newPrereqTestDSCI()), fakeclient.WithInterceptorFuncs(interceptor.Funcs{
				List: func(ctx context.Context, cli client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
					if _, isDSC := list.(*dscApi.DataScienceClusterList); isDSC {
						dscReads++
						if tt.listErr != nil {
							return tt.listErr
						}
					}
					return cli.List(ctx, list, opts...)
				},
			}))
			g.Expect(err).NotTo(HaveOccurred())

			rr := &odhtype.ReconciliationRequest{
				Client:   cli,
				Instance: &configApi.PlatformModule{ObjectMeta: metav1.ObjectMeta{Name: handler.GetName()}},
				Release:  common.Release{Name: cluster.SelfManagedRhoai},
			}
			provisionErr := provisionModuleOperator(ctx, rr)
			g.Expect(dscReads).To(Equal(1))
			stageErr := stageModuleOperatorResources(modules.DefaultRegistry())(ctx, rr)
			g.Expect(dscReads).To(Equal(2), "staging must read the DSC again")

			if tt.listErr != nil {
				g.Expect(errors.Is(provisionErr, tt.listErr)).To(BeTrue(), "provisioning must return the DSC read error: %v", provisionErr)
				g.Expect(rr.HelmCharts).To(BeEmpty(), "provisioning must not queue a chart when it cannot read the DSC")
				g.Expect(rr.Manifests).To(BeEmpty())
				g.Expect(errors.Is(stageErr, tt.listErr)).To(BeTrue(), "staging must return the DSC read error: %v", stageErr)
				g.Expect(stager.stageCalls).To(BeZero(), "staging must stop before calling the resource stager")
				return
			}

			g.Expect(provisionErr).NotTo(HaveOccurred())
			g.Expect(rr.HelmCharts).To(HaveLen(1))
			values, err := rr.HelmCharts[0].Values(ctx)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(values).To(HaveKeyWithValue("notebooksNamespace", ""))
			g.Expect(values).To(HaveKeyWithValue("modelRegistryNamespace", ""))
			g.Expect(stageErr).NotTo(HaveOccurred())
			g.Expect(stager.stageCalls).To(Equal(1))
			g.Expect(stager.stagedValues).To(Equal(map[string]string{"notebooksNamespace": "", "modelRegistryNamespace": ""}))
		})
	}
}

func TestDashboardMissingTargetNamespaceDeploysWithoutGrant(t *testing.T) {
	withCleanRegistries(t)
	g := NewWithT(t)
	ctx := t.Context()
	handler := dashboard.NewHandler()
	stager := &recordingOperatorStager{ModuleHandler: handler, DSCOperatorValuesProvider: handler}
	modules.Add(stager)

	dsc := &dscApi.DataScienceCluster{ObjectMeta: metav1.ObjectMeta{Name: "default-dsc"}}
	dsc.Spec.Components.Dashboard.Standard.ManagementState = operatorv1.Managed
	dsc.Spec.Components.Workbenches.ManagementState = operatorv1.Managed
	cached, err := fakeclient.New(fakeclient.WithObjects(newPrereqTestDSCI(), dsc))
	g.Expect(err).NotTo(HaveOccurred())
	live, err := fakeclient.New()
	g.Expect(err).NotTo(HaveOccurred())
	stage := withModuleResourceClient(live, modules.DefaultRegistry(), stageModuleOperatorResources(modules.DefaultRegistry()))

	reconcile := func() (map[string]any, error) {
		rr := &odhtype.ReconciliationRequest{
			Client:   cached,
			Instance: &configApi.PlatformModule{ObjectMeta: metav1.ObjectMeta{Name: handler.GetName()}},
			Release:  common.Release{Name: cluster.SelfManagedRhoai},
		}
		g.Expect(provisionModuleOperator(ctx, rr)).To(Succeed())
		g.Expect(rr.HelmCharts).To(HaveLen(1))
		values, err := rr.HelmCharts[0].Values(ctx)
		g.Expect(err).NotTo(HaveOccurred())
		stageErr := stage(ctx, rr)
		g.Expect(rr.Client).To(Equal(cached), "the rest of the reconcile stays on the cached client")
		g.Expect(stager.stagedClient).To(Equal(live), "staging reads and writes grants through the live client")
		return values, stageErr
	}

	// Workbenches has not created its namespace yet: render and stage without
	// the notebooks grant, and retry until the namespace exists.
	values, err := reconcile()
	g.Expect(values).To(HaveKeyWithValue("notebooksNamespace", ""))
	g.Expect(stager.stagedValues).To(HaveKeyWithValue("notebooksNamespace", ""))
	var requeue odherrors.RequeueAfterError
	g.Expect(errors.As(err, &requeue)).To(BeTrue(), "a pending target must not stop the rollout: %v", err)
	g.Expect(requeue.After).To(Equal(time.Minute))

	g.Expect(cached.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: cluster.DefaultNotebooksNamespaceRHOAI}})).To(Succeed())
	values, err = reconcile()
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(values).To(HaveKeyWithValue("notebooksNamespace", cluster.DefaultNotebooksNamespaceRHOAI))
	g.Expect(stager.stagedValues).To(HaveKeyWithValue("notebooksNamespace", cluster.DefaultNotebooksNamespaceRHOAI))
}

func TestCachedDeploySkipsStagedResources(t *testing.T) {
	g := NewWithT(t)
	grant := makeUnstructuredResource("Role", "rbac.authorization.k8s.io", "dashboard-operator-notebooks-secret-role")
	grant.SetNamespace("teams-notebooks")
	operator := makeUnstructuredResource(gvk.Deployment.Kind, "apps", "operator")
	all := []unstructured.Unstructured{grant, operator}
	rr := &odhtype.ReconciliationRequest{
		Resources:  all,
		Extensions: map[string]any{stagedResourcesKey: resourceKeySet([]unstructured.Unstructured{grant})},
	}
	var deployed []string
	err := withoutStagedResources(func(_ context.Context, rr *odhtype.ReconciliationRequest) error {
		for i := range rr.Resources {
			deployed = append(deployed, rr.Resources[i].GetName())
		}
		return nil
	})(t.Context(), rr)
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(deployed).To(Equal([]string{"operator"}))
	g.Expect(rr.Resources).To(Equal(all), "inventory and stale cleanup still see the staged resources")
}

func TestStaleCleanupUsesModuleResourceClient(t *testing.T) {
	g := NewWithT(t)
	pm, desired, stale := completionFixture(t)
	stagers := &modules.Registry{}
	stagers.Add(&recordingOperatorStager{ModuleHandler: modules.DefaultRegistry().Lookup(pm.Name)})

	// A stale grant outside the manager cache is only visible to the live client.
	cached, err := fakeclient.New(fakeclient.WithObjects(pm), fakeclient.WithInterceptorFuncs(interceptor.Funcs{
		Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
			if key == client.ObjectKeyFromObject(stale) {
				return errors.New("unable to get: namespace is not in the cache")
			}
			return c.Get(ctx, key, obj, opts...)
		},
	}))
	g.Expect(err).NotTo(HaveOccurred())
	live, err := fakeclient.New(fakeclient.WithObjects(stale))
	g.Expect(err).NotTo(HaveOccurred())

	complete := withModuleResourceClient(live, stagers, updatePlatformModuleStatus)
	var pending odherrors.StopError
	g.Expect(errors.As(complete(t.Context(), completionRequest(pm, cached, desired)), &pending)).To(BeTrue())
	g.Expect(k8serr.IsNotFound(live.Get(t.Context(), client.ObjectKeyFromObject(stale), &corev1.ConfigMap{}))).To(BeTrue())
	g.Expect(complete(t.Context(), completionRequest(pm, cached, desired))).To(Succeed())
}
