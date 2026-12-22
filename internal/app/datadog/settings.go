// Package datadog is the Datadog sink of core's telemetry port, on by default (docs/observability.md).
//
// It sends traces (requests, SQL, runs, searches, answers) with runtime metrics and the profiler, LLM Observability
// (runs and answers are workflows, searches are retrievals, model calls sit under them), the argus.* metrics and JSON
// logs that carry the trace. ARGUS_DD_MODE says how. With agent, everything goes through a Datadog Agent. With
// agentless, metrics, logs and LLM Observability go straight to Datadog with DD_API_KEY, without traces and profiles.
// With auto, it is agentless when there is a key and no Agent address. Keys come from the environment only.
package datadog

import (
	"errors"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

// settings are the sink's environment variables.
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

// mode is how to reach Datadog, from ARGUS_DD_MODE and what the environment offers.
func mode() string {
	if m := strings.ToLower(text("ARGUS_DD_MODE", "auto")); m == agent || m == agentless {
		return m
	}
	has := text("DD_AGENT_HOST", "") != "" || text("DD_TRACE_AGENT_URL", "") != "" || text("DD_DOGSTATSD_URL", "") != ""
	if text("DD_API_KEY", "") != "" && !has {
		return agentless
	}
	return agent
}

// load reads the settings. The arguments service and version name the process when DD_SERVICE and DD_VERSION do not.
func load(service, version string) (settings, error) {
	s := settings{mode: mode(), site: text("DD_SITE", "datadoghq.eu"), key: text("DD_API_KEY", ""),
		env: text("DD_ENV", text("ARGUS_ENV", "local")), service: text("DD_SERVICE", service),
		version: text("DD_VERSION", version), mlApp: text("DD_LLMOBS_ML_APP", "argus"),
		statsd: text("DD_DOGSTATSD_URL", net.JoinHostPort(text("DD_AGENT_HOST", "localhost"),
			text("DD_DOGSTATSD_PORT", "8125"))),
		llmobs: on("ARGUS_DD_LLMOBS"), logs: on("ARGUS_DD_LOGS"), profiling: on("ARGUS_DD_PROFILING"),
		runtimeMetrics: on("DD_RUNTIME_METRICS_ENABLED"), gaugeEvery: time.Minute}
	s.tracing = s.mode == agent && on("DD_TRACE_ENABLED")
	if v, err := strconv.ParseFloat(text("ARGUS_DD_GAUGE_INTERVAL_S", "60"), 64); err == nil && v > 0 {
		s.gaugeEvery = time.Duration(v * float64(time.Second))
	}
	if s.mode == agentless && s.key == "" {
		return s, errors.New("ARGUS_DD_MODE=agentless needs DD_API_KEY")
	}
	return s, nil
}

// tags are the tags of everything the process sends.
func (s settings) tags() []string {
	return []string{"env:" + s.env, "service:" + s.service, "version:" + s.version}
}
