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

// Up tells whether the database answers. An answer that refuses this role is fine, because migrate makes the role.
func Up(ctx context.Context, address string) error {
	if inMemory(address) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	c, err := pgx.Connect(ctx, address)
	var said *pgconn.PgError
	if errors.As(err, &said) && said.Code != startingUp {
		return nil
	}
	if err != nil {
		return err
	}
	return c.Close(ctx)
}

// Migrated tells whether the database has the tables of this version. The error is server.ErrNewer when a later
// version changed them in a way that this one can't work with, and then waiting does not help.
func Migrated(ctx context.Context, address string) error {
	if inMemory(address) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	found, err := server.Look(ctx, address)
	if err == nil && len(found.Pending) > 0 {
		err = fmt.Errorf("%d changes of the tables are still to come, the first is %s", len(found.Pending),
			found.Pending[0])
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
