// Tests of the Cedar compiler: grants decide as the Roles screen says, and the committed schema is current.

package policy

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/cedar-policy/cedar-go"
)

// schemaFile is the schema Terraform gives Verified Permissions.
var schemaFile = filepath.Join("..", "..", "..", "deploy", "terraform", "aws", "access", "schema.cedarschema.json")

// TestSchemaFileIsCurrent fails when the committed schema differs from Schema (UPDATE=1 rewrites it).
func TestSchemaFileIsCurrent(t *testing.T) {
	want, err := Schema()
	if err != nil {
		t.Fatal(err)
	}
	want = append(want, '\n')
	if os.Getenv("UPDATE") == "1" {
		if err := os.WriteFile(schemaFile, want, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(schemaFile)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s is stale: run UPDATE=1 go test ./internal/access/policy", schemaFile)
	}
}

// TestGrantsDecide checks workspace grants, namespace grants, team grants and the workspace-only actions.
func TestGrantsDecide(t *testing.T) {
	editor, _ := Builtin(RoleEditor)
	admin, _ := Builtin(RoleAdmin)
	viewer, _ := Builtin(RoleViewer)
	grants := []Compiled{
		{ID: ForGrant("1"), Cedar: Compile(Grant{ID: "1", Tenant: "acme", SubjectKind: SubjectUser, SubjectID: "ann",
			Role: RoleViewer}, viewer.Actions)},
		{ID: ForGrant("2"), Cedar: Compile(Grant{ID: "2", Tenant: "acme", SubjectKind: SubjectTeam, SubjectID: "sales",
			Role: RoleEditor, Namespace: "calls"}, editor.Actions)},
		{ID: ForGrant("3"), Cedar: Compile(Grant{ID: "3", Tenant: "acme", SubjectKind: SubjectUser, SubjectID: "bob",
			Role: RoleAdmin, Namespace: "docs"}, admin.Actions)},
	}
	ps, err := Set(grants)
	if err != nil {
		t.Fatal(err)
	}
	ann := Entities("acme", "ann", "ann@example.org", []string{"sales"}, []string{"calls", "docs"})
	bob := Entities("acme", "bob", "bob@example.org", nil, []string{"calls", "docs"})
	cases := []struct {
		name   string
		em     cedar.EntityMap
		who    string
		action string
		ns     string
		want   bool
	}{
		{"viewer reads every namespace", ann, "ann", "ontology.read", "docs", true},
		{"viewer cannot edit docs", ann, "ann", "ontology.edit", "docs", false},
		{"team editor edits calls", ann, "ann", "ontology.edit", "calls", true},
		{"namespace admin cannot manage members", bob, "bob", "members.manage", "", false},
		{"namespace admin manages docs settings", bob, "bob", "settings.manage", "docs", true},
		{"namespace grant does not leak to calls", bob, "bob", "ontology.read", "calls", false},
		{"other tenant", ann, "ann", "ontology.read", "", false},
	}
	for _, c := range cases {
		tenant := "acme"
		if c.name == "other tenant" {
			tenant = "globex"
		}
		d := Decide(ps, c.em, c.who, c.action, ResourceUID(tenant, c.ns))
		if d.Allowed != c.want {
			t.Errorf("%s: allowed=%v want %v", c.name, d.Allowed, c.want)
		}
	}
}
