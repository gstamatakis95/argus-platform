# "Argus · App": the app's own metrics, in the order work flows: the page in the browser, requests, documents in,
# streams, records, clusters, taxonomies, agent runs, the knowledge base, people reviewing, automations, answer tests and alerts, search and Ask, then the relay
# that keeps search up to date. The names are the catalogue of core's
# telemetry port. Model calls have their own dashboard (dashboard_llm.tf).

locals {
  # The workbench in people's browsers (Real User Monitoring), without the visits of machines.
  browser = "service:${local.services.web} @session.type:user ${local.e}"

  app_dashboard_groups = [
    {
      title = "The workbench in the browser", color = "people"
      rows = [[
        {
          title  = "Pages opened", w = 3, display = "bars"
          events = { source = "rum", search = "@type:view ${local.browser}" }
        },
        {
          title = "Main content shown after, slowest 25% (ns)", w = 3
          events = {
            source = "rum", search = "@type:view ${local.browser}", agg = "pc75", metric = "@view.largest_contentful_paint"
          }
        },
        {
          title  = "Errors on the page", w = 3, display = "bars"
          events = { source = "rum", search = "@type:error ${local.browser}", by = ["@error.source"] }
        },
        {
          title = "Pages with the most errors", kind = "toplist", w = 3
          events = {
            source = "rum", search = "@type:error ${local.browser}", by = ["@view.url_path_group"]
          }
        },
      ]]
    },
    {
      title = "Requests from outside", color = "outside"
      rows = [
        [
          {
            title = "Requests by result", w = 4, display = "bars"
            q     = "sum:argus.http.requests{${local.e},${local.no_probes}} by {status_class}.as_count()"
          },
          { title = "Request time by route, slowest 5% (s)", w = 5
            q     = "p95:argus.http.latency{${local.e},${local.no_probes}} by {route}"
            crit  = var.api_p95_critical_s
          },
          {
            title = "Requests being answered now", w = 3, display = "area"
            q     = "max:argus.http.in_flight{${local.e}}"
          },
        ],
        [
          {
            title = "Busiest routes", kind = "toplist", w = 4
            q     = "sum:argus.http.requests{${local.e},${local.no_probes}} by {route}.as_count()"
          },
          { title = "Routes that fail", kind = "toplist", w = 4
            q     = "sum:argus.http.requests{${local.e},${local.no_probes},status_class:5xx} by {route}.as_count()"
          },
          {
            title = "How request times spread (s)", kind = "heatmap", w = 4
            q     = "histogram:argus.http.latency{${local.e},${local.no_probes}}"
          },
        ],
      ]
    },
    {
      title = "Calls between our programs (gRPC)", color = "ours"
      rows = [[
        {
          title = "Calls by answer", w = 4, display = "bars"
          q     = "sum:argus.rpc.requests{${local.e}} by {code}.as_count()"
        },
        {
          title = "Busiest methods", kind = "toplist", w = 4
          q     = "sum:argus.rpc.requests{${local.e}} by {rpc_service,method}.as_count()"
        },
        { title = "Call time by service, slowest 5% (s)", q = "p95:argus.rpc.latency{${local.e}} by {rpc_service}", w = 4 },
      ]]
    },
    {
      title = "Documents in", color = "outside"
      rows = [[
        {
          title = "Documents read by format", w = 4, display = "bars"
          q     = "sum:argus.ingest.documents{${local.e}} by {format}.as_count()"
        },
        {
          title = "Files dropped by result", w = 4, display = "bars"
          q     = "sum:argus.uploads.files{${local.e}} by {outcome}.as_count()"
        },
        { title = "Bytes dropped", q = "sum:argus.uploads.bytes{${local.e}}.as_count()", w = 4, display = "bars" },
      ]]
    },
    {
      title = "Streams, such as a topic of Kafka", color = "outside"
      rows = [[
        {
          title = "Entries by result", w = 3, display = "bars"
          q     = "sum:argus.stream.entries{${local.e}} by {stream,outcome}.as_count()"
        },
        {
          title = "Age of a message once it is stored, slowest 5% (s)", w = 3
          q     = "p95:argus.stream.delay{${local.e}} by {stream}"
        },
        {
          title = "Interruptions", w = 3, display = "bars"
          q     = "sum:argus.stream.interruptions{${local.e}} by {stream}.as_count()"
          crit  = var.stream_interruptions_critical
        },
        {
          title = "Paused, because many documents wait to be read (1 is yes)", w = 3, display = "area"
          q     = "max:argus.stream.paused{${local.e}} by {stream}"
        },
      ]]
    },
    {
      title = "Records with fields, and links between them", color = "ours"
      rows = [[
        {
          title = "Records written to the graph or taken out", w = 4, display = "bars"
          q     = "sum:argus.records.written{${local.e}} by {outcome}.as_count()"
        },
        {
          title = "Items of lists written as things of their own", w = 4, display = "bars"
          q     = "sum:argus.records.items{${local.e}}.as_count()"
        },
        {
          title = "Fields that name another record: found, or not there yet", w = 4, display = "bars"
          q     = "sum:argus.records.links{${local.e}} by {outcome}.as_count()"
        },
      ]]
    },
    {
      title = "Clusters", color = "ours"
      rows = [[
        {
          title = "Documents by step: taken in, read by a model, added to a pin", w = 4, display = "bars"
          q     = "sum:argus.clusters.documents{${local.e}} by {step}.as_count()"
        },
        {
          title = "Time per step, slowest 5% (s)", w = 4
          q     = "p95:argus.work.duration{${local.e},feature:clusters} by {step}"
        },
        {
          title = "Documents a program keeps in memory", w = 4
          q     = "max:argus.clusters.held{${local.e}} by {service}"
        },
      ]]
    },
    {
      title = "Taxonomies", color = "ours"
      rows = [[
        {
          title = "Documents filed, by who found the place", w = 6, display = "bars"
          q     = "sum:argus.taxonomies.documents{${local.e}} by {found_by}.as_count()"
        },
        {
          title = "Changes of a tree: made, suggested, accepted, rejected", w = 6, display = "bars"
          q     = "sum:argus.taxonomies.changes{${local.e}} by {outcome}.as_count()"
        },
      ]]
    },
    {
      title = "Agent runs", color = "ours"
      rows = [
        [
          {
            title = "Runs by kind and result", w = 3, display = "bars"
            q     = "sum:argus.runs{${local.e}} by {kind,outcome}.as_count()"
          },
          {
            title = "Runs by algorithm", w = 3, display = "bars"
            q     = "sum:argus.runs{${local.e}} by {kind,algorithm}.as_count()"
          },
          {
            title = "Time per run, slowest 5% (s)", w = 3
            q     = "p95:argus.run.duration{${local.e}} by {kind,algorithm}"
          },
          {
            title = "Documents worked through", w = 3, display = "bars"
            q     = "sum:argus.run.documents{${local.e}} by {kind}.as_count()"
          },
        ],
        [
          { title = "Facts found, by what became of them", w = 6, display = "bars"
            q     = "sum:argus.extraction.facts{${local.e}} by {outcome}.as_count()"
          },
          {
            title = "Changes to the ontology proposed", w = 6, display = "bars"
            q     = "sum:argus.discovery.ops{${local.e}}.as_count()"
          },
        ],
      ]
    },
    {
      title = "The knowledge base (counted once a minute)", color = "kept"
      rows = [
        [
          { title = "Documents", kind = "query_value", q = "max:argus.kb.documents{${local.e}}", w = 3, agg = "last" },
          { title = "Entities", kind = "query_value", q = "max:argus.kb.entities{${local.e}}", w = 3, agg = "last" },
          { title = "Rules", kind = "query_value", q = "max:argus.kb.rules{${local.e}}", w = 3, agg = "last" },
          {
            title = "Open review items", kind = "query_value", w = 3, agg = "last"
            q     = "max:argus.kb.review_open{${local.e}}"
            warn  = var.review_backlog_critical * 0.4, crit = var.review_backlog_critical
          },
        ],
        [
          { title = "Facts by status", q = "max:argus.kb.assertions{${local.e}} by {status}", w = 6, display = "area" },
          { title = "Ontology changes waiting", q = "max:argus.kb.changesets_proposed{${local.e}}", w = 3 },
          { title = "Applied, nobody looked yet", q = "max:argus.kb.changesets_unreviewed{${local.e}}", w = 3 },
        ],
      ]
    },
    {
      title = "People reviewing", color = "people"
      rows = [[
        {
          title = "Decisions by action", w = 4, display = "bars"
          q     = "sum:argus.review.decisions{${local.e}} by {action}.as_count()"
        },
        {
          title = "Decisions by kind of item", w = 4, display = "bars"
          q     = "sum:argus.review.decisions{${local.e}} by {kind}.as_count()"
        },
        { title = "Review items open", w = 4
          q     = "max:argus.kb.review_open{${local.e}}"
          crit  = var.review_backlog_critical
        },
      ]]
    },
    {
      title = "Automations", color = "ours"
      rows = [[
        {
          title = "Runs by how they ended", w = 4, display = "bars"
          q     = "sum:argus.rules.runs{${local.e}} by {outcome}.as_count()"
        },
        {
          title = "Calls by action and result", w = 4, display = "bars"
          q     = "sum:argus.rules.actions{${local.e}} by {action,outcome}.as_count()"
        },
        {
          title = "Time per call, slowest 5% (s)", w = 4
          q     = "p95:argus.rules.action.latency{${local.e}} by {action}"
        },
      ]]
    },
    {
      title = "Answer tests and change alerts", color = "people"
      rows = [[
        {
          title = "Test questions by verdict", w = 6, display = "bars"
          q     = "sum:argus.answertests.questions{${local.e}} by {verdict}.as_count()"
        },
        {
          title = "Alerts raised for people", w = 6, display = "bars"
          q     = "sum:argus.alerts.raised{${local.e}} by {kind}.as_count()"
        },
      ]]
    },
    {
      title = "Search and Ask", color = "ours"
      rows = [
        [
          {
            title = "Searches by mode", w = 4, display = "bars"
            q     = "sum:argus.search.queries{${local.e}} by {mode}.as_count()"
          },
          { title = "Search time, slowest 5% (s)", w = 4
            q     = "p95:argus.search.latency{${local.e}} by {mode}"
            crit  = var.search_p95_critical_s
          },
          { title = "Results per search, median", q = "p50:argus.search.results{${local.e}} by {mode}", w = 4 },
        ],
        [
          {
            title = "Results put in order, by reranker and result", w = 6, display = "bars"
            q     = "sum:argus.search.reranks{${local.e}} by {reranker,outcome}.as_count()"
          },
          {
            title = "Time to put them in order, slowest 5% (s)", w = 6
            q     = "p95:argus.search.rerank.latency{${local.e}} by {reranker}"
          },
        ],
        [
          {
            title = "Questions by result", w = 6, display = "bars"
            q     = "sum:argus.ask.questions{${local.e}} by {outcome}.as_count()"
          },
          { title = "Time to answer, slowest 5% (s)", w = 6
            q     = "p95:argus.ask.latency{${local.e}}"
            warn  = var.ask_p95_critical_s / 2, crit = var.ask_p95_critical_s
          },
        ],
        [
          {
            title = "Tools a model called while it answered", w = 6, display = "bars"
            q     = "sum:argus.agent.calls{${local.e}} by {tool,outcome}.as_count()"
          },
          {
            title = "Requests to the model per answer, median", w = 6
            q     = "p50:argus.agent.rounds{${local.e}} by {step,outcome}"
          },
        ],
      ]
    },
    {
      title = "Live documents", color = "ours"
      rows = [[
        {
          title = "Sections by who wrote them and result", w = 12, display = "bars"
          q     = "sum:argus.livedocs.sections{${local.e}} by {writer,outcome}.as_count()"
        },
      ]]
    },
    {
      title = "Keeping search up to date (relay)", color = "kept"
      rows = [
        [
          { title = "Search is behind by (s)", w = 4
            q     = "max:argus.relay.lag_seconds{${local.e}}"
            warn  = var.relay_lag_warning_s, crit = var.relay_lag_critical_s
          },
          { title = "Changes copied", q = "sum:argus.relay.versions{${local.e}}.as_count()", w = 4, display = "bars" },
          { title = "Failures", q = "sum:argus.relay.errors{${local.e}}.as_count()", w = 4, display = "bars" },
        ],
        [
          { title = "Time per batch, slowest 5% (s)", q = "p95:argus.relay.batch.duration{${local.e}}", w = 4 },
          { title = "Batches written", q = "sum:argus.relay.batches{${local.e}}.as_count()", w = 4, display = "bars" },
          {
            title = "Search documents written or deleted", w = 4, display = "bars"
            q     = "sum:argus.relay.ops{${local.e}}.as_count()"
          },
        ],
      ]
    },
  ]
}
