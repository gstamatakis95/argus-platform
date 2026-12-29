# Datadog Software Catalog: the system `argus`, one service per deployed program (web, edge, api, worker, relay, migrate)
# and one datastore per store they keep data in (Postgres, OpenSearch, the uploads bucket), in the catalog's v3 schema
# (github.com/DataDog/schema, service-catalog/v3), with resource datadog_software_catalog (attribute `entity`, a YAML or
# JSON document).
#
# `depends_on` says what a program calls at run time. Change it here in the same pull request that changes the wiring in
# cmd/argus-platform or edge/src, and take a program out when it is gone.
#
# Entities are organisation-wide (an entity has no env), so exactly one state may own them: the state of
# `catalog_env` (default dev, the only environment so far. Set it to prod once prod exists). Every other environment
# leaves it alone, so no two states create the same entity. The distribution percentiles (integrations.tf) follow it.
#
# Links point at the repository's docs and at Datadog searches by `service:` tag. Owner is a team handle, never a
# person's e-mail, because the repository is public.

variable "manage_catalog" {
  description = "Create the organisation-wide objects (Software Catalog, percentiles). Null: when env is catalog_env."
  type        = bool
  default     = null
}

variable "catalog_env" {
  description = "The one environment whose state owns the organisation-wide objects."
  type        = string
  default     = "dev"
}

variable "repository_url" {
  description = "URL of the repository the catalog links to (the OIDC trust uses the same repo-name variable)."
  type        = string
  default     = "https://github.com/gstamatakis95/argus-platform"
}

variable "core_repository_url" {
  description = "URL of argus-knowledge-base, which holds most of the code the programs run (go.mod pins the commit)."
  type        = string
  default     = "https://github.com/gstamatakis95/argus-knowledge-base"
}

locals {
  manage_catalog   = coalesce(var.manage_catalog, var.env == var.catalog_env)
  catalog_docs_url = "${var.repository_url}/blob/main"
  catalog_app_url  = "https://app.${var.datadog_site}"
  catalog_owner    = "argus"

  catalog_dashboard_links = local.manage_catalog && var.manage_dashboard ? [{
    name = "Argus · Overview"
    type = "dashboard"
    url  = "${local.catalog_app_url}${datadog_dashboard_json.overview[0].url}"
  }] : []

  # Shared by every process of the app image: go.mod pins argus-knowledge-base.
  catalog_app_shared = [
    "cmd/argus-platform/**", "go.mod", "go.sum", "internal/app/config/**", "internal/app/database/**",
    "internal/app/datadog/**", "internal/app/metrics/**",
  ]
  catalog_core_shared = ["server/**", "internal/**", "ports/**"]

  # The stores, by the short name `depends_on` uses.
  catalog_stores = {
    for k, name in { postgres = "postgres", search = "opensearch", uploads = "uploads" } :
    k => "${var.service_prefix}-${name}"
  }
  catalog_store_refs = { for k, name in local.catalog_stores : k => "datastore:${name}" }

  catalog_datastores = {
    (local.catalog_stores.postgres) = {
      display     = "Argus Postgres"
      description = "RDS for PostgreSQL. Holds everything argus knows, people and rights, and the jobs table, which is the queue."
      tier        = "1"
      type        = "postgres"
      link = {
        name = "Database Monitoring"
        url  = "${local.catalog_app_url}/databases"
      }
    }
    (local.catalog_stores.search) = {
      display     = "Argus OpenSearch"
      description = "The search documents, a copy the relay makes from Postgres. It can be built again at any time."
      tier        = "2"
      type        = "opensearch"
      link = {
        name = "Metrics"
        url  = "${local.catalog_app_url}/metric/summary?filter=elasticsearch"
      }
    }
    (local.catalog_stores.uploads) = {
      display     = "Argus uploads"
      description = "The S3 bucket for files people drop into the workbench. The worker reads them, S3 deletes them after 30 days."
      tier        = "2"
      type        = "s3"
      link = {
        name = "Metrics"
        url  = "${local.catalog_app_url}/metric/summary?filter=aws.s3"
      }
    }
  }

  catalog_services = {
    (local.services.web) = {
      display     = "Argus workbench"
      description = "The workbench in people's browsers, watched by Real User Monitoring. Its files are argus-knowledge-base's, the edge serves them."
      tier        = "2"
      type        = "web"
      languages   = ["js"]
      depends_on  = ["service:${local.services.edge}"]
      paths       = ["tools/workbench/**"]
      core_paths  = ["workbench/**"]
      docs        = "docs/pages/observability.html"
    }
    (local.services.edge) = {
      display     = "Argus edge"
      description = "Cloudflare Worker: serves the workbench, checks the sign-in, limits rates and passes the rest to the API through the tunnel. Its Wikipedia tap files jobs on the API."
      tier        = "1"
      type        = "web"
      languages   = ["js"]
      depends_on  = ["service:${local.services.api}"]
      paths       = ["edge/**"]
      core_paths  = []
      docs        = "edge/README.md"
    }
    (local.services.api) = {
      display     = "Argus API"
      description = "The HTTP and gRPC API, the tools for agents (MCP), people and rights, and the backend of the workbench, on the k3s node."
      tier        = "1"
      type        = "http"
      languages   = ["go"]
      depends_on  = values(local.catalog_store_refs)
      core_paths  = local.catalog_core_shared
      paths = concat(
        [
          "internal/app/agents/**", "internal/app/objects/**",
          "internal/app/gate/**", "internal/app/cognito/**", "internal/app/cedar/**", "internal/app/uploads/**",
          "internal/app/opensearch/**",
        ],
        local.catalog_app_shared,
      )
      docs = "docs/pages/hosting.html"
    }
    (local.services.worker) = {
      display     = "Argus worker"
      description = "Claims jobs from the jobs table in Postgres (dropped files, samples, Wikipedia events), reads and runs extraction."
      tier        = "2"
      type        = "custom"
      languages   = ["go"]
      depends_on  = values(local.catalog_store_refs)
      core_paths  = local.catalog_core_shared
      paths = concat(
        ["internal/app/work/**", "internal/app/objects/**", "internal/app/opensearch/**"], local.catalog_app_shared,
      )
      docs = "docs/pages/hosting.html"
    }
    (local.services.relay) = {
      display     = "Argus relay"
      description = "Follows the Postgres version log (transactional outbox) and indexes it into OpenSearch."
      tier        = "2"
      type        = "custom"
      languages   = ["go"]
      depends_on  = [local.catalog_store_refs.postgres, local.catalog_store_refs.search]
      core_paths  = local.catalog_core_shared
      paths       = concat(["internal/app/opensearch/**"], local.catalog_app_shared)
      docs        = "docs/pages/hosting.html"
    }
    "${var.service_prefix}-migrate" = {
      display     = "Argus migrate"
      description = "Runs once in every deploy, before the programs start: creates and upgrades the tables and the search indexes."
      tier        = "3"
      type        = "custom"
      languages   = ["go"]
      depends_on  = [local.catalog_store_refs.postgres, local.catalog_store_refs.search]
      core_paths  = local.catalog_core_shared
      paths       = concat(["internal/app/opensearch/**"], local.catalog_app_shared)
      docs        = "docs/pages/hosting.html"
    }
  }
}

resource "datadog_software_catalog" "system" {
  count = local.manage_catalog ? 1 : 0

  entity = jsonencode({
    apiVersion = "v3"
    kind       = "system"
    metadata = {
      name        = "argus"
      displayName = "Argus"
      description = "Agent-built bitemporal knowledge graph with human-in-the-loop review."
      owner       = local.catalog_owner
      tags        = ["team:argus"]
      links = concat(
        [
          { name = "Repository", type = "repo", provider = "GitHub", url = var.repository_url },
          { name = "Core repository", type = "repo", provider = "GitHub", url = var.core_repository_url },
          {
            name     = "Design overview"
            type     = "doc"
            provider = "GitHub"
            url      = "${local.catalog_docs_url}/docs/pages/overview.html"
          },
          {
            name     = "Core and platform"
            type     = "doc"
            provider = "GitHub"
            url      = "${local.catalog_docs_url}/docs/pages/hosting.html"
          },
        ],
        local.catalog_dashboard_links,
      )
    }
    spec = {
      lifecycle = "experimental"
      tier      = "1"
      components = concat(
        [for name in keys(local.catalog_services) : "service:${name}"], values(local.catalog_store_refs),
      )
    }
    datadog = {
      codeLocations = [
        { repositoryURL = var.repository_url, paths = ["**"] },
        { repositoryURL = var.core_repository_url, paths = ["**"] },
      ]
    }
  })
}

resource "datadog_software_catalog" "service" {
  for_each = local.manage_catalog ? local.catalog_services : {}

  entity = jsonencode({
    apiVersion = "v3"
    kind       = "service"
    metadata = {
      name        = each.key
      displayName = each.value.display
      description = each.value.description
      owner       = local.catalog_owner
      tags        = ["team:argus"]
      links = concat(
        [
          { name = "Source", type = "repo", provider = "GitHub", url = var.repository_url },
          { name = "Docs", type = "doc", provider = "GitHub", url = "${local.catalog_docs_url}/${each.value.docs}" },
          {
            name = "Monitors"
            type = "other"
            url  = "${local.catalog_app_url}/monitors/manage?q=${urlencode("service:${each.key} team:argus")}"
          },
        ],
        local.catalog_dashboard_links,
      )
    }
    spec = {
      lifecycle   = "experimental"
      tier        = each.value.tier
      type        = each.value.type
      languages   = each.value.languages
      dependsOn   = each.value.depends_on
      componentOf = ["system:argus"]
    }
    datadog = {
      codeLocations = concat(
        [{ repositoryURL = var.repository_url, paths = each.value.paths }],
        [for p in [each.value.core_paths] : { repositoryURL = var.core_repository_url, paths = p } if length(p) > 0],
      )
    }
  })
}

resource "datadog_software_catalog" "datastore" {
  for_each = local.manage_catalog ? local.catalog_datastores : {}

  entity = jsonencode({
    apiVersion = "v3"
    kind       = "datastore"
    metadata = {
      name        = each.key
      displayName = each.value.display
      description = each.value.description
      owner       = local.catalog_owner
      tags        = ["team:argus"]
      links = concat(
        [
          { name = "Docs", type = "doc", provider = "GitHub", url = "${local.catalog_docs_url}/docs/pages/hosting.html" },
          { name = each.value.link.name, type = "other", url = each.value.link.url },
        ],
        local.catalog_dashboard_links,
      )
    }
    spec = {
      lifecycle   = "experimental"
      tier        = each.value.tier
      type        = each.value.type
      componentOf = ["system:argus"]
    }
  })
}

output "catalog_entities" {
  description = "Software Catalog entity references this state owns."
  value = concat(
    [for s in datadog_software_catalog.system : "system:argus"],
    [for k, _ in datadog_software_catalog.service : "service:${k}"],
    [for k, _ in datadog_software_catalog.datastore : "datastore:${k}"],
  )
}
