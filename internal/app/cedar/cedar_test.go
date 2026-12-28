// Tests of Cedar: it answers like core's own engine, and the committed schema is current.

package cedar

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/gstamatakis95/argus-knowledge-base/ports/access/accesstest"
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
		t.Fatalf("%s is stale: run UPDATE=1 go test ./internal/app/cedar", schemaFile)
	}
}

// TestLocal asks Cedar what every engine has to answer alike.
func TestLocal(t *testing.T) {
	accesstest.Run(t, Local{})
}
