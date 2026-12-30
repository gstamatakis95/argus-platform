# "Argus · Runtime": the processes themselves. trace.* comes from the spans of internal/app/datadog, runtime.go.* from
# dd-trace-go every ten seconds, container.* and kubernetes.* from the Agent on the node. All need an Agent: a process
# that sends straight to Datadog has none of them.

locals {
  runtime_scope = "${local.e},service:argus-*"

  runtime_dashboard_groups = [
    {
      title = "Requests and SQL as traced", color = "ours"
      rows = [
        [
          {
            title = "Requests by service", w = 4, display = "bars"
            q     = "sum:trace.http.request.hits{${local.runtime_scope}} by {service}.as_count()"
          },
          {
            title = "Failed requests by route", w = 4, display = "bars"
            q     = "sum:trace.http.request.errors{${local.runtime_scope}} by {resource_name}.as_count()"
          },
          {
            title = "Slowest routes, slowest 5% (s)", kind = "toplist", w = 4
            q     = "p95:trace.http.request{${local.runtime_scope}} by {resource_name}"
          },
        ],
        [
          {
            title = "SQL statements by service", w = 4, display = "bars"
            q     = "sum:trace.postgres.query.hits{${local.runtime_scope}} by {service}.as_count()"
          },
          {
            title = "SQL time, slowest 5% (s)", w = 4
            q     = "p95:trace.postgres.query{${local.runtime_scope}} by {service}"
          },
          {
            title = "Failed SQL", w = 4, display = "bars"
            q     = "sum:trace.postgres.query.errors{${local.runtime_scope}} by {service}.as_count()"
          },
        ],
      ]
    },
    {
      title = "Background jobs as traced", color = "ours"
      rows = [[
        {
          title = "Jobs by kind", w = 4, display = "bars"
          q     = "sum:trace.argus.job.hits{${local.runtime_scope}} by {resource_name}.as_count()"
        },
        {
          title = "Failed jobs by kind", w = 4, display = "bars"
          q     = "sum:trace.argus.job.errors{${local.runtime_scope}} by {resource_name}.as_count()"
        },
        {
          title = "Time per job, slowest 5% (s)", w = 4
          q     = "p95:trace.argus.job{${local.runtime_scope}} by {resource_name}"
        },
      ]]
    },
    {
      title = "Steps of features", color = "ours"
      rows = [[
        {
          title = "Busiest steps", kind = "toplist", w = 4
          q     = "sum:argus.work.runs{${local.e}} by {feature,step}.as_count()"
        },
        {
          title = "Failed steps", w = 4, display = "bars"
          q     = "sum:argus.work.runs{${local.e},outcome:failed} by {feature,step}.as_count()"
        },
        {
          title = "Time per step, slowest 5% (s)", kind = "toplist", w = 4
          q     = "p95:argus.work.duration{${local.e}} by {feature,step}"
        },
      ]]
    },
    {
      title = "What a program waits for", color = "ours"
      rows = [
        [
          {
            title = "SQL by schema, slowest 5% (s)", w = 4
            q     = "p95:argus.db.latency{${local.e}} by {schema}"
          },
          {
            title = "Connections to Postgres", w = 4, display = "area"
            q     = "sum:argus.db.connections{${local.e}} by {state}"
          },
          {
            title = "Jobs waiting for a worker, slowest 5% (s)", w = 4
            q     = "p95:argus.jobs.wait{${local.e}} by {kind}"
          },
        ],
        [
          {
            title = "Requests to other services by answer", w = 6, display = "bars"
            q     = "sum:argus.outbound.requests{${local.e}} by {peer,status_class}.as_count()"
          },
          {
            title = "Time of other services, slowest 5% (s)", w = 6
            q     = "p95:argus.outbound.latency{${local.e}} by {peer}"
          },
        ],
      ]
    },
    {
      title = "The Go runtime", color = "ours"
      rows = [
        [
          { title = "Goroutines", w = 4
            q     = "max:runtime.go.num_goroutine{${local.runtime_scope}} by {service}"
            crit  = var.goroutines_critical
          },
          {
            title = "Heap in use (bytes)", w = 4
            q     = "max:runtime.go.mem_stats.heap_inuse{${local.runtime_scope}} by {service}"
          },
          {
            title = "Memory taken from the system (bytes)", w = 4
            q     = "max:runtime.go.mem_stats.sys{${local.runtime_scope}} by {service}"
          },
        ],
        [
          { title = "Longest pause for garbage collection (ns)", w = 6
            q     = "max:runtime.go.gc_stats.pause_quantiles.max{${local.runtime_scope}} by {service}"
          },
          { title = "Share of CPU spent on garbage collection", w = 6
            q     = "max:runtime.go.mem_stats.gc_cpu_fraction{${local.runtime_scope}} by {service}"
          },
        ],
      ]
    },
    {
      title = "Containers", color = "ours"
      rows = [[
        { title = "CPU (nanocores)", q = "avg:container.cpu.usage{${local.runtime_scope}} by {service}", w = 4 },
        { title = "Memory (bytes)", q = "max:container.memory.usage{${local.runtime_scope}} by {service}", w = 4 },
        { title = "Restarts", q = "max:kubernetes.containers.restarts{${local.runtime_scope}} by {service}", w = 4 },
      ]]
    },
    {
      title = "The server they run on", color = "ours"
      rows = [
        [
          { title = "Memory still free (share)", w = 4
            q     = "min:system.mem.pct_usable{${local.e}} by {host}"
            crit  = var.node_free_memory_critical
          },
          { title = "Stopped by the kernel for lack of memory", w = 4, display = "bars"
            q     = "sum:oom_kill.oom_process.count{${local.e}} by {kube_container_name}.as_count()"
          },
          { title = "CPU not in use (%)", w = 4
            q     = "avg:system.cpu.idle{${local.e}} by {host}"
          },
        ],
        [
          { title = "HTTP requests the kernel saw arrive", w = 6, display = "bars"
            q     = "sum:universal.http.server.hits{${local.e}} by {service}.as_count()"
          },
          { title = "HTTP requests the kernel saw leave", w = 6, display = "bars"
            q     = "sum:universal.http.client.hits{${local.e}} by {service}.as_count()"
          },
        ],
      ]
    },
    {
      title = "Logs"
      rows = [
        [
          { title  = "Log lines by service", w = 6, display = "bars"
            events = { source = "logs", search = "service:argus-* ${local.e}", by = ["service"] }
          },
          { title  = "Errors and warnings", w = 6, display = "bars"
            events = { source = "logs", search = "service:argus-* status:(error OR warn) ${local.e}", by = ["service", "status"] }
          },
        ],
        [
          {
            title  = "Latest errors", kind = "stream", w = 12, h = 4
            search = "service:argus-* status:error ${local.e}"
          },
        ],
      ]
    },
  ]
}
