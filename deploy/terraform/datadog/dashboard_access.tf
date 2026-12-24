# "Argus · Access": who gets in and what they may do. argus.auth.* is the gate and the sign-in, argus.access.* core's work
# on people and rights, aws.cognito.* the sign-in itself. No widget names a person: that is the audit log's job, in the app.

locals {
  access_dashboard_groups = [
    {
      title = "At a glance"
      rows = [[
        {
          title = "Requests refused at the gate (%)", kind = "query_value", w = 3, unit = "%"
          qs = {
            no  = "sum:argus.auth.requests{${local.e},outcome:refused}.as_count()"
            all = "sum:argus.auth.requests{${local.e}}.as_count()"
          }
          f = "100 * default_zero(no) / all"
        },
        {
          title = "Permission questions answered no (%)", kind = "query_value", w = 3, unit = "%"
          qs = {
            no  = "sum:argus.access.decisions{${local.e},outcome:deny}.as_count()"
            all = "sum:argus.access.decisions{${local.e}}.as_count()"
          }
          f = "100 * default_zero(no) / all"
        },
        {
          title = "The two engines disagreed", kind = "query_value", w = 3, crit = 0
          q     = "sum:argus.access.decisions{${local.e},engine:drift}.as_count()"
        },
        {
          title = "Oldest policy change not copied yet (s)", kind = "query_value", w = 3, unit = "s"
          q     = "max:argus.access.outbox.oldest_age_seconds{${local.e}}"
          crit  = var.access_outbox_age_critical_s
        },
      ]]
    },
    {
      title = "At the door", color = "outside"
      rows = [
        [
          {
            title = "Sign-in checks by result", w = 4, display = "bars"
            q     = "sum:argus.auth.requests{${local.e}} by {outcome}.as_count()"
          },
          {
            title = "Sign-in checks by kind of token", w = 4, display = "bars"
            q     = "sum:argus.auth.requests{${local.e}} by {method}.as_count()"
          },
          {
            title = "Refused at the edge for too many requests", w = 4, display = "bars"
            q     = "sum:argus.edge.rate_limited{${local.e}} by {route}.as_count()"
          },
        ],
        [
          {
            title = "Google sign-ins", w = 3, display = "bars"
            q     = "sum:aws.cognito.federation_successes{*}.as_count()"
          },
          {
            title = "Sessions renewed", w = 3, display = "bars"
            q     = "sum:aws.cognito.token_refresh_successes{*}.as_count()"
          },
          {
            title = "Sign-ins slowed down by AWS", w = 3, display = "bars"
            q     = "sum:aws.cognito.federation_throttles{*}.as_count()"
          },
          {
            title = "Turnstile checks by result", w = 3, display = "bars"
            q     = "sum:argus.edge.turnstile{${local.e}} by {outcome}.as_count()"
          },
        ],
      ]
    },
    {
      title = "What people may do", color = "people"
      rows = [
        [
          {
            title = "Decisions by result", w = 4, display = "bars"
            q     = "sum:argus.access.decisions{${local.e}} by {outcome}.as_count()"
          },
          {
            title = "Decisions by engine", w = 4, display = "bars"
            q     = "sum:argus.access.decisions{${local.e}} by {engine}.as_count()"
          },
          {
            title = "Time to decide, slowest 5% (s)", w = 4
            q     = "p95:argus.access.decision.latency{${local.e}} by {engine}"
          },
        ],
        [
          {
            title = "What people do most", kind = "toplist", w = 4
            q     = "sum:argus.access.requests{${local.e}} by {method}.as_count()"
          },
          {
            title = "Calls by answer", w = 4, display = "bars"
            q     = "sum:argus.access.requests{${local.e}} by {code}.as_count()"
          },
          { title = "Call time, slowest 5% (s)", q = "p95:argus.access.latency{${local.e}} by {method}", w = 4 },
        ],
      ]
    },
    {
      title = "The copy of the policies in Verified Permissions", color = "kept"
      rows = [[
        { title = "Changes waiting", q = "max:argus.access.outbox.pending{${local.e}}", w = 3 },
        { title = "Oldest change waiting (s)", w = 3
          q     = "max:argus.access.outbox.oldest_age_seconds{${local.e}}"
          crit  = var.access_outbox_age_critical_s
        },
        {
          title = "Changes sent by result", w = 3, display = "bars"
          q     = "sum:argus.access.policy_changes{${local.e}} by {op,outcome}.as_count()"
        },
        {
          title = "Verified Permissions did not answer", w = 3, display = "bars"
          q     = "sum:argus.access.engine_errors{${local.e}}.as_count()"
        },
      ]]
    },
    {
      title = "Latest warnings"
      rows = [[
        { title  = "Warnings and errors about people, rights and sign-in", kind = "stream", w = 12, h = 4
          search = "service:${local.services.api} status:(error OR warn) (access OR permissions OR signing) ${local.e}"
        },
      ]]
    },
  ]
}
