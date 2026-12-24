// Package rum is Datadog's browser monitoring (Real User Monitoring) in the workbench: the script that goes into the
// head of the page, and nothing without an application id and a client token. Both are public by design. Typed input is
// masked, page text stays visible.
package rum

import (
	"cmp"
	"encoding/json"
)

// The European site of Datadog, and where its browser SDK is loaded from.
const (
	site = "datadoghq.eu"
	sdk  = "https://www.datadoghq-browser-agent.com/eu1/v7/datadog-rum.js"
)

// name calls a view by the screen in the hash of the address, such as /entities/? for one entity. The workbench is one
// page, so every view would be "/" otherwise.
const name = `c.beforeSend=function(e){var s=(e.view.url.split('#')[1]||'').split('?')[0].split('/').filter(Boolean);` +
	`if(s[0])e.view.name='/'+s[0]+(s.length>1?'/?':'')};`

// RUM names the application in Datadog that the sessions go to: the rum part of argus.yaml.
type RUM struct {
	ApplicationID string `yaml:"application_id"`
	ClientToken   string `yaml:"client_token"`
}

// Head is the HTML for the head of the workbench page in a deploy (dev without a name). The API is same-origin, so its
// traces join the session. The script is loaded with crossorigin, or the browser refuses to load the part that records
// session replays. The profiler shows where the page spends its time. It starts only when the page comes with the
// header Document-Policy: js-profiling, which the edge adds (edge/src/index.ts). The service is always argus-web, since
// DD_SERVICE is the name of the program that serves the page.
func (r RUM) Head(env, version string) string {
	if r.ApplicationID == "" || r.ClientToken == "" {
		return ""
	}
	cfg, err := json.Marshal(map[string]any{"applicationId": r.ApplicationID, "clientToken": r.ClientToken,
		"site": site, "service": "argus-web", "env": cmp.Or(env, "dev"), "version": version, "sessionSampleRate": 100,
		"sessionReplaySampleRate": 100, "profilingSampleRate": 100, "trackUserInteractions": true,
		"trackResources": true, "trackLongTasks": true, "defaultPrivacyLevel": "mask-user-input"})
	if err != nil {
		return ""
	}
	return `<script src="` + sdk + `" crossorigin></script>` +
		`<script>(function(c){c.allowedTracingUrls=[location.origin];` + name +
		`window.DD_RUM && window.DD_RUM.init(c);})(` + string(cfg) + `);</script>`
}
