"""The production store: Postgres behind core's store port (`ontosvc.interfaces.Backend`).

Core's tables (ontosvc.store) are the schema, and core's SQLAlchemy expressions are the queries, so this adapter is
small. What it adds over core's SQLite backend:

- **Insertion order.** Core relies on reads without an ORDER BY coming back in insertion order (SQLite's rowid
  order). Postgres promises no order, so every table gets a hidden `_ord bigserial` column, set on insert and never
  changed, and every read orders by it (after the caller's own order, as a tie-break).
- **JSONB.** JSON columns are created as `jsonb`, which can be compared and indexed.
- **Indexes** on the columns core filters by most (ids, foreign keys, the version log's time columns).
- **Namespaces.** `?schema=<name>` keeps a store in its own Postgres schema. A store opened through
  ONTOSVC_MEMORY_STORE_URL (tests) gets a fresh schema that is dropped when the process ends.
- **Row-level security.** Every table carries core's scope (`tenant`, `namespace`). Each unit of work sets
  `argus.tenant` and `argus.namespace` for its transaction (`bind_scope`), and a policy on every table admits only
  rows of that scope, for reads and writes alike. Core already filters by scope above the port; this is the second
  wall, so a bug or a raw query cannot cross tenants. A unit of work that sets no scope sees nothing. The app must
  connect as a role that is not a superuser and has no BYPASSRLS (superusers skip every policy).
- **Graph walks in the database.** `fact_paths` finds the shortest chains of live facts between two entities with
  one recursive query, instead of loading every fact into the process.

Rows are keyed by their own ids (entity ids for entities, fact ids for facts), so the tables could be distributed
by `entity_id` later (Citus) without changing core.
"""
from __future__ import annotations

import atexit
import contextlib
import logging
import threading
import urllib.parse
import uuid
from typing import Any, Iterator

import sqlalchemy as sa
from sqlalchemy.ext.compiler import compiles

from ontosvc.interfaces import SqlBackend, Tx, clauses, defaults, key_of

ORD = "_ord"
log = logging.getLogger("ontoplatform.postgres")
_DROP: list["PostgresBackend"] = []
_DROP_LOCK = threading.Lock()
# Columns worth an index when a table has them: what core filters and joins on.
RLS_POLICY = "argus_scope"
# A row is visible and writable only inside its own scope. `*` as the namespace means every namespace of the tenant
# (listing a tenant's namespaces); there is no way to name every tenant.
RLS_CHECK = ("tenant = current_setting('argus.tenant', true) AND "
             "(namespace = current_setting('argus.namespace', true) OR current_setting('argus.namespace', true) = '*')")
INDEXED = ("id", "kind", "status", "entity_id", "subject_id", "object_id", "property_id", "class_id", "doc_id", "target_id",
           "tx_from", "tx_to", "valid_from", "valid_to", "source_ref", "merged_into", "created_at")


@compiles(sa.JSON, "postgresql")
def _jsonb(_type: Any, _compiler: Any, **_: Any) -> str:
    return "JSONB"


def engine_url(url: str) -> tuple[str, str | None]:
    """`postgresql://...` as a psycopg 3 URL, and the schema named by `?schema=` (removed from the URL)."""
    u = urllib.parse.urlsplit(url)
    q = dict(urllib.parse.parse_qsl(u.query))
    schema = q.pop("schema", None)
    scheme = "postgresql+psycopg"
    return urllib.parse.urlunsplit((scheme, u.netloc, u.path, urllib.parse.urlencode(q), "")), schema


class _PgTx(Tx):
    def __init__(self, c: sa.Connection):
        self.c = c

    @staticmethod
    def _order(table: sa.Table, order: Any) -> list[Any]:
        return [*(clauses(order) if order is not None else []), sa.literal_column(f'"{table.name}"."{ORD}"')]

    def select(self, table, where=None, order=None, limit=None, cols=None):  # type: ignore[no-untyped-def]
        q = sa.select(*[table.c[k] for k in cols]) if cols else sa.select(table)
        for w in clauses(where):
            q = q.where(w)
        q = q.order_by(*self._order(table, order))
        if limit:
            q = q.limit(limit)
        return [dict(r._mapping) for r in self.c.execute(q)]

    def count(self, table, where=None):  # type: ignore[no-untyped-def]
        q = sa.select(sa.func.count()).select_from(table)
        for w in clauses(where):
            q = q.where(w)
        return int(self.c.execute(q).scalar() or 0)

    def agg(self, table, exprs, where=None):  # type: ignore[no-untyped-def]
        q = sa.select(*[getattr(sa.func, fn)(*([] if e is None else [e])) for fn, e in exprs]).select_from(table)
        for w in clauses(where):
            q = q.where(w)
        return tuple(self.c.execute(q).one())

    def group(self, table, keys, where=None):  # type: ignore[no-untyped-def]
        labelled = [k.label(f"k{i}") for i, k in enumerate(keys)]
        q = sa.select(*labelled, sa.func.count().label("n")).select_from(table)
        for w in clauses(where):
            q = q.where(w)
        q = q.group_by(*labelled).order_by(*labelled)
        return [dict(r._mapping) for r in self.c.execute(q)]

    def insert(self, table, rows):  # type: ignore[no-untyped-def]
        if not rows:
            return []
        keys = set().union(*rows)
        self.c.execute(table.insert(), [{k: r.get(k) for k in keys} for r in rows])
        return [defaults(table, r) for r in rows]

    def update(self, table, where, vals):  # type: ignore[no-untyped-def]
        key = key_of(table)
        ids = [r[0] for r in self.c.execute(sa.select(table.c[key]).where(*clauses(where)).order_by(*self._order(table, None)))]
        for k in range(0, len(ids), 1000):
            self.c.execute(table.update().where(table.c[key].in_(ids[k:k + 1000])).values(**vals))
        return ids

    def delete(self, table, where):  # type: ignore[no-untyped-def]
        key = key_of(table)
        ids = [r[0] for r in self.c.execute(sa.select(table.c[key]).where(*clauses(where)).order_by(*self._order(table, None)))]
        for k in range(0, len(ids), 1000):
            self.c.execute(table.delete().where(table.c[key].in_(ids[k:k + 1000])))
        return ids


class PostgresBackend(SqlBackend):
    """Core's store on Postgres 15 or later (RDS for PostgreSQL in the cloud, the stock image locally)."""

    kind = "postgresql"

    def __init__(self, url: str, ephemeral: bool = False):  # noqa: D107 - SqlBackend's constructor is SQLite-only
        eng_url, schema = engine_url(url)
        self.ns = schema or ("t" + uuid.uuid4().hex[:12] if ephemeral else "public")
        self.ephemeral = ephemeral
        self.url = url
        opts = f"-csearch_path={self.ns}"
        pool: dict[str, Any] = {"poolclass": sa.pool.NullPool} if ephemeral else {"pool_pre_ping": True, "pool_size": 5, "max_overflow": 10}
        # a test store opens and closes its connections per unit of work: hundreds of stores live in one test run
        self.engine = sa.create_engine(eng_url, connect_args={"options": opts, "application_name": "argus"}, **pool)
        if self.ns != "public":
            with self.engine.begin() as c:
                c.execute(sa.text(f'CREATE SCHEMA IF NOT EXISTS "{self.ns}"'))
        self.rls_enforced = self._rls_enforced()
        if not self.rls_enforced:
            log.warning("Postgres role bypasses row-level security (superuser or BYPASSRLS): only core's scope filter "
                        "separates tenants. Connect as a plain role (docs/configuration.md, ARGUS_DATABASE_URL).")
        if ephemeral:
            with _DROP_LOCK:
                if not _DROP:
                    atexit.register(_drop_ephemeral)
                _DROP.append(self)

    def _rls_enforced(self) -> bool:
        """False when the role this backend connects as skips every row-level security policy."""
        with self.engine.connect() as c:
            r = c.execute(sa.text("SELECT rolsuper OR rolbypassrls FROM pg_roles WHERE rolname = current_user")).scalar()
        return not r

    @contextlib.contextmanager
    def tx(self) -> Iterator[Tx]:
        with self.engine.begin() as c:
            yield _PgTx(c)
        self.generation += 1

    @staticmethod
    def bind_scope(t: Tx, scope: Any, all_namespaces: bool = False) -> None:
        """Set the scope of this unit of work for row-level security (transaction-local settings)."""
        c = t.c  # type: ignore[attr-defined]
        c.execute(sa.text("SELECT set_config('argus.tenant', :t, true), set_config('argus.namespace', :n, true)"),
                  {"t": scope.tenant, "n": "*" if all_namespaces else scope.namespace})

    @contextlib.contextmanager
    def read(self) -> Iterator[Tx]:
        with self.engine.connect() as c:
            yield _PgTx(c)
            c.rollback()

    def ensure(self, tables: list[sa.Table]) -> None:
        if not tables:
            return
        md = tables[0].metadata
        with self.engine.begin() as cx:
            cx.execute(sa.text("SELECT pg_advisory_xact_lock(hashtext(:k))"), {"k": f"argus-ddl-{self.ns}"})  # one process at a time
            md.create_all(cx, tables=tables)
            insp = sa.inspect(cx)
            for t in tables:
                have = {c["name"] for c in insp.get_columns(t.name, schema=self.ns)}
                for c in t.c:
                    if c.name not in have:  # databases created before a column existed
                        dflt = c.server_default.arg if c.server_default is not None else None  # type: ignore[attr-defined]
                        extra = f" NOT NULL DEFAULT '{dflt}'" if isinstance(dflt, str) else ""
                        cx.execute(sa.text(f'ALTER TABLE "{t.name}" ADD COLUMN "{c.name}" {c.type.compile(self.engine.dialect)}{extra}'))
                if ORD not in have:
                    cx.execute(sa.text(f'ALTER TABLE "{t.name}" ADD COLUMN "{ORD}" bigserial'))
                    cx.execute(sa.text(f'CREATE INDEX IF NOT EXISTS "ix_{t.name}_{ORD}" ON "{t.name}" ("{ORD}")'))
                if "tenant" in t.c and "namespace" in t.c:
                    cx.execute(sa.text(f'CREATE INDEX IF NOT EXISTS "ix_{t.name}_scope" ON "{t.name}" (tenant, namespace)'))
                    cx.execute(sa.text(f'ALTER TABLE "{t.name}" ENABLE ROW LEVEL SECURITY'))
                    cx.execute(sa.text(f'ALTER TABLE "{t.name}" FORCE ROW LEVEL SECURITY'))  # the owner too: the app owns its tables
                    cx.execute(sa.text(f'DROP POLICY IF EXISTS {RLS_POLICY} ON "{t.name}"'))
                    cx.execute(sa.text(f'CREATE POLICY {RLS_POLICY} ON "{t.name}" USING ({RLS_CHECK}) WITH CHECK ({RLS_CHECK})'))
                for col in INDEXED:
                    if col in t.c and not (len(t.primary_key.columns) == 1 and t.primary_key.columns[0].name == col):
                        cx.execute(sa.text(f'CREATE INDEX IF NOT EXISTS "ix_{t.name}_{col}" ON "{t.name}" ("{col}")'))

    def fact_paths(self, a: str, b: str, hops: int, live: list[str], limit: int, scope: Any = None) -> list[list[str]]:
        """The shortest chains of live facts from entity a to entity b (either direction), as lists of fact ids.

        One recursive query: a breadth-first walk over the subject/object ends of live facts, stopping at the first
        depth that reaches b. Cycles are cut by keeping the entities already on a path."""
        q = sa.text("""
            WITH RECURSIVE edges AS (
                SELECT id::text AS fid, subject_id::text AS x, object_id::text AS y FROM assertions WHERE object_id IS NOT NULL AND status = ANY(CAST(:live AS text[]))
                  AND tenant = :tenant AND namespace = :namespace
                UNION ALL
                SELECT id::text, object_id::text, subject_id::text FROM assertions WHERE object_id IS NOT NULL AND status = ANY(CAST(:live AS text[]))
                  AND tenant = :tenant AND namespace = :namespace
            ), walk(node, facts, seen, depth) AS (
                SELECT CAST(:a AS text), ARRAY[]::text[], ARRAY[CAST(:a AS text)], 0
                UNION ALL
                SELECT e.y, w.facts || e.fid, w.seen || e.y, w.depth + 1
                FROM walk w JOIN edges e ON e.x = w.node
                WHERE w.depth < :hops AND w.node <> CAST(:b AS text) AND NOT e.y = ANY(w.seen)
            )
            SELECT facts FROM walk WHERE node = CAST(:b AS text)
            AND depth = (SELECT min(depth) FROM walk WHERE node = CAST(:b AS text))
            ORDER BY facts LIMIT :limit""")
        if scope is None:
            raise ValueError("fact_paths needs the scope of the store asking (core passes it)")
        with self.engine.connect() as c:
            self.bind_scope(_PgTx(c), scope)
            return [list(r[0]) for r in c.execute(q, {"a": a, "b": b, "hops": hops, "live": live, "limit": limit,
                                                       "tenant": scope.tenant, "namespace": scope.namespace})]

    def wipe(self) -> None:
        with self.engine.begin() as c:
            c.execute(sa.text(f'DROP SCHEMA IF EXISTS "{self.ns}" CASCADE'))

    def close(self) -> None:
        self.engine.dispose()

    def describe(self) -> dict[str, Any]:
        u = urllib.parse.urlsplit(self.url)
        return {"engine": "postgresql", "host": u.hostname, "database": u.path.lstrip("/"), "schema": self.ns}


def _drop_ephemeral() -> None:
    for b in _DROP:
        try:
            b.wipe()
            b.close()
        except Exception:  # the server may be gone already at exit
            pass
