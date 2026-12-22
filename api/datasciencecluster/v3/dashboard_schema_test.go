package v3_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"sigs.k8s.io/yaml"

	"github.com/opendatahub-io/opendatahub-operator/v2/tests/envtestutil"
)

func TestDashboardURLSchemaDeprecation(t *testing.T) {
	t.Parallel()
	root, err := envtestutil.FindProjectRoot()
	require.NoError(t, err)
	for _, overlay := range []string{"", "rhoai"} {
		crdPath := filepath.Join(root, "config", overlay, "crd", "bases", "datasciencecluster.opendatahub.io_datascienceclusters.yaml")
		data, err := os.ReadFile(crdPath)
		require.NoError(t, err, "reading %s", crdPath)
		var crd apiextensionsv1.CustomResourceDefinition
		require.NoError(t, yaml.Unmarshal(data, &crd), "parsing %s", crdPath)
		for _, version := range crd.Spec.Versions {
			schema := version.Schema.OpenAPIV3Schema
			url := schema.Properties["status"].Properties["components"].Properties["dashboard"].Properties["url"]
			require.Equal(t, "string", url.Type, "%s (%s)", crdPath, version.Name)
			require.Contains(t, url.Description, "Deprecated: Use status.url on the Dashboard resource", "%s (%s)", crdPath, version.Name)
		}
	}
}
