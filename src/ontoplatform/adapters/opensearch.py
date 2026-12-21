"""The production search engine: OpenSearch behind core's search port (`ontosvc.interfaces.LogIndex`).

One index per kind of projected document (entities, facts, chunks, schema, documents), named
`<prefix>-<namespace>-<kind>`, plus one small `<prefix>-<namespace>-state` index that holds the cursor in the
version log. Each document:

    head          names, labels, titles: the words a person types to find it (boosted; also as you type)
    body          the rest of its text: quotes, summaries, passages, definitions
    vector        its embedding, a `knn_vector` (HNSW, cosine) on the Lucene engine, so filters apply during the search
    f_<field>     every scalar or list-of-strings field of the document, as keywords, for filters
    doc           the whole projected document, stored but not indexed: a search result is made from it

Tenancy. The indexes are shared by every scope (tenant and namespace) of a database, which keeps the shard count flat
at a thousand tenants. Each document carries `f_tenant` and `f_namespace`, its `_id` is `<tenant>--<namespace>:<id>`,
it is routed by tenant (one tenant's documents sit on one shard), and every query, count and delete filters on both
fields. The adapter takes the scope from the store it indexes, so no caller can ask for another tenant's documents.

Freshness comes from core (`LogIndex.refresh`): the version log is the store's transactional outbox, and the
documents a write touches are rewritten from the rows. Writes use `refresh=true`, so a person finds what they
have just written. The platform's relay (`ontoplatform relay`) runs the same refresh in a loop to keep lag low
when nobody is searching.

URL: `opensearch+http://host:9200` or `opensearch+https://user:password@host` (basic auth), or
`opensearch+https://vpc-....es.amazonaws.com?aws=eu-north-1` to sign requests with the instance's IAM role (SigV4).
`?prefix=` sets the index prefix (default `argus`).
"""
from __future__ import annotations

import atexit
import json
import re
import time
import urllib.parse
from typing import Any, Iterable

from ontosvc.interfaces import HAS_VECTOR, KINDS, LogIndex

HEAD = {"entities": ["name", "aliases"], "facts": ["subject_name", "object_name", "property_label"], "chunks": ["title"],
        "schema": ["label", "aliases"], "documents": ["title"]}
BODY = {"entities": ["summary"], "facts": ["text", "value_norm", "quotes"], "chunks": ["text"], "schema": ["definition", "hint"],
        "documents": ["body"]}
BASE: dict[str, list[dict[str, Any]]] = {
    "entities": [{"term": {"f_status": "active"}}],
    "facts": [{"term": {"f_live": True}}],
    "schema": [{"term": {"f_active": True}}],
    "chunks": [{"bool": {"must_not": {"term": {"f_status": "superseded"}}}}],
    "documents": [{"bool": {"must_not": {"term": {"f_status": "superseded"}}}}],
}
MIN_COSINE_SCORE = 0.575  # cosine 0.15 on OpenSearch's (1 + cos) / 2 scale: the in-process index's floor
_EPHEMERAL: list["OpenSearchIndex"] = []


def _text(d: dict[str, Any], fields: list[str]) -> str:
    out = []
    for f in fields:
        v = d.get(f)
        if isinstance(v, list):
            out += [str(x) for x in v if x]
        elif v:
            out.append(str(v))
    return " ".join(out)


def to_source(kind: str, d: dict[str, Any]) -> dict[str, Any]:
    """A projected document as an OpenSearch document."""
    p: dict[str, Any] = {"id": d["id"], "head": _text(d, HEAD[kind]), "body": _text(d, BODY[kind])}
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
    p["doc"] = json.loads(json.dumps(doc, default=str))
    if d.get("vector") is not None and kind in HAS_VECTOR:
        p["vector"] = [float(x) for x in d["vector"]]
    return p


def lexical_query(q: str) -> dict[str, Any]:
    """The typed words: each word with one edit of slack from four letters on, the whole phrase boosted, and the last
    word as a prefix (typing in progress). Names count three times as much as running text."""
    return {"bool": {"should": [
        {"multi_match": {"query": q, "fields": ["head^3", "body"], "type": "best_fields", "fuzziness": "AUTO:4,8", "prefix_length": 1}},
        {"multi_match": {"query": q, "fields": ["head^4", "body^2"], "type": "phrase"}},
        {"multi_match": {"query": q, "fields": ["head.prefix^2", "head.prefix._2gram", "head.prefix._3gram"], "type": "bool_prefix"}},
    ], "minimum_should_match": 1}}


def parse_url(url: str) -> tuple[str, dict[str, str]]:
    u = urllib.parse.urlsplit(url)
    scheme = u.scheme.split("+", 1)[1] if "+" in u.scheme else "http"
    q = dict(urllib.parse.parse_qsl(u.query))
    return urllib.parse.urlunsplit((scheme, u.netloc, u.path, "", "")), q


class OpenSearchIndex(LogIndex):
    engine = "opensearch"

    def __init__(self, url: str, search: Any):
        super().__init__(search)
        from opensearchpy import OpenSearch, RequestsHttpConnection

        base, q = parse_url(url)
        kw: dict[str, Any] = {"hosts": [base], "timeout": 30, "max_retries": 2, "retry_on_timeout": True}
        if region := q.get("aws"):
            import boto3
            from opensearchpy import AWSV4SignerAuth

            kw.update(http_auth=AWSV4SignerAuth(boto3.Session().get_credentials(), region, "es"), connection_class=RequestsHttpConnection)
        self.os = OpenSearch(**kw)
        self.prefix = q.get("prefix", "argus")
        db = self.st.db
        self.ns = re.sub(r"[^a-z0-9_-]", "-", str(getattr(db, "ns", "main")).lower())
        self.scope = getattr(self.st, "scope", None) or __import__("ontosvc.scope", fromlist=["DEFAULT"]).DEFAULT
        self.route = self.scope.tenant
        self._ready = False
        if getattr(db, "ephemeral", False):
            if not _EPHEMERAL:
                atexit.register(_drop_ephemeral)
            _EPHEMERAL.append(self)

    # ---- names and mappings --------------------------------------------------------------------------------
    def name(self, kind: str) -> str:
        return f"{self.prefix}-{self.ns}-{kind}"

    def _mapping(self, kind: str) -> dict[str, Any]:
        props: dict[str, Any] = {
            "id": {"type": "keyword"},
            "head": {"type": "text", "analyzer": "folding", "fields": {"prefix": {"type": "search_as_you_type", "analyzer": "folding"}}},
            "body": {"type": "text", "analyzer": "folding"},
            "doc": {"type": "object", "enabled": False},
        }
        settings: dict[str, Any] = {"number_of_shards": 1, "number_of_replicas": 0, "refresh_interval": "1s",
                                    "analysis": {"analyzer": {"folding": {"tokenizer": "standard", "filter": ["lowercase", "asciifolding"]}}}}
        if kind in HAS_VECTOR:
            settings["knn"] = True
            props["vector"] = {"type": "knn_vector", "dimension": self.dims,
                               "method": {"name": "hnsw", "engine": "lucene", "space_type": "cosinesimil"}}
        return {"settings": {"index": settings},
                "mappings": {"dynamic_templates": [{"strings": {"match_mapping_type": "string", "match": "f_*", "mapping": {"type": "keyword"}}}],
                             "properties": props}}

    # ---- the scope -----------------------------------------------------------------------------------------
    def _key(self, id_: str) -> str:
        return f"{self.scope.slug}:{id_}"

    def _mine(self) -> list[dict[str, Any]]:
        return [{"term": {"f_tenant": self.scope.tenant}}, {"term": {"f_namespace": self.scope.namespace}}]

    # ---- adapter hooks -------------------------------------------------------------------------------------
    def setup(self) -> None:
        for kind in KINDS:
            n = self.name(kind)
            if self.os.indices.exists(index=n):
                if kind in HAS_VECTOR:
                    m = self.os.indices.get_mapping(index=n)[n]["mappings"].get("properties", {}).get("vector", {})
                    if m.get("dimension") != self.dims:
                        self.os.indices.delete(index=n)
                    else:
                        continue
                else:
                    continue
            self.os.indices.create(index=n, body=self._mapping(kind))
        st = self.name("state")
        if not self.os.indices.exists(index=st):
            self.os.indices.create(index=st, body={"settings": {"index": {"number_of_shards": 1, "number_of_replicas": 0}},
                                                   "mappings": {"dynamic": False, "properties": {}}})
        self._ready = True

    def state(self) -> dict[str, Any] | None:
        try:
            r = self.os.get(index=self.name("state"), id=self._key("cursor"), routing=self.route)
        except Exception as e:  # missing index or document: never built
            if getattr(e, "status_code", None) == 404:
                return None
            raise
        return r["_source"]  # type: ignore[no-any-return]

    def set_state(self, **vals: Any) -> None:
        cur = self.state() or {}
        self.os.index(index=self.name("state"), id=self._key("cursor"), body={**cur, **vals}, refresh=True, routing=self.route)

    def put(self, kind: str, docs: list[dict[str, Any]]) -> None:
        if not self._ready:
            self.setup()
        body: list[dict[str, Any]] = []
        for d in docs:
            src = {**to_source(kind, d), "f_tenant": self.scope.tenant, "f_namespace": self.scope.namespace}
            body += [{"index": {"_index": self.name(kind), "_id": self._key(d["id"]), "routing": self.route}}, src]
        for i in range(0, len(body), 1000):
            r = self.os.bulk(body=body[i:i + 1000], refresh=True)
            if r.get("errors"):
                bad = [it for it in r["items"] if "error" in next(iter(it.values()))][:3]
                raise RuntimeError(f"OpenSearch bulk write failed: {bad}")

    def remove(self, kind: str, ids: list[str]) -> None:
        body = [{"delete": {"_index": self.name(kind), "_id": self._key(i), "routing": self.route}} for i in ids]
        for i in range(0, len(body), 1000):
            self.os.bulk(body=body[i:i + 1000], refresh=True)

    def drop(self, kind: str) -> None:
        if self.os.indices.exists(index=self.name(kind)):
            self.os.delete_by_query(index=self.name(kind), body={"query": {"bool": {"filter": self._mine()}}}, refresh=True,
                                    conflicts="proceed", routing=self.route)

    def _fact_links(self, fact_ids: list[str]) -> Iterable[tuple[list[str] | None, list[str] | None]]:
        if not fact_ids:
            return []
        r = self.os.mget(index=self.name("facts"), body={"ids": [self._key(i) for i in fact_ids]}, routing=self.route,
                         _source_includes=["f_ends", "f_doc_ids"])
        out = []
        for d in r["docs"]:
            if d.get("found"):
                s = d["_source"]
                ends, docs = s.get("f_ends"), s.get("f_doc_ids")
                out.append((ends if isinstance(ends, list) else [ends] if ends else [], docs if isinstance(docs, list) else [docs] if docs else []))
        return out

    def counts(self) -> dict[str, int]:
        out = {}
        for k in KINDS:
            n = self.name(k)
            out[k] = int(self.os.count(index=n, routing=self.route, body={"query": {"bool": {"filter": self._mine()}}})["count"]) \
                if self.os.indices.exists(index=n) else 0
        return out

    def _filters(self, kind: str, filters: dict[str, Any], when: Any) -> list[dict[str, Any]]:
        flt = [*self._mine(), *BASE[kind]]
        for k, v in filters.items():
            if not re.fullmatch(r"[a-z_]+", k) or k in ("tenant", "namespace"):
                raise ValueError(f"unknown filter {k!r}")
            flt.append({"terms": {f"f_{k}": v if isinstance(v, list) else [v]}})
        at, frm, to = when.valid_at, when.valid_from, when.valid_to

        def starts_before(t: str, inclusive: bool) -> dict[str, Any]:  # valid_from <= t (missing: since always)
            return {"bool": {"should": [{"range": {"f_valid_from": {"lte" if inclusive else "lt": t}}},
                                        {"bool": {"must_not": {"exists": {"field": "f_valid_from"}}}}], "minimum_should_match": 1}}

        def ends_after(t: str) -> dict[str, Any]:  # t < valid_to (missing: still holds)
            return {"bool": {"should": [{"range": {"f_valid_to": {"gt": t}}},
                                        {"bool": {"must_not": {"exists": {"field": "f_valid_to"}}}}], "minimum_should_match": 1}}

        if at:
            flt += [starts_before(at, True), ends_after(at)]
        if frm or to:
            flt += [starts_before(to or "9999", False), ends_after(frm or "")]
        return flt

    def rank(self, kind: str, q: str, qvec: list[float] | None, size: int, filters: dict[str, Any], when: Any,
             mode: str) -> tuple[dict[str, list[str]], dict[str, dict[str, Any]], dict[str, float]]:
        self.refresh()
        flt = self._filters(kind, filters, when)
        jobs: list[tuple[str, dict[str, Any]]] = []
        if mode != "vector" and q.strip():
            jobs.append(("lexical", {"size": size, "_source": ["doc"], "query": {"bool": {"must": lexical_query(q), "filter": flt}},
                                     "sort": ["_score", {"id": "asc"}]}))
        if mode != "lexical" and qvec is not None and kind in HAS_VECTOR:
            jobs.append(("vector", {"size": size, "_source": ["doc"], "min_score": MIN_COSINE_SCORE,
                                    "query": {"knn": {"vector": {"vector": [float(x) for x in qvec], "k": max(size * 4, 100),
                                                                 "filter": {"bool": {"filter": flt}}}}}}))
        out: dict[str, list[str]] = {}
        docs: dict[str, dict[str, Any]] = {}
        took: dict[str, float] = {}
        if not jobs:
            return out, docs, took
        body: list[dict[str, Any]] = []
        for _, b in jobs:
            body += [{"index": self.name(kind), "routing": self.route}, b]
        t0 = time.time()
        res = self.os.msearch(body=body)["responses"]
        wall = round((time.time() - t0) * 1000, 1)
        for (name, _), r in zip(jobs, res):
            if "error" in r:
                raise RuntimeError(f"OpenSearch {name} search failed: {r['error']}")
            hits = r["hits"]["hits"]
            out[name] = [h["_source"]["doc"]["id"] for h in hits]
            took[name] = float(r.get("took", wall))
            for h in hits:
                docs.setdefault(h["_source"]["doc"]["id"], h["_source"]["doc"])
        return out, docs, took

    def wipe(self) -> None:
        for k in (*KINDS, "state"):
            if self.os.indices.exists(index=self.name(k)):
                self.os.indices.delete(index=self.name(k))


def _drop_ephemeral() -> None:
    for ix in _EPHEMERAL:
        try:
            ix.wipe()
        except Exception:  # the cluster may be gone already at exit
            pass
