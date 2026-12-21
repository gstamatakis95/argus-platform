# Datadog Software Catalog: the system `argus` and one entity per deployed component (api, worker, relay, edge), in the
# catalog's v3 schema (github.com/DataDog/schema, service-catalog/v3), with resource datadog_software_catalog
# (attribute `entity`, a YAML or JSON document).
# Adapted from the old argus repository's infra/datadog/terraform/catalog.tf.
#
# Entities are organisation-wide (an entity has no env), so exactly one state may own them: the state of
# `catalog_env` (default dev, the only environment so far; set it to prod once prod exists). Every other environment
# leaves it alone, so no two states create the same entity. The distribution percentiles (integrations.tf) follow it. The old argus entities (argus-engine, -ingester, -lake, -backfill, -gateway, -web) were archived on
# 2026-12-21 and the old system definition deleted; the system name `argus` is reused here.
#
# Links point at the repository's docs and at Datadog searches by `service:` tag. Owner is a team handle, never a
# person's e-mail, because the repository will be open-sourced.

variable "manage_catalog" {
  description = "Create the organisation-wide objects (Software Catalog, percentiles; null: when env is catalog_env)."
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
  default     = "https://github.com/gstamatakis95/argus"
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

  # Shared by every Python service: the core library and the workspace lockfile.
  catalog_python_shared = ["core/src/**", "pyproject.toml", "uv.lock"]

  catalog_services = {
    (local.services.edge) = {
      display     = "Argus edge"
      description = "Cloudflare Worker: UI assets, auth, rate limits, change tap and queue buffer; proxies to the API."
      tier        = "1"
      type        = "web"
      languages   = ["js"]
      depends_on  = ["service:${local.services.api}"]
      paths       = ["platform/edge/**"]
      docs        = "platform/edge/README.md"
    }
    (local.services.api) = {
      display     = "Argus API"
      description = "Python HTTP API, MCP agent tools and the review workbench backend, on the k3s node."
      tier        = "1"
      type        = "http"
      languages   = ["python"]
      depends_on  = []
      paths = concat(
        ["platform/src/ontoplatform/api/**", "platform/src/ontoplatform/adapters/**"], local.catalog_python_shared,
      )
      docs = "docs/24-core-and-platform.md"
    }
    (local.services.worker) = {
      display     = "Argus worker"
      description = "Pulls change events from the edge queue and runs extraction (XBRL, Claude) into Postgres."
      tier        = "2"
      type        = "custom"
      languages   = ["python"]
      depends_on  = ["service:${local.services.edge}"]
      paths = concat(
        ["platform/src/ontoplatform/ingest/**", "platform/src/ontoplatform/adapters/**"], local.catalog_python_shared,
      )
      docs = "docs/26-edgar-live-demo.md"
    }
    (local.services.relay) = {
      display     = "Argus relay"
      description = "Follows the Postgres version log (transactional outbox) and indexes it into OpenSearch."
      tier        = "2"
      type        = "custom"
      languages   = ["python"]
      depends_on  = []
      paths       = concat(["platform/src/ontoplatform/adapters/**"], local.catalog_python_shared)
      docs        = "docs/24-core-and-platform.md"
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
      description = "Agent-built bitemporal knowledge graph with human-in-the-loop review; live demo on SEC EDGAR."
      owner       = local.catalog_owner
      tags        = ["team:argus"]
      links = concat(
        [
          { name = "Repository", type = "repo", provider = "GitHub", url = var.repository_url },
          {
            name     = "Design overview"
            type     = "doc"
            provider = "GitHub"
            url      = "${local.catalog_docs_url}/docs/00-design-overview.md"
          },
          {
            name     = "Core and platform"
            type     = "doc"
            provider = "GitHub"
            url      = "${local.catalog_docs_url}/docs/24-core-and-platform.md"
          },
        ],
        local.catalog_dashboard_links,
      )
    }
    spec = {
      lifecycle  = "experimental"
      tier       = "1"
      components = [for name in keys(local.catalog_services) : "service:${name}"]
    }
    datadog = {
      codeLocations = [{ repositoryURL = var.repository_url, paths = ["**"] }]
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
      codeLocations = [{ repositoryURL = var.repository_url, paths = each.value.paths }]
    }
  })
}

output "catalog_entities" {
  description = "Software Catalog entity references this state owns."
  value = concat(
    [for s in datadog_software_catalog.system : "system:argus"],
    [for k, _ in datadog_software_catalog.service : "service:${k}"],
  )
}
