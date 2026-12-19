"""Where rows live. Three stores behind one small interface.

    Neo4jBackend   the service's database. Every row is a node labelled with its table; links between rows
                   (a fact and its subject, a quote and its source, a mention and its entity) are relationships,
                   kept in the same transaction as the rows, so the data can be walked as a graph.
    SqlBackend     an embedded SQLite file or memory database: tests, offline evaluations, a one-person demo.
    MemBackend     rows in a dict: the state of the data at one past point of the two time axes, built from
                   the version log when a request looks at the past.

All three take the same SQLAlchemy expressions (see expr.py) and return plain dicts with every column of the
table present, so the code above them does not know which one answered.

A unit of work is a transaction (`with backend.tx() as t:`). Its methods:

    select(table, where, order, limit, cols)  rows
    count(table, where)                       how many
    agg(table, [(fn, expr), ...], where)      min / max / count over the matching rows
    group(table, [expr, ...], where)          one dict per distinct key, with its count as "n"
    insert(table, rows)                       rows as stored (defaults and generated numbers filled in)
    update(table, where, values)              keys of the rows changed
    delete(table, where)                      keys of the rows removed
"""
from __future__ import annotations

import contextlib
import copy
import json
import threading
import time
import urllib.parse
from collections import defaultdict
from typing import Any, Iterator

import sqlalchemy as sa
from sqlalchemy.sql.schema import Column

from . import expr as X

Row = dict[str, Any]


def key_of(table: sa.Table) -> str:
    pk = list(table.primary_key.columns)
    return pk[0].name if len(pk) == 1 else ("id" if "id" in table.c else pk[0].name)


def autoinc(table: sa.Table) -> str | None:
    """The column a store numbers itself (the op log's sequence), if any."""
    pk = list(table.primary_key.columns)
    if len(pk) == 1 and isinstance(pk[0].type, sa.Integer) and pk[0].autoincrement in (True, "auto"):
        return pk[0].name
    return None


def defaults(table: sa.Table, row: Row) -> Row:
    """Every column present, with the column's scalar default where the row gives none."""
    out = {}
    for c in table.c:
        if c.name in row:
            out[c.name] = row[c.name]
        elif c.default is not None and getattr(c.default, "is_scalar", False):
            out[c.name] = c.default.arg
        else:
            out[c.name] = None
    return out


def _clauses(where: Any) -> list[Any]:
    return X._clauses(where)


class Tx:
    def select(self, table: sa.Table, where: Any = None, order: Any = None, limit: int | None = None,
               cols: list[str] | None = None) -> list[Row]:
        raise NotImplementedError

    def count(self, table: sa.Table, where: Any = None) -> int:
        raise NotImplementedError

    def agg(self, table: sa.Table, exprs: list[tuple[str, Any]], where: Any = None) -> tuple[Any, ...]:
        raise NotImplementedError

    def group(self, table: sa.Table, keys: list[Any], where: Any = None) -> list[Row]:
        raise NotImplementedError

    def insert(self, table: sa.Table, rows: list[Row]) -> list[Row]:
        raise NotImplementedError

    def update(self, table: sa.Table, where: Any, vals: Row) -> list[Any]:
        raise NotImplementedError

    def delete(self, table: sa.Table, where: Any) -> list[Any]:
        raise NotImplementedError

    def update_rows(self, table: sa.Table, where: Any, vals: Row) -> list[Row]:
        """`update`, returning the changed rows whole (as they are after the change)."""
        keys = self.update(table, where, vals)
        key, out = key_of(table), []
        for k in range(0, len(keys), 400):
            out += self.select(table, table.c[key].in_(keys[k:k + 400]))
        return out

    def get(self, table: sa.Table, key: Any) -> Row | None:
        r = self.select(table, table.c[key_of(table)] == key)
        return r[0] if r else None


class Backend:
    kind = "?"
    generation = 0  # committed write transactions of this process: a cheap "has anything changed?" for caches

    def tx(self) -> Any:
        """A read-write transaction (context manager yielding a Tx)."""
        raise NotImplementedError

    def read(self) -> Any:
        """A read-only unit of work."""
        return self.tx()

    def ensure(self, tables: list[sa.Table]) -> None:
        """Make the tables usable (create them, or their indexes)."""

    def close(self) -> None:
        pass

    def describe(self) -> dict[str, Any]:
        return {"engine": self.kind}


# ---- SQLite ------------------------------------------------------------------------------------------

class _SqlTx(Tx):
    def __init__(self, c: sa.Connection):
        self.c = c

    def select(self, table, where=None, order=None, limit=None, cols=None):
        q = sa.select(*[table.c[k] for k in cols]) if cols else sa.select(table)
        for w in _clauses(where):
            q = q.where(w)
        if order is not None:
            q = q.order_by(*_clauses(order))
        if limit:
            q = q.limit(limit)
        return [dict(r._mapping) for r in self.c.execute(q)]

    def count(self, table, where=None):
        q = sa.select(sa.func.count()).select_from(table)
        for w in _clauses(where):
            q = q.where(w)
        return int(self.c.execute(q).scalar() or 0)

    def agg(self, table, exprs, where=None):
        q = sa.select(*[getattr(sa.func, fn)(*([] if e is None else [e])) for fn, e in exprs]).select_from(table)
        for w in _clauses(where):
            q = q.where(w)
        return tuple(self.c.execute(q).one())

    def group(self, table, keys, where=None):
        labelled = [k.label(f"k{i}") for i, k in enumerate(keys)]
        q = sa.select(*labelled, sa.func.count().label("n")).select_from(table)
        for w in _clauses(where):
            q = q.where(w)
        q = q.group_by(*labelled).order_by(*labelled)
        return [dict(r._mapping) for r in self.c.execute(q)]

    def insert(self, table, rows):
        if not rows:
            return []
        keys = set().union(*rows)
        self.c.execute(table.insert(), [{k: r.get(k) for k in keys} for r in rows])
        return [defaults(table, r) for r in rows]

    def update(self, table, where, vals):
        key = key_of(table)
        ids = [r[0] for r in self.c.execute(sa.select(table.c[key]).where(*_clauses(where)))]
        for k in range(0, len(ids), 400):
            self.c.execute(table.update().where(table.c[key].in_(ids[k:k + 400])).values(**vals))
        return ids

    def delete(self, table, where):
        key = key_of(table)
        ids = [r[0] for r in self.c.execute(sa.select(table.c[key]).where(*_clauses(where)))]
        for k in range(0, len(ids), 400):
            self.c.execute(table.delete().where(table.c[key].in_(ids[k:k + 400])))
        return ids


class SqlBackend(Backend):
    kind = "sqlite"

    def __init__(self, url: str):
        kw: dict[str, Any] = {"connect_args": {"check_same_thread": False}}
        if url in ("sqlite://", "sqlite:///:memory:"):
            kw["poolclass"] = sa.pool.StaticPool
        if not url.startswith("sqlite"):
            raise ValueError("the embedded store is SQLite (sqlite:///path.db or sqlite://); the service store is Neo4j (neo4j://...)")
        self.engine = sa.create_engine(url, **kw)
        self.url = url

    @contextlib.contextmanager
    def tx(self) -> Iterator[Tx]:
        with self.engine.begin() as c:
            yield _SqlTx(c)
        self.generation += 1

    @contextlib.contextmanager
    def read(self) -> Iterator[Tx]:
        with self.engine.connect() as c:
            yield _SqlTx(c)

    def ensure(self, tables):
        md = tables[0].metadata if tables else None
        if md is not None:
            md.create_all(self.engine, tables=tables)
        with self.engine.begin() as cx:  # databases created before a column existed
            insp = sa.inspect(cx)
            for t in tables:
                have = {c["name"] for c in insp.get_columns(t.name)}
                for c in t.c:
                    if c.name not in have:
                        cx.execute(sa.text(f'ALTER TABLE "{t.name}" ADD COLUMN "{c.name}" {c.type.compile(self.engine.dialect)}'))

    def close(self):
        self.engine.dispose()

    def describe(self):
        return {"engine": "sqlite", "url": self.url.split("?")[0]}


# ---- in memory ---------------------------------------------------------------------------------------

class _MemTx(Tx):
    def __init__(self, b: "MemBackend"):
        self.b = b

    def _rows(self, table: sa.Table, where: Any) -> list[Row]:
        f = X.predicate(where)
        return [r for r in self.b.data[table.name].values() if f(r)]

    def select(self, table, where=None, order=None, limit=None, cols=None):
        rows = X.sort_rows(self._rows(table, where), order) if order is not None else self._rows(table, where)
        if limit:
            rows = rows[:limit]
        return [({k: r.get(k) for k in cols} if cols else copy.deepcopy(r)) for r in rows]

    def count(self, table, where=None):
        return len(self._rows(table, where))

    def agg(self, table, exprs, where=None):
        rows = self._rows(table, where)
        out = []
        for fn, e in exprs:
            if fn == "count":
                out.append(len(rows))
                continue
            f = X.evaluator(e)
            vals = [v for v in (f(r) for r in rows) if v is not None]
            out.append((min if fn == "min" else max)(vals) if vals else None)
        return tuple(out)

    def group(self, table, keys, where=None):
        fs = [X.evaluator(k) for k in keys]
        n: dict[tuple[Any, ...], int] = defaultdict(int)
        for r in self._rows(table, where):
            n[tuple(f(r) for f in fs)] += 1
        out = [{**{f"k{i}": v for i, v in enumerate(k)}, "n": c} for k, c in n.items()]
        return X.sort_rows(out, [sa.column(f"k{i}") for i in range(len(keys))])

    def insert(self, table, rows):
        key, inc = key_of(table), autoinc(table)
        out = []
        for r in rows:
            r = defaults(table, r)
            if inc and r.get(inc) is None:
                self.b.seq[table.name] += 1
                r[inc] = self.b.seq[table.name]
            elif inc:
                self.b.seq[table.name] = max(self.b.seq[table.name], int(r[inc]))
            self.b.data[table.name][r[key]] = copy.deepcopy(r)
            out.append(r)
        return out

    def update(self, table, where, vals):
        rows = self._rows(table, where)
        for r in rows:
            r.update(copy.deepcopy(vals))
        return [r[key_of(table)] for r in rows]

    def delete(self, table, where):
        key = key_of(table)
        gone = [r[key] for r in self._rows(table, where)]
        for k in gone:
            self.b.data[table.name].pop(k, None)
        return gone


class MemBackend(Backend):
    kind = "memory"

    def __init__(self) -> None:
        self.data: dict[str, dict[Any, Row]] = defaultdict(dict)
        self.seq: dict[str, int] = defaultdict(int)
        self.lock = threading.RLock()

    @contextlib.contextmanager
    def tx(self) -> Iterator[Tx]:
        with self.lock:
            yield _MemTx(self)
            self.generation += 1


# ---- Neo4j -------------------------------------------------------------------------------------------

#: links between rows, kept as relationships: (table, column) -> (relationship type, target table).
#: A relationship goes from the row that holds the reference to the row it names.
LINKS: dict[tuple[str, str], tuple[str, str]] = {
    ("assertions", "subject_id"): ("SUBJECT", "entities"),
    ("assertions", "object_id"): ("OBJECT", "entities"),
    ("assertions", "merged_into"): ("MERGED_INTO", "assertions"),
    ("entities", "merged_into"): ("MERGED_INTO", "entities"),
    ("evidence", "target_id"): ("SUPPORTS", "assertions"),
    ("evidence", "doc_id"): ("QUOTES", "documents"),
    ("mentions", "entity_id"): ("MENTIONS", "entities"),
    ("mentions", "doc_id"): ("IN", "documents"),
    ("chunks", "doc_id"): ("PART_OF", "documents"),
    ("segments", "doc_id"): ("PART_OF", "documents"),
}
_IDX_DONE: set[tuple[str, str, str]] = set()
_ORD = [0]
_ORD_LOCK = threading.Lock()


def _next_ord() -> int:
    """Insertion order of a node (`_ord`): nanoseconds since the epoch, strictly increasing within the process."""
    with _ORD_LOCK:
        _ORD[0] = max(_ORD[0] + 1, time.time_ns())
        return _ORD[0]
_IDX_LOCK = threading.Lock()


def parse_neo4j_url(url: str) -> dict[str, Any]:
    """neo4j://user:password@host:7687/database?ns=name. The scheme may be neo4j, neo4j+s, bolt or bolt+s.
    `ns` keeps several independent stores in one database (tests); every node carries it."""
    u = urllib.parse.urlsplit(url)
    q = dict(urllib.parse.parse_qsl(u.query))
    netloc = u.hostname or "localhost"
    if u.port:
        netloc += f":{u.port}"
    return {"uri": f"{u.scheme}://{netloc}", "user": urllib.parse.unquote(u.username or "neo4j"),
            "password": urllib.parse.unquote(u.password or ""), "database": (u.path or "/").strip("/") or "neo4j", "ns": q.get("ns", "")}


class _NeoTx(Tx):
    def __init__(self, b: "Neo4jBackend", run: Any, write: bool):
        self.b, self.run, self.write = b, run, write

    # -- encoding ----------------------------------------------------------------------------------
    def _enc(self, c: Column, v: Any) -> Any:
        return self.b.encode(c, v)

    def _row(self, table: sa.Table, props: dict[str, Any], cols: list[str] | None = None) -> Row:
        names = cols or [c.name for c in table.c]
        return {k: self.b.decode(table.c[k], props.get(k)) for k in names}

    def _match(self, table: sa.Table, where: Any) -> tuple[str, dict[str, Any]]:
        c = X.Cypher("n", self._enc)
        w = c.where(where)
        return f"MATCH (n:`{table.name}`) WHERE n._ns = $ns AND {w}", {**c.params, "ns": self.b.ns}

    # -- reads ---------------------------------------------------------------------------------------
    def select(self, table, where=None, order=None, limit=None, cols=None):
        m, p = self._match(table, where)
        ret = "n {" + ", ".join(f".`{k}`" for k in cols) + "}" if cols else "properties(n)"
        q = f"{m} RETURN {ret} AS r"
        if order is not None and (not isinstance(order, (list, tuple)) or order):
            c = X.Cypher("n", self._enc, prefix="o")
            q += " ORDER BY " + c.order(order)
            p.update(c.params)
        else:  # no order asked for: in the order of insertion, as an embedded store returns rows, so callers that take "the first" agree
            q += f" ORDER BY n._ord, n.`{key_of(table)}`"
        if limit:
            q += f" LIMIT {int(limit)}"
        return [self._row(table, rec["r"], cols) for rec in self.run(q, p)]

    def count(self, table, where=None):
        m, p = self._match(table, where)
        return int(self.run(f"{m} RETURN count(n) AS c", p)[0]["c"])

    def agg(self, table, exprs, where=None):
        m, p = self._match(table, where)
        c = X.Cypher("n", self._enc, prefix="a")
        parts = [f"count(n) AS a{i}" if fn == "count" else f"{fn}({c.expr(e)}) AS a{i}" for i, (fn, e) in enumerate(exprs)]
        rec = self.run(f"{m} RETURN {', '.join(parts)}", {**p, **c.params})[0]
        return tuple(rec[f"a{i}"] for i in range(len(exprs)))

    def group(self, table, keys, where=None):
        m, p = self._match(table, where)
        c = X.Cypher("n", self._enc, prefix="g")
        ks = [f"{c.expr(k)} AS k{i}" for i, k in enumerate(keys)]
        q = f"{m} RETURN {', '.join(ks)}, count(n) AS n ORDER BY {', '.join(f'k{i}' for i in range(len(keys)))}"
        return [dict(r) for r in self.run(q, {**p, **c.params})]

    # -- writes --------------------------------------------------------------------------------------
    def insert(self, table, rows):
        if not rows:
            return []
        key, inc = key_of(table), autoinc(table)
        rows = [defaults(table, r) for r in rows]
        if inc:
            need = [r for r in rows if r.get(inc) is None]
            if need:
                top = self.run("MERGE (c:_counter {_ns: $ns, name: $name}) ON CREATE SET c.v = 0 "
                               "SET c.v = c.v + $n RETURN c.v AS v", {"ns": self.b.ns, "name": f"{table.name}.{inc}", "n": len(need)})[0]["v"]
                for i, r in enumerate(need):
                    r[inc] = top - len(need) + 1 + i
            have = [int(r[inc]) for r in rows if r not in need]
            if have:
                self.run("MERGE (c:_counter {_ns: $ns, name: $name}) ON CREATE SET c.v = 0 SET c.v = CASE WHEN c.v < $m THEN $m ELSE c.v END",
                         {"ns": self.b.ns, "name": f"{table.name}.{inc}", "m": max(have)})
        enc = [{k: self._enc(table.c[k], v) for k, v in r.items() if v is not None} | {"_ns": self.b.ns, "_ord": _next_ord()} for r in rows]
        for i in range(0, len(enc), 2000):
            self.run(f"UNWIND $rows AS r CREATE (n:`{table.name}`) SET n = r", {"rows": enc[i:i + 2000]})
        self._link(table, [r[key] for r in rows], set(table.c.keys()))
        return rows

    def update(self, table, where, vals):
        return [r[key_of(table)] for r in self.update_rows(table, where, vals, whole=False)]

    def update_rows(self, table, where, vals, whole=True):
        m, p = self._match(table, where)
        key = key_of(table)
        enc = {k: self._enc(table.c[k], v) for k, v in vals.items()}
        ret = "properties(n)" if whole else f"n {{.`{key}`}}"
        rows = [self._row(table, r["r"], None if whole else [key]) for r in self.run(f"{m} SET n += $vals RETURN {ret} AS r", {**p, "vals": enc})]
        if rows:
            self._link(table, [r[key] for r in rows], set(vals), back=False)
        return rows

    def delete(self, table, where):
        m, p = self._match(table, where)
        key = key_of(table)
        return [r["k"] for r in self.run(f"{m} WITH n, n.`{key}` AS k DETACH DELETE n RETURN k", p)]

    def _link(self, table: sa.Table, keys: list[Any], changed: set[str], back: bool = True) -> None:
        """Keep the relationships of the given rows in step with their reference columns, in one statement. On insert,
        rows that already named the new ones (by id) are linked to them too."""
        key = key_of(table)
        out = [(col, rel, dst) for (src, col), (rel, dst) in LINKS.items() if src == table.name and col in changed]
        inc = [(src, col, rel) for (src, col), (rel, dst) in LINKS.items() if back and dst == table.name]
        if not out and not inc:
            return
        parts = [f"MATCH (n:`{table.name}`) WHERE n._ns = $ns AND n.`{key}` IN $keys"]
        if out:
            types = "|".join(f"`{rel}`" for _, rel, _ in out)
            parts.append(f"CALL (n) {{ OPTIONAL MATCH (n)-[r:{types}]->() DELETE r }}")
            for col, rel, dst in out:
                parts.append(f"CALL (n) {{ MATCH (m:`{dst}`) WHERE m._ns = $ns AND m.id = n.`{col}` MERGE (n)-[:`{rel}`]->(m) }}")
        for src, col, rel in inc:
            parts.append(f"CALL (n) {{ MATCH (x:`{src}`) WHERE x._ns = $ns AND x.`{col}` = n.id MERGE (x)-[:`{rel}`]->(n) }}")
        self.run(" ".join(parts), {"ns": self.b.ns, "keys": keys})


class Neo4jBackend(Backend):
    kind = "neo4j"

    def __init__(self, url: str):
        from neo4j import GraphDatabase  # optional dependency: pip install "ontosvc[neo4j]"

        cfg = parse_neo4j_url(url)
        self.cfg, self.ns, self.database = cfg, cfg["ns"], cfg["database"]
        self.driver = GraphDatabase.driver(cfg["uri"], auth=(cfg["user"], cfg["password"]), notifications_min_severity="OFF")
        self.url = url
        # One writer at a time per process: the API, a background extraction and the search indexer then never
        # deadlock on each other's rows. Reads are not held up.
        self.write_lock = threading.RLock()
        self._local = threading.local()
        self.generation = 0  # committed write transactions of this process: a cheap "has anything changed?"

    # -- values --------------------------------------------------------------------------------------
    @staticmethod
    def encode(c: Column, v: Any) -> Any:
        if v is None:
            return None
        if isinstance(c.type, sa.JSON):
            return json.dumps(v, default=str, sort_keys=False)
        if isinstance(v, (dict, list, tuple, set)):
            return json.dumps(list(v) if isinstance(v, (set, tuple)) else v, default=str)
        return v

    @staticmethod
    def decode(c: Column, v: Any) -> Any:
        if v is None:
            return None
        if isinstance(c.type, sa.JSON) and isinstance(v, str):
            try:
                return json.loads(v)
            except ValueError:
                return v
        if isinstance(c.type, sa.Float) and isinstance(v, int) and not isinstance(v, bool):
            return float(v)
        return v

    # -- units of work ---------------------------------------------------------------------------------
    @contextlib.contextmanager
    def tx(self) -> Iterator[Tx]:
        cur = getattr(self._local, "tx", None)
        if cur is not None and cur.write:  # a unit of work inside another one joins it
            yield cur
            return
        with self.write_lock, self.driver.session(database=self.database) as s:
            t = s.begin_transaction()
            run = lambda q, p=None: list(t.run(q, p or {}))  # noqa: E731
            tx = _NeoTx(self, run, True)
            self._local.tx = tx
            try:
                yield tx
                t.commit()
                self.generation += 1
            except BaseException:
                t.rollback()
                raise
            finally:
                self._local.tx = None
                t.close()

    @contextlib.contextmanager
    def read(self) -> Iterator[Tx]:
        cur = getattr(self._local, "tx", None)
        if cur is not None:
            yield cur  # read your own uncommitted writes
            return
        run = lambda q, p=None: self.driver.execute_query(q, p or {}, database_=self.database, routing_="r").records  # noqa: E731
        yield _NeoTx(self, run, False)

    def cypher(self, q: str, params: dict[str, Any] | None = None, write: bool = False) -> list[dict[str, Any]]:
        """Run a Cypher statement (search, graph walks). `$ns` is the store's namespace."""
        p = {"ns": self.ns, **(params or {})}
        cur = getattr(self._local, "tx", None)
        if cur is not None:
            return [dict(r) for r in cur.run(q, p)]
        if write:
            with self.write_lock:
                return [dict(r) for r in self.driver.execute_query(q, p, database_=self.database).records]
        return [dict(r) for r in self.driver.execute_query(q, p, database_=self.database, routing_="r").records]

    def ensure(self, tables):
        """Indexes: (namespace, key) for each table and (namespace, column) for each indexed column."""
        stmts = []
        for t in tables:
            cols = [key_of(t), *[c.name for c in t.c if c.index and c.name != key_of(t)]]
            cols += [c.name for (src, c_) in LINKS if src == t.name for c in [t.c[c_]] if c.name not in cols]
            if t.name == "versions":
                cols += ["tx_to"]
            for col in dict.fromkeys(cols):
                stmts.append((t.name, col, f"CREATE INDEX `ix_{t.name}_{col}` IF NOT EXISTS FOR (n:`{t.name}`) ON (n._ns, n.`{col}`)"))
            if t.name == "versions":
                stmts.append((t.name, "kind_id", "CREATE INDEX ix_versions_kind_id IF NOT EXISTS FOR (n:versions) ON (n._ns, n.kind, n.id)"))
        stmts.append(("_counter", "name", "CREATE INDEX ix_counter IF NOT EXISTS FOR (n:_counter) ON (n._ns, n.name)"))
        with _IDX_LOCK:
            todo = [(t, c, s) for t, c, s in stmts if (self.cfg["uri"] + self.database, t, c) not in _IDX_DONE]
            if not todo:
                return
            with self.driver.session(database=self.database) as s:
                for _, _, q in todo:
                    s.run(q).consume()
            for t, c, _ in todo:
                _IDX_DONE.add((self.cfg["uri"] + self.database, t, c))

    def wipe(self) -> int:
        """Remove every node of this namespace (tests)."""
        n = 0
        while True:
            r = self.cypher("MATCH (n) WHERE n._ns = $ns WITH n LIMIT 20000 DETACH DELETE n RETURN count(*) AS c", write=True)
            n += r[0]["c"]
            if not r[0]["c"]:
                return n

    def close(self):
        self.driver.close()

    def describe(self):
        info = self.driver.execute_query("CALL dbms.components() YIELD name, versions, edition RETURN name, versions, edition",
                                         database_=self.database, routing_="r").records
        k = next((r for r in info if r["name"] == "Neo4j Kernel"), None)
        return {"engine": "neo4j", "uri": self.cfg["uri"], "database": self.database, "namespace": self.ns,
                "version": k["versions"][0] if k else None, "edition": k["edition"] if k else None}


_EPHEMERAL: list[Neo4jBackend] = []


def _wipe_ephemeral() -> None:
    for b in _EPHEMERAL:
        try:
            b.wipe()
            b.close()
        except Exception:  # the server may be gone already at exit
            pass


def open_backend(url: str) -> Backend:
    """The backend for a store URL. With ONTOSVC_MEMORY_STORE_URL set (a neo4j:// URL), a store that would live in
    memory (`sqlite://`) is opened in Neo4j instead, in a namespace of its own that is removed when the process ends:
    the whole test suite and the offline evaluations then run on Neo4j unchanged."""
    import os
    import uuid

    scheme = url.split(":", 1)[0]
    if scheme in ("neo4j", "neo4j+s", "neo4j+ssc", "bolt", "bolt+s", "bolt+ssc"):
        return Neo4jBackend(url)
    mem = os.environ.get("ONTOSVC_MEMORY_STORE_URL")
    if mem and url in ("", "sqlite://", "sqlite:///:memory:"):
        if not _EPHEMERAL:
            import atexit

            atexit.register(_wipe_ephemeral)
        b = Neo4jBackend(mem + ("&" if "?" in mem else "?") + f"ns=t{uuid.uuid4().hex[:10]}")
        _EPHEMERAL.append(b)
        return b
    return SqlBackend(url or "sqlite://")
