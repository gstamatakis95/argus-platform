"""The Neo4j store: rows as nodes, references as relationships, the version log, search on Neo4j's own indexes.

Runs when ONTOSVC_TEST_NEO4J_URL is set, e.g. neo4j://neo4j:ontoonto1@localhost:7687. Each test works in a
namespace of its own and removes it afterwards. The rest of the suite runs on Neo4j too when
ONTOSVC_MEMORY_STORE_URL is set to the same URL (every in-memory store then lives in Neo4j).
"""
import os
import time
import uuid

import pytest
from fastapi.testclient import TestClient

from ontosvc import store as S
from ontosvc.api import create_app
from ontosvc.backends.heuristic import HeuristicBackend
from ontosvc.config import Settings
from ontosvc.db import expr as X
from ontosvc.db.backends import LINKS, MemBackend, parse_neo4j_url
from ontosvc.service import Service

from test_api import CALLS

URL = os.environ.get("ONTOSVC_TEST_NEO4J_URL")
need = pytest.mark.skipif(not URL, reason="set ONTOSVC_TEST_NEO4J_URL to run")


def url() -> str:
    return f"{URL}{'&' if '?' in URL else '?'}ns=t{uuid.uuid4().hex[:10]}"


@pytest.fixture
def svc():
    s = Service(S.Store(url()), HeuristicBackend(), Settings(database_url="neo4j://unused"))
    yield s
    s.store.db.wipe()


def load(svc):
    c = TestClient(create_app(svc))
    for ref, text in CALLS:
        text = text.replace(". ", ".\n").replace("Agent:", "\nAgent:")
        assert c.post("/documents", json={"format": "transcript_text", "content": text, "ref": ref, "meta": {"date": "2026-05-01"}}).status_code == 201
    assert c.post("/runs/discovery", json={"wait": True}).json()["status"] == "done"
    assert c.post("/runs/population", json={"wait": True}).json()["status"] == "done"
    return c


# ---- no server needed ---------------------------------------------------------------------------------------------
def test_urls_name_server_database_and_namespace():
    c = parse_neo4j_url("neo4j+s://ops:p%40ss@db.example.com:7687/onto?ns=tenant1")
    assert c == {"uri": "neo4j+s://db.example.com:7687", "user": "ops", "password": "p@ss", "database": "onto", "ns": "tenant1"}
    assert parse_neo4j_url("bolt://localhost")["database"] == "neo4j" and parse_neo4j_url("bolt://localhost")["ns"] == ""


def test_expressions_compile_to_cypher_and_evaluate_alike():
    E = S.entities
    rows = [{"id": "1", "name": "Acme", "status": "active", "locked": True, "aliases": None},
            {"id": "2", "name": None, "status": "merged", "locked": False, "aliases": None},
            {"id": "3", "name": "beta", "status": "active", "locked": None, "aliases": None}]
    cases = [(E.c.status == "active", ["1", "3"]), (E.c.name.is_(None), ["2"]), (E.c.name != "Acme", ["3"]),  # unknown is not true
             (E.c.name.in_(["Acme", None]), ["1"]), (~E.c.name.in_(["Acme"]), ["3"]), (E.c.name.ilike("%ET%"), ["3"]),
             ((E.c.locked == True) | (E.c.name == "beta"), ["1", "3"]), (E.c.id.in_([]), [])]  # noqa: E712
    for where, want in cases:
        assert [r["id"] for r in rows if X.predicate(where)(r)] == want, str(where)
        c = X.Cypher("n")
        assert c.where(where) and all(k.startswith("p") for k in c.params)
    assert X.Cypher("n").order([E.c.name.desc(), E.c.id]) == "n.`name` DESC, n.`id`"
    assert [r["id"] for r in X.sort_rows(rows, [E.c.name])] == ["1", "3", "2"]  # missing last, as Cypher sorts
    m = MemBackend()
    with m.tx() as t:
        t.insert(S.oplog, [{"layer": "tbox", "op": {}}, {"layer": "abox", "op": {}}])
        assert [r["seq"] for r in t.select(S.oplog, order=S.oplog.c.seq)] == [1, 2] and t.agg(S.oplog, [("max", S.oplog.c.seq)]) == (2,)


# ---- on Neo4j -----------------------------------------------------------------------------------------------------
@need
def test_rows_versions_and_links_live_in_neo4j(svc):
    st = svc.store
    assert st.is_graph and st.db.describe()["engine"] == "neo4j"
    load(svc)
    A = S.assertions
    linked = [a for a in st.rows(A) if a["object_id"]]
    n_subject = st.cypher("MATCH (a:assertions)-[:SUBJECT]->(e:entities) WHERE a._ns = $ns AND e.id = a.subject_id RETURN count(*) AS c")[0]["c"]
    n_object = st.cypher("MATCH (a:assertions)-[:OBJECT]->(e:entities) WHERE a._ns = $ns AND e.id = a.object_id RETURN count(*) AS c")[0]["c"]
    assert n_subject == st.count(A) and n_object == len(linked)  # every reference is a relationship too
    quotes = st.cypher("MATCH (v:evidence)-[:SUPPORTS]->(:assertions), (v)-[:QUOTES]->(:documents) WHERE v._ns = $ns RETURN count(v) AS c")[0]["c"]
    assert quotes == st.count(S.evidence, S.evidence.c.target_kind == "assertion")
    assert {rel for _, (rel, _) in LINKS.items()} >= {"SUBJECT", "OBJECT", "SUPPORTS", "QUOTES", "MENTIONS", "PART_OF"}
    # a merge moves the facts to the surviving entity: the relationships follow in the same transaction
    a = linked[0]
    other = st.add_entity(st.get(S.entities, a["subject_id"])["class_id"], "Acme Duplicate Ltd")
    st.merge_entities(a["subject_id"], other, "human", "dana")
    got = st.cypher("MATCH (f:assertions {_ns: $ns, id: $id})-[:SUBJECT]->(e) RETURN e.id AS e", {"id": a["id"]})
    assert [r["e"] for r in got] == [other]
    assert st.cypher("MATCH (e:entities {_ns: $ns, id: $id})-[:MERGED_INTO]->(t) RETURN t.id AS t", {"id": a["subject_id"]})[0]["t"] == other
    # the version log is in Neo4j as well, and its rules hold
    assert st.count(S.versions) > st.count(A) and not any(st.temporal.check([S.entities, A]).values())
    assert st.group(S.versions, S.versions.c.kind)  # aggregation happens in the database


@need
def test_time_travel_and_the_cascade_on_neo4j(svc):
    c = load(svc)
    st = svc.store
    t0 = S.now()
    time.sleep(0.01)
    doc = st.rows(S.documents)[0]
    before = {a["id"] for a in st.rows(S.assertions) if a["status"] in S.LIVE_STATES}
    r = c.delete(f"/documents/{doc['id']}").json()
    assert r["documents"] == [doc["id"]] and r["evidence"] > 0
    assert not st.cypher("MATCH (v:evidence)-[:QUOTES]->(d:documents {_ns: $ns, id: $d}) RETURN v", {"d": doc["id"]})  # gone with its links
    with S.view(None, t0):  # what we believed before the deletion: the source, its quotes and its facts
        assert st.get(S.documents, doc["id"])["body"] == doc["body"]
        assert {a["id"] for a in st.rows(S.assertions) if a["status"] in S.LIVE_STATES} == before
    # the past is read-only and served over HTTP like the present
    assert c.get("/ui/documents", params={"tx_at": t0}).json()["total"] == len(CALLS)
    assert c.post("/documents", params={"tx_at": t0}, json={"format": "transcript_text", "content": "x", "ref": "y"}).status_code == 409


@need
def test_search_runs_on_neo4j_indexes_and_follows_every_write(svc):
    c = load(svc)
    st = c.get("/search/status").json()
    assert st["engine"] == "neo4j" and st["store"]["engine"] == "neo4j" and st["documents"]["entities"] > 0 and st["state"]["dims"] == 256
    r = c.get("/search", params={"q": "acme", "trace": "true"}).json()
    acme = r["by_kind"]["entities"][0]
    assert acme["label"].lower().startswith("acme") and {x["retriever"] for x in r["trace"]["retrievers"]} == {"lexical", "vector"}
    assert r["trace"]["engine"] == "neo4j"
    assert c.get("/search", params={"q": "acm", "kinds": "entities", "mode": "lexical"}).json()["results"][0]["id"] == acme["id"]  # prefix
    assert c.get("/search", params={"q": "Akme Corp", "kinds": "entities", "mode": "vector"}).json()["results"][0]["id"] == acme["id"]
    facts = c.get("/search", params={"q": "acme", "kinds": "facts", "entity_id": acme["id"]}).json()["results"]
    assert facts and all(acme["id"] in (f["subject_id"], f["object_id"]) for f in facts) and facts[0]["evidence"]
    assert c.get("/search", params={"q": "summit plan", "kinds": "chunks"}).json()["results"][0]["kind"] == "passage"
    assert c.get("/search", params={"q": "account", "kinds": "schema"}).json()["results"][0]["label"] == "account"
    mid = S.now()
    time.sleep(0.01)
    c.patch(f"/ui/entities/{acme['id']}", json={"name": "Zenith Industrial"})  # no sleep: the next search sees it
    assert c.get("/search", params={"q": "zenith", "kinds": "entities"}).json()["results"][0]["id"] == acme["id"]
    assert acme["id"] not in [x["id"] for x in c.get("/search", params={"q": "zenith", "kinds": "entities", "tx_at": mid}).json()["results"]]
    gone = c.get("/search", params={"q": "acme", "kinds": "facts"}).json()["results"][0]
    with svc.store.acting("human", "dana", "wrong"):
        svc.store.update(S.assertions, S.assertions.c.id == gone["id"], status="rejected")
    assert gone["id"] not in [x["id"] for x in c.get("/search", params={"q": "acme", "kinds": "facts", "limit": 50}).json()["results"]]


@need
def test_paths_between_two_entities_come_from_one_cypher_query(svc):
    c = load(svc)
    g = c.get("/ui/instances/graph").json()
    ids = [n["id"] for n in g["nodes"]]
    found = None
    for i, a in enumerate(ids):
        for b in ids[i + 1:]:
            r = c.get("/ui/instances/paths", params={"a": a, "b": b}).json()
            if r["paths"] and r["paths"][0]["hops"] >= 2:
                found = r
                break
        if found:
            break
    assert found and found["engine"] == "neo4j"
    steps = found["paths"][0]["steps"]
    names = [found["from"]["name"]] + [s["object"] if s["forward"] else s["subject"] for s in steps]
    assert names[-1] == found["to"]["name"] and all(s["property"] for s in steps)
    with S.view(None, S.now()):
        assert GraphPathsInProcess(svc, found)  # a past point walks the same chain in process


def GraphPathsInProcess(svc, found):
    from ontosvc.graphview import GraphView

    r = GraphView(svc).paths(found["from"]["id"], found["to"]["id"])
    return r["engine"] == "in-process" and r["paths"] and r["paths"][0]["hops"] == found["paths"][0]["hops"]
