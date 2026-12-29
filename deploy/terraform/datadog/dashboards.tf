# How every dashboard is drawn. A dashboard is a list of groups in its own dashboard*.tf file, and this file turns the
# groups into the JSON Datadog takes. datadog_dashboard_json keeps the plan free of the native resource's false diffs.
#
# A group is { title, color?, rows }, a row is a list of widgets whose widths add up to 12, and a widget is:
#
#   title, w       what it shows, and its width in columns
#   kind           timeseries (default), query_value, toplist, heatmap, note, monitors, slos, stream
#   q              one metric query
#   qs, f          several named metric queries, and the formula over them ({ a = "...", b = "..." }, "100 * a / b")
#   events         instead of q: { source, search, by?, agg?, metric? } over logs, spans, ci_tests, ...
#   unit           a label for query_value, or null
#   agg            how query_value and toplist reduce the time frame to one number (default: sum for counts, else the
#                  query's own aggregator)
#   warn, crit     query_value turns yellow and red from here on, a timeseries gets a line at each. low = true turns the
#                  comparison around. The numbers are the monitors' own variables, so a red widget is an alert.
#   display        line (default), bars or area
#   text           a note's Markdown
#
# Colours are the project's: yellow from outside, blue our programs, green what is kept, pink people, gray the rest.

locals {
  # Every dashboard: its title, one line on what it answers, and its groups.
  dashboards = {
    app = {
      title       = "Argus · App"
      description = "The app step by step: the browser, requests, documents and streams in, records, clusters, taxonomies, agent runs, reviews, automations, answer tests, search and Ask, the relay."
      groups      = local.app_dashboard_groups
    }
    platform = {
      title       = "Argus · Platform"
      description = "Every managed component: the edge and what it reaches, tools for agents, uploads, jobs, Postgres and OpenSearch."
      groups      = local.platform_dashboard_groups
    }
    llm = {
      title       = "Argus · LLM Gateway"
      description = "Every model call: spend by step, model, tenant and payer, failures, speed, tokens and the prompt cache."
      groups      = local.llm_dashboard_groups
    }
    access = {
      title       = "Argus · Access"
      description = "Who gets in: sign-in checks, permission decisions, the copy of the policies in Verified Permissions, and refusals."
      groups      = local.access_dashboard_groups
    }
    runtime = {
      title       = "Argus · Runtime"
      description = "The processes themselves: requests, SQL and jobs as traced, goroutines, memory, garbage collection, containers and error logs."
      groups      = local.runtime_dashboard_groups
    }
    delivery = {
      title       = "Argus · Delivery"
      description = "How changes reach main in argus-knowledge-base and argus-platform: pull requests, tests, and what keeps failing."
      groups      = local.delivery_dashboard_groups
    }
  }

  all_groups = merge({ for k, d in local.dashboards : k => d.groups }, { overview = local.dashboard_groups })

  # Widgets with their queries written out as Datadog's query objects. Everything of unequal shape is kept as JSON text,
  # because Terraform wants one type on both sides of a conditional.
  widgets_read = { for dk, groups in local.all_groups : dk => [
    for g in groups : [
      for row in g.rows : [
        for w in row : {
          title   = try(w.title, "")
          kind    = try(w.kind, "timeseries")
          width   = w.w
          height  = try(w.h, try(w.kind, "") == "query_value" ? 2 : 3)
          display = try(w.display, "line")
          unit    = try(w.unit, null)
          text    = try(w.text, "")
          search  = try(w.search, "")
          formula = try(w.f, "q")
          marks   = [for m in [["warning", try(w.warn, null)], ["error", try(w.crit, null)]] : m if m[1] != null]
          low     = try(w.low, false)
          queries = try(w.events, null) != null ? jsonencode([{
            name        = "q"
            data_source = w.events.source
            search      = { query = w.events.search }
            indexes     = ["*"]
            compute = merge({ aggregation = try(w.events.agg, "count") },
            try({ metric = w.events.metric }, {}))
            group_by = [for facet in try(w.events.by, []) : {
              facet = facet
              limit = 10
              sort = merge({ aggregation = try(w.events.agg, "count"), order = "desc" },
              try({ metric = w.events.metric }, {}))
            }]
            }]) : jsonencode([for name, q in try(w.qs, { q = w.q }, {}) : {
            name        = name
            data_source = "metrics"
            query       = q
            aggregator = try(w.agg, strcontains(q, ".as_count()") ? "sum" : (
            startswith(q, "p") ? "percentile" : split(":", q)[0]))
          }])
        }
      ]
    ]
  ] }

  # A timeseries takes the queries without the aggregator, which only a single number needs.
  widget_definitions = { for dk, groups in local.widgets_read : dk => [
    for rows in groups : [
      for row in rows : [
        for w in row : jsondecode({
          timeseries = jsonencode({
            type          = "timeseries"
            title         = w.title
            show_legend   = true
            legend_layout = "auto"
            requests = [{
              response_format = "timeseries"
              queries         = [for q in jsondecode(w.queries) : { for k, v in q : k => v if k != "aggregator" }]
              formulas        = [{ formula = w.formula }]
              display_type    = w.display
            }]
            markers = [for m in w.marks : {
              value        = "y = ${m[1]}"
              display_type = "${m[0]} dashed"
              label        = m[0] == "error" ? " alerts " : " warns "
            }]
          })
          query_value = jsonencode(merge(w.unit == null ? {} : { custom_unit = w.unit }, {
            type      = "query_value"
            title     = w.title
            precision = 2
            autoscale = true
            requests = [{
              response_format = "scalar"
              queries         = jsondecode(w.queries)
              formulas        = [{ formula = w.formula }]
              # The first rule that fits wins, so red comes before yellow and green is the rest.
              conditional_formats = length(w.marks) == 0 ? [] : concat(
                [for m in reverse(w.marks) : {
                  comparator = w.low ? "<" : ">"
                  value      = m[1]
                  palette    = m[0] == "error" ? "white_on_red" : "white_on_yellow"
                }],
                [{
                  comparator = w.low ? ">=" : "<="
                  value      = w.marks[0][1]
                  palette    = "white_on_green"
                }]
              )
            }]
            timeseries_background = { type = "area" }
          }))
          toplist = jsonencode({
            type  = "toplist"
            title = w.title
            requests = [{
              response_format = "scalar"
              queries         = jsondecode(w.queries)
              formulas        = [{ formula = w.formula }]
              sort            = { count = 10, order_by = [{ type = "formula", index = 0, order = "desc" }] }
            }]
          })
          heatmap = jsonencode({
            type  = "heatmap"
            title = w.title
            requests = [{
              request_type = "histogram"
              query        = try({ for k, v in jsondecode(w.queries)[0] : k => v if k != "aggregator" }, null)
            }]
          })
          note = jsonencode({
            type             = "note"
            content          = w.text
            background_color = "transparent"
            font_size        = "14"
            text_align       = "left"
            vertical_align   = "top"
            show_tick        = false
            has_padding      = true
          })
          monitors = jsonencode({
            type                = "manage_status"
            title               = w.title
            summary_type        = "monitors"
            display_format      = "countsAndList"
            color_preference    = "background"
            hide_zero_counts    = true
            show_last_triggered = true
            show_priority       = true
            query               = w.search
            sort                = "status,asc"
          })
          slos = jsonencode({
            type  = "slo_list"
            title = w.title
            requests = [{
              request_type = "slo_list"
              query = {
                query_string = w.search
                limit        = 20
                sort         = [{ column = "status.error_budget_remaining", order = "asc" }]
              }
            }]
          })
          stream = jsonencode({
            type  = "list_stream"
            title = w.title
            requests = [{
              response_format = "event_list"
              columns = [
                { field = "status_line", width = "auto" }, { field = "timestamp", width = "auto" },
                { field = "service", width = "auto" }, { field = "content", width = "full" },
              ]
              query = { data_source = "logs_stream", query_string = w.search, indexes = [], storage = "hot" }
            }]
          })
        }[w.kind])
      ]
    ]
  ] }

  # Rows stack inside a group and groups stack down the page. A row is as tall as its tallest widget.
  row_heights = { for dk, groups in local.widgets_read : dk => [
    for rows in groups : [for row in rows : max([for w in row : w.height]...)]
  ] }

  dashboard_widgets = { for dk, groups in local.all_groups : dk => [
    for gi, g in groups : {
      definition = {
        type             = "group"
        title            = g.title
        layout_type      = "ordered"
        show_title       = true
        background_color = try(local.group_colors[g.color], "gray")
        widgets = flatten([
          for ri, row in local.widgets_read[dk][gi] : [
            for wi, w in row : {
              definition = local.widget_definitions[dk][gi][ri][wi]
              layout = {
                x      = sum(concat([0], [for before in slice(row, 0, wi) : before.width]))
                y      = sum(concat([0], slice(local.row_heights[dk][gi], 0, ri)))
                width  = w.width
                height = local.row_heights[dk][gi][ri]
              }
            }
          ]
        ])
      }
      layout = {
        x      = 0
        y      = sum(concat([0], [for above in slice(local.row_heights[dk], 0, gi) : 1 + sum(above)]))
        width  = 12
        height = 1 + sum(local.row_heights[dk][gi])
      }
    }
  ] }

  group_colors = { outside = "vivid_yellow", ours = "vivid_blue", kept = "vivid_green", people = "vivid_pink" }

  dashboard_frame = {
    layout_type = "ordered"
    reflow_type = "fixed"
    notify_list = []
    tags        = ["team:argus"]
    template_variables = [
      { name = "env", prefix = "env", available_values = [], defaults = [var.env] },
    ]
  }

  # The env filter of every widget. Data that has no env tag (Cloudflare, CI events) is not filtered.
  e = "env:$env.value"
}

resource "datadog_dashboard_json" "argus" {
  for_each = { for k, d in local.dashboards : k => d if var.manage_dashboard }

  dashboard = jsonencode(merge(local.dashboard_frame, {
    title       = each.value.title
    description = each.value.description
    widgets     = local.dashboard_widgets[each.key]
  }))

  lifecycle {
    precondition {
      condition     = !strcontains(jsonencode(local.dashboard_widgets[each.key]), ":null")
      error_message = "A widget of this dashboard has a null field, which Datadog refuses: leave the field out instead."
    }
  }
}

# The start page is on its own because it links to the others, whose addresses exist only once they do. The list goes in
# as the last step, as JSON text without its quotes, in place of the word DASHBOARD_LINKS.
resource "datadog_dashboard_json" "overview" {
  count = var.manage_dashboard ? 1 : 0

  dashboard = replace(
    jsonencode(merge(local.dashboard_frame, {
      title       = "Argus · Overview"
      description = "Start here: is everything up, what is it doing, and which dashboard answers the next question."
      widgets     = local.dashboard_widgets.overview
    })),
    "DASHBOARD_LINKS",
    trim(jsonencode(join("\n\n", concat(["**Where to look next**"], [
      for k in ["app", "llm", "access", "platform", "runtime", "delivery"] :
      "[${local.dashboards[k].title}](${datadog_dashboard_json.argus[k].url}): ${local.dashboard_questions[k]}"
    ]))), "\""),
  )

  lifecycle {
    precondition {
      condition     = !strcontains(jsonencode(local.dashboard_widgets.overview), ":null")
      error_message = "A widget of the overview has a null field, which Datadog refuses: leave the field out instead."
    }
  }
}
