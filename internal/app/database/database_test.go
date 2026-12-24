// The name a program gives its database connections.

package database

import "testing"

// TestNamed checks that a program puts its name on its connections and leaves everything else in the URL alone.
func TestNamed(t *testing.T) {
	for _, c := range []struct{ address, program, want string }{
		{"postgresql://u:p%40ss@db:5432/argus?sslmode=require", "argus-api",
			"postgresql://u:p%40ss@db:5432/argus?application_name=argus-api&sslmode=require"},
		{"postgres://db/argus", "argus-worker", "postgres://db/argus?application_name=argus-worker"},
		{"postgres://db/argus?application_name=mine", "argus-api", "postgres://db/argus?application_name=mine"},
		{"postgres://db/argus", "", "postgres://db/argus"},
		{"host=db dbname=argus", "argus-api", "host=db dbname=argus"},
		{"memory://", "argus-api", "memory://"},
	} {
		if got := Named(c.address, c.program); got != c.want {
			t.Errorf("Named(%q, %q) = %q, want %q", c.address, c.program, got, c.want)
		}
	}
}
