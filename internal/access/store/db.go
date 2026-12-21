// Package store is the access domain's Postgres: one schema (argus_access by default), goose migrations embedded in
// the binary, and transactions that bind the caller to the session settings the row-level security policies read.
package store

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"regexp"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
)

//go:embed migrations/*.sql
var migrations embed.FS

var schemaRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)

// DB is the pool of the access schema.
type DB struct {
	Pool   *pgxpool.Pool
	Schema string
}

// Bind is who a transaction acts for: the tenant it works in, and the person whose own rows it may also see.
type Bind struct {
	Tenant string
	User   string
	Email  string
}

// Open connects with search_path set to schema, creating the schema when it is missing.
func Open(ctx context.Context, url, schema string) (*DB, error) {
	if !schemaRe.MatchString(schema) {
		return nil, fmt.Errorf("bad schema name %q", schema)
	}
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if _, err := pool.Exec(ctx, "CREATE SCHEMA IF NOT EXISTS "+pgx.Identifier{schema}.Sanitize()); err != nil {
		pool.Close()
		return nil, err
	}
	return &DB{Pool: pool, Schema: schema}, nil
}

// Close closes the pool.
func (d *DB) Close() {
	d.Pool.Close()
}

// Migrate applies the pending migrations under a Postgres advisory lock, so replicas starting together do not race.
func (d *DB) Migrate(ctx context.Context) error {
	sub, err := fs.Sub(migrations, "migrations")
	if err != nil {
		return err
	}
	sqldb := stdlib.OpenDBFromPool(d.Pool)
	defer func() { _ = sqldb.Close() }()
	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return err
	}
	p, err := goose.NewProvider(goose.DialectPostgres, sqldb, sub,
		goose.WithSessionLocker(locker), goose.WithTableName(d.Schema+".goose_db_version"))
	if err != nil {
		return err
	}
	_, err = p.Up(ctx)
	return err
}

// Tx runs fn in a transaction bound to b. Settings are local to the transaction, so a pooled connection never
// carries one caller's scope into the next.
func (d *DB) Tx(ctx context.Context, b Bind, fn func(pgx.Tx) error) error {
	tx, err := d.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	_, err = tx.Exec(ctx, `SELECT set_config('argus.tenant', $1, true), set_config('argus.user', $2, true),
		set_config('argus.email', $3, true)`, b.Tenant, b.User, b.Email)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ErrNotFound is returned when a row the caller named does not exist or is not visible to them.
var ErrNotFound = errors.New("not found")
