//nolint:testpackage // Exercises the package-private provisioning and staging actions.
package platformmodules

import (
	"context"
	"errors"
	"testing"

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
	odhtype "github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/types"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/fakeclient"

	. "github.com/onsi/gomega"
)

type recordingOperatorStager struct {
	modules.ModuleHandler
	modules.DSCOperatorValuesProvider

	stagedValues map[string]string
	stageCalls   int
}

func (s *recordingOperatorStager) StageOperatorResources(
	_ context.Context, _ client.Client, values map[string]string, _ []unstructured.Unstructured, _ func([]unstructured.Unstructured) error,
) error {
	s.stageCalls++
	s.stagedValues = values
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
