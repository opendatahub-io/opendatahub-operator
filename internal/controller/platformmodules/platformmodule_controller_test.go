//nolint:testpackage // Exercises package-private event routing directly.
package platformmodules

import (
	"context"
	"testing"

	k8serr "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	componentApi "github.com/opendatahub-io/opendatahub-operator/v2/api/components/v1alpha1"
	configApi "github.com/opendatahub-io/opendatahub-operator/v2/api/config/v1alpha2"
	dsciv2 "github.com/opendatahub-io/opendatahub-operator/v2/api/dscinitialization/v2"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/dag"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/provision"
	odhtype "github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/types"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/fakeclient"

	. "github.com/onsi/gomega"
)

func TestAIPipelinesNamespaceRequests(t *testing.T) {
	const monitoringNamespace = "custom-monitoring"
	for _, tc := range []struct {
		name                string
		createdNamespace    string
		configuredNamespace string
		lookupErr           error
		wantRequest         bool
	}{
		{name: "matching namespace", createdNamespace: monitoringNamespace, configuredNamespace: monitoringNamespace, wantRequest: true},
		{name: "unrelated namespace", createdNamespace: "other", configuredNamespace: monitoringNamespace},
		{name: "no monitoring namespace configured", createdNamespace: monitoringNamespace},
		{
			name: "transient lookup error", createdNamespace: monitoringNamespace, configuredNamespace: monitoringNamespace,
			lookupErr: k8serr.NewServiceUnavailable("DSCInitialization temporarily unavailable"), wantRequest: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)
			dsci := &dsciv2.DSCInitialization{ObjectMeta: metav1.ObjectMeta{Name: "default-dsci"}}
			dsci.Spec.Monitoring.Namespace = tc.configuredNamespace
			cli, err := fakeclient.New(
				fakeclient.WithObjects(dsci),
				fakeclient.WithInterceptorFuncs(interceptor.Funcs{
					List: func(ctx context.Context, cli client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
						if tc.lookupErr != nil {
							return tc.lookupErr
						}
						return cli.List(ctx, list, opts...)
					},
				}),
			)
			g.Expect(err).NotTo(HaveOccurred())

			requests := aiPipelinesNamespaceRequests(t.Context(), cli, tc.createdNamespace)
			if tc.wantRequest {
				g.Expect(requests).To(ConsistOf(reconcile.Request{NamespacedName: client.ObjectKey{Name: componentApi.AIPipelinesComponentName}}))
			} else {
				g.Expect(requests).To(BeEmpty())
			}
		})
	}
}

func TestPlatformDAGAdvanceRequestsTargetsOnlyNewlyEligibleRunlevel(t *testing.T) {
	g := NewWithT(t)
	withCleanRegistries(t)

	addRunlevelModule("rl20", 20)
	addRunlevelModule("rl31", 31)

	oldPlatform := platformWithDAG(20)
	newPlatform := oldPlatform.DeepCopy()
	newPlatform.Status.DAG.ClearedRunlevel = 31

	requests := platformDAGAdvanceRequests(oldPlatform, newPlatform)
	g.Expect(requests).To(HaveLen(1))
	g.Expect(requests[0].Name).To(Equal("rl31"))
}

func TestPlatformDAGAdvanceRequestsStartsOnlyFirstRunlevelForNewRelease(t *testing.T) {
	g := NewWithT(t)
	withCleanRegistries(t)

	addRunlevelModule("rl20", 20)
	addRunlevelModule("rl31", 31)

	oldPlatform := platformWithDAG(31)
	newPlatform := oldPlatform.DeepCopy()
	newPlatform.Status.DAG.Release = testRelease("2.0.0")
	newPlatform.Status.DAG.ClearedRunlevel = 20

	requests := platformDAGAdvanceRequests(oldPlatform, newPlatform)
	g.Expect(requests).To(HaveLen(1))
	g.Expect(requests[0].Name).To(Equal("rl20"))
}

func TestPlatformDAGAdvanceRequestsWakesAllClearedBatchesForNewRelease(t *testing.T) {
	g := NewWithT(t)
	withCleanRegistries(t)

	addRunlevelModule("rl20", 20)
	addRunlevelModule("rl31", 31)

	oldPlatform := platformWithDAG(31)
	newPlatform := oldPlatform.DeepCopy()
	newPlatform.Status.DAG.Release = testRelease("2.0.0")
	newPlatform.Status.DAG.ClearedRunlevel = 31

	requests := platformDAGAdvanceRequests(oldPlatform, newPlatform)
	g.Expect(requests).To(ConsistOf(
		reconcile.Request{NamespacedName: client.ObjectKey{Name: "rl20"}},
		reconcile.Request{NamespacedName: client.ObjectKey{Name: "rl31"}},
	))
}

func TestPlatformDAGAdvanceRequestsSupportsRunlevelZero(t *testing.T) {
	for _, name := range []string{"only runlevel zero", "with later runlevel"} {
		t.Run(name, func(t *testing.T) {
			g := NewWithT(t)
			withCleanRegistries(t)
			addRunlevelModule("rl0", 0)
			if name == "with later runlevel" {
				addRunlevelModule("rl20", 20)
			}
			oldPlatform := platformWithDAG(0)
			newPlatform := oldPlatform.DeepCopy()
			newPlatform.Status.DAG.Release = testRelease("2.0.0")

			requests := platformDAGAdvanceRequests(oldPlatform, newPlatform)
			g.Expect(requests).To(HaveLen(1))
			g.Expect(requests[0].Name).To(Equal("rl0"))
			g.Expect(platformDAGAdvanceRequests(newPlatform, newPlatform.DeepCopy())).To(BeEmpty())

			cli, err := fakeclient.New(fakeclient.WithObjects(newPlatform))
			g.Expect(err).NotTo(HaveOccurred())
			rr := &odhtype.ReconciliationRequest{Client: cli, Instance: &configApi.PlatformModule{ObjectMeta: metav1.ObjectMeta{Name: "rl0"}}, Release: newPlatform.Status.DAG.Release}
			g.Expect(checkPlatformModuleRunlevelGate(t.Context(), rr)).To(Succeed())
			g.Expect(rr.SkipDeploy).To(BeFalse())
		})
	}
}

func addRunlevelModule(name string, runlevel int) {
	// Handlers define module behavior; the unified registry defines DAG ordering.
	modules.Add(
		&stubModuleHandler{BaseHandler: modules.BaseHandler{Config: modules.ModuleConfig{
			Name: name,
			GVK:  schema.GroupVersionKind{Kind: name},
		}}},
	)
	provision.DefaultRegistry().Add(name, provision.KindModule, dag.RL(runlevel))
}

func platformWithDAG(clearedRunlevel int) *configApi.Platform {
	return &configApi.Platform{
		ObjectMeta: metav1.ObjectMeta{Name: configApi.PlatformInstanceName},
		Status: configApi.PlatformStatus{DAG: configApi.PlatformDAGStatus{
			Release:         testRelease("1.0.0"),
			ClearedRunlevel: clearedRunlevel,
		}},
	}
}

func TestPlatformDAGAdvanceRequestsIgnoresMissingRelease(t *testing.T) {
	g := NewWithT(t)
	withCleanRegistries(t)
	addRunlevelModule("rl0", 0)
	oldPlatform := platformWithDAG(0)
	newPlatform := &configApi.Platform{}
	g.Expect(platformDAGAdvanceRequests(oldPlatform, newPlatform)).To(BeEmpty())
}
