//nolint:testpackage
package auth

import (
	"bytes"
	"slices"
	"testing"
	"text/template"

	rbacv1 "k8s.io/api/rbac/v1"
	"sigs.k8s.io/yaml"

	. "github.com/onsi/gomega"
)

const brandConfigMapName = "dashboard-brand-default"

func renderAdminGroupRole(g Gomega) rbacv1.Role {
	tmpl, err := template.ParseFS(resourcesFS, AdminGroupRoleTemplate)
	g.Expect(err).ToNot(HaveOccurred())
	var buf bytes.Buffer
	g.Expect(tmpl.Execute(&buf, map[string]any{"AppNamespace": "test-namespace"})).To(Succeed())
	var role rbacv1.Role
	g.Expect(yaml.Unmarshal(buf.Bytes(), &role)).To(Succeed())
	return role
}

// Admin-group roles should grant patch and update on the dashboard brand ConfigMap alone.
// Create is not narrowed by resourceNames; the dashboard operator owns ConfigMap creation.
func TestAdminGroupRoleBrandConfigMapRule(t *testing.T) {
	g := NewWithT(t)
	role := renderAdminGroupRole(g)

	var brandRules []rbacv1.PolicyRule
	for _, rule := range role.Rules {
		if slices.Contains(rule.ResourceNames, brandConfigMapName) {
			brandRules = append(brandRules, rule)
		}
	}
	g.Expect(brandRules).To(HaveLen(1), "exactly one rule names the brand ConfigMap")

	rule := brandRules[0]
	g.Expect(rule.APIGroups).To(Equal([]string{""}))
	g.Expect(rule.Resources).To(Equal([]string{"configmaps"}))
	g.Expect(rule.ResourceNames).To(Equal([]string{brandConfigMapName}))
	g.Expect(rule.Verbs).To(ConsistOf("patch", "update"))
}
