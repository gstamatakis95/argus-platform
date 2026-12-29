# More monitors, in the shape monitors.tf describes: access, the edge, agents' tools, jobs, the data stores, the
# processes, and the tests on main. The last map holds one "went silent" monitor per service, off when var.live is false.

locals {
  runtime_filter = "env:${var.env},service:${var.service_prefix}-*"

  # The gRPC codes that mean we failed. The others (not found, permission denied) are good answers to a bad question.
  our_fault = "code IN (internal,unknown,unavailable,deadline_exceeded,data_loss)"

  monitor_definitions_more = merge({
    "origin-down" = {
      name              = "The services behind the edge do not answer"
      type              = "query alert"
      query             = "max(last_15m):max:argus.edge.origin_up{env:${var.env}} by {target} < 1"
      service           = local.services.edge
      priority          = 1
      critical          = 1
      message           = <<-EOT
        {{#is_alert}}The edge got no good answer from {{target.name}} for 15 minutes. People see errors.{{/is_alert}}
        {{#is_no_data}}The edge has stopped asking. Its timer or its Datadog key is broken.{{/is_no_data}}
        {{#is_recovery}}{{target.name}} answers the edge again.{{/is_recovery}}
        The tunnel, the machine, or Postgres and OpenSearch behind the app. The edge's logs name the answer it got.
      EOT
      notify_no_data    = var.live
      no_data_timeframe = 45
    }

    "ledger-errors" = {
      name            = "Model costs not written down"
      type            = "query alert"
      query           = "sum(last_1h):sum:argus.llm.ledger_errors{env:${var.env},op:add}.as_count() > 0"
      service         = local.services.worker
      priority        = 2
      critical        = 0
      message         = <<-EOT
        {{#is_alert}}The cost of {{value}} model calls is missing from the spend ledger. The budget cap does not count
        them.{{/is_alert}}
        {{#is_recovery}}Costs are written down again.{{/is_recovery}}
        The error log has the step, the run and the cost of each. Postgres is the usual cause.
      EOT
      on_missing_data = "resolve"
    }

    "automations-stuck" = {
      name            = "Automations fail or wait for a person"
      type            = "query alert"
      query           = "sum(last_1h):sum:argus.rules.runs{env:${var.env} AND outcome IN (failed,asks)}.as_count() > 0"
      service         = local.services.worker
      priority        = 3
      critical        = 0
      message         = <<-EOT
        {{#is_alert}}{{value}} runs of automations failed, or stopped to ask whether a call went through.{{/is_alert}}
        {{#is_recovery}}Automations run through again.{{/is_recovery}}
        The Automations screen lists the runs and takes the answer.
      EOT
      on_missing_data = "resolve"
    }

    "rerank-errors" = {
      name            = "The reranker fails"
      type            = "query alert"
      query           = "sum(last_1h):sum:argus.search.reranks{env:${var.env},outcome:failed} by {reranker}.as_count() > 5"
      service         = local.services.api
      priority        = 4
      critical        = 5
      message         = <<-EOT
        {{#is_alert}}The reranker {{reranker.name}} failed {{value}} times in an hour. Searches work, in a worse
        order.{{/is_alert}}
        {{#is_recovery}}{{reranker.name}} works again.{{/is_recovery}}
        The log has the reason. A model that does not answer is the usual one.
      EOT
      on_missing_data = "resolve"
    }

    "browser-errors" = {
      name = "Many errors in the browser"
      type = "rum alert"
      query = join("", [
        "rum(\"@type:error service:${local.services.web} env:${var.env}\").rollup(\"count\").last(\"15m\")",
        " > ${var.browser_errors_critical}",
      ])
      service         = local.services.web
      priority        = 3
      critical        = var.browser_errors_critical
      message         = <<-EOT
        {{#is_alert}}The workbench ran into {{value}} errors in people's browsers in 15 minutes.{{/is_alert}}
        {{#is_recovery}}The workbench is quiet again.{{/is_recovery}}
        Error Tracking groups them, and Session Replay shows what the person did.
      EOT
      on_missing_data = "resolve"
    }

    "access-errors" = {
      name            = "Calls about people and rights failing"
      type            = "query alert"
      query           = "sum(last_10m):sum:argus.access.requests{env:${var.env} AND ${local.our_fault}}.as_count() > 0"
      service         = local.services.api
      priority        = 1
      critical        = 0
      message         = <<-EOT
        {{#is_alert}}{{value}} calls about people and rights failed in 10 minutes. People may be locked out.{{/is_alert}}
        {{#is_recovery}}They are answered again.{{/is_recovery}}
        "Argus · Access" shows the calls, and the logs of ${local.services.api} the error.
      EOT
      on_missing_data = "resolve"
    }

    "access-drift" = {
      name            = "The two permission engines disagree"
      type            = "query alert"
      query           = "sum(last_1h):sum:argus.access.decisions{env:${var.env},engine:drift}.as_count() > 0"
      service         = local.services.api
      priority        = 2
      critical        = 0
      message         = <<-EOT
        {{#is_alert}}Cedar and Verified Permissions gave {{value}} different answers in the last hour.{{/is_alert}}
        {{#is_recovery}}Both engines agree again.{{/is_recovery}}
        Look for policy changes that were not copied, then compare the two policy sets.
      EOT
      on_missing_data = "resolve"
    }

    "access-engine-errors" = {
      name            = "Verified Permissions does not answer"
      type            = "query alert"
      query           = "sum(last_15m):sum:argus.access.engine_errors{env:${var.env}}.as_count() > 0"
      service         = local.services.api
      priority        = 2
      critical        = 0
      message         = <<-EOT
        {{#is_alert}}{{value}} questions to Verified Permissions failed in 15 minutes.{{/is_alert}}
        {{#is_recovery}}Verified Permissions answers again.{{/is_recovery}}
        Cedar in the app answers meanwhile. Check the role of the node and the AWS status page.
      EOT
      on_missing_data = "resolve"
    }

    "access-outbox-age" = {
      name = "Policy changes not copied"
      type = "query alert"
      query = join("", [
        "min(last_10m):max:argus.access.outbox.oldest_age_seconds{env:${var.env}}",
        " > ${var.access_outbox_age_critical_s}",
      ])
      service         = local.services.api
      priority        = 2
      critical        = var.access_outbox_age_critical_s
      message         = <<-EOT
        {{#is_alert}}A policy change has waited {{value}} s to reach Verified Permissions.{{/is_alert}}
        {{#is_recovery}}Policy changes are being copied again.{{/is_recovery}}
        Until it arrives, a right that was taken away may still work. Check the logs of ${local.services.api}.
      EOT
      on_missing_data = "resolve"
    }

    "refused-sign-ins" = {
      name = "Many refused sign-ins"
      type = "query alert"
      query = join("", [
        "sum(last_15m):sum:argus.auth.requests{env:${var.env},outcome:refused}.as_count()",
        " > ${var.refused_sign_ins_critical}",
      ])
      service         = local.services.api
      priority        = 3
      critical        = var.refused_sign_ins_critical
      message         = <<-EOT
        {{#is_alert}}The API refused {{value}} tokens in 15 minutes.{{/is_alert}}
        {{#is_recovery}}Refused tokens are back to normal.{{/is_recovery}}
        Either somebody is guessing, or a client kept an expired token.
      EOT
      on_missing_data = "resolve"
    }

    "stream-interrupted" = {
      name = "A stream keeps failing"
      type = "query alert"
      query = join("", [
        "sum(last_15m):sum:argus.stream.interruptions{env:${var.env}} by {stream}.as_count()",
        " > ${var.stream_interruptions_critical}",
      ])
      service         = local.services.worker
      priority        = 2
      critical        = var.stream_interruptions_critical
      message         = <<-EOT
        {{#is_alert}}The stream {{stream.name}} was interrupted {{value}} times in 15 minutes, so little or nothing comes in.{{/is_alert}}
        {{#is_recovery}}The stream {{stream.name}} runs again.{{/is_recovery}}
        The worker's log says whether the queue or the database failed. The queue keeps the messages until they are stored.
      EOT
      on_missing_data = "resolve"
    }

    "stream-refused" = {
      name = "Entries of a stream are refused"
      type = "query alert"
      query = join("", [
        "sum(last_1h):sum:argus.stream.entries{env:${var.env},outcome:refused} by {stream}.as_count()",
        " > ${var.stream_refused_critical}",
      ])
      service         = local.services.worker
      priority        = 3
      critical        = var.stream_refused_critical
      message         = <<-EOT
        {{#is_alert}}{{value}} entries of {{stream.name}} could not be stored in the last hour. They are left out.{{/is_alert}}
        {{#is_recovery}}The entries of {{stream.name}} are stored again.{{/is_recovery}}
        The worker's log names each entry and what is wrong with it. Often the sender changed its format.
      EOT
      on_missing_data = "resolve"
    }

    "rate-limited" = {
      name = "Many requests refused at the edge"
      type = "query alert"
      query = join("", [
        "sum(last_15m):sum:argus.edge.rate_limited{env:${var.env}} by {route}.as_count()",
        " > ${var.rate_limited_critical}",
      ])
      service         = local.services.edge
      priority        = 3
      critical        = var.rate_limited_critical
      message         = <<-EOT
        {{#is_alert}}The rate limit refused {{value}} requests to {{route.name}} in 15 minutes.{{/is_alert}}
        {{#is_recovery}}The rate limit is quiet again.{{/is_recovery}}
        Abuse, or a limit that is too low for real use.
      EOT
      on_missing_data = "resolve"
    }

    "edge-errors" = {
      name            = "Edge Worker failing"
      type            = "query alert"
      query           = "sum(last_15m):sum:cloudflare.workers.requests.errors{*}.as_count() > ${var.edge_errors_critical}"
      service         = local.services.edge
      priority        = 2
      critical        = var.edge_errors_critical
      message         = <<-EOT
        {{#is_alert}}The Cloudflare Worker failed {{value}} requests in 15 minutes.{{/is_alert}}
        {{#is_recovery}}The Worker is fine again.{{/is_recovery}}
        The Worker's logs hold the exception. A recent deploy is the usual cause.
      EOT
      on_missing_data = "resolve"
    }

    "mcp-errors" = {
      name            = "Tool calls of agents failing"
      type            = "query alert"
      query           = "sum(last_15m):sum:argus.mcp.calls{env:${var.env},outcome:error}.as_count() > 10"
      service         = local.services.api
      priority        = 3
      critical        = 10
      message         = <<-EOT
        {{#is_alert}}{{value}} MCP tool calls failed in 15 minutes.{{/is_alert}}
        {{#is_recovery}}Tool calls succeed again.{{/is_recovery}}
        "Argus · Platform" shows which tool, which operation and which agent.
      EOT
      on_missing_data = "resolve"
    }

    "rpc-errors" = {
      name            = "Calls between our programs failing"
      type            = "query alert"
      query           = "sum(last_10m):sum:argus.rpc.requests{env:${var.env} AND ${local.our_fault}} by {rpc_service}.as_count() > 5"
      service         = local.services.api
      priority        = 2
      critical        = 5
      message         = <<-EOT
        {{#is_alert}}{{rpc_service.name}} failed {{value}} gRPC calls in 10 minutes.{{/is_alert}}
        {{#is_recovery}}The calls succeed again.{{/is_recovery}}
        The traces in APM hold the error.
      EOT
      on_missing_data = "resolve"
    }

    "job-failures" = {
      name = "Jobs failing"
      type = "query alert"
      query = join("", [
        "sum(last_1h):sum:argus.jobs.finished{env:${var.env} AND outcome IN (retry,dead)} by {kind}.as_count()",
        " > ${var.job_failure_critical}",
      ])
      service         = local.services.worker
      priority        = 3
      critical        = var.job_failure_critical
      message         = <<-EOT
        {{#is_alert}}{{value}} jobs of kind {{kind.name}} failed in the last hour.{{/is_alert}}
        {{#is_recovery}}Jobs of this kind succeed again.{{/is_recovery}}
        They are retried first. `argus-platform jobs stats` shows what is left.
      EOT
      on_missing_data = "resolve"
    }

    "search-p95-latency" = {
      name            = "Search is slow"
      type            = "query alert"
      query           = "percentile(last_15m):p95:argus.search.latency{env:${var.env}} > ${var.search_p95_critical_s}"
      service         = local.services.api
      priority        = 3
      critical        = var.search_p95_critical_s
      warning         = var.search_p95_critical_s / 2
      message         = <<-EOT
        {{#is_alert}}The slowest 5% of searches take {{value}} s.{{/is_alert}}
        {{#is_recovery}}Search is fast again.{{/is_recovery}}
        Check OpenSearch's memory and shards on "Argus · Platform".
      EOT
      on_missing_data = "resolve"
    }

    "llm-p95-latency" = {
      name            = "Models are slow"
      type            = "query alert"
      query           = "percentile(last_30m):p95:argus.llm.latency{env:${var.env}} by {model} > ${var.llm_p95_critical_s}"
      service         = local.services.worker
      priority        = 4
      critical        = var.llm_p95_critical_s
      message         = <<-EOT
        {{#is_alert}}The slowest 5% of calls to {{model.name}} take {{value}} s.{{/is_alert}}
        {{#is_recovery}}{{model.name}} is fast again.{{/is_recovery}}
        Usually the provider. Runs take longer but do not fail.
      EOT
      on_missing_data = "resolve"
    }

    "tenant-spend-daily" = {
      name = "One tenant spends a lot"
      type = "query alert"
      query = join("", [
        "sum(last_1d):sum:argus.tenant.llm_cost_usd{env:${var.env},payer:platform} by {tenant}.as_count()",
        " > ${var.tenant_daily_budget_usd}",
      ])
      service         = local.services.worker
      priority        = 3
      critical        = var.tenant_daily_budget_usd
      message         = <<-EOT
        {{#is_alert}}Tenant {{tenant.name}} spent {{value}} USD on models in 24 hours, on the platform's own key.{{/is_alert}}
        {{#is_recovery}}Tenant {{tenant.name}} is back under the limit.{{/is_recovery}}
        Spend on a tenant's own key is not counted here.
      EOT
      on_missing_data = "resolve"
    }

    "rds-cpu" = {
      name            = "Postgres CPU high"
      type            = "query alert"
      query           = "avg(last_30m):avg:aws.rds.cpuutilization{${local.dash_rds}} > ${var.rds_cpu_critical}"
      service         = local.services.api
      priority        = 3
      critical        = var.rds_cpu_critical
      message         = <<-EOT
        {{#is_alert}}Postgres has used {{value}}% CPU for 30 minutes.{{/is_alert}}
        {{#is_recovery}}Postgres CPU is back to normal.{{/is_recovery}}
        Database Monitoring lists the costliest queries.
      EOT
      on_missing_data = "resolve"
    }

    "rds-connections" = {
      name = "Postgres running out of connections"
      type = "query alert"
      query = join("", [
        "max(last_10m):max:postgresql.percent_usage_connections{${local.dash_rds}}",
        " > ${var.rds_connections_critical}",
      ])
      service         = local.services.api
      priority        = 2
      critical        = var.rds_connections_critical
      message         = <<-EOT
        {{#is_alert}}{{value}} of the Postgres connections are in use (1 is all of them).{{/is_alert}}
        {{#is_recovery}}There are enough free connections again.{{/is_recovery}}
        Look for a service with too many pods or a transaction left open.
      EOT
      on_missing_data = "resolve"
    }

    "rds-deadlocks" = {
      name            = "Postgres deadlocks"
      type            = "query alert"
      query           = "sum(last_1h):sum:postgresql.deadlocks{${local.dash_rds}}.as_count() > 0"
      service         = local.services.api
      priority        = 4
      critical        = 0
      message         = <<-EOT
        {{#is_alert}}Postgres broke {{value}} deadlocks in the last hour.{{/is_alert}}
        {{#is_recovery}}No deadlocks in the last hour.{{/is_recovery}}
        Two writers take the same rows in a different order. The Postgres log names both.
      EOT
      on_missing_data = "resolve"
    }

    "opensearch-disk" = {
      name = "OpenSearch disk nearly full"
      type = "query alert"
      query = join("", [
        "min(last_15m):min:elasticsearch.fs.total.available_in_bytes{${local.dash_os}}",
        " < ${var.opensearch_free_disk_critical_bytes}",
      ])
      service         = local.services.relay
      priority        = 2
      critical        = var.opensearch_free_disk_critical_bytes
      message         = <<-EOT
        {{#is_alert}}OpenSearch has {{value}} bytes free. It stops taking writes when full.{{/is_alert}}
        {{#is_recovery}}OpenSearch has room again.{{/is_recovery}}
        Raise the volume size in the aws stack.
      EOT
      on_missing_data = "resolve"
    }

    "opensearch-heap" = {
      name            = "OpenSearch short of memory"
      type            = "query alert"
      query           = "min(last_30m):max:jvm.mem.heap_in_use{${local.dash_os}} > ${var.opensearch_heap_critical}"
      service         = local.services.relay
      priority        = 3
      critical        = var.opensearch_heap_critical
      message         = <<-EOT
        {{#is_alert}}OpenSearch has kept {{value}}% of its Java memory in use for 30 minutes.{{/is_alert}}
        {{#is_recovery}}OpenSearch has memory to spare again.{{/is_recovery}}
        Fewer shards or a larger instance.
      EOT
      on_missing_data = "resolve"
    }

    "container-restarts" = {
      name = "A program keeps restarting"
      type = "query alert"
      query = join("", [
        "change(max(last_30m),last_30m):max:kubernetes.containers.restarts{${local.runtime_filter}} by {service}",
        " > ${var.container_restarts_critical}",
      ])
      service         = local.services.api
      priority        = 2
      critical        = var.container_restarts_critical
      message         = <<-EOT
        {{#is_alert}}{{service.name}} restarted {{value}} times in 30 minutes.{{/is_alert}}
        {{#is_recovery}}{{service.name}} is stable again.{{/is_recovery}}
        Its last log lines before the restart say why. No error there usually means it ran out of memory.
      EOT
      on_missing_data = "resolve"
    }

    "killed-for-memory" = {
      name = "The kernel stopped a program for lack of memory"
      type = "query alert"
      query = join("", [
        "sum(last_15m):sum:oom_kill.oom_process.count{env:${var.env}} by {kube_container_name}.as_count()",
        " > 0",
      ])
      service         = local.services.api
      priority        = 3
      critical        = 0
      message         = <<-EOT
        {{#is_alert}}{{kube_container_name.name}} used more memory than it may, and the kernel stopped it.{{/is_alert}}
        {{#is_recovery}}Nothing was stopped for lack of memory in the last 15 minutes.{{/is_recovery}}
        Argus · Runtime shows whether its memory grew slowly, which is a leak, or at once, which is one large job.
      EOT
      on_missing_data = "resolve"
    }

    "node-memory" = {
      name            = "The server runs out of memory"
      type            = "query alert"
      query           = "avg(last_15m):min:system.mem.pct_usable{env:${var.env}} by {host} < ${var.node_free_memory_critical}"
      service         = local.services.api
      priority        = 2
      critical        = var.node_free_memory_critical
      message         = <<-EOT
        {{#is_alert}}Only {{value}} of the memory of {{host.name}} is free (1 is all of it).{{/is_alert}}
        {{#is_recovery}}{{host.name}} has memory to spare again.{{/is_recovery}}
        Argus · Runtime shows which container takes it. Next: a lower limit for that one, or a larger server.
      EOT
      on_missing_data = "resolve"
    }

    "goroutines" = {
      name            = "Goroutines pile up"
      type            = "query alert"
      query           = "min(last_30m):max:runtime.go.num_goroutine{${local.runtime_filter}} by {service} > ${var.goroutines_critical}"
      service         = local.services.api
      priority        = 3
      critical        = var.goroutines_critical
      message         = <<-EOT
        {{#is_alert}}{{service.name}} has held {{value}} goroutines for 30 minutes. That is a leak.{{/is_alert}}
        {{#is_recovery}}{{service.name}} is back to normal.{{/is_recovery}}
        The goroutine profile in the profiler shows where they wait.
      EOT
      on_missing_data = "resolve"
    }

    "error-logs" = {
      name = "Many error logs"
      type = "log alert"
      query = join("", [
        "logs(\"service:${var.service_prefix}-* status:error env:${var.env}\").index(\"*\").rollup(\"count\")",
        ".by(\"service\").last(\"15m\") > ${var.error_logs_critical}",
      ])
      service         = local.services.api
      priority        = 3
      critical        = var.error_logs_critical
      message         = <<-EOT
        {{#is_alert}}{{service.name}} logged {{value}} errors in 15 minutes.{{/is_alert}}
        {{#is_recovery}}{{service.name}} is quiet again.{{/is_recovery}}
        "Argus · Runtime" lists the latest ones.
      EOT
      on_missing_data = "resolve"
    }

    "new-error" = {
      name = "A new kind of error"
      type = "error-tracking alert"
      query = join("", [
        "error-tracking(\"service:${var.service_prefix}-* env:${var.env}\").source(\"all\").new()",
        ".rollup(\"count\").by(\"@issue.id\").last(\"1d\") > 0",
      ])
      service         = local.services.api
      priority        = 4
      critical        = 0
      message         = <<-EOT
        {{#is_alert}}An error that was never seen before: {{issue.attributes.error.type}}
        {{issue.attributes.error.message}}{{/is_alert}}
        Error Tracking shows the first trace that had it.
      EOT
      on_missing_data = "resolve"
    }
    },
    # The tests on main have no environment, so one state watches them.
    { for slug, m in {
      "tests-on-main" = {
        name = "Tests failing on main"
        type = "ci-tests alert"
        query = join("", [
          "ci-tests(\"test_level:test @test.status:fail @git.branch:main\").rollup(\"count\")",
          ".by(\"@test.service\").last(\"1h\") > 0",
        ])
        service         = local.services.api
        priority        = 3
        critical        = 0
        message         = <<-EOT
          {{#is_alert}}{{value}} tests failed on main in the last hour.{{/is_alert}}
          {{#is_recovery}}The tests on main pass again.{{/is_recovery}}
          "Argus · Delivery" names them.
        EOT
        on_missing_data = "resolve"
      }
  } : slug => m if local.manage_catalog })

  # Every Go process reports its goroutines through the Agent every ten seconds. The edge has no such
  # process: tap-freshness covers it where the stream runs, and synthetics.tf where the public address is set.
  monitor_definitions_silent = {
    for k in ["api", "worker", "relay"] : "silent-${k}" => {
      name              = "${local.services[k]} went silent"
      type              = "query alert"
      query             = "min(last_15m):max:runtime.go.num_goroutine{env:${var.env},service:${local.services[k]}} < 1"
      service           = local.services[k]
      priority          = 1
      critical          = 1
      notify_no_data    = true
      no_data_timeframe = 30
      message           = <<-EOT
        {{#is_no_data}}Nothing has arrived from ${local.services[k]} for 30 minutes. It is down, or its Agent is.{{/is_no_data}}
        {{#is_recovery}}${local.services[k]} is back.{{/is_recovery}}
      EOT
    } if var.live
  }
}
