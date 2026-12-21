"""The Postgres store and the OpenSearch index against real servers. The whole core suite also runs on them in CI
(ONTOSVC_MEMORY_STORE_URL + ONTOSVC_SEARCH_URL), which is the conformance run of interface I2; these tests cover
what only the adapters do."""
from __future__ import annotations

from conftest import OS, PG, needs_os, needs_pg

from ontosvc import store as S
from ontosvc.backends.heuristic import HeuristicBackend
from ontosvc.config import Settings
from ontosvc.service import Service


def _svc(search: bool = False) -> Service:
    st = S.Store(PG + ("&" if "?" in PG else "?") + "schema=t" + __import__("uuid").uuid4().hex[:10])
    return Service(st, HeuristicBackend(), Settings(database_url=st.url, search_url=OS if search else ""))


@needs_pg
def test_reads_without_order_come_back_in_insertion_order():
    svc = _svc()
    st = svc.store
    st.apply_ops([{"op": "add_class", "id": "Account", "label": "account"}], "seed", "t", None)
    names = [f"Acme {i:03d}" for i in range(60, 0, -1)]
    for n in names:
        st.add_entity("Account", n)
    assert [e["name"] for e in st.rows(S.entities)] == names
    assert svc.store.db.describe()["engine"] == "postgresql"
    svc.store.db.wipe()


@needs_pg
def test_fact_paths_in_the_database_match_the_walk_in_process():
    from ontosvc.evals import knowledge as K
    from ontosvc.graphview import GraphView

    svc = _svc()
    K.build(svc.store)
    A = S.assertions
    facts = svc.store.rows(A, A.c.object_id.isnot(None), A.c.status.in_(["committed", "pending"]))
    ents = sorted({f["subject_id"] for f in facts} | {f["object_id"] for f in facts})[:8]
    g = GraphView(svc)
    pg_walk = svc.store.db.fact_paths
    checked = 0
    for i, x in enumerate(ents):
        for y in ents[i + 1:]:
            in_db = g.paths(x, y)
            svc.store.db.fact_paths = None  # the in-process walk, as on SQLite
            try:
                local = g.paths(x, y)
            finally:
                svc.store.db.fact_paths = pg_walk
            assert in_db["engine"] == "postgresql" and local["engine"] == "in-process"
            assert [p["hops"] for p in in_db["paths"]][:1] == [p["hops"] for p in local["paths"]][:1], (x, y)
            checked += bool(local["paths"])
    assert checked
    svc.store.db.wipe()


@needs_os
def test_search_follows_the_log_and_travels_on_valid_time():
    svc = _svc(search=True)
    st = svc.store
    st.apply_ops([{"op": "add_class", "id": "Account", "label": "account"}], "seed", "t", None)
    eid = st.add_entity("Account", "Zenith Logistics")
    r = svc.search.search("zenith", ["entities"])
    assert svc.search.engine == "opensearch" and r["results"] and r["results"][0]["id"] == eid
    assert svc.search.graph.lag_seconds() is not None
    assert svc.search.status()["documents"]["entities"] >= 1
    svc.search.graph.wipe()
    svc.store.db.wipe()
