// Package database answers what the platform asks about core's database besides using it: whether it is up, and whether
// the role in the URL is held back by row-level security. A database in memory (memory://) is always up and has no
// roles.
package database

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/gstamatakis95/argus-knowledge-base/server"
)

// startingUp is what Postgres says while it starts.
const startingUp = "57P03"

// inMemory tells whether the URL names a database in the process.
func inMemory(address string) bool {
	return strings.HasPrefix(address, "memory:")
}

// Named adds the name of the program to the URL, so that Postgres and Datadog tell the connections of the API, the
// worker and the relay apart. A URL that has a name keeps it, and one that is no URL stays as it is.
func Named(address, program string) string {
	u, err := url.Parse(address)
	if err != nil || program == "" || !strings.HasPrefix(u.Scheme, "postgres") {
		return address
	}
	q := u.Query()
	if q.Get("application_name") != "" {
		return address
	}
	q.Set("application_name", program)
	u.RawQuery = q.Encode()
	return u.String()
}

// Up tells whether the database answers. Before migrate has run, an answer that refuses this role is fine: the
// role is made by then. After it every schema has a table that lists its migrations, which a database of v0.3.0
// gets only with its upgrade.
func Up(ctx context.Context, address string, migrated bool) error {
	if inMemory(address) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	c, err := pgx.Connect(ctx, address)
	var said *pgconn.PgError
	if !migrated && errors.As(err, &said) && said.Code != startingUp {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = c.Close(ctx) }()
	if !migrated {
		return nil
	}
	schemas := server.Schemas()
	var n int
	err = c.QueryRow(ctx, `SELECT count(DISTINCT n.nspname) FROM pg_namespace n JOIN pg_class c
		ON c.relnamespace = n.oid AND c.relkind = 'r' AND c.relname = 'migrations'
		WHERE n.nspname = ANY ($1)`, schemas).Scan(&n)
	if err == nil && n < len(schemas) {
		err = fmt.Errorf("%d of %d schemas have the tables of this version", n, len(schemas))
	}
	return err
}

// Role names the role of the database URL, which must not be able to look past row-level security.
func Role(ctx context.Context, address string) (string, error) {
	if inMemory(address) {
		return "none", nil
	}
	c, err := pgx.Connect(ctx, address)
	if err != nil {
		return "", err
	}
	defer func() { _ = c.Close(ctx) }()
	var role string
	var free bool
	err = c.QueryRow(ctx, `SELECT rolname, rolsuper OR rolbypassrls FROM pg_roles
		WHERE rolname = current_user`).Scan(&role, &free)
	if err == nil && free {
		err = fmt.Errorf("the role %s bypasses row-level security", role)
	}
	return role, err
}
