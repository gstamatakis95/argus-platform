// Package metrics adds the platform's own metrics to core's closed catalogue. Each one has a widget or a monitor in
// deploy/terraform/datadog, which a test checks. A metric never carries query text, titles or user data, and a tenant
// only where it is about spend: a thousand tenants would be a thousand series per metric.
package metrics

import (
	"maps"

	"github.com/gstamatakis95/argus-core/ports/telemetry"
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
		Description: "1 when the edge got an answer from the app or the access service through the tunnel, else 0"},
	"argus.edge.origin_seconds": {Kind: "gauge", Unit: "second", Tags: []string{"target"},
		Description: "Time that answer took, from the edge and back"},
	"argus.access.requests": {Kind: "count", Unit: "request", Tags: []string{"method", "code"},
		Description: "Calls of the access service by method and answer"},
	"argus.access.latency": {Kind: "histogram", Unit: "second", Tags: []string{"method"},
		Description: "Time the access service took to answer a call"},
	"argus.access.decisions": {Kind: "count", Unit: "decision", Tags: []string{"engine", "outcome"},
		Description: "Permission decisions by engine and outcome (allow, deny, error)"},
	"argus.access.decision.latency": {Kind: "histogram", Unit: "second", Tags: []string{"engine"},
		Description: "Time an engine took to decide"},
	"argus.access.engine_errors": {Kind: "count", Unit: "error", Tags: []string{},
		Description: "Decisions Verified Permissions could not make, answered with cedar-go"},
	"argus.access.policy_changes": {Kind: "count", Unit: "change", Tags: []string{"op", "outcome"},
		Description: "Policy changes sent to Verified Permissions"},
	"argus.access.outbox.pending": {Kind: "gauge", Unit: "change", Tags: []string{},
		Description: "Policy changes waiting for Verified Permissions"},
	"argus.access.outbox.oldest_age_seconds": {Kind: "gauge", Unit: "second", Tags: []string{},
		Description: "Age of the oldest waiting policy change"},
}

// init adds them to the catalogue.
func init() {
	maps.Copy(telemetry.Metrics, platform)
}
