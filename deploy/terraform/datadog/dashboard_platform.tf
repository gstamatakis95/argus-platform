# "Argus · Platform": every managed component, in the order a request travels. Where each number comes from:
#
#   argus.*                        the app, and the edge Worker for argus.edge.* and argus.tap.*
#   aws.rds.*, aws.s3.*            CloudWatch, from the namespaces of var.aws_metric_namespaces
#   postgresql.*, elasticsearch.*  the cluster-checks Agent (Database Monitoring, the elastic check on OpenSearch)
#   cloudflare.*                   the Cloudflare integration
#
# Sign-in and permissions are on "Argus · Access", containers on "Argus · Runtime", models on "Argus · LLM Gateway".

locals {
  platform_dashboard_groups = [
    {
      title = "The edge (Cloudflare Worker)", color = "outside"
      rows = [
        [
          { title = "Requests", q = "sum:cloudflare.workers.requests.all{*}.as_count()", w = 4, display = "bars" },
          {
            title = "Failed requests", w = 4, display = "bars"
            q     = "sum:cloudflare.workers.requests.errors{*}.as_count()"
          },
          { title = "Refused for too many requests", w = 4, display = "bars"
            q     = "sum:argus.edge.rate_limited{${local.e}} by {route}.as_count()"
          },
        ],
        [
          { title = "The services answer the edge (1 yes, 0 no)", w = 4
            q     = "min:argus.edge.origin_up{${local.e}} by {target}"
          },
          { title = "Time of that answer (s)", q = "max:argus.edge.origin_seconds{${local.e}} by {target}", w = 4 },
          { title = "Age of the last Wikipedia event (s)", w = 4
            q     = "max:argus.tap.last_event_age_seconds{${local.e}}"
            warn  = var.tap_age_warning_s, crit = var.tap_age_critical_s
          },
        ],
      ]
    },
    {
      title = "Tools for agents (MCP)", color = "outside"
      rows = [
        [
          {
            title = "Calls by tool", w = 4, display = "bars"
            q     = "sum:argus.mcp.calls{${local.e}} by {tool}.as_count()"
          },
          {
            title = "Calls by result", w = 4, display = "bars"
            q     = "sum:argus.mcp.calls{${local.e}} by {outcome}.as_count()"
          },
          {
            title = "Calls by agent", w = 4, display = "bars"
            q     = "sum:argus.mcp.calls{${local.e}} by {agent}.as_count()"
          },
        ],
        [
          {
            title = "Operations agents run most", w = 6, kind = "toplist"
            q     = "sum:argus.mcp.calls{${local.e}} by {operation}.as_count()"
          },
          {
            title = "Time of a call by tool, slowest 5% (s)", w = 6
            q     = "p95:argus.mcp.latency{${local.e}} by {tool}"
          },
        ],
      ]
    },
    {
      title = "Uploads (S3)", color = "kept"
      rows = [[
        {
          title = "Files dropped by result", w = 3, display = "bars"
          q     = "sum:argus.uploads.files{${local.e}} by {outcome}.as_count()"
        },
        { title = "Direct uploads finished", w = 3, display = "bars"
          q     = "sum:argus.uploads.completions{${local.e}} by {outcome}.as_count()"
        },
        { title = "Bucket size (bytes, once a day)", q = "max:aws.s3.bucket_size_bytes{*} by {bucketname}", w = 3 },
        { title = "Objects (once a day)", q = "max:aws.s3.number_of_objects{*} by {bucketname}", w = 3 },
      ]]
    },
    {
      title = "Jobs (a Postgres table is the queue)", color = "ours"
      rows = [
        [
          { title = "Jobs by state", q = "max:argus.jobs.depth{${local.e}} by {state}", w = 4, display = "area" },
          { title = "Oldest job waiting (s)", w = 4
            q     = "max:argus.jobs.oldest_age_seconds{${local.e},state:ready}"
            warn  = var.jobs_ready_age_critical_s / 3, crit = var.jobs_ready_age_critical_s
          },
          { title = "Jobs taken at once", q = "max:argus.worker.batch_size{${local.e}}", w = 4 },
        ],
        [
          {
            title = "Finished by result", w = 4, display = "bars"
            q     = "sum:argus.jobs.finished{${local.e}} by {outcome}.as_count()"
          },
          {
            title = "Finished by kind", w = 4, display = "bars"
            q     = "sum:argus.jobs.finished{${local.e}} by {kind}.as_count()"
          },
          {
            title = "Time per job by kind, slowest 5% (s)", w = 4
            q     = "p95:argus.jobs.duration{${local.e}} by {kind}"
          },
        ],
      ]
    },
    {
      title = "Postgres (RDS)", color = "kept"
      rows = [
        [
          {
            title = "CPU (%)", w = 3, crit = var.rds_cpu_critical
            q     = "avg:aws.rds.cpuutilization{${local.dash_rds}}"
          },
          { title = "Connections used (share)", w = 3
            q     = "max:postgresql.percent_usage_connections{${local.dash_rds}}"
            crit  = var.rds_connections_critical
          },
          { title = "Free disk (bytes)", w = 3
            q     = "min:aws.rds.free_storage_space{${local.dash_rds}}"
            crit  = var.rds_free_storage_critical_bytes
          },
          {
            title = "Deadlocks", w = 3, display = "bars"
            q     = "sum:postgresql.deadlocks{${local.dash_rds}}.as_count()"
          },
        ],
        [
          {
            title = "Time spent on queries (ns)", w = 6, display = "bars"
            q     = "sum:postgresql.queries.time{${local.dash_rds}}.as_count()"
          },
          { title = "Costliest queries (ns)", kind = "toplist", w = 6
            q     = "sum:postgresql.queries.time{${local.dash_rds}} by {query}.as_count()"
          },
        ],
        [
          { title = "Largest tables, indexes included (bytes)", kind = "toplist", w = 4
            q     = "max:postgresql.total_size{${local.dash_rds}} by {schema,table}"
          },
          { title = "Tables read from start to end (scans a second)", kind = "toplist", w = 4
            q     = "avg:postgresql.seq_scans{${local.dash_rds}} by {schema,table}"
          },
          { title = "Rows waiting for a vacuum", kind = "toplist", w = 4
            q     = "max:postgresql.dead_rows{${local.dash_rds}} by {schema,table}"
          },
        ],
      ]
    },
    {
      title = "OpenSearch", color = "kept"
      rows = [
        [
          {
            title = "Health (0 red, 1 yellow, 2 green)", w = 3
            q     = "min:elasticsearch.cluster_status{${local.dash_os}}"
          },
          { title = "Nodes", q = "max:elasticsearch.number_of_nodes{${local.dash_os}}", w = 3 },
          { title = "Shards in use", q = "max:elasticsearch.active_shards{${local.dash_os}}", w = 3 },
          {
            title = "Searches", w = 3, display = "bars"
            q     = "sum:elasticsearch.search.query.total{${local.dash_os}}.as_count()"
          },
        ],
        [
          { title = "Memory used by Java (%)", w = 6
            q     = "max:jvm.mem.heap_in_use{${local.dash_os}}"
            crit  = var.opensearch_heap_critical
          },
          { title = "Free disk (bytes)", q = "min:elasticsearch.fs.total.available_in_bytes{${local.dash_os}}", w = 6 },
        ],
        [
          { title = "Size by index (bytes)", q = "max:elasticsearch.index.store_size{${local.dash_os}} by {index_name}", w = 6 },
          { title = "Documents by index", q = "max:elasticsearch.index.docs.count{${local.dash_os}} by {index_name}", w = 6 },
        ],
      ]
    },
  ]
}
