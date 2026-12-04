package deploy

import (
	"errors"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func MergeDeployments(source *unstructured.Unstructured, target *unstructured.Unstructured) error {
	containersPath := []string{"spec", "template", "spec", "containers"}
	replicasPath := []string{"spec", "replicas"}

	//
	// Resources
	//

	sc, ok, err := unstructured.NestedFieldNoCopy(source.Object, containersPath...)
	if err != nil && ok {
		return err
	}
	tc, ok, err := unstructured.NestedFieldNoCopy(target.Object, containersPath...)
	if err != nil && ok {
		return err
	}

	resources := make(map[string]interface{})

	var sourceContainers []interface{}
	if sc != nil {
		sourceContainers, ok = sc.([]interface{})
		if !ok {
			return errors.New("field is not a slice")
		}
	}

	var targetContainers []interface{}
	if tc != nil {
		targetContainers, ok = tc.([]interface{})
		if !ok {
			return errors.New("field is not a slice")
		}
	}

	for i := range sourceContainers {
		m, ok := sourceContainers[i].(map[string]interface{})
		if !ok {
			return errors.New("field is not a map")
		}

		name, ok := m["name"]
		if !ok {
			// can't deal with unnamed containers
			continue
		}

		r, ok := m["resources"]
		if !ok {
			r = make(map[string]interface{})
		}

		//nolint:forcetypeassert,errcheck
		resources[name.(string)] = r
	}

	for i := range targetContainers {
		m, ok := targetContainers[i].(map[string]interface{})
		if !ok {
			return errors.New("field is not a map")
		}

		name, ok := m["name"]
		if !ok {
			// can't deal with unnamed containers
			continue
		}

		//nolint:errcheck
		nr, ok := resources[name.(string)]
		if !ok {
			continue
		}

		//nolint:forcetypeassert,errcheck
		if len(nr.(map[string]interface{})) == 0 {
			delete(m, "resources")
		} else {
			m["resources"] = nr
		}
	}

	//
	// Replicas
	//
	// Preserve positive user scales (ODS-2664). Do not copy live replicas < 1:
	// a transient scale-to-zero (tests, manual scale) would otherwise be
	// force-owned by the component SSA apply and leave a Managed component
	// permanently NotReady across upgrades.
	sourceReplica, ok, err := unstructured.NestedFieldNoCopy(source.Object, replicasPath...)
	if err != nil {
		return err
	}
	if !ok {
		unstructured.RemoveNestedField(target.Object, replicasPath...)
	} else if replicaCount(sourceReplica) >= 1 {
		if err := unstructured.SetNestedField(target.Object, sourceReplica, replicasPath...); err != nil {
			return err
		}
	}

	return nil
}

func replicaCount(v any) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case int32:
		return int64(n)
	case int:
		return int64(n)
	case float64:
		return int64(n)
	default:
		return 0
	}
}
