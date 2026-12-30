// Tests of the processes together, on a real Postgres (ARGUS_TEST_DATABASE_URL, a role that may create databases)
// and, when ARGUS_TEST_OS_URL is set, a real OpenSearch: a file goes from the browser through the bucket, the queue,
// the worker and the relay to a search result, in its own workspace only.

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/gstamatakis95/argus-knowledge-base/ports/blob"
	"github.com/gstamatakis95/argus-knowledge-base/server"

	"github.com/gstamatakis95/argus-platform/internal/app/cognito"
	"github.com/gstamatakis95/argus-platform/internal/app/config"
	"github.com/gstamatakis95/argus-platform/internal/app/objects"
	"github.com/gstamatakis95/argus-platform/internal/app/opensearch"
	"github.com/gstamatakis95/argus-platform/internal/app/work"
)

const page = "# Plans\n\nAcme Corp uses the Summit plan. Globex uses the Basic plan.\n"

// emptyDatabase makes an empty database, in memory without a test server, and drops it after the test.
func emptyDatabase(t *testing.T) string {
	t.Helper()
	base := os.Getenv("ARGUS_TEST_DATABASE_URL")
	if base == "" {
		return "memory://" + strings.ToLower(rand.Text())
	}
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	name := "argus_platform_" + hex.EncodeToString(b)
	ctx := context.Background()
	c, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = c.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)")
		_ = c.Close(ctx)
	})
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	return u.String()
}

// platform is the platform running in the test.
type platform struct {
	t      *testing.T
	a      *app
	cfg    config.Config
	url    string
	bucket *objects.Memory
	tokens map[string]string
}

// launch is start with the workspace acme, which ada owns. There bob may only read, and cat edits the namespace default
// and nothing else.
func launch(t *testing.T, own ...string) *platform {
	t.Helper()
	p := start(t, own...)
	p.must("ada", "CreateWorkspace", map[string]any{"id": "acme", "name": "Acme"})
	p.invite("bob", "viewer")
	p.invite("cat", "member", map[string]any{"namespace": "default", "role": "editor"})
	return p
}

// settle works in a folder with these settings and names an empty database.
func settle(t *testing.T, file map[string]string) {
	t.Helper()
	t.Setenv("ARGUS_DATABASE_URL", emptyDatabase(t))
	t.Chdir(t.TempDir())
	text := ""
	for name, value := range file {
		text += name + ": " + value + "\n"
	}
	if err := os.WriteFile("argus.yaml", []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// start migrates and starts everything but the loops. Settings of its own are given in pairs.
func start(t *testing.T, own ...string) *platform {
	t.Helper()
	file := map[string]string{"env": "test", "uploads_bucket": "memory", "telemetry": "none",
		"cognito": "{issuer: stub}", "no_sample": "true"}
	if u := os.Getenv("ARGUS_TEST_OS_URL"); u != "" {
		file["search_url"] = u + "?prefix=argus-" + strings.ToLower(rand.Text()[:8])
	}
	for i := 0; i < len(own); i += 2 {
		file[own[i]] = own[i+1]
	}
	settle(t, file)
	t.Setenv("ARGUS_API_TOKEN", "tok")
	t.Setenv("ARGUS_ORIGIN_SHARED_SECRET", "edge")
	ctx := context.Background()
	if err := run(ctx, []string{"migrate"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load("", nil)
	if err != nil {
		t.Fatal(err)
	}
	a, err := open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.core.Close)
	if cfg.SearchOutside() {
		ix, err := opensearch.Open(ctx, cfg.SearchURL)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ix.Drop(ctx) })
	}
	ts := httptest.NewServer(a.core.Handler())
	t.Cleanup(ts.Close)
	return &platform{t: t, a: a, cfg: cfg, url: ts.URL, bucket: a.bucket.(*objects.Memory),
		tokens: map[string]string{}}
}

// token is an ID token of somebody at example.org.
func (p *platform) token(who string) string {
	p.t.Helper()
	if p.tokens[who] == "" {
		raw, err := p.a.stub.Sign(who+"@example.org", "", cognito.StubClient, time.Hour)
		if err != nil {
			p.t.Fatal(err)
		}
		p.tokens[who] = raw
	}
	return p.tokens[who]
}

// through are the headers of a person's request behind the edge.
func (p *platform) through(who, tenant string) []string {
	p.t.Helper()
	return []string{"x-argus-edge-auth", "edge", "authorization", "Bearer " + p.token(who), "x-argus-tenant", tenant,
		"content-type", "application/json"}
}

// must makes a call of the access service that has to work.
func (p *platform) must(who, method string, body map[string]any) map[string]any {
	p.t.Helper()
	code, got := p.call("POST", accessRPC+method, body, p.through(who, "acme")...)
	if code != http.StatusOK {
		p.t.Fatalf("%s by %s: %d %v", method, who, code, got)
	}
	return got
}

// accessRPC is where the calls of the access service are.
const accessRPC = "/argus.access.v1.AccessService/"

// invite has ada invite somebody to acme, who accepts.
func (p *platform) invite(who, role string, grants ...map[string]any) {
	p.t.Helper()
	made := p.must("ada", "CreateInvite", map[string]any{"tenant": "acme", "email": who + "@example.org", "role": role,
		"grants": grants})
	p.must(who, "AcceptInvite", map[string]any{"tenant": "acme", "id": made["id"]})
}

// call makes a request with headers given in pairs and reads the JSON answer.
func (p *platform) call(method, path string, body any, headers ...string) (int, map[string]any) {
	p.t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest(method, p.url+path, bytes.NewReader(b))
	for i := 0; i < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	out := map[string]any{}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

// as makes a request for a signed-in person working in acme, the way the edge does.
func (p *platform) as(who, method, path string, body any) (int, map[string]any) {
	p.t.Helper()
	return p.asIn(who, "default", method, path, body)
}

// asIn is as in another namespace than the default one.
func (p *platform) asIn(who, namespace, method, path string, body any) (int, map[string]any) {
	p.t.Helper()
	return p.call(method, path, body, append(p.through(who, "acme"), "x-argus-namespace", namespace)...)
}

// job reads the job in an answer.
func job(m map[string]any) map[string]any {
	j, _ := m["job"].(map[string]any)
	return j
}

// id is the path element of a job.
func id(m map[string]any) string {
	b, _ := json.Marshal(job(m)["id"])
	return string(b)
}

// upload announces a file, sends it to the bucket and returns the job.
func (p *platform) upload(name, sent, kind string) string {
	p.t.Helper()
	code, got := p.as("ada", "POST", "/platform/uploads", map[string]any{"filename": name,
		"content_type": "text/markdown", "size": len(page)})
	if code != http.StatusCreated {
		p.t.Fatalf("presign %d %v", code, got)
	}
	key, _ := job(got)["blob_key"].(string)
	if !strings.HasPrefix(key, "acme/default/uploads/") {
		p.t.Fatalf("key %q is outside the workspace", key)
	}
	if sent != "" {
		if _, err := p.bucket.Put(context.Background(), key, strings.NewReader(sent), kind); err != nil {
			p.t.Fatal(err)
		}
	}
	return id(got)
}

// drain runs the queue until nothing is left.
func (p *platform) drain() {
	p.t.Helper()
	w := &work.Worker{Cfg: p.cfg, Core: p.a.core, Queue: p.a.core.Queue(), Bucket: p.bucket}
	for {
		n, err := w.Once(context.Background())
		if err != nil {
			p.t.Fatal(err)
		}
		if n == 0 {
			return
		}
	}
}

// found searches for the company in the uploaded page.
func (p *platform) found(headers ...string) {
	p.t.Helper()
	code, got := p.call("GET", "/search?q=globex", nil, headers...)
	if l, _ := got["results"].([]any); code != http.StatusOK || len(l) == 0 {
		p.t.Fatalf("search with %q: %d %v", headers[:1], code, got)
	}
}

// TestUploadReachesSearch follows a file all the way and checks that another workspace does not see it.
func TestUploadReachesSearch(t *testing.T) {
	p := launch(t)
	j := p.upload("plans.md", page, "text/markdown")
	if code, got := p.as("bob", "POST", "/platform/uploads/"+j+"/complete", nil); code != http.StatusForbidden {
		t.Fatalf("bob completed ada's upload: %d %v", code, got)
	}
	for range 2 {
		if code, got := p.as("ada", "POST", "/platform/uploads/"+j+"/complete", nil); code != http.StatusAccepted ||
			job(got)["state"] != "ready" {
			t.Fatalf("complete %d %v", code, got)
		}
	}
	p.drain()
	code, got := p.as("bob", "GET", "/platform/jobs/"+j, nil)
	if code != http.StatusOK || job(got)["state"] != "done" {
		t.Fatalf("job %d %v", code, got)
	}
	key, _ := job(got)["blob_key"].(string)
	if _, err := p.bucket.Stat(context.Background(), key); !errors.Is(err, blob.ErrNotFound) {
		t.Errorf("the file %q is still in the bucket after it was read: %v", key, err)
	}
	err := run(context.Background(), []string{"relay", "--once"}, io.Discard)
	if (err != nil) != (p.cfg.SearchURL == "") {
		t.Fatalf("relay %v", err)
	}
	p.found("authorization", "Bearer "+p.token("ada"), "x-argus-tenant", "acme")
	p.found("authorization", "Bearer tok", "x-argus-tenant", "acme")
	visitor := []string{"x-argus-edge-auth", "edge", "x-argus-tenant", "acme"}
	if code, got := p.call("GET", "/search?q=globex", nil, visitor...); code != http.StatusUnauthorized {
		t.Fatalf("a visitor read acme by naming it: %d %v", code, got)
	}
	if code, _ = p.call("GET", "/platform/jobs/"+j, nil, "authorization", "Bearer tok"); code != http.StatusNotFound {
		t.Fatalf("another tenant sees the job: %d", code)
	}
}

// spaces reads the namespaces in an answer by name.
func spaces(m map[string]any) map[string]map[string]any {
	out := map[string]map[string]any{}
	l, _ := m["namespaces"].([]any)
	for _, v := range l {
		n, _ := v.(map[string]any)
		name, _ := n["name"].(string)
		out[name] = n
	}
	return out
}

// TestCloneRunsOnTheQueue clones a workspace's namespace through the worker and checks who may ask for it.
func TestCloneRunsOnTheQueue(t *testing.T) {
	p := launch(t)
	j := p.upload("plans.md", page, "text/markdown")
	if code, got := p.as("ada", "POST", "/platform/uploads/"+j+"/complete", nil); code != http.StatusAccepted {
		t.Fatalf("complete %d %v", code, got)
	}
	p.drain()
	body := map[string]any{"targets": []map[string]string{{"name": "copy"}}}
	if code, got := p.as("bob", "POST", "/ui/namespaces/clone", body); code != http.StatusForbidden {
		t.Fatalf("bob may only read but cloned: %d %v", code, got)
	}
	code, got := p.as("ada", "POST", "/ui/namespaces/clone", body)
	if code != http.StatusAccepted || spaces(got)["copy"]["state"] != "cloning" {
		t.Fatalf("clone %d %v", code, got)
	}
	p.drain()
	code, got = p.as("ada", "GET", "/ui/namespaces", nil)
	if n := spaces(got)["copy"]; code != http.StatusOK || n["state"] != "ready" || n["cloned_from"] != "default" {
		t.Fatalf("after the worker ran: %d %v", code, got)
	}
}

// TestASampleRunsOnTheQueue loads a sample through the worker, asks it something and deletes it, and checks who may.
func TestASampleRunsOnTheQueue(t *testing.T) {
	p := launch(t)
	body := map[string]any{"id": "artemis"}
	if code, got := p.as("bob", "POST", "/ui/samples", body); code != http.StatusForbidden {
		t.Fatalf("bob may only read but loaded a sample: %d %v", code, got)
	}
	code, got := p.as("ada", "POST", "/ui/samples", body)
	if code != http.StatusAccepted {
		t.Fatalf("load %d %v", code, got)
	}
	p.drain()
	_, got = p.as("bob", "GET", "/ui/samples", nil)
	list, _ := got["samples"].([]any)
	first, _ := list[0].(map[string]any)
	ns, _ := first["namespace"].(string)
	if first["state"] != "ready" || ns == "" {
		t.Fatalf("after the worker ran: %v", got)
	}
	_, got = p.asIn("ada", ns, "GET", "/ask?q=Who+is+the+commander+of+Artemis+III", nil)
	if said, _ := got["answer"].(string); !strings.Contains(said, "Bresnik") {
		t.Errorf("the sample says %v", got)
	}
	if code, got := p.asIn("bob", ns, "DELETE", "/ui/samples", nil); code != http.StatusForbidden {
		t.Errorf("bob deleted the sample: %d %v", code, got)
	}
	if code, got := p.asIn("ada", ns, "DELETE", "/ui/samples", nil); code != http.StatusOK {
		t.Errorf("delete %d %v", code, got)
	}
	if _, got = p.as("ada", "GET", "/ui/namespaces", nil); spaces(got)[ns] != nil {
		t.Errorf("the sample is still listed: %v", got)
	}
}

// TestANewWorkspaceHasASample checks that whoever makes a workspace finds a sample beside its empty namespace.
func TestANewWorkspaceHasASample(t *testing.T) {
	p := launch(t, "no_sample", "false")
	p.drain()
	_, got := p.as("ada", "GET", "/ui/samples", nil)
	list, _ := got["samples"].([]any)
	if first, _ := list[0].(map[string]any); first["state"] != "ready" {
		t.Errorf("the samples are %v", got)
	}
}

// TestRefusedUploads checks everything an upload can get wrong.
func TestRefusedUploads(t *testing.T) {
	p := launch(t)
	good := map[string]any{"filename": "a.md", "content_type": "text/markdown", "size": 10}
	for _, c := range []struct {
		who, field string
		value      any
		want       int
	}{
		{"ada", "filename", "a.exe", 415}, {"ada", "content_type", "nonsense", 400}, {"ada", "size", 1 << 40, 413},
		{"ada", "size", 0, 422}, {"ada", "modified", "yesterday", 422}, {"ada", "namespace", "No/Good", 400},
		{"cat", "filename", "b.md", 201},
		{"cat", "namespace", "secret", 403}, {"bob", "filename", "a.md", 403},
	} {
		body := map[string]any{}
		for k, v := range good {
			body[k] = v
		}
		body[c.field] = c.value
		if code, got := p.as(c.who, "POST", "/platform/uploads", body); code != c.want {
			t.Errorf("%s with %s=%v: %d %v, want %d", c.who, c.field, c.value, code, got, c.want)
		}
	}
	for _, c := range []struct {
		name, sent, kind string
		want             int
		state            string
	}{
		{"never.md", "", "", 409, "waiting"}, {"short.md", "x", "text/markdown", 422, "dead"},
		{"type.md", page, "text/html", 422, "dead"},
	} {
		j := p.upload(c.name, c.sent, c.kind)
		if code, got := p.as("ada", "POST", "/platform/uploads/"+j+"/complete", nil); code != c.want {
			t.Errorf("%s: %d %v, want %d", c.name, code, got, c.want)
		}
		if _, got := p.as("ada", "GET", "/platform/jobs/"+j, nil); job(got)["state"] != c.state {
			t.Errorf("%s ends as %v, want %s", c.name, job(got), c.state)
		}
	}
	if left, _ := p.bucket.List(context.Background(), "acme/"); len(left) != 0 {
		t.Errorf("refused files stay in the bucket: %v", left)
	}
}

// TestEventsComeFromTheEdgeOnce files a tap event twice and tries to file one as somebody else.
func TestEventsComeFromTheEdgeOnce(t *testing.T) {
	p := launch(t)
	ev := map[string]any{"source": "wikipedia", "event_id": "e1", "title": "x"}
	for _, want := range []bool{true, false} {
		code, got := p.call("POST", "/internal/jobs", ev, "x-argus-edge-auth", "edge")
		if code != http.StatusAccepted || got["created"] != want || job(got)["namespace"] != "wikipedia" {
			t.Fatalf("event %d %v, want created %v", code, got, want)
		}
	}
	if code, _ := p.call("POST", "/internal/jobs", ev, "authorization", "Bearer tok"); code != http.StatusForbidden {
		t.Errorf("the API token filed an event: %d", code)
	}
	if code, _ := p.as("ada", "POST", "/internal/jobs", ev); code != http.StatusForbidden {
		t.Errorf("a person filed an event: %d", code)
	}
	if code, _ := p.call("POST", "/internal/jobs", map[string]any{}, "x-argus-edge-auth", "edge"); code != 400 {
		t.Errorf("an event without an id: %d", code)
	}
	p.drain()
	var out bytes.Buffer
	if err := run(context.Background(), []string{"jobs", "stats"}, &out); err != nil ||
		!strings.Contains(out.String(), "\"dead\": {\n  \"depth\": 1,") {
		t.Errorf("the event no handler knows is not parked: %v %s", err, out.String())
	}
	out.Reset()
	if err := run(context.Background(), []string{"jobs", "requeue", "--kind", "wikipedia"}, &out); err != nil ||
		!strings.Contains(out.String(), `"requeued": 1`) {
		t.Errorf("requeue: %v %s", err, out.String())
	}
}

// bearer adds the API token to every request.
type bearer struct{}

// RoundTrip adds the header.
func (bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer tok")
	return http.DefaultTransport.RoundTrip(r)
}

// TestProbesAndMCP checks what needs credentials, and MCP behind the gate.
func TestProbesAndMCP(t *testing.T) {
	p := launch(t)
	for path, want := range map[string]int{"/healthz": 200, "/readyz": 200, "/health": 200, "/ontology": 401,
		"/platform/jobs/1": 401, "/mcp": 401} {
		if code, got := p.call("GET", path, nil); code != want {
			t.Errorf("%s without credentials: %d %v, want %d", path, code, got, want)
		}
	}
	c, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(context.Background(),
		&mcp.StreamableClientTransport{Endpoint: p.url + "/mcp", DisableStandaloneSSE: true,
			HTTPClient: &http.Client{Transport: bearer{}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if tools, err := c.ListTools(context.Background(), nil); err != nil || len(tools.Tools) == 0 {
		t.Fatalf("tools %v (%v)", tools, err)
	}
}

// raw posts a body as it is, with headers given in pairs, and returns the status and the answer.
func (p *platform) raw(path, body string, headers ...string) (int, string) {
	p.t.Helper()
	req, err := http.NewRequest(http.MethodPost, p.url+path, strings.NewReader(body))
	if err != nil {
		p.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for i := 0; i < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// TestAgentToolsNeedASignIn asks /mcp for its tools as everybody who may not have them, and as those who may.
func TestAgentToolsNeedASignIn(t *testing.T) {
	p := launch(t)
	const list = `{"jsonrpc": "2.0", "id": 1, "method": "tools/list", "params": {}}`
	edge := func(who string) []string { return p.through(who, "acme") }
	for name, c := range map[string]struct {
		headers []string
		want    int
	}{
		"nobody":         {nil, 401},
		"a wrong token":  {[]string{"authorization", "Bearer wrong"}, 401},
		"an empty token": {[]string{"authorization", "Bearer "}, 401},
		"a wrong secret": {[]string{"x-argus-edge-auth", "wrong"}, 401},
		"a person past the edge": {[]string{"authorization", "Bearer " + p.token("ada"),
			"x-argus-tenant", "acme"}, 200},
		"a name and no proof":      {[]string{"x-argus-user", "ada@example.org", "argus-tenant", "acme"}, 401},
		"a person nobody knows":    {edge("eve"), 403},
		"a person who only reads":  {edge("bob"), 200},
		"a person who may edit":    {edge("ada"), 200},
		"a machine with the token": {[]string{"authorization", "Bearer tok"}, 200},
	} {
		if code, got := p.raw("/mcp", list, c.headers...); code != c.want ||
			(code == 200) != strings.Contains(got, "ask_graph") {
			t.Errorf("%s: %d %.200s, want %d", name, code, got, c.want)
		}
	}
	for _, path := range []string{"/mcp/", "/MCP", "/mcp?ns=default", "/healthz/../mcp"} {
		if code, got := p.raw(path, list); code != http.StatusUnauthorized {
			t.Errorf("%s without credentials: %d %.200s", path, code, got)
		}
	}
}

// TestBodiesAreBounded sends 5 MB where only a file may be that large.
func TestBodiesAreBounded(t *testing.T) {
	p := start(t, "cognito", "{}")
	long := strings.Repeat("a ", 5<<19)
	for path, want := range map[string]int{"/mcp": 413, "/ontology/ops": 413, "/internal/jobs": 413,
		"/ui/uploads?name=long.txt": 202} {
		if code, got := p.raw(path, `{"a": "`+long+`"}`, "x-argus-edge-auth", "edge"); code != want {
			t.Errorf("%s: %d %.200s, want %d", path, code, got, want)
		}
	}
}

// onServer gives a test an empty Postgres database with the settings of a small platform, and says what a command does
// on it.
func onServer(t *testing.T) func(args ...string) (string, error) {
	t.Helper()
	if os.Getenv("ARGUS_TEST_DATABASE_URL") == "" {
		t.Skip("ARGUS_TEST_DATABASE_URL is not set")
	}
	settle(t, map[string]string{"uploads_bucket": "memory", "telemetry": "none"})
	return func(args ...string) (string, error) {
		var out bytes.Buffer
		err := run(t.Context(), args, &out)
		return out.String(), err
	}
}

// ask runs one statement on the database of the test and reads its one answer.
func ask(t *testing.T, statement string, answer any) {
	t.Helper()
	c, err := pgx.Connect(t.Context(), os.Getenv("ARGUS_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close(t.Context()) }()
	if err := c.QueryRow(t.Context(), statement).Scan(answer); err != nil {
		t.Fatal(err)
	}
}

// TestWaitForTheTables waits for them before and after migrate, and once a later version has changed them.
func TestWaitForTheTables(t *testing.T) {
	do := onServer(t)
	if _, err := do("wait", "--timeout", "10s"); err != nil {
		t.Fatalf("Postgres is up: %v", err)
	}
	if said, err := do("migrate", "--check"); err != nil || !strings.Contains(said, `"new": true`) {
		t.Fatalf("the check of an empty database: %v %s", err, said)
	}
	if _, err := do("wait", "--migrated", "--timeout", "1s"); err == nil {
		t.Fatal("an empty database counts as migrated")
	}
	if said, err := do("migrate"); err != nil || !strings.Contains(said, "00100_") {
		t.Fatalf("migrate: %v %s", err, said)
	}
	if _, err := do("wait", "--migrated", "--timeout", "10s"); err != nil {
		t.Fatalf("after migrate: %v", err)
	}
	var version int
	ask(t, `INSERT INTO knowledge.migrations (version, name, program, one_way)
		VALUES (900, '00900_new.sql', 'later', true) RETURNING version`, &version)
	for _, args := range [][]string{{"wait", "--migrated"}, {"migrate"}, {"migrate", "--check"}} {
		if _, err := do(args...); !errors.Is(err, server.ErrNewer) {
			t.Errorf("%v on the database of a later version: %v", args, err)
		}
	}
}

// TestCheck asks what the process depends on, as a role that row-level security binds and as one that it does not.
func TestCheck(t *testing.T) {
	do := onServer(t)
	if _, err := do("migrate"); err != nil {
		t.Fatal(err)
	}
	var free bool
	ask(t, `SELECT rolsuper OR rolbypassrls FROM pg_roles WHERE rolname = current_user`, &free)
	said, err := do("check")
	if free && (err == nil || !strings.Contains(err.Error(), "bypasses row-level security")) {
		t.Fatalf("a role that bypasses row-level security passed: %v", err)
	}
	if !free && (err != nil || !strings.Contains(said, `"bucket": "ok"`)) {
		t.Fatalf("check: %v %s", err, said)
	}
}

// watch is a rule that notes every new thing.
const watch = `document: { dsl: '1.1.0', namespace: default, name: new-things, version: '1.0.0' }
schedule: { on: { one: { with: { type: argus.entity.added } } } }
input: { from: '${ .[0] }' }
do:
  - note:
      call: log:1.0.0@default
      with: { text: '${ .subject.name }' }
`

// TestRulesRunOnTheQueue publishes a rule, adds a thing, and finds its finished run. Who may only read sees the run
// and changes nothing.
func TestRulesRunOnTheQueue(t *testing.T) {
	p := launch(t)
	const at = "/ui/automations"
	if code, got := p.as("bob", "POST", at+"/rules", map[string]any{"source": watch}); code != http.StatusForbidden {
		t.Fatalf("bob may only read but wrote a rule: %d %v", code, got)
	}
	code, got := p.as("ada", "POST", at+"/rules", map[string]any{"source": watch})
	rule, _ := got["id"].(string)
	if code >= 300 || rule == "" {
		t.Fatalf("save %d %v", code, got)
	}
	if code, got = p.as("ada", "POST", at+"/rules/"+rule+"/publish", map[string]any{"rev": got["rev"]}); code >= 300 {
		t.Fatalf("publish %d %v", code, got)
	}
	ops := map[string]any{"ops": []map[string]any{{"op": "add_class", "id": "cls_service", "label": "service"}}}
	if code, got = p.as("ada", "POST", "/ontology/ops", ops); code >= 300 {
		t.Fatalf("add a class %d %v", code, got)
	}
	thing := map[string]any{"name": "Billing", "class_id": "cls_service"}
	if code, got = p.as("ada", "POST", "/ui/entities", thing); code >= 300 {
		t.Fatalf("add a thing %d %v", code, got)
	}
	var runs []any
	done := func() bool {
		p.drain()
		code, got = p.as("bob", "GET", at+"/runs", nil)
		runs, _ = got["items"].([]any)
		if code != http.StatusOK || len(runs) != 1 {
			return false
		}
		m, _ := runs[0].(map[string]any)
		return m["state"] == "finished"
	}
	for end := time.Now().Add(10 * time.Second); !done(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("runs %d %v", code, got)
		}
	}
	code, got = p.call("GET", at+"/runs", nil, "authorization", "Bearer tok")
	if runs, _ = got["items"].([]any); code != http.StatusOK || len(runs) != 0 {
		t.Fatalf("another workspace sees the runs: %d %v", code, got)
	}
}
