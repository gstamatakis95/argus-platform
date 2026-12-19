"""Search documents inside Neo4j, ranked by its full-text and vector indexes.

Each projected document (project.py) is one node, labelled `_search_<kind>`, in the same database and namespace
as the rows it describes:

    _ns, id     namespace and document id (the id of the entity, fact, passage, source or schema element)
    head        names, labels, titles: the words a person types to find it (boosted)
    body        the rest of its text: quotes, summaries, passages, definitions
    vector      its embedding (search/embed.py)
    f_<field>   every scalar or list field of the document, for filters (status, review, class path, ends, ...)
    doc         the whole document as JSON, which is what a search result is made from

Per kind there is one full-text index on (head, body) and one vector index on `vector`, queried with the Cypher
SEARCH clause (Neo4j 2026.09 and later). Filters are applied in the same statement.

Freshness: a write appends versions to the log in the same transaction as the rows. `refresh()` reads the
versions that opened or closed since its cursor, asks the dependency map which documents they touch, and
rebuilds those. The cursor and the dimensions of the vectors live in a `_search_state` node. Every search
refreshes first (at most a few times a second), so a person always finds what they have just written.
"""
from __future__ import annotations

import json
import re
import threading
import time
from collections import defaultdict
from typing import Any

from .. import store as S
from .project import KINDS

REV = 1  # raise when the shape of a search node changes: the index is then rebuilt
HEAD = {"entities": ["name", "aliases"], "facts": ["subject_name", "object_name", "property_label"], "chunks": ["title"],
        "schema": ["label", "aliases"], "documents": ["title"]}
BODY = {"entities": ["summary"], "facts": ["text", "value_norm", "quotes"], "chunks": ["text"], "schema": ["definition", "hint"],
        "documents": ["body"]}
BASE = {"entities": "n.f_status = 'active'", "facts": "n.f_live = true", "schema": "n.f_active = true",
        "chunks": "coalesce(n.f_status, '') <> 'superseded'", "documents": "coalesce(n.f_status, '') <> 'superseded'"}
HAS_VECTOR = ("entities", "facts", "chunks", "schema")
_WORD = re.compile(r"[a-z0-9]+")
OVERLAP_S = 5.0  # versions are re-read this far behind the cursor: a transaction that took its time is never missed


def label(kind: str) -> str:
    return f"_search_{kind}"


def _text(d: dict[str, Any], fields: list[str]) -> str:
    out = []
    for f in fields:
        v = d.get(f)
        if isinstance(v, list):
            out += [str(x) for x in v if x]
        elif v:
            out.append(str(v))
    return " ".join(out)


def lucene(q: str) -> str:
    """The typed words as a Lucene query: each word exactly, as a prefix (typing in progress) and, from four letters
    on, with one edit of slack; names count three times as much as running text, the whole phrase twice more."""
    words = _WORD.findall(q.lower())[:24]
    if not words:
        return ""
    parts = []
    for w in words:
        parts += [f"{w}^2", f"{w}*"] + ([f"{w}~1"] if len(w) > 3 else [])
    terms = " ".join(parts)
    phrase = " ".join(words)
    return f'head:({terms})^3 OR body:({terms}) OR head:"{phrase}"^4 OR body:"{phrase}"^2'


def node(kind: str, d: dict[str, Any], ns: str) -> dict[str, Any]:
    """A projected document as the properties of its search node."""
    p: dict[str, Any] = {"_ns": ns, "id": d["id"], "head": _text(d, HEAD[kind]), "body": _text(d, BODY[kind])}
    for k, v in d.items():
        if k in ("view", "vector", "body", "id"):
            continue
        if isinstance(v, (str, int, float, bool)):
            p[f"f_{k}"] = v
        elif isinstance(v, list) and v and all(isinstance(x, str) for x in v):
            p[f"f_{k}"] = v
    doc = {k: v for k, v in d.items() if k != "vector"}
    if kind == "documents" and isinstance(doc.get("body"), str):
        doc["body"] = doc["body"][:600]  # a result shows the opening; the source itself is a row of its own
    p["doc"] = json.dumps(doc, default=str)
    if d.get("vector") is not None:
        p["vector"] = [float(x) for x in d["vector"]]
    return p


class GraphIndex:
    def __init__(self, search: Any):
        self.search, self.st, self.p = search, search.st, search.projector
        self.dims = search.embedder.dims
        self.lock = threading.Lock()
        self.checked = 0.0
        self._gen = -1  # the store's write generation at the last refresh
        self._seen: dict[str, Any] = {}  # vid -> tx_to of versions inside the overlap window, already applied
        self.last: dict[str, Any] = {}

    # ---- Cypher ------------------------------------------------------------------------------------------
    def q(self, cypher: str, params: dict[str, Any] | None = None, write: bool = False) -> list[dict[str, Any]]:
        return self.st.cypher(cypher, params, write)

    def _indexes(self) -> None:
        ns_dims = self.dims
        for kind in KINDS:
            lb = label(kind)
            self.q(f"CREATE INDEX `ix{lb}_id` IF NOT EXISTS FOR (n:`{lb}`) ON (n._ns, n.id)", write=True)
            self.q(f"CREATE FULLTEXT INDEX `ft{lb}` IF NOT EXISTS FOR (n:`{lb}`) ON EACH [n.head, n.body] "
                   "OPTIONS {indexConfig: {`fulltext.analyzer`: 'standard-folding', `fulltext.eventually_consistent`: false}}", write=True)
            if kind in HAS_VECTOR:
                have = self.q("SHOW VECTOR INDEXES YIELD name, options WHERE name = $n RETURN options", {"n": f"vec{lb}"})
                dims = ((have[0]["options"] or {}).get("indexConfig") or {}).get("vector.dimensions") if have else None
                if dims is not None and int(dims) != ns_dims:
                    self.q(f"DROP INDEX `vec{lb}`", write=True)
                self.q(f"CREATE VECTOR INDEX `vec{lb}` IF NOT EXISTS FOR (n:`{lb}`) ON n.vector WITH [n._ns] "
                       f"OPTIONS {{indexConfig: {{`vector.dimensions`: {ns_dims}, `vector.similarity_function`: 'cosine'}}}}", write=True)
        self.q("CREATE INDEX ix_search_state IF NOT EXISTS FOR (n:_search_state) ON (n._ns)", write=True)
        self.q("CALL db.awaitIndexes(120)")

    def state(self) -> dict[str, Any] | None:
        r = self.q("MATCH (s:_search_state) WHERE s._ns = $ns RETURN properties(s) AS s")
        return r[0]["s"] if r else None

    def _set_state(self, **vals: Any) -> None:
        self.q("MERGE (s:_search_state {_ns: $ns}) SET s += $v", {"v": vals}, write=True)

    # ---- writing documents -----------------------------------------------------------------------------------
    def _write(self, kind: str, ids: list[str] | None) -> dict[str, int]:
        """Rebuild the named documents (all of them for None) and remove the ones whose row is gone."""
        ns, lb = self.st.db.ns, label(kind)
        n_up = n_del = 0
        pages = self.p.pages(kind) if ids is None else ([ids] if kind == "schema" else [ids[i:i + 400] for i in range(0, len(ids), 400)])
        for page in pages:
            docs = self.p.schema(None if ids is None else page) if kind == "schema" else getattr(self.p, kind)(page)
            nodes = [node(kind, d, ns) for d in docs]
            keep = {d["id"] for d in docs}
            gone = [i for i in page if i not in keep] if ids is not None else []
            if gone:
                self.q(f"MATCH (n:`{lb}`) WHERE n._ns = $ns AND n.id IN $ids DETACH DELETE n", {"ids": gone}, write=True)
                n_del += len(gone)
            for i in range(0, len(nodes), 500):
                self.q(f"UNWIND $rows AS r MERGE (n:`{lb}` {{_ns: r._ns, id: r.id}}) SET n = r", {"rows": nodes[i:i + 500]}, write=True)
            n_up += len(nodes)
        return {"written": n_up, "removed": n_del}

    def rebuild(self, kinds: list[str] | None = None, log: Any = None) -> dict[str, int]:
        """Build the named kinds (default: all) from the rows. The cursor is taken first, so nothing written during
        the build is missed by the next refresh."""
        with self.lock:
            return self._rebuild(kinds, log)

    def _rebuild(self, kinds: list[str] | None = None, log: Any = None) -> dict[str, int]:
        if True:
            self._indexes()
            cur = self._cursor()
            out = {}
            for kind in kinds or list(KINDS):
                self._drop(kind)
                out[kind] = self._write(kind, None)["written"]
                if log:
                    log(f"{kind}: {out[kind]} documents")
            self._set_state(tx=cur["tx"], seq=cur["seq"], dims=self.dims, rev=REV, embedder=self.search.embedder.name, built_at=S.now())
            self._seen.clear()
            self.checked = time.time()
            return out

    def _drop(self, kind: str) -> None:
        while self.q(f"MATCH (n:`{label(kind)}`) WHERE n._ns = $ns WITH n LIMIT 10000 DETACH DELETE n RETURN count(*) AS c",
                     write=True)[0]["c"]:
            pass

    def _cursor(self) -> dict[str, Any]:
        V, O = S.versions, S.oplog
        a, b = self.st.raw_agg(V, ("max", V.c.tx_from), ("max", V.c.tx_to))
        return {"tx": max(a or "", b or ""), "seq": int(self.st.raw_agg(O, ("max", O.c.seq))[0] or 0)}

    # ---- following the log -------------------------------------------------------------------------------------
    def _quiet(self) -> bool:
        """Nothing written by this process since the last refresh, and another process had its chance recently."""
        return getattr(self.st.db, "generation", 0) == self._gen and time.time() - self.checked < 2.0

    def refresh(self, force: bool = False) -> dict[str, Any]:
        """Apply what the version log says changed since the last refresh. Cheap when nothing did: a write in this
        process is noticed at once (read your own writes), one in another process within two seconds."""
        if not force and self._quiet():
            return {}
        with self.lock:
            if not force and self._quiet():
                return {}
            self._gen = getattr(self.st.db, "generation", 0)
            self.checked = time.time()
            st = self.state()
            if st is None or st.get("dims") != self.dims or st.get("rev") != REV or st.get("embedder") != self.search.embedder.name:
                return {"rebuilt": self._rebuild()}
            t0 = time.time()
            V, O = S.versions, S.oplog
            since = st.get("tx") or ""
            back = _minus(since, OVERLAP_S)
            rows = self.st.raw_rows(V, (V.c.tx_from > back) | (V.c.tx_to > back), cols=["vid", "kind", "id", "data", "tx_from", "tx_to"])
            fresh = [r for r in rows if self._seen.get(r["vid"], "-") != r["tx_to"]]
            ops = self.st.raw_rows(O, O.c.seq > int(st.get("seq") or 0), order=O.c.seq)
            if not fresh and not ops:
                return {}
            affected: dict[str, set[str]] = defaultdict(set)
            for r in fresh:
                data = r["data"] if isinstance(r["data"], dict) else {}
                row = {**data, ("target_id" if r["kind"] == "review_tags" else "id"): r["id"]}
                for kind, ids in self.p.affected(r["kind"], row).items():
                    affected[kind] |= ids
            for r in ops:
                for kind, ids in self.p.affected("oplog", r).items():
                    affected[kind] |= ids
            # a fact that moved to other entities leaves its old ends with other counts; its old documents named them
            facts = sorted(affected.get("facts") or ())
            for i in range(0, len(facts), 1000):
                for r in self.q("MATCH (n:_search_facts) WHERE n._ns = $ns AND n.id IN $ids RETURN n.f_ends AS e, n.f_doc_ids AS d",
                                {"ids": facts[i:i + 1000]}):
                    affected["entities"] |= set(r["e"] or [])
                    affected["documents"] |= set(r["d"] or [])
            stats = {}
            for kind in KINDS:
                ids = affected.get(kind)
                if not ids:
                    continue
                if kind == "schema" and "*" in ids:
                    self._drop("schema")
                    stats[kind] = self._write(kind, None)
                else:
                    stats[kind] = self._write(kind, sorted(i for i in ids if i != "*"))
            newest = max([since, *(r["tx_from"] or "" for r in rows), *(r["tx_to"] or "" for r in rows)])
            edge = _minus(newest, OVERLAP_S)
            self._seen = {r["vid"]: r["tx_to"] for r in rows if (r["tx_from"] or "") > edge or (r["tx_to"] or "") > edge}
            self._set_state(tx=newest, seq=max([int(st.get("seq") or 0), *(int(r["seq"]) for r in ops)]))
            self.last = {"versions": len(fresh), "ops": len(ops), "written": stats, "took_ms": round((time.time() - t0) * 1000, 1), "at": S.now()}
            return self.last

    # ---- ranking -------------------------------------------------------------------------------------------------
    def _filters(self, kind: str, filters: dict[str, Any], when: Any) -> tuple[str, dict[str, Any]]:
        parts, params = [BASE[kind]], {}
        for i, (k, v) in enumerate(filters.items()):
            if not re.fullmatch(r"[a-z_]+", k):
                raise ValueError(f"unknown filter {k!r}")
            params[f"f{i}"] = v if isinstance(v, list) else [v]
            parts.append(f"any(x IN (CASE WHEN valueType(n.f_{k}) STARTS WITH 'LIST' THEN n.f_{k} ELSE [n.f_{k}] END) WHERE x IN $f{i})")
        for axis in ("valid",):
            at, frm, to = getattr(when, f"{axis}_at"), getattr(when, f"{axis}_from"), getattr(when, f"{axis}_to")
            a, b = f"coalesce(n.f_{axis}_from, '')", f"coalesce(n.f_{axis}_to, '9999')"
            if at:
                params[f"{axis}_at"] = at
                parts.append(f"{a} <= ${axis}_at AND ${axis}_at < {b}")
            if frm or to:
                params[f"{axis}_lo"], params[f"{axis}_hi"] = frm or "", to or "9999"
                parts.append(f"{a} < ${axis}_hi AND ${axis}_lo < {b}")
        return " AND ".join(f"({p})" for p in parts), params

    def rank(self, kind: str, q: str, qvec: list[float] | None, size: int, filters: dict[str, Any], when: Any,
             mode: str) -> tuple[dict[str, list[str]], dict[str, dict[str, Any]], dict[str, float]]:
        self.refresh()
        lb = label(kind)
        where, params = self._filters(kind, filters, when)
        out: dict[str, list[str]] = {}
        docs: dict[str, dict[str, Any]] = {}
        took: dict[str, float] = {}
        jobs = []
        if mode != "vector" and (lq := lucene(q)):
            jobs.append(("lexical", f"CYPHER 25 MATCH (n:`{lb}`) SEARCH n IN (FULLTEXT INDEX `ft{lb}` FOR $q LIMIT $k) SCORE AS score "
                                    f"WHERE n._ns = $ns AND {where} RETURN n.id AS id, n.doc AS doc, score ORDER BY score DESC, id LIMIT $size",
                         {"q": lq, "k": size * 8}))
        if mode != "lexical" and qvec is not None and kind in HAS_VECTOR:
            jobs.append(("vector", f"CYPHER 25 MATCH (n:`{lb}`) SEARCH n IN (VECTOR INDEX `vec{lb}` FOR $v WHERE n._ns = $ns LIMIT $k) SCORE AS score "
                                   f"WHERE score > 0.575 AND {where} RETURN n.id AS id, n.doc AS doc, score ORDER BY score DESC, id LIMIT $size",
                         {"v": [float(x) for x in qvec], "k": size * 8}))
        for name, cy, p in jobs:
            t0 = time.time()
            rows = self.q(cy, {**params, **p, "size": size})
            took[name] = round((time.time() - t0) * 1000, 1)
            out[name] = [r["id"] for r in rows]
            for r in rows:
                docs.setdefault(r["id"], json.loads(r["doc"]))
        return out, docs, took

    def status(self) -> dict[str, Any]:
        self.refresh()
        counts = {k: self.q(f"MATCH (n:`{label(k)}`) WHERE n._ns = $ns RETURN count(n) AS c")[0]["c"] for k in KINDS}
        return {"documents": counts, "state": self.state(), "last_refresh": self.last}


def _minus(ts: str, seconds: float) -> str:
    """An ISO time `seconds` earlier (the log's times are UTC with microseconds; text order is time order)."""
    import datetime as dt

    if not ts:
        return ""
    try:
        t = dt.datetime.fromisoformat(ts.replace("Z", "+00:00"))
    except ValueError:
        return ""
    if t.tzinfo is None:
        t = t.replace(tzinfo=dt.timezone.utc)
    return (t - dt.timedelta(seconds=seconds)).astimezone(dt.timezone.utc).strftime("%Y-%m-%dT%H:%M:%S.%f+00:00")
