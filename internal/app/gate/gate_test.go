// Tests for the gate: who gets past it, whom core takes them for, and which requests are the edge's own.

package gate

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/gstamatakis95/argus-platform/internal/app/config"
)

// ask sends a request with headers given in pairs through a gate, to a handler that says what core would see: whether
// the request is from whoever runs Argus, in which workspace, and whether the edge itself made it.
func ask(g *Gate, path string, headers ...string) (int, string) {
	h := g.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strconv.FormatBool(r.Header.Get("Authorization") == "Bearer "+g.Token()) + " " +
			r.Header.Get(tenantHeader) + r.Header.Get(webTenantHeader) + " " +
			strconv.FormatBool(FromEdge(r.Context()))))
	}))
	r := httptest.NewRequest(http.MethodGet, path, nil)
	for i := 0; i < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		return w.Code, ""
	}
	return w.Code, w.Body.String()
}

// TestGate asks as everybody there is, where people sign in and where nothing signs them in.
func TestGate(t *testing.T) {
	cfg := config.Config{Env: "test", EdgeSecret: "edge", APIToken: "tok"}
	strict := cfg
	strict.Cognito.Issuer = config.StubIssuer
	for _, c := range []struct {
		name            string
		headers         []string
		code            int
		loose, required string
	}{
		{"nobody", nil, 401, "", ""},
		{"a wrong secret", []string{edgeHeader, "wrong"}, 401, "", ""},
		{"an empty secret", []string{edgeHeader, ""}, 401, "", ""},
		{"a visitor", []string{edgeHeader, "edge"}, 200, "true default true", "false  true"},
		{"a visitor who names a workspace", []string{edgeHeader, "edge", webTenantHeader, "acme"}, 200,
			"true acme true", "false acme true"},
		{"the API token", []string{"Authorization", "Bearer tok"}, 200, "true default false", "true default false"},
		{"the API token in a workspace", []string{"Authorization", "Bearer tok", tenantHeader, "acme"}, 200,
			"true acme false", "true acme false"},
		{"a machine at the edge", []string{edgeHeader, "edge", callerHeader, machine}, 200, "true default false",
			"true default false"},
		{"whoever says to be a machine", []string{callerHeader, machine}, 401, "", ""},
		{"a sign-in", []string{edgeHeader, "edge", "Authorization", "Bearer a.b.c", webTenantHeader, "acme"}, 200,
			"false acme false", "false acme false"},
		{"a session", []string{edgeHeader, "edge", "Cookie", "argus_session=x"}, 200, "false  false", "false  false"},
	} {
		for want, g := range map[*string]*Gate{&c.loose: New(cfg), &c.required: New(strict)} {
			if code, got := ask(g, "/ontology", c.headers...); code != c.code || got != *want {
				t.Errorf("%s: %d %q, want %d %q", c.name, code, got, c.code, *want)
			}
		}
	}
}

// TestHealthIsOpen asks for the health checks without credentials, and that a missing secret opens nothing.
func TestHealthIsOpen(t *testing.T) {
	g := New(config.Config{Env: "test"})
	for path, want := range map[string]int{"/health": 200, "/healthz": 200, "/readyz": 200, "/ontology": 401} {
		if code, _ := ask(g, path, "Authorization", ""); code != want {
			t.Errorf("%s: %d, want %d", path, code, want)
		}
	}
}

// TestAnotherSite sends a change from a page of another site: the gate lends it no token, and one that has its own
// comes through.
func TestAnotherSite(t *testing.T) {
	g := New(config.Config{Env: "test", EdgeSecret: "edge", APIToken: "tok"})
	h := g.Wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	for _, c := range []struct {
		method, site, token string
		code                int
	}{
		{http.MethodPost, "cross-site", "", http.StatusForbidden},
		{http.MethodPost, "same-origin", "", http.StatusOK},
		{http.MethodPost, "", "", http.StatusOK},
		{http.MethodGet, "cross-site", "", http.StatusOK},
		{http.MethodPost, "cross-site", "Bearer tok", http.StatusOK},
	} {
		r := httptest.NewRequest(c.method, "/entities", nil)
		r.Header.Set(edgeHeader, "edge")
		if c.site != "" {
			r.Header.Set("Sec-Fetch-Site", c.site)
		}
		if c.token != "" {
			r.Header.Set("Authorization", c.token)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != c.code {
			t.Errorf("%s from %q with token %q: %d, want %d", c.method, c.site, c.token, w.Code, c.code)
		}
	}
}
