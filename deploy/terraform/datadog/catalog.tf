# Datadog Software Catalog: the system `argus` and one entity per deployed component (web, api, worker, relay, edge, access), in the
# catalog's v3 schema (github.com/DataDog/schema, service-catalog/v3), with resource datadog_software_catalog
# (attribute `entity`, a YAML or JSON document).
# Adapted from the old argus repository's infra/datadog/terraform/catalog.tf.
#
# Entities are organisation-wide (an entity has no env), so exactly one state may own them: the state of
# `catalog_env` (default dev, the only environment so far. Set it to prod once prod exists). Every other environment
# leaves it alone, so no two states create the same entity. The distribution percentiles (integrations.tf) follow it. The old argus entities (argus-engine, -ingester, -lake, -backfill, -gateway, -web) were archived on
# 2026-12-21 and the old system definition deleted. The system name `argus` is reused here.
#
# Links point at the repository's docs and at Datadog searches by `service:` tag. Owner is a team handle, never a
# person's e-mail, because the repository will be open-sourced.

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

  # Shared by every process of the app image: go.mod pins argus-core.
  catalog_app_shared = ["cmd/argus-platform/**", "go.mod", "go.sum", "internal/app/config/**", "internal/app/datadog/**"]

  catalog_services = {
    (local.services.web) = {
      display     = "Argus workbench"
      description = "The workbench in people's browsers, watched by Real User Monitoring. Its files are argus-core's, the edge serves them."
      tier        = "2"
      type        = "web"
      languages   = ["js"]
      depends_on  = ["service:${local.services.edge}"]
      paths       = ["tools/workbench/**"]
      docs        = "docs/observability.md"
    }
    (local.services.edge) = {
      display     = "Argus edge"
      description = "Cloudflare Worker: UI assets, auth, rate limits, change tap (files jobs on the API). Proxies to the API."
      tier        = "1"
      type        = "web"
      languages   = ["js"]
      depends_on  = ["service:${local.services.api}"]
      paths       = ["edge/**"]
      docs        = "edge/README.md"
    }
    (local.services.api) = {
      display     = "Argus API"
      description = "The HTTP and gRPC API, MCP agent tools and the review workbench backend, on the k3s node."
      tier        = "1"
      type        = "http"
      languages   = ["go"]
      depends_on  = []
      paths = concat(
        ["internal/app/gate/**", "internal/app/uploads/**", "internal/app/opensearch/**"], local.catalog_app_shared,
      )
      docs = "docs/hosting.md"
    }
    (local.services.worker) = {
      display     = "Argus worker"
      description = "Claims jobs from the Postgres jobs table (uploads from S3, tap events) and runs extraction."
      tier        = "2"
      type        = "custom"
      languages   = ["go"]
      depends_on  = ["service:${local.services.edge}"]
      paths = concat(
        ["internal/app/work/**", "internal/app/objects/**"], local.catalog_app_shared,
      )
      docs = "docs/hosting.md"
    }
    (local.services.relay) = {
      display     = "Argus relay"
      description = "Follows the Postgres version log (transactional outbox) and indexes it into OpenSearch."
      tier        = "2"
      type        = "custom"
      languages   = ["go"]
      depends_on  = []
      paths       = concat(["internal/app/opensearch/**"], local.catalog_app_shared)
      docs        = "docs/hosting.md"
    }
    (local.services.access) = {
      display     = "Argus access"
      description = "Teams, groups, invites and permissions: decides who may do what, and copies the policies to Verified Permissions."
      tier        = "1"
      type        = "grpc"
      languages   = ["go"]
      depends_on  = []
      paths       = ["cmd/argus-access/**", "internal/access/**", "go.mod", "go.sum"]
      docs        = "docs/access.md"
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
          {
            name     = "Design overview"
            type     = "doc"
            provider = "GitHub"
            url      = "${local.catalog_docs_url}/docs/overview.md"
          },
          {
            name     = "Core and platform"
            type     = "doc"
            provider = "GitHub"
            url      = "${local.catalog_docs_url}/docs/hosting.md"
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
