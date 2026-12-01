package registry_test

import (
	"context"
	"errors"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/opendatahub-io/opendatahub-operator/v2/api/common"
	dscApi "github.com/opendatahub-io/opendatahub-operator/v2/api/datasciencecluster/v3"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/components/registry"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/dag"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/provision"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/types"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/operatorconfig"

	. "github.com/onsi/gomega"
)

type fakeComponentHandler struct {
	name    string
	enabled bool
}

func (f *fakeComponentHandler) Init(_ common.Platform, _ operatorconfig.OperatorSettings) error {
	return nil
}
func (f *fakeComponentHandler) GetName() string { return f.name }
func (f *fakeComponentHandler) NewCRObject(_ context.Context, _ client.Client, _ *dscApi.DataScienceCluster) (common.PlatformObject, error) {
	return nil, nil
}
func (f *fakeComponentHandler) NewComponentReconciler(_ context.Context, _ ctrl.Manager) error {
	return nil
}
func (f *fakeComponentHandler) UpdateDSCStatus(_ context.Context, _ *types.ReconciliationRequest) (metav1.ConditionStatus, error) {
	return metav1.ConditionTrue, nil
}
func (f *fakeComponentHandler) GroupVersionKind() schema.GroupVersionKind {
	return schema.GroupVersionKind{}
}
func (f *fakeComponentHandler) IsEnabled(_ *dscApi.DataScienceCluster) bool {
	return f.enabled
}

func TestForEachSkipsSuppressedComponents(t *testing.T) {
	g := NewWithT(t)

	reg := &registry.Registry{}
	reg.Add(&fakeComponentHandler{name: "comp-a", enabled: true})
	reg.Add(&fakeComponentHandler{name: "comp-b", enabled: true})
	reg.Add(&fakeComponentHandler{name: "comp-c", enabled: true})

	reg.Disable("comp-b")

	var visited []string
	err := reg.ForEach(func(ch registry.ComponentHandler) error {
		visited = append(visited, ch.GetName())
		return nil
	})

	g.Expect(err).ShouldNot(HaveOccurred())
	g.Expect(visited).Should(HaveLen(2))
	g.Expect(visited).Should(ContainElement("comp-a"))
	g.Expect(visited).Should(ContainElement("comp-c"))
	g.Expect(visited).ShouldNot(ContainElement("comp-b"))
}

func TestForEachVisitsAllWhenNoneSuppressed(t *testing.T) {
	g := NewWithT(t)

	reg := &registry.Registry{}
	reg.Add(&fakeComponentHandler{name: "comp-x", enabled: true})
	reg.Add(&fakeComponentHandler{name: "comp-y", enabled: true})

	var visited []string
	err := reg.ForEach(func(ch registry.ComponentHandler) error {
		visited = append(visited, ch.GetName())
		return nil
	})

	g.Expect(err).ShouldNot(HaveOccurred())
	g.Expect(visited).Should(HaveLen(2))
}

func TestForEachCollectsErrors(t *testing.T) {
	g := NewWithT(t)

	reg := &registry.Registry{}
	reg.Add(&fakeComponentHandler{name: "comp-err", enabled: true})

	err := reg.ForEach(func(ch registry.ComponentHandler) error {
		return errors.New("test error")
	})

	g.Expect(err).Should(HaveOccurred())
}

func TestAddSyncsProvisionRegistry(t *testing.T) {
	g := NewWithT(t)

	prov := provision.DefaultRegistry()
	prov.Reset()
	t.Cleanup(func() { prov.Reset() })

	reg := &registry.Registry{}
	reg.Add(&fakeComponentHandler{name: "sync-comp", enabled: true},
		registry.WithRunlevel(dag.RL(31)))

	order, found := prov.LookupOrder("sync-comp")
	g.Expect(found).Should(BeTrue(), "Add must register a component node in the provision registry")
	g.Expect(order).Should(Equal(31))

	reg.Disable("sync-comp")
	batches, err := prov.ResolvedBatches()
	g.Expect(err).ShouldNot(HaveOccurred())
	for _, batch := range batches {
		for _, node := range batch {
			g.Expect(node.GetName()).ShouldNot(Equal("sync-comp"), "Disable must propagate to the provision registry")
		}
	}
}

func TestReAddAfterDisableReenables(t *testing.T) {
	g := NewWithT(t)

	prov := provision.DefaultRegistry()
	prov.Reset()
	t.Cleanup(func() { prov.Reset() })

	reg := &registry.Registry{}
	reg.Add(&fakeComponentHandler{name: "readd-comp", enabled: true},
		registry.WithRunlevel(dag.RL(31)))

	reg.Disable("readd-comp")

	// Re-Add must re-enable the provision node (matches the previous
	// double-registration behavior in cmd/main.go) and keep the runlevel.
	reg.Add(&fakeComponentHandler{name: "readd-comp", enabled: true},
		registry.WithRunlevel(dag.RL(31)))

	order, found := prov.LookupOrder("readd-comp")
	g.Expect(found).Should(BeTrue())
	g.Expect(order).Should(Equal(31))

	batches, err := prov.ResolvedBatches()
	g.Expect(err).ShouldNot(HaveOccurred())
	inBatches := false
	for _, batch := range batches {
		for _, node := range batch {
			if node.GetName() == "readd-comp" {
				inBatches = true
			}
		}
	}
	g.Expect(inBatches).Should(BeTrue(), "re-Add after Disable must re-enable the provision node")
}

func TestForEachIsDeterministic(t *testing.T) {
	g := NewWithT(t)

	reg := &registry.Registry{}
	reg.Add(&fakeComponentHandler{name: "zebra", enabled: true}, registry.WithRunlevel(dag.RL(20)))
	reg.Add(&fakeComponentHandler{name: "alpha", enabled: true}, registry.WithRunlevel(dag.RL(20)))
	reg.Add(&fakeComponentHandler{name: "middle", enabled: true}, registry.WithRunlevel(dag.RL(20)))

	var visited []string
	err := reg.ForEach(func(ch registry.ComponentHandler) error {
		visited = append(visited, ch.GetName())
		return nil
	})

	g.Expect(err).ShouldNot(HaveOccurred())
	g.Expect(visited).Should(Equal([]string{"alpha", "middle", "zebra"}))
}

func TestLookup(t *testing.T) {
	g := NewWithT(t)

	reg := &registry.Registry{}
	h := &fakeComponentHandler{name: "findme", enabled: true}
	reg.Add(h)

	g.Expect(reg.Lookup("findme")).Should(Equal(h))
	g.Expect(reg.Lookup("nonexistent")).Should(BeNil())
}
