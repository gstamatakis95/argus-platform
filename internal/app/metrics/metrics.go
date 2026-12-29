// Package metrics adds the platform's own metrics to core's closed catalogue. Each one has a widget or a monitor in
// deploy/terraform/datadog, which a test checks. A metric never carries query text, titles or user data, and a tenant
// only where it is about spend: a thousand tenants would be a thousand series per metric.
package metrics

import (
	"maps"

	"github.com/gstamatakis95/argus-knowledge-base/ports/telemetry"
)

// platform are the metrics only the platform sends.
var platform = map[string]telemetry.Metric{
	"argus.jobs.depth": {Kind: "gauge", Unit: "job", Tags: []string{"state"},
		Description: "Jobs in the table by state"},
	"argus.jobs.oldest_age_seconds": {Kind: "gauge", Unit: "second", Tags: []string{"state"},
		Description: "Age of the oldest job in each state (ready: since it became claimable)"},
	"argus.jobs.finished": {Kind: "count", Unit: "job", Tags: []string{"kind", "outcome"},
		Description: "Job runs by kind and how they ended (done, retry, dead, lost)"},
	"argus.jobs.duration": {Kind: "histogram", Unit: "second", Tags: []string{"kind"},
		Description: "Time a handler spent on one job"},
	"argus.uploads.completions": {Kind: "count", Unit: "upload", Tags: []string{"outcome"},
		Description: "Upload completions the API checked against S3"},
	"argus.edge.origin_up": {Kind: "gauge", Unit: "", Tags: []string{"target"},
		Description: "1 when the edge got an answer from the app through the tunnel, else 0"},
	"argus.edge.origin_seconds": {Kind: "gauge", Unit: "second", Tags: []string{"target"},
		Description: "Time that answer took, from the edge and back"},
	"argus.access.engine_errors": {Kind: "count", Unit: "error", Tags: []string{},
		Description: "Decisions Verified Permissions could not make, answered with cedar-go"},
}

// init adds them to the catalogue.
func init() {
	maps.Copy(telemetry.Metrics, platform)
}
