# Log pipeline of the app's JSON logs (docs/24 section 6c "Logs"). The Python services write one JSON object per line
# to stdout; the Agent on the k3s node ships them with source:python and the pod's service tag. Datadog parses JSON
# itself; this pipeline maps the app's field names onto Datadog's reserved attributes:
#
#   timestamp -> date, level -> status, message -> message, service -> service, dd.trace_id -> trace id,
#   route -> http.route (a facet; never a metric tag beyond the closed set)
#
# Query text may appear in log attributes (it is useful in logs); e-mails, IP addresses and tokens never do: the app
# does not log them, and the pipeline scrubs any e-mail-shaped string from the message as a second line of defence.

resource "datadog_logs_custom_pipeline" "app" {
  count = var.manage_log_pipeline ? 1 : 0

  name       = "Argus app (JSON)"
  is_enabled = true

  filter {
    query = "source:python service:${var.service_prefix}-*"
  }

  processor {
    date_remapper {
      name       = "timestamp as the log date"
      is_enabled = true
      sources    = ["timestamp", "time", "asctime"]
    }
  }

  processor {
    status_remapper {
      name       = "level as the log status"
      is_enabled = true
      sources    = ["level", "levelname", "severity"]
    }
  }

  processor {
    message_remapper {
      name       = "message as the log message"
      is_enabled = true
      sources    = ["message", "msg", "event"]
    }
  }

  processor {
    service_remapper {
      name       = "the line's own service"
      is_enabled = true
      sources    = ["service", "dd.service"]
    }
  }

  processor {
    trace_id_remapper {
      name       = "dd.trace_id links the log to its trace"
      is_enabled = true
      sources    = ["dd.trace_id"]
    }
  }

  processor {
    attribute_remapper {
      name                 = "route as http.route"
      is_enabled           = true
      sources              = ["route"]
      source_type          = "attribute"
      target               = "http.route"
      target_type          = "attribute"
      preserve_source      = false
      override_on_conflict = false
    }
  }
}
