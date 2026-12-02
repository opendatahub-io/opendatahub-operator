package registry_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/opendatahub-io/opendatahub-operator/v2/api/common"
	dscApi "github.com/opendatahub-io/opendatahub-operator/v2/api/datasciencecluster/v3"
	cr "github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/components/registry"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/dag"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/types"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/operatorconfig"
)

type fakeHandler struct {
	name string
}

func (f *fakeHandler) GetName() string                                                 { return f.name }
func (f *fakeHandler) Init(_ common.Platform, _ operatorconfig.OperatorSettings) error { return nil }
func (f *fakeHandler) NewCRObject(_ context.Context, _ client.Client, _ *dscApi.DataScienceCluster) (common.PlatformObject, error) {
	return nil, nil
}
func (f *fakeHandler) NewComponentReconciler(_ context.Context, _ ctrl.Manager) error { return nil }
func (f *fakeHandler) UpdateDSCStatus(_ context.Context, _ *types.ReconciliationRequest) (metav1.ConditionStatus, error) {
	return metav1.ConditionTrue, nil
}
func (f *fakeHandler) GroupVersionKind() schema.GroupVersionKind   { return schema.GroupVersionKind{} }
func (f *fakeHandler) IsEnabled(_ *dscApi.DataScienceCluster) bool { return true }

func TestForEach_DAGOrder(t *testing.T) {
	t.Parallel()

	reg := &cr.Registry{}

	reg.Add(&fakeHandler{name: "ext-a"}, cr.WithRunlevel(dag.RL(30)))
	reg.Add(&fakeHandler{name: "infra-a"}, cr.WithRunlevel(dag.RL(0)))
	reg.Add(&fakeHandler{name: "ai-a"}, cr.WithRunlevel(dag.RL(20)))

	var order []string
	err := reg.ForEach(func(ch cr.ComponentHandler) error {
		order = append(order, ch.GetName())
		return nil
	})
	require.NoError(t, err)

	require.Len(t, order, 3)
	assert.Equal(t, "infra-a", order[0])
	assert.Equal(t, "ai-a", order[1])
	assert.Equal(t, "ext-a", order[2])
}

func TestLookup_DAG(t *testing.T) {
	t.Parallel()

	reg := &cr.Registry{}

	reg.Add(&fakeHandler{name: "kserve"})

	assert.NotNil(t, reg.Lookup("kserve"))
	assert.Nil(t, reg.Lookup("nonexistent"))
}
