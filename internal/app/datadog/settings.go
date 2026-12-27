// Package datadog is the Datadog sink of core's telemetry port, on by default (docs/pages/observability.html).
//
// It sends traces (requests, SQL, runs, searches, answers) with runtime metrics and the profiler, LLM Observability
// (runs and answers are workflows, searches are retrievals, model calls sit under them), the argus.* metrics and JSON
// logs that carry the trace. With a Datadog Agent everything goes through it. With a key (DD_API_KEY) and no address of
// an Agent, metrics, logs and LLM Observability go straight to Datadog, without traces and profiles. Only Datadog's own
// variables, which its Agent and tracer read too, are read here.
package datadog

import (
	"net"
	"os"
	"slices"
	"strings"
	"time"
)

// settings are how the sink works.
type settings struct {
	mode, site, key, env, service, version, mlApp, statsd string
	tracing, llmobs, logs, profiling, runtimeMetrics      bool
	gaugeEvery                                            time.Duration
}

// The two ways to reach Datadog.
const (
	agent     = "agent"
	agentless = "agentless"
)

// text reads a variable with a default.
func text(name, def string) string {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v
	}
	return def
}

// on reads a switch that is on unless it says otherwise.
func on(name string) bool {
	return !slices.Contains([]string{"0", "false", "no", "off"}, strings.ToLower(text(name, "1")))
}

// mode is how to reach Datadog, from what the environment offers.
func mode() string {
	has := text("DD_AGENT_HOST", "") != "" || text("DD_TRACE_AGENT_URL", "") != "" || text("DD_DOGSTATSD_URL", "") != ""
	if text("DD_API_KEY", "") != "" && !has {
		return agentless
	}
	return agent
}

// load reads the settings. The arguments name the process when DD_SERVICE, DD_VERSION and DD_ENV do not.
func load(service, version, env string) settings {
	s := settings{mode: mode(), site: text("DD_SITE", "datadoghq.eu"), key: text("DD_API_KEY", ""),
		env: text("DD_ENV", env), service: text("DD_SERVICE", service),
		version: text("DD_VERSION", version), mlApp: text("DD_LLMOBS_ML_APP", "argus"),
		statsd: text("DD_DOGSTATSD_URL", net.JoinHostPort(text("DD_AGENT_HOST", "localhost"),
			text("DD_DOGSTATSD_PORT", "8125"))),
		llmobs: true, logs: true, profiling: true, runtimeMetrics: on("DD_RUNTIME_METRICS_ENABLED"),
		gaugeEvery: time.Minute}
	s.tracing = s.mode == agent && on("DD_TRACE_ENABLED")
	return s
}

// tags are the tags of everything the process sends.
func (s settings) tags() []string {
	return []string{"env:" + s.env, "service:" + s.service, "version:" + s.version}
}
