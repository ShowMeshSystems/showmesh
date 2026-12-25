package api

import (
	"slices"
	"testing"

	"github.com/showmeshsystems/showmesh/internal/coordinator/identity"
)

// TestOpenAPIRoleEnumsMatchTheIdentityRoles finds every role property in the
// component schemas, so a new one is checked without being listed here.
func TestOpenAPIRoleEnumsMatchTheIdentityRoles(t *testing.T) {
	var want []string
	for _, role := range identity.Roles() {
		want = append(want, string(role))
	}
	slices.Sort(want)

	doc, ok := loadOpenAPIDocument(t).(map[string]any)
	if !ok {
		t.Fatal("openapi document root is not an object")
	}
	var checked []string
	for name, raw := range navMap(t, doc, "components", "schemas") {
		schema, _ := raw.(map[string]any)
		properties, _ := schema["properties"].(map[string]any)
		role, _ := properties["role"].(map[string]any)
		if role["enum"] == nil {
			continue
		}
		got := stringSlice(t, role["enum"], name+".role.enum")
		if !slices.Contains(got, string(identity.RoleViewer)) {
			continue // another kind of role, such as an audio node's
		}
		checked = append(checked, name)
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s.role enum = %v, want %v", name, got, want)
		}
	}
	for _, name := range []string{"PrincipalSummary", "PrincipalObject", "CreatePrincipalRequest", "SetPrincipalRoleRequest"} {
		if !slices.Contains(checked, name) {
			t.Errorf("%s declares no principal role enum", name)
		}
	}
}
