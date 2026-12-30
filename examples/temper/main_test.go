// Tests of the demo. Both versions of Proposals pass the same contract. The one on Temper runs when ARGUS_TEST_TEMPER
// names the folder that start-temper.sh made.

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// sample is a complete draft.
var sample = Draft{Customer: "Acme", Task: "Call Acme", Reason: "It ends soon.", Fact: "ass_1",
	Statement: "Acme subscribes to Apex", Quote: "We are on Apex.", Source: "call 1"}

// refused fails the test unless err is a refusal.
func refused(t *testing.T, err error, what string) {
	t.Helper()
	var no *Refusal
	if !errors.As(err, &no) {
		t.Errorf("%s gave %v, not a refusal", what, err)
	}
}

// must fails the test on an error.
func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// phase waits until the list shows a proposal, since a list may come a moment after a move.
func phase(t *testing.T, p Proposals, id string, want Phase) {
	t.Helper()
	var got Phase
	for range 50 {
		all, err := p.List(t.Context())
		must(t, err)
		for _, x := range all {
			if x.ID == id {
				got = x.Phase
			}
		}
		if got == want {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("%s is %q, not %q", id, got, want)
}

// contract holds a version of Proposals to what the demo needs of it.
func contract(t *testing.T, p Proposals) {
	ctx, id := t.Context(), "t"+strings.ToLower(time.Now().Format("150405.000000000")[7:])
	must(t, p.Propose(ctx, agent, id, sample))
	if err := p.Propose(ctx, agent, id, sample); !errors.Is(err, ErrExists) {
		t.Errorf("a second proposal with the id gave %v", err)
	}
	refused(t, p.Propose(ctx, cara, id+"p", sample), "a person who proposes")
	noFact, noQuote := sample, sample
	noFact.Fact, noQuote.Quote = "", ""
	refused(t, p.Propose(ctx, agent, id+"f", noFact), "a proposal without a fact")
	refused(t, p.Propose(ctx, agent, id+"q", noQuote), "a proposal without a quote")
	refused(t, p.Do(ctx, agent, id, Start), "a start without a yes")
	refused(t, p.Do(ctx, agent, id, Approve), "an agent that approves")
	refused(t, p.Do(ctx, ben, id, Approve), "someone who is no reviewer")
	refused(t, p.Do(ctx, ann, id, Approve), "the person whose agent asked")
	refused(t, p.Do(ctx, cara, id, "expire"), "a person who plays the clock")
	refused(t, p.Do(ctx, agent, id, "expire"), "an agent that plays the clock")
	must(t, p.Do(ctx, cara, id, Approve))
	phase(t, p, id, Approved)
	refused(t, p.Do(ctx, cara, id, Start), "a person who starts the task")
	must(t, p.Do(ctx, agent, id, Start))
	refused(t, p.Do(ctx, agent, id, Start), "a second start on one yes")
	must(t, p.Do(ctx, agent, id, Fail))
	must(t, p.Do(ctx, cara, id, Approve))
	must(t, p.Do(ctx, agent, id, Start))
	must(t, p.Do(ctx, agent, id, Finish))
	refused(t, p.Do(ctx, cara, id, Reject), "a decision after the end")
	phase(t, p, id, Done)
	steps, err := p.History(ctx, id)
	must(t, err)
	var said []string
	for _, s := range steps {
		said = append(said, s.Move)
	}
	if got := strings.Join(said, " "); got != "propose approve start fail approve start finish" {
		t.Errorf("the history is %q", got)
	}
}

// TestMemory holds the version in memory to the contract.
func TestMemory(t *testing.T) { contract(t, NewMemory(time.Now)) }

// TestTemper holds the version on Temper to the contract.
func TestTemper(t *testing.T) {
	dir := os.Getenv("ARGUS_TEST_TEMPER")
	if dir == "" {
		t.Skip("ARGUS_TEST_TEMPER names no folder of a running Temper")
	}
	p, err := OpenTemper(dir)
	must(t, err)
	contract(t, p)
}

// TestClocks checks the two moves that the clock makes.
func TestClocks(t *testing.T) {
	now := time.Now()
	p := NewMemory(func() time.Time { return now })
	must(t, p.Propose(t.Context(), agent, "a", sample))
	must(t, p.Propose(t.Context(), agent, "b", sample))
	must(t, p.Do(t.Context(), cara, "b", Approve))
	must(t, p.Do(t.Context(), agent, "b", Start))
	now = now.Add(actWithin)
	refused(t, p.Do(t.Context(), agent, "b", Finish), "an answer after the task was given up")
	phase(t, p, "b", Unsure)
	now = now.Add(answerWithin)
	refused(t, p.Do(t.Context(), cara, "a", Approve), "a yes after seven days")
	phase(t, p, "a", Expired)
}

// known is knowledge made for a test.
type known struct {
	plans []Plan
	holds bool
	err   error
}

// Plans gives the plans.
func (k *known) Plans(context.Context) ([]Plan, error) { return k.plans, k.err }

// Holds gives the answer.
func (k *known) Holds(context.Context, string, string) (bool, error) { return k.holds, k.err }

// broken is a desk that takes nothing.
type broken struct{}

// Add fails.
func (broken) Add(context.Context, Task) error { return errors.New("the desk is closed") }

// plans are one that changed, one that ends and one with nothing to do about.
var plans = []Plan{
	{Customer: "Acme", Before: "Launch", Now: "Apex", Since: "2026-01-02", Fact: "f1", Statement: "s", Quote: "q"},
	{Customer: "Birch", Now: "Summit", Ends: "2026-12-30", Fact: "f2", Statement: "s", Quote: "q"},
	{Customer: "Cedar", Now: "Scale", Fact: "f3", Statement: "s", Quote: "q"},
}

// TestAgent follows a proposal from argus to a task.
func TestAgent(t *testing.T) {
	ctx, k, desk := t.Context(), &known{plans: plans, holds: true}, &List{}
	a := &Agent{Knows: k, Proposals: NewMemory(time.Now), Desk: desk}
	for want := range []int{0, 1} {
		added, err := a.Look(ctx)
		must(t, err)
		if added != 2-2*want {
			t.Errorf("look %d added %d", want+1, added)
		}
	}
	must(t, a.Work(ctx))
	if n := len(desk.All()); n != 0 {
		t.Fatalf("%d tasks before anybody approved", n)
	}
	must(t, a.Proposals.Do(ctx, cara, "f1", Approve))
	k.err = errors.New("argus is away")
	if a.Work(ctx) == nil {
		t.Error("the agent acted without argus")
	}
	phase(t, a.Proposals, "f1", Approved)
	k.err = nil
	must(t, a.Work(ctx))
	must(t, a.Work(ctx))
	phase(t, a.Proposals, "f1", Done)
	if all := desk.All(); len(all) != 1 || all[0].What != "Welcome Acme to Apex" {
		t.Errorf("the tasks are %v", all)
	}
	must(t, a.Proposals.Do(ctx, cara, "f2", Approve))
	k.holds = false
	must(t, a.Work(ctx))
	phase(t, a.Proposals, "f2", Outdated)
	if n := len(desk.All()); n != 1 {
		t.Errorf("%d tasks after a fact changed", n)
	}
}

// TestAgentFails checks that a task which the desk refuses ends as failed.
func TestAgentFails(t *testing.T) {
	a := &Agent{Knows: &known{plans: plans, holds: true}, Proposals: NewMemory(time.Now), Desk: broken{}}
	_, err := a.Look(t.Context())
	must(t, err)
	must(t, a.Proposals.Do(t.Context(), cara, "f1", Approve))
	if a.Work(t.Context()) == nil {
		t.Error("nobody heard that the desk is closed")
	}
	phase(t, a.Proposals, "f1", Failed)
}

// answers are what argus gives for the sample data, cut to what the agent reads.
var answers = map[string]string{
	"search_facts": `{"by_kind": {"facts": [
		{"id": "ass_2", "label": "Acme subscribes to Apex", "subject": "Acme", "subject_id": "ent_1", "object": "Apex",
		 "valid_from": "2026-05-02", "valid_to": null, "state": "committed",
		 "evidence": [{"doc_title": "call 7", "quote": "Acme is on Apex."}]},
		{"id": "ass_3", "label": "Birch subscribes to Apex", "subject": "Birch", "subject_id": "ent_2",
		 "object": "Apex",
		 "state": "committed", "evidence": []}]}}`,
	"entity_timeline": `{"lanes": [{"property_id": "subscribesTo", "inverse": false, "bars": [
		{"id": "ass_1", "value": "Launch"}, {"id": "ass_2", "value": "Apex"}]}]}`,
	"fact_history": `{"versions": [
		{"tx_to": "2026-05-24",
		 "fact": {"subject": "Acme", "property": "subscribes to", "value": "Scale", "state": "committed"}},
		{"tx_to": null,
		 "fact": {"subject": "Acme", "property": "subscribes to", "value": "Apex", "state": "committed"}}]}`,
	"ended_history": `{"versions": [{"tx_to": null, "valid_to": "2026-11-01",
		"fact": {"subject": "Acme", "property": "subscribes to", "value": "Apex", "state": "committed"}}]}`,
}

// TestArgus reads from an MCP server that answers as argus does.
func TestArgus(t *testing.T) {
	s := mcp.NewServer(&mcp.Implementation{Name: "argus", Version: "test"}, nil)
	for name, answer := range answers {
		s.AddTool(&mcp.Tool{Name: name, InputSchema: json.RawMessage(`{"type":"object"}`)},
			func(_ context.Context, r *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				if strings.Contains(string(r.Params.Arguments), "nothing") {
					return &mcp.CallToolResult{StructuredContent: map[string]any{"error": "no such fact"}}, nil
				}
				if strings.Contains(string(r.Params.Arguments), "ended") {
					return &mcp.CallToolResult{StructuredContent: json.RawMessage(answers["ended_history"])}, nil
				}
				return &mcp.CallToolResult{StructuredContent: json.RawMessage(answer)}, nil
			})
	}
	web := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true}))
	defer web.Close()
	a, err := DialArgus(t.Context(), web.URL)
	must(t, err)
	defer func() { _ = a.Close() }()
	got, err := a.Plans(t.Context())
	must(t, err)
	want := Plan{Customer: "Acme", Before: "Launch", Now: "Apex", Since: "2026-05-02", Fact: "ass_2",
		Statement: "Acme subscribes to Apex", Quote: "Acme is on Apex.", Source: "call 7"}
	if len(got) != 1 || got[0] != want {
		t.Errorf("the plans are %+v", got)
	}
	for statement, holds := range map[string]bool{want.Statement: true, "Acme subscribes to Scale": false} {
		if still, err := a.Holds(t.Context(), "ass_2", statement); err != nil || still != holds {
			t.Errorf("%q holds: %v, %v", statement, still, err)
		}
	}
	if still, err := a.Holds(t.Context(), "ended", want.Statement); err != nil || still {
		t.Errorf("a fact that ended holds: %v, %v", still, err)
	}
	if _, err := a.Holds(t.Context(), "nothing", ""); err == nil {
		t.Error("a fact that is not there gave no error")
	}
}

// TestPage clicks through the page.
func TestPage(t *testing.T) {
	desk := &List{}
	a := &Agent{Knows: &known{plans: plans, holds: true}, Proposals: NewMemory(time.Now), Desk: desk}
	web := httptest.NewServer((&Page{Agent: a, Tasks: desk, Argus: "http://argus.invalid"}).Handler())
	defer web.Close()
	click := func(path, as string) string {
		t.Helper()
		res, err := http.PostForm(web.URL+path, url.Values{"as": {as}})
		must(t, err)
		defer func() { _ = res.Body.Close() }()
		var b strings.Builder
		_, err = b.WriteString(res.Request.URL.Query().Get("problem") + "|" + res.Request.URL.Query().Get("note"))
		must(t, err)
		return b.String()
	}
	for _, c := range []struct{ path, as, want string }{
		{"/look", "cara", "|The agent read argus and proposed"},
		{"/proposals/f1/approve", "agent", "Only a person decides."},
		{"/proposals/f1/approve", "ann", "The person whose agent asked"},
		{"/proposals/f1/approve", "cara", "|Approved."},
		{"/proposals/f2/reject", "cara", "|Rejected."},
	} {
		if got := click(c.path, c.as); !strings.HasPrefix(got, c.want) {
			t.Errorf("%s as %s says %q", c.path, c.as, got)
		}
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, web.URL+"/proposals/f2/approve", nil)
	must(t, err)
	req.Header.Set("Origin", "https://elsewhere.invalid")
	res, err := http.DefaultClient.Do(req)
	must(t, err)
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusForbidden {
		t.Errorf("a write from another site gave %d", res.StatusCode)
	}
}
