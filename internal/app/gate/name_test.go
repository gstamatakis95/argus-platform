// Tests for who a request is made for: the name of a person, of a machine and of a visitor, and how long it is kept.

package gate

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect"

	accessv1 "github.com/gstamatakis95/argus-platform/gen/go/argus/access/v1"
	"github.com/gstamatakis95/argus-platform/gen/go/argus/access/v1/accessv1connect"
	"github.com/gstamatakis95/argus-platform/internal/app/config"
)

// naming makes a gate in front of a handler that says whom core would see: the subject, the kind and the actor.
func naming(f *fake, signIn bool) http.Handler {
	g := New(config.Config{Env: "test", RequireAuth: true, RequireSignIn: signIn, EdgeSecret: "edge", APIToken: "tok",
		DefaultTenant: "default", AccessCache: 5 * time.Second})
	if f != nil {
		g.check = f
	}
	return g.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, _ := g.Authenticate(r.Context(), r.Header)
		_, _ = w.Write([]byte(p.Subject + "|" + p.Kind + "|" + strings.Join(r.Header.Values(actorHeader), ",")))
	}))
}

// signedIn are the headers of a request the edge passes on for the person of a token.
func signedIn(token string, more ...string) []string {
	return append([]string{edgeHeader, "edge", personHeader, token}, more...)
}

// TestWhoAsks checks the name every sort of caller gets, on every sort of path, when callers through the edge must be
// signed in. By default a visitor is a machine, and nothing else differs.
func TestWhoAsks(t *testing.T) {
	const actor = "x-argus-actor"
	edge := []string{edgeHeader, "edge", actor, "Vera"}
	for _, path := range []string{"/ui/team/alerts", "/ui/team/me", "/ontology", "/mcp",
		"/argus.alerts.v1.AlertsService/Count"} {
		for name, c := range map[string]struct {
			headers []string
			want    string
		}{
			"ann":                   {signedIn("ann", actor, "Vera"), "ann@example.com|user|ann@example.com"},
			"bob, who names nobody": {signedIn("bob"), "bob@example.com|user|bob@example.com"},
			"an odd address":        {signedIn("a%b"), "a%b@example.com|user|a%25b@example.com"},
			"a person with a token": {signedIn("ann", "Authorization", "Bearer tok", actor, "Vera"),
				"ann@example.com|user|ann@example.com"},
			"a machine":             {[]string{"Authorization", "Bearer tok", actor, "Vera"}, "machine|service|Vera"},
			"a machine at the edge": {append(edge, edgeCallerHeader, edgeMachine), "machine|service|Vera"},
			"our token at the edge": {append(edge, "Authorization", "Bearer tok"), "machine|service|Vera"},
			"a visitor":             {edge, "|visitor|Vera"},
			"a visitor who pretends": {append(edge, edgeCallerHeader, "person", "Authorization", "Bearer no"),
				"|visitor|Vera"},
		} {
			f := &fake{allow: []string{"ontology.read", "ontology.edit"}}
			if code, got := send(naming(f, true), "GET", path, c.headers...); code != 200 || got != c.want {
				t.Errorf("%s on %s: %d %q, want %q", name, path, code, got, c.want)
			}
			want := strings.Replace(c.want, "|visitor|", "machine|service|", 1)
			if code, got := send(naming(f, false), "GET", path, c.headers...); code != 200 || got != want {
				t.Errorf("%s on %s by default: %d %q, want %q", name, path, code, got, want)
			}
		}
		_, got := send(naming(nil, true), "GET", path, signedIn("ann", actor, "Vera")...)
		if got != "machine|service|Vera" {
			t.Errorf("%s without an access service: %q", path, got)
		}
	}
}

// TestNobodyWithoutAName checks that a person the access service does not name gets nowhere.
func TestNobodyWithoutAName(t *testing.T) {
	for name, c := range map[string]struct {
		token string
		err   error
		code  int
		rpc   string
	}{
		"down":    {"ann", ErrUnavailable, 503, "unavailable"},
		"expired": {"ann", &Denied{Reason: "sign in again", Expired: true}, 403, "permission_denied"},
		"blank":   {"blank", nil, 403, "permission_denied"},
	} {
		f := &fake{allow: []string{"ontology.read"}, nameErr: c.err}
		h := naming(f, false)
		for range 2 {
			if code, got := send(h, "GET", "/ontology", signedIn(c.token)...); code != c.code {
				t.Errorf("%s: %d %s, want %d", name, code, got, c.code)
			}
		}
		if f.named != 2 {
			t.Errorf("%s: asked %d times, a failure must not be kept", name, f.named)
		}
		code, got := send(h, "POST", "/argus.alerts.v1.AlertsService/Count",
			signedIn(c.token, "Content-Type", "application/json")...)
		if code != c.code || !strings.Contains(got, `"code":"`+c.rpc+`"`) {
			t.Errorf("%s over RPC: %d %s", name, code, got)
		}
	}
}

// TestNamesAreKeptForAWhile checks that a name is asked once per token until it is too old.
func TestNamesAreKeptForAWhile(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fake{allow: []string{"ontology.read"}}
		h := naming(f, false)
		for i, c := range []struct {
			token string
			wait  time.Duration
			asked int
		}{{"ann", 0, 1}, {"ann", 4 * time.Second, 1}, {"bob", 0, 2}, {"ann", 2 * time.Second, 3}, {"ann", 0, 3}} {
			time.Sleep(c.wait)
			_, got := send(h, "GET", "/ontology", signedIn(c.token)...)
			if f.named != c.asked || !strings.HasPrefix(got, c.token+"@") {
				t.Errorf("request %d: %q after %d questions, want %d", i, got, f.named, c.asked)
			}
		}
	})
}

// TestACacheIsBounded fills a cache with more tokens than it keeps.
func TestACacheIsBounded(t *testing.T) {
	var c cache[int]
	key := func(i int) [32]byte {
		return sha256.Sum256(binary.BigEndian.AppendUint64(nil, uint64(i)))
	}
	for i := range keepAnswers + 1 {
		c.put(key(i), i, time.Minute)
		if len(c.known) > keepAnswers {
			t.Fatalf("%d answers are kept", len(c.known))
		}
	}
	if v, ok := c.get(key(keepAnswers)); !ok || v != keepAnswers {
		t.Errorf("the newest answer is lost: %d %v", v, ok)
	}
	if _, ok := c.get(key(0)); ok {
		t.Error("the oldest answer is still there")
	}
}

// answers is an access service that gives one answer to WhoAmI.
type answers struct {
	accessv1connect.UnimplementedAccessServiceHandler
	err error
}

// WhoAmI repeats the token, or fails.
func (a answers) WhoAmI(_ context.Context, r *connect.Request[accessv1.WhoAmIRequest]) (
	*connect.Response[accessv1.WhoAmIResponse], error) {
	return connect.NewResponse(&accessv1.WhoAmIResponse{Name: r.Header().Get("Authorization")}), a.err
}

// TestRemoteName checks what the gate makes of each answer of the access service.
func TestRemoteName(t *testing.T) {
	for _, c := range []struct {
		err  error
		code int
	}{
		{nil, 200}, {connect.NewError(connect.CodeUnauthenticated, nil), 403},
		{connect.NewError(connect.CodePermissionDenied, nil), 403},
		{connect.NewError(connect.CodeInternal, nil), 503}, {connect.NewError(connect.CodeUnimplemented, nil), 503},
	} {
		mux := http.NewServeMux()
		mux.Handle(accessv1connect.NewAccessServiceHandler(answers{err: c.err}))
		srv := httptest.NewServer(mux)
		g := New(config.Config{AccessURL: srv.URL})
		name, err := g.check.Name(context.Background(), "jwt")
		srv.Close()
		w := httptest.NewRecorder()
		if err != nil {
			RefuseError(w, err)
		}
		if w.Code != c.code || (name == "Bearer jwt") != (c.err == nil) {
			t.Errorf("%v: %d %q, want %d", c.err, w.Code, name, c.code)
		}
	}
}
