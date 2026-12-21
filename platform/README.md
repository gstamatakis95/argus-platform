# platform/

Serving, adapters and infrastructure for Argus (package `ontoplatform`). The `core/` package (`ontosvc`) never
imports anything here; this side uses only the public core modules (`tools/check_boundary.py`).

[![Diagram: the runtime, from the edge to Postgres and OpenSearch](../docs/diagrams/platform-readme/01-runtime.svg)](../docs/diagrams/platform-readme/01-runtime.d2)

| Path | What |
| --- | --- |
| `src/ontoplatform/adapters/postgres.py` | Store backend for `postgresql://` URLs (entry point `ontosvc.backends`): schema per namespace, `_ord` insertion order, recursive-CTE fact paths |
| `src/ontoplatform/adapters/opensearch.py` | Search index for `opensearch+http(s)://` URLs (entry point `ontosvc.search_indexes`): one index per kind, kNN (Lucene HNSW, cosine), SigV4 with `?aws=<region>` |
| `src/ontoplatform/api/` | `argus api`: the lab app behind auth (edge shared secret or bearer token), JSON access log, MCP at `/mcp`, `/healthz`, `/readyz` |
| `src/ontoplatform/relay.py` | `argus relay`: follows the version log (the outbox) into OpenSearch |
| `src/ontoplatform/ingest/` | `argus worker`: Cloudflare Queues pull consumer; dispatches each event to the handler for its `source` (entry point group `ontoplatform.sources`), acks after commit, retries on failure |
| `edge/` | Cloudflare Worker (TypeScript): see [edge/README.md](edge/README.md) |
| `deploy/charts/argus/` | Helm chart for the app node (values for local kind and AWS) |
| `deploy/local/` | `make up` / `make down` / `make smoke`: kind cluster with Postgres, OpenSearch, SeaweedFS, the edge in workerd, optional Datadog Agent |
| `deploy/terraform/` | bootstrap, aws, cloudflare, datadog stacks: see [deploy/terraform/README.md](deploy/terraform/README.md) |

## Run the tests

```sh
pip install -e "core[dev]" -e "platform[dev]"
docker run -d --name pg -p 5432:5432 -e POSTGRES_USER=argus -e POSTGRES_PASSWORD=argus mirror.gcr.io/library/postgres:17.12
docker run -d --name os -p 9200:9200 -e discovery.type=single-node -e DISABLE_SECURITY_PLUGIN=true \
  mirror.gcr.io/opensearchproject/opensearch:3.10.1
ARGUS_TEST_PG_URL=postgresql://argus:argus@localhost:5432/argus ARGUS_TEST_OS_URL=opensearch+http://localhost:9200 \
  pytest -q platform/tests
# Conformance: the whole core suite with every store in Postgres and every index in OpenSearch.
ONTOSVC_MEMORY_STORE_URL=postgresql://argus:argus@localhost:5432/argus ONTOSVC_SEARCH_URL=opensearch+http://localhost:9200 \
  pytest -q core/tests
```

CI runs both (job `platform` in `.github/workflows/ci.yml`).
