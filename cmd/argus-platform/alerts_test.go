// Tests of whose alerts a request reaches through the whole platform: a person has their own box, whatever name the
// workbench sends, and a machine says whom it acts for. A visitor has none once people must be signed in.

package main

import (
	"net/http"
	"testing"
)

const (
	prefsPath = "/ui/team/alerts/prefs"
	alertsRPC = "/argus.alerts.v1.AlertsService/"
)

// TestPeopleReachTheirOwnAlerts lets two people of one workspace set preferences while each names the other.
func TestPeopleReachTheirOwnAlerts(t *testing.T) {
	p := launch(t)
	as := func(who, actor string) []string {
		return []string{"x-argus-edge-auth", "edge", "x-argus-user-token", who, "x-argus-tenant", "acme",
			"x-argus-actor", actor, "content-type", "application/json"}
	}
	put := map[string]any{"soon_days": 9}
	if code, got := p.call("PUT", prefsPath, put, as("ada", "bob%40example.com")...); code != http.StatusOK {
		t.Fatalf("ada: %d %v", code, got)
	}
	for who, want := range map[string]bool{"ada": true, "bob": false} {
		for _, actor := range []string{"ada%40example.com", "bob%40example.com", "Vera", ""} {
			code, got := p.call("GET", prefsPath, nil, as(who, actor)...)
			if code != http.StatusOK || (got["soon_days"] == 9.0) != want {
				t.Errorf("%s as %q: %d %v", who, actor, code, got)
			}
		}
		code, got := p.call("GET", "/ui/team/me", nil, as(who, "Vera")...)
		if code != http.StatusOK || got["name"] != who+"@example.com" {
			t.Errorf("%s is shown as %v: %d", who, got["name"], code)
		}
		if code, got = p.call("POST", "/ui/team/pulse", map[string]any{"route": "#/inbox"}, as(who, "Vera")...); code !=
			http.StatusOK {
			t.Errorf("the bell of %s: %d %v", who, code, got)
		}
	}
	for _, c := range []struct {
		who, member string
		want        int
	}{
		{"bob", "", 200}, {"bob", "Bob@Example.com", 200}, {"bob", "ada@example.com", 403}, {"bob", "Vera", 403},
		{"ada", "bob@example.com", 403},
	} {
		code, got := p.call("POST", alertsRPC+"GetPrefs", map[string]any{"memberId": c.member}, as(c.who, "Vera")...)
		if code != c.want || c.want == 200 && got["soonDays"] == 9.0 {
			t.Errorf("%s asks for %q over RPC: %d %v, want %d", c.who, c.member, code, got, c.want)
		}
	}
}

// TestVisitorsAndMachines asks for the alerts of Vera with the edge's secret alone, and as a machine that proves it is
// one, when people must be signed in. Everything else stays open to a visitor.
func TestVisitorsAndMachines(t *testing.T) {
	p := launch(t, "ARGUS_REQUIRE_SIGN_IN", "1")
	asked := []string{"x-argus-actor", "Vera", "content-type", "application/json"}
	for name, c := range map[string]struct {
		headers []string
		want    int
	}{
		"a visitor":                 {[]string{"x-argus-edge-auth", "edge"}, 403},
		"a visitor with some token": {[]string{"x-argus-edge-auth", "edge", "authorization", "Bearer no"}, 403},
		"a machine at the edge":     {[]string{"x-argus-edge-auth", "edge", "x-argus-edge-caller", "machine"}, 200},
		"a machine":                 {[]string{"authorization", "Bearer tok"}, 200},
	} {
		h := append(c.headers, asked...)
		for _, path := range []string{prefsPath, "/ui/team/alerts", "/ui/team/inbox"} {
			if code, got := p.call("GET", path, nil, h...); code != c.want {
				t.Errorf("%s on %s: %d %v, want %d", name, path, code, got, c.want)
			}
		}
		for _, body := range []map[string]any{{"memberId": "Vera"}, {}} {
			if code, got := p.call("POST", alertsRPC+"GetPrefs", body, h...); code != c.want {
				t.Errorf("%s over RPC with %v: %d %v, want %d", name, body, code, got, c.want)
			}
		}
		if code, got := p.call("GET", "/ui/team/me", nil, h...); code != http.StatusOK || got["name"] != "Vera" {
			t.Errorf("%s: %d %v", name, code, got)
		}
	}
}

// TestAlertsThroughTheEdgeByDefault reads and changes the alerts of whom the workbench names, with the edge's secret
// alone, as long as the edge passes no person's token on.
func TestAlertsThroughTheEdgeByDefault(t *testing.T) {
	p := launch(t)
	for who, days := range map[string]float64{"Vera": 11, "Ann": 12} {
		h := []string{"x-argus-edge-auth", "edge", "x-argus-actor", who, "content-type", "application/json"}
		if code, got := p.call("PUT", prefsPath, map[string]any{"soon_days": days}, h...); code != http.StatusOK {
			t.Fatalf("%s: %d %v", who, code, got)
		}
		if code, got := p.call("GET", prefsPath, nil, h...); code != http.StatusOK || got["soon_days"] != days {
			t.Errorf("%s has %d %v", who, code, got)
		}
		if code, got := p.call("POST", "/ui/team/pulse", map[string]any{}, h...); code != http.StatusOK {
			t.Errorf("the bell of %s: %d %v", who, code, got)
		}
		code, got := p.call("POST", alertsRPC+"GetPrefs", map[string]any{"memberId": who}, h...)
		if code != http.StatusOK || got["soonDays"] != days {
			t.Errorf("%s over RPC: %d %v", who, code, got)
		}
	}
}

// TestNobodySignsInLocally runs without an access service, where everybody says who they are.
func TestNobodySignsInLocally(t *testing.T) {
	p := launch(t, "ARGUS_ACCESS_URL", "")
	for who, days := range map[string]float64{"Vera": 11, "Ann": 12} {
		h := []string{"x-argus-edge-auth", "edge", "x-argus-actor", who, "x-argus-user-token", "ada"}
		if code, got := p.call("PUT", prefsPath, map[string]any{"soon_days": days}, h...); code != http.StatusOK {
			t.Fatalf("%s: %d %v", who, code, got)
		}
		if _, got := p.call("GET", prefsPath, nil, h...); got["soon_days"] != days {
			t.Errorf("%s has %v", who, got)
		}
	}
}
