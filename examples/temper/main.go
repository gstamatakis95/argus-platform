// Command temper is a demo of argus as the source of knowledge for an app that acts. An agent reads the graph of argus
// over MCP and proposes follow-up tasks. A person approves, and only then is a task made. The proposals are kept in
// memory, or on a Temper server when -temper names one. README.md says how to run both.
package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	_ "embed"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// main runs a command and reports its error.
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "temper demo:", err)
		os.Exit(1)
	}
}

// run picks the command. Without one it serves the page.
func run(ctx context.Context, args []string) error {
	switch {
	case len(args) == 2 && args[0] == "keys":
		return MakeKeys(args[1])
	case len(args) == 3 && args[0] == "register":
		folder, err := Register(ctx, args[1], args[2])
		if err == nil {
			fmt.Println(folder)
		}
		return err
	case len(args) == 3 && args[0] == "deploy":
		return Deploy(ctx, args[1], args[2])
	}
	return serve(ctx, args)
}

// serve shows the page until it is interrupted.
func serve(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("temper", flag.ContinueOnError)
	argus := fs.String("argus", "http://127.0.0.1:8080", "address of argus")
	folder := fs.String("temper", "", "folder made by start-temper.sh. Without it the proposals are kept in memory")
	addr := fs.String("addr", "127.0.0.1:8099", "address of the page")
	if err := fs.Parse(args); err != nil {
		return err
	}
	var proposals Proposals = NewMemory(time.Now)
	if *folder != "" {
		t, err := OpenTemper(*folder)
		if err != nil {
			return err
		}
		proposals = t
	}
	knows, err := DialArgus(ctx, *argus+"/mcp")
	if err != nil {
		return err
	}
	defer func() { _ = knows.Close() }()
	desk := &List{}
	a := &Agent{Knows: knows, Proposals: proposals, Desk: desk}
	go work(ctx, a)
	p := &Page{Agent: a, Tasks: desk, Argus: *argus}
	s := &http.Server{Addr: *addr, Handler: p.Handler(), ReadHeaderTimeout: 5 * time.Second}
	context.AfterFunc(ctx, func() { _ = s.Close() })
	slog.Info("open http://"+*addr, "proposals", proposals.Name())
	if err := s.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// work lets the agent carry out what was approved, once a second. It logs a problem once and not every second.
func work(ctx context.Context, a *Agent) {
	last := ""
	for tick := time.Tick(time.Second); ; {
		select {
		case <-ctx.Done():
			return
		case <-tick:
		}
		now := ""
		if err := a.Work(ctx); err != nil {
			now = err.Error()
		}
		if now != last && now != "" {
			slog.Warn("the agent could not finish its work and tries again", "problem", now)
		}
		last = now
	}
}

// The agent. It reads argus, proposes tasks and carries out what a person approved. It follows plain rules and asks no
// model, so the demo costs nothing and gives the same answer each time. A model could take the place of draft.

// Task is what the agent makes once a person approved it.
type Task struct {
	Proposal string
	Customer string
	What     string
}

// Desk takes tasks. The same proposal twice leaves one task, so trying again is safe.
type Desk interface {
	Add(ctx context.Context, t Task) error
}

// List is a desk in memory, in place of a real system for tasks.
type List struct {
	mu    sync.Mutex
	tasks []Task
}

// Add takes a task.
func (l *List) Add(_ context.Context, t Task) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, have := range l.tasks {
		if have.Proposal == t.Proposal {
			return nil
		}
	}
	l.tasks = append(l.tasks, t)
	return nil
}

// All gives the tasks so far.
func (l *List) All() []Task {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]Task(nil), l.tasks...)
}

// Agent joins what argus knows with what the proposals allow.
type Agent struct {
	Knows     Knowledge
	Proposals Proposals
	Desk      Desk
}

// Look reads the plans in argus and proposes a task where one is due. It gives how many proposals are new. The id comes
// from the fact, so a second look proposes nothing twice.
func (a *Agent) Look(ctx context.Context) (int, error) {
	plans, err := a.Knows.Plans(ctx)
	if err != nil {
		return 0, err
	}
	added := 0
	for _, p := range plans {
		d, due := draft(p)
		if !due {
			continue
		}
		switch err := a.Proposals.Propose(ctx, agent, p.Fact, d); {
		case errors.Is(err, ErrExists):
		case err != nil:
			return added, err
		default:
			added++
		}
	}
	return added, nil
}

// draft is the task for a plan, if one is due.
func draft(p Plan) (Draft, bool) {
	d := Draft{Customer: p.Customer, Fact: p.Fact, Statement: p.Statement, Quote: p.Quote, Source: p.Source}
	switch {
	case p.Ends != "":
		d.Task = "Call " + p.Customer + " about renewing " + p.Now
		d.Reason = fmt.Sprintf("%s ends on %s.", p.Now, p.Ends)
	case p.Before != "" && p.Before != p.Now:
		d.Task = "Welcome " + p.Customer + " to " + p.Now
		d.Reason = fmt.Sprintf("Moved from %s to %s on %s.", p.Before, p.Now, p.Since)
	default:
		return Draft{}, false
	}
	return d, true
}

// Work carries out every approved proposal. Just before it acts it asks argus again, and a proposal whose fact changed
// in the meantime ends as outdated. When argus does not answer, the proposal stays approved for the next time.
func (a *Agent) Work(ctx context.Context) error {
	all, err := a.Proposals.List(ctx)
	if err != nil {
		return err
	}
	var problems []error
	for _, p := range all {
		if p.Phase == Approved {
			problems = append(problems, a.carryOut(ctx, p))
		}
	}
	return errors.Join(problems...)
}

// carryOut makes the task of one proposal.
func (a *Agent) carryOut(ctx context.Context, p Proposal) error {
	holds, err := a.Knows.Holds(ctx, p.Fact, p.Statement)
	if err != nil {
		return err
	}
	if !holds {
		return a.Proposals.Do(ctx, agent, p.ID, Outdate)
	}
	if err := a.Proposals.Do(ctx, agent, p.ID, Start); err != nil {
		return err
	}
	if err := a.Desk.Add(ctx, Task{Proposal: p.ID, Customer: p.Customer, What: p.Task}); err != nil {
		return errors.Join(err, a.Proposals.Do(ctx, agent, p.ID, Fail))
	}
	return a.Proposals.Do(ctx, agent, p.ID, Finish)
}

// What the agent reads. Argus is reached over MCP, the way any agent reaches it, and nothing in argus knows this demo.

// Plan is a fact about the plan a customer is on, with the plan before it.
type Plan struct {
	Customer  string
	Before    string
	Now       string
	Since     string
	Ends      string
	Fact      string
	Statement string
	Quote     string
	Source    string
}

// Knowledge is what the agent needs to know.
type Knowledge interface {
	// Plans gives the current plan of every customer.
	Plans(ctx context.Context) ([]Plan, error)
	// Holds tells whether a fact still says the same.
	Holds(ctx context.Context, fact, statement string) (bool, error)
}

// plansProperty is the property of the sample data that links a customer to its plan.
const plansProperty = "subscribesTo"

// Argus reads from the MCP server of argus.
type Argus struct{ session *mcp.ClientSession }

// DialArgus connects to the MCP address of argus, such as http://127.0.0.1:8080/mcp.
func DialArgus(ctx context.Context, url string) (*Argus, error) {
	c := mcp.NewClient(&mcp.Implementation{Name: "follow-up-demo", Version: "1"}, nil)
	s, err := c.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: url, DisableStandaloneSSE: true}, nil)
	if err != nil {
		return nil, fmt.Errorf("argus at %s: %w", url, err)
	}
	return &Argus{session: s}, nil
}

// Close ends the connection.
func (a *Argus) Close() error { return a.session.Close() }

// ask calls a tool and reads its answer into out.
func (a *Argus) ask(ctx context.Context, tool string, args map[string]any, out any) error {
	res, err := a.session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		return fmt.Errorf("argus tool %s: %w", tool, err)
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		return err
	}
	var said struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(raw, &said); err != nil {
		return fmt.Errorf("argus tool %s: %w", tool, err)
	}
	if res.IsError || said.Error != "" {
		return fmt.Errorf("argus tool %s: %s", tool, said.Error)
	}
	return json.Unmarshal(raw, out)
}

// found is a fact as search_facts gives it.
type found struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Subject   string `json:"subject"`
	SubjectID string `json:"subject_id"`
	Object    string `json:"object"`
	ValidFrom string `json:"valid_from"`
	ValidTo   string `json:"valid_to"`
	State     string `json:"state"`
	Evidence  []struct {
		Title string `json:"doc_title"`
		Quote string `json:"quote"`
	} `json:"evidence"`
}

// Plans gives the current plan of every customer. A fact without a quote is left out, since nobody could check it.
func (a *Argus) Plans(ctx context.Context) ([]Plan, error) {
	var res struct {
		ByKind struct {
			Facts []found `json:"facts"`
		} `json:"by_kind"`
	}
	err := a.ask(ctx, "search_facts", map[string]any{"query": "subscribes to", "property_id": plansProperty,
		"limit": 50}, &res)
	if err != nil {
		return nil, err
	}
	var out []Plan
	for _, f := range res.ByKind.Facts {
		if f.State != "committed" || len(f.Evidence) == 0 {
			continue
		}
		before, err := a.before(ctx, f)
		if err != nil {
			return nil, err
		}
		p := Plan{Customer: f.Subject, Before: before, Now: f.Object, Since: f.ValidFrom, Ends: f.ValidTo, Fact: f.ID,
			Statement: f.Label, Quote: f.Evidence[0].Quote, Source: f.Evidence[0].Title}
		for _, e := range f.Evidence {
			if p.Ends != "" && strings.Contains(e.Quote, p.Ends) {
				p.Quote, p.Source = e.Quote, e.Title
			}
		}
		out = append(out, p)
	}
	return out, nil
}

// before is the plan a customer had just before this one, empty when argus knows of none.
func (a *Argus) before(ctx context.Context, f found) (string, error) {
	var res struct {
		Lanes []struct {
			Property string `json:"property_id"`
			Inverse  bool   `json:"inverse"`
			Bars     []struct {
				ID    string `json:"id"`
				Value string `json:"value"`
			} `json:"bars"`
		} `json:"lanes"`
	}
	if err := a.ask(ctx, "entity_timeline", map[string]any{"entity_id": f.SubjectID}, &res); err != nil {
		return "", err
	}
	for _, l := range res.Lanes {
		if l.Property != plansProperty || l.Inverse {
			continue
		}
		last := ""
		for _, b := range l.Bars {
			if b.ID == f.ID {
				return last, nil
			}
			last = b.Value
		}
	}
	return "", nil
}

// Holds tells whether argus still believes a fact and it still says the same.
func (a *Argus) Holds(ctx context.Context, fact, statement string) (bool, error) {
	var res struct {
		Versions []struct {
			Until string `json:"tx_to"`
			Ends  string `json:"valid_to"`
			Fact  struct {
				Subject  string `json:"subject"`
				Property string `json:"property"`
				Value    string `json:"value"`
				State    string `json:"state"`
			} `json:"fact"`
		} `json:"versions"`
	}
	if err := a.ask(ctx, "fact_history", map[string]any{"fact_id": fact}, &res); err != nil {
		return false, err
	}
	if len(res.Versions) == 0 {
		return false, errors.New("argus gave no version of the fact")
	}
	v := res.Versions[len(res.Versions)-1]
	says := v.Fact.Subject + " " + v.Fact.Property + " " + v.Fact.Value
	over := v.Until != "" || v.Ends != "" && v.Ends <= time.Now().UTC().Format(time.DateOnly)
	return !over && v.Fact.State == "committed" && says == statement, nil
}

// The keys of a demo on Temper. Temper takes no passwords. It trusts an issuer, which is this program here, and reads
// who calls from the tokens that the issuer signs. A real installation has its own sign-in service in this place.

// The names in the tokens. The addresses only have to be the same on both sides, nobody opens them.
const (
	operatorIssuer = "https://operator.argus-demo.invalid/"
	peopleIssuer   = "https://people.argus-demo.invalid/"
	keyID          = "k1"
	agentClient    = "follow-up-agent"
)

// Keys sign for the operator of the server and for the people who use it.
type Keys struct{ operator, people *ecdsa.PrivateKey }

// MakeKeys writes new keys into a folder, and the operator's public key as temper-serve wants it.
func MakeKeys(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	k := Keys{}
	for name, into := range map[string]**ecdsa.PrivateKey{"operator.pem": &k.operator, "people.pem": &k.people} {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return err
		}
		der, err := x509.MarshalECPrivateKey(key)
		if err != nil {
			return err
		}
		text := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der})
		if err := os.WriteFile(filepath.Join(dir, name), text, 0o600); err != nil {
			return err
		}
		*into = key
	}
	x, y, err := point(k.operator)
	if err != nil {
		return err
	}
	line := operatorIssuer + "\n" + keyID + "\n" + x + "\n" + y + "\n"
	return os.WriteFile(filepath.Join(dir, "operator-issuer"), []byte(line), 0o600)
}

// ReadKeys reads the keys of a folder.
func ReadKeys(dir string) (*Keys, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	k := &Keys{}
	for name, into := range map[string]**ecdsa.PrivateKey{"operator.pem": &k.operator, "people.pem": &k.people} {
		text, err := root.ReadFile(name)
		if err != nil {
			return nil, err
		}
		block, _ := pem.Decode(text)
		if block == nil {
			return nil, errors.New(name + " holds no key")
		}
		if *into, err = x509.ParseECPrivateKey(block.Bytes); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
	}
	return k, nil
}

// point gives the two halves of a public key in hex.
func point(k *ecdsa.PrivateKey) (x, y string, err error) {
	raw, err := k.PublicKey.Bytes()
	if err != nil {
		return "", "", err
	}
	return fmt.Sprintf("%x", raw[1:33]), fmt.Sprintf("%x", raw[33:]), nil
}

// person signs a token for someone who uses the app. The client in the token tells Temper that an agent calls.
func (k *Keys) person(c Caller) (string, error) {
	client := ""
	if c.Agent {
		client = agentClient
	}
	return sign(k.people, claims{Issuer: peopleIssuer, Audience: "records", Subject: c.Name, Client: client})
}

// platform signs a token for the operator.
func (k *Keys) platform() (string, error) {
	return sign(k.operator, claims{Issuer: operatorIssuer, Audience: "platform", Subject: "operator"})
}

// claims are what a token says. The audience is one text and no list.
type claims struct {
	Issuer   string `json:"iss"`
	Audience string `json:"aud"`
	Subject  string `json:"sub"`
	Expires  int64  `json:"exp"`
	Client   string `json:"client_id,omitempty"`
}

// sign makes a token that is good for ten minutes.
func sign(key *ecdsa.PrivateKey, c claims) (string, error) {
	s, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: key},
		(&jose.SignerOptions{}).WithHeader("kid", keyID))
	if err != nil {
		return "", err
	}
	c.Expires = time.Now().Add(10 * time.Minute).Unix()
	return jwt.Signed(s).Claims(c).Serialize()
}

// The version of Proposals that needs no server. It is the default, so the demo works fully without Temper.

// The two clocks, the same as in proposals.qnt.
const (
	answerWithin = 7 * 24 * time.Hour
	actWithin    = 5 * time.Minute
)

// rule says from where a move leads to where, and whether a person or an agent makes it.
type rule struct {
	from   []Phase
	to     Phase
	person bool
}

// rules are the moves, the same as in proposals.qnt.
var rules = map[Move]rule{
	Approve: {from: []Phase{Proposed, Unsure, Failed}, to: Approved, person: true},
	Reject:  {from: []Phase{Proposed, Unsure, Failed}, to: Rejected, person: true},
	Start:   {from: []Phase{Approved}, to: Acting},
	Outdate: {from: []Phase{Approved}, to: Outdated},
	Finish:  {from: []Phase{Acting}, to: Done},
	Fail:    {from: []Phase{Acting}, to: Failed},
}

// kept is a proposal in memory.
type kept struct {
	Proposal
	askedFor string
	steps    []Step
}

// Memory keeps proposals in the process.
type Memory struct {
	mu  sync.Mutex
	all map[string]*kept
	now func() time.Time
}

// NewMemory makes an empty one with a clock.
func NewMemory(now func() time.Time) *Memory { return &Memory{all: map[string]*kept{}, now: now} }

// Name says what keeps the proposals.
func (m *Memory) Name() string { return "the version in memory" }

// Propose adds a proposal.
func (m *Memory) Propose(_ context.Context, by Caller, id string, d Draft) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case m.all[id] != nil:
		return ErrExists
	case !by.Agent:
		return refuse("Only an agent proposes.")
	case d.Fact == "":
		return refuse("A proposal names the fact it rests on.")
	case d.Quote == "":
		return refuse("A proposal quotes where the fact was said.")
	}
	k := &kept{Proposal: Proposal{Draft: d, ID: id}, askedFor: by.Name}
	k.to("propose", Proposed, m.now())
	m.all[id] = k
	return nil
}

// Do makes a move.
func (m *Memory) Do(_ context.Context, by Caller, id string, move Move) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := m.all[id]
	if k == nil {
		return refuse("There is no such proposal.")
	}
	k.tick(m.now())
	r, known := rules[move]
	switch {
	case !known:
		return refuse("There is no such move.")
	case r.person && by.Agent:
		return refuse("Only a person decides.")
	case r.person && !slices.Contains(reviewers, by):
		return refuse("Only a reviewer decides.")
	case !r.person && !by.Agent:
		return refuse("Only an agent does this.")
	case move == Approve && by.Name == k.askedFor:
		return refuse("The person whose agent asked cannot approve.")
	case !slices.Contains(r.from, k.Phase):
		return refuse("A proposal that is %s cannot %s.", strings.ToLower(string(k.Phase)), move)
	}
	if move == Start {
		k.Starts++
	}
	k.to(string(move), r.to, m.now())
	return nil
}

// List gives every proposal.
func (m *Memory) List(context.Context) ([]Proposal, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Proposal, 0, len(m.all))
	for _, k := range m.all {
		k.tick(m.now())
		out = append(out, k.Proposal)
	}
	return out, nil
}

// History gives what happened to a proposal.
func (m *Memory) History(_ context.Context, id string) ([]Step, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := m.all[id]
	if k == nil {
		return nil, refuse("There is no such proposal.")
	}
	k.tick(m.now())
	return slices.Clone(k.steps), nil
}

// tick makes the moves of the clock.
func (k *kept) tick(now time.Time) {
	switch {
	case k.Phase == Proposed && !now.Before(k.Updated.Add(answerWithin)):
		k.to("expire", Expired, k.Updated.Add(answerWithin))
	case k.Phase == Acting && !now.Before(k.Updated.Add(actWithin)):
		k.to("lose", Unsure, k.Updated.Add(actWithin))
	}
}

// to puts a proposal in a phase.
func (k *kept) to(move string, p Phase, at time.Time) {
	k.Phase, k.Updated = p, at
	k.steps = append(k.steps, Step{Move: move, Phase: p, At: at})
}

// The page of the demo: what waits for a decision, what was decided, and what the agent did.

//go:embed page.html
var pageHTML string

// page is the template.
var page = template.Must(template.New("page").Funcs(template.FuncMap{
	"clock": func(t time.Time) string { return t.Local().Format("15:04:05") },
	"lower": func(p Phase) string { return strings.ToLower(string(p)) },
}).Parse(pageHTML))

// callers are the people and the agent one can be on the page.
var callers = map[string]Caller{"ann": ann, "ben": ben, "cara": cara, "agent": agent}

// Page serves the demo.
type Page struct {
	Agent *Agent
	Tasks *List
	Argus string
}

// row is a proposal with its history.
type row struct {
	Proposal
	Steps []Step
	// Open is set while a person can decide.
	Open bool
}

// view is what the template shows.
type view struct {
	As, Keeper, Argus string
	Note, Problem     string
	Rows              []row
	Tasks             []Task
}

// Handler gives the routes. Writes from another site are refused.
func (p *Page) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", p.show)
	mux.HandleFunc("POST /look", p.look)
	mux.HandleFunc("POST /proposals/{id}/{move}", p.decide)
	return http.NewCrossOriginProtection().Handler(mux)
}

// who is the caller chosen on the page, Cara at first.
func who(r *http.Request) string {
	if _, ok := callers[r.FormValue("as")]; ok {
		return r.FormValue("as")
	}
	return "cara"
}

// show draws the page.
func (p *Page) show(w http.ResponseWriter, r *http.Request) {
	v := view{As: who(r), Keeper: p.Agent.Proposals.Name(), Argus: p.Argus, Note: r.FormValue("note"),
		Problem: r.FormValue("problem"), Tasks: p.Tasks.All()}
	rows, err := p.rows(r.Context())
	if err != nil {
		slog.Error("read the proposals", "err", err)
		v.Problem = "The proposals cannot be read now. The server that keeps them does not answer."
	}
	v.Rows = rows
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := page.Execute(w, v); err != nil {
		slog.Error("draw the page", "err", err)
	}
}

// rows reads the proposals with their histories, those that wait for a person first.
func (p *Page) rows(ctx context.Context) ([]row, error) {
	all, err := p.Agent.Proposals.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]row, 0, len(all))
	for _, x := range all {
		steps, err := p.Agent.Proposals.History(ctx, x.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, row{Proposal: x, Steps: steps, Open: slices.Contains(rules[Approve].from, x.Phase)})
	}
	slices.SortFunc(out, func(a, b row) int {
		if a.Open != b.Open {
			if a.Open {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Customer, b.Customer)
	})
	return out, nil
}

// look lets the agent read argus.
func (p *Page) look(w http.ResponseWriter, r *http.Request) {
	added, err := p.Agent.Look(r.Context())
	note := "The agent read argus and found nothing new."
	if added > 0 {
		note = "The agent read argus and proposed something. Nothing happens until a person approves."
	}
	back(w, r, note, err)
}

// decide sends the decision of whoever is chosen on the page. Whether they may is not decided here.
func (p *Page) decide(w http.ResponseWriter, r *http.Request) {
	move, as := Move(r.PathValue("move")), who(r)
	if move != Approve && move != Reject {
		http.NotFound(w, r)
		return
	}
	err := p.Agent.Proposals.Do(r.Context(), callers[as], r.PathValue("id"), move)
	note := "Rejected. No task is made."
	if move == Approve {
		note = "Approved. The agent asks argus once more whether the fact still holds, then makes the task."
	}
	back(w, r, note, err)
}

// back shows the page again with what happened.
func back(w http.ResponseWriter, r *http.Request, note string, err error) {
	q := url.Values{"as": {who(r)}}
	var no *Refusal
	switch {
	case errors.As(err, &no):
		q.Set("problem", no.Words)
	case err != nil:
		slog.Error("the page", "err", err)
		q.Set("problem", "That did not work, a server does not answer. Nothing was changed.")
	default:
		q.Set("note", note)
	}
	http.Redirect(w, r, "/?"+q.Encode(), http.StatusSeeOther)
}

// What the demo is about: proposals of follow-up tasks, who may move them and how. Two versions of Proposals exist, one
// in memory and one on Temper, and both pass the same test.

// Phase is where a proposal stands.
type Phase string

// The phases of a proposal. Unsure means that the agent went silent after it started, so nobody knows if there is a
// task.
const (
	Proposed Phase = "Proposed"
	Approved Phase = "Approved"
	Acting   Phase = "Acting"
	Unsure   Phase = "Unsure"
	Done     Phase = "Done"
	Failed   Phase = "Failed"
	Outdated Phase = "Outdated"
	Rejected Phase = "Rejected"
	Expired  Phase = "Expired"
)

// Move is a step that a proposal can take.
type Move string

// The moves that a caller may ask for. The clock makes two more by itself: a proposal expires after seven days without
// an answer, and a started task becomes unsure after five minutes without news.
const (
	Approve Move = "approve"
	Reject  Move = "reject"
	Start   Move = "start"
	Outdate Move = "outdate"
	Finish  Move = "finish"
	Fail    Move = "fail"
)

// Caller is who asks. An agent acts for a person and carries that person's name.
type Caller struct {
	Name  string
	Agent bool
}

// String names the caller for people.
func (c Caller) String() string {
	name := strings.ToUpper(c.Name[:1]) + c.Name[1:]
	if c.Agent {
		return name + "'s agent"
	}
	return name
}

// The people of the demo. The agent works for Ann. Ann and Cara may review, Ben may not.
var (
	ann   = Caller{Name: "ann"}
	ben   = Caller{Name: "ben"}
	cara  = Caller{Name: "cara"}
	agent = Caller{Name: "ann", Agent: true}
)

// reviewers are the people who may decide.
var reviewers = []Caller{ann, cara}

// Draft is what an agent proposes, with the fact it rests on.
type Draft struct {
	Customer string `json:"customer"`
	Task     string `json:"task"`
	Reason   string `json:"reason"`
	// Fact is the id of the fact in argus, and Statement is what the fact said when the agent read it.
	Fact      string `json:"fact"`
	Statement string `json:"statement"`
	Quote     string `json:"quote"`
	Source    string `json:"source"`
}

// Proposal is a draft with what became of it.
type Proposal struct {
	Draft
	ID      string    `json:"-"`
	Phase   Phase     `json:"phase"`
	Starts  int       `json:"starts"`
	Updated time.Time `json:"-"`
}

// Step is one entry in the history of a proposal.
type Step struct {
	Move  string
	Phase Phase
	At    time.Time
}

// Proposals keeps proposals and decides which moves are allowed. Refusals are a *Refusal, with words for the caller.
type Proposals interface {
	// Name says what keeps the proposals.
	Name() string
	// Propose adds a proposal. It gives ErrExists when the id is taken.
	Propose(ctx context.Context, by Caller, id string, d Draft) error
	// Do makes a move.
	Do(ctx context.Context, by Caller, id string, m Move) error
	// List gives every proposal.
	List(ctx context.Context) ([]Proposal, error)
	// History gives what happened to a proposal, the oldest step first.
	History(ctx context.Context, id string) ([]Step, error)
}

// ErrExists says that a proposal with this id is there already.
var ErrExists = errors.New("the proposal exists")

// Refusal is a move that is not allowed.
type Refusal struct{ Words string }

// Error is the reason in words.
func (r *Refusal) Error() string { return r.Words }

// refuse makes a refusal.
func refuse(format string, args ...any) error { return &Refusal{Words: fmt.Sprintf(format, args...)} }

// Puts the app on a new Temper server, in two steps with Temper's own admission between them. start-temper.sh runs
// them.

// Setup is where the app is, kept in setup.json.
type Setup struct {
	URL    string `json:"url"`
	Tenant string `json:"tenant"`
	App    string `json:"app"`
}

// setupFile is the name of the file in the folder.
const setupFile = "setup.json"

// readSetup reads the file.
func readSetup(dir string) (Setup, error) {
	var s Setup
	root, err := os.OpenRoot(dir)
	if err != nil {
		return s, err
	}
	defer func() { _ = root.Close() }()
	raw, err := root.ReadFile(setupFile)
	if err != nil {
		return s, err
	}
	return s, json.Unmarshal(raw, &s)
}

// Register makes a tenant that trusts our issuer, and an app in it. It gives the name of the folder in which the
// server looks for the verdicts of the app.
func Register(ctx context.Context, dir, url string) (string, error) {
	keys, err := ReadKeys(dir)
	if err != nil {
		return "", err
	}
	platform, err := keys.platform()
	if err != nil {
		return "", err
	}
	s, c := Setup{URL: url}, &http.Client{Timeout: time.Minute}
	if err := post(ctx, c, platform, url+"/tenants", struct{}{}, &s); err != nil {
		return "", fmt.Errorf("make a tenant: %w", err)
	}
	x, y, err := point(keys.people)
	if err != nil {
		return "", err
	}
	issuer := map[string]any{"issuer": peopleIssuer, "audience": "records", "signs_people_in": true,
		"keys": []map[string]string{{"kid": keyID, "crv": "P-256", "x": x, "y": y}}}
	if err := post(ctx, c, platform, url+"/tenants/"+s.Tenant+"/issuers", issuer, nil); err != nil {
		return "", fmt.Errorf("trust the issuer: %w", err)
	}
	owner, err := keys.person(ann)
	if err != nil {
		return "", err
	}
	name := map[string]string{"readable_name": "argus follow-ups"}
	if err := post(ctx, c, owner, url+"/apps", name, &s); err != nil {
		return "", fmt.Errorf("make the app: %w", err)
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return "", err
	}
	folder := fmt.Sprintf("t%032s-a%032s-", s.Tenant, s.App)
	return folder, os.WriteFile(filepath.Join(dir, setupFile), raw, 0o600)
}

// Deploy hands the app to the server, waits until it is taken and names the reviewers.
func Deploy(ctx context.Context, dir, spec string) error {
	t, err := OpenTemper(dir)
	if err != nil {
		return err
	}
	platform, err := t.keys.platform()
	if err != nil {
		return err
	}
	owner, err := t.keys.person(ann)
	if err != nil {
		return err
	}
	app := t.setup.URL + "/apps/" + t.setup.App
	if err := t.deploy(ctx, owner, app+"/bundles", spec); err != nil {
		return err
	}
	grant := map[string]string{"issuer": peopleIssuer, "subject": ann.Name, "role": "owner"}
	grants := t.setup.URL + "/tenants/" + t.setup.Tenant + "/apps/" + t.setup.App + "/grants"
	if err := post(ctx, t.client, platform, grants, grant, nil); err != nil {
		return fmt.Errorf("make %s the owner: %w", ann, err)
	}
	for _, r := range reviewers {
		grant := map[string]string{"subject": r.Name, "role": "reviewer"}
		if err := post(ctx, t.client, owner, app+"/grants", grant, nil); err != nil {
			return fmt.Errorf("make %s a reviewer: %w", r, err)
		}
	}
	return nil
}

// deploy sends the app until the server says that it runs it, each time under the same key.
func (t *Temper) deploy(ctx context.Context, owner, address, spec string) error {
	text, err := os.ReadFile(filepath.Clean(spec))
	if err != nil {
		return err
	}
	key := rand.Text()
	for range 40 {
		var res struct {
			Taken bool `json:"nodes_confirmed"`
		}
		if err := postOnce(ctx, t.client, owner, key, address, text, &res); err != nil {
			return fmt.Errorf("deploy the app: %w", err)
		}
		if res.Taken {
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return errors.New("the server did not take the app in ten seconds")
}

// The version of Proposals on Temper. Every rule about who may do what is in proposals.qnt and is checked by Temper, so
// this file only sends moves and passes on the answer.

// Temper keeps proposals in a running Temper server.
type Temper struct {
	keys   *Keys
	setup  Setup
	client *http.Client
}

// OpenTemper reads the folder that start-temper.sh made.
func OpenTemper(dir string) (*Temper, error) {
	keys, err := ReadKeys(dir)
	if err != nil {
		return nil, err
	}
	s, err := readSetup(dir)
	if err != nil {
		return nil, err
	}
	return &Temper{keys: keys, setup: s, client: &http.Client{Timeout: 30 * time.Second}}, nil
}

// Name says what keeps the proposals.
func (t *Temper) Name() string { return "Temper at " + t.setup.URL }

// Propose adds a proposal.
func (t *Temper) Propose(ctx context.Context, by Caller, id string, d Draft) error {
	err := t.move(ctx, by, id, "propose", d)
	var no *answered
	if errors.As(err, &no) && no.Code == "record_exists" {
		return ErrExists
	}
	return worded(err, by, "propose")
}

// Do makes a move.
func (t *Temper) Do(ctx context.Context, by Caller, id string, m Move) error {
	return worded(t.move(ctx, by, id, string(m), struct{}{}), by, m)
}

// move sends one move.
func (t *Temper) move(ctx context.Context, by Caller, id, name string, input any) error {
	token, err := t.keys.person(by)
	if err != nil {
		return err
	}
	return post(ctx, t.client, token, t.record(id)+"/App."+name, input, nil)
}

// record is the address of one proposal.
func (t *Temper) record(id string) string {
	return fmt.Sprintf("%s('%s')", t.set(), url.PathEscape(id))
}

// set is the address of all proposals.
func (t *Temper) set() string { return t.setup.URL + "/apps/" + t.setup.App + "/tdata/Proposal" }

// stored is a proposal as Temper gives it.
type stored struct {
	Proposal
	Updated int64 `json:"updated"`
}

// List gives every proposal.
func (t *Temper) List(ctx context.Context) ([]Proposal, error) {
	var res struct {
		Rows []struct {
			ID     string `json:"id"`
			Fields stored `json:"fields"`
		} `json:"rows"`
	}
	if err := t.get(ctx, t.set()+"?$top=1000", &res); err != nil {
		return nil, err
	}
	out := make([]Proposal, 0, len(res.Rows))
	for _, v := range res.Rows {
		p := v.Fields.Proposal
		p.ID, p.Updated = v.ID, time.UnixMilli(v.Fields.Updated)
		out = append(out, p)
	}
	return out, nil
}

// History gives what happened to a proposal.
func (t *Temper) History(ctx context.Context, id string) ([]Step, error) {
	var res struct {
		Moves []struct {
			Action string `json:"action"`
			Time   int64  `json:"time"`
			Fields struct {
				Phase Phase `json:"phase"`
			} `json:"fields"`
		} `json:"moves"`
	}
	if err := t.get(ctx, t.record(id)+"/$history", &res); err != nil {
		return nil, worded(err, ann, "read")
	}
	out := make([]Step, 0, len(res.Moves))
	for _, m := range res.Moves {
		out = append(out, Step{Move: m.Action, Phase: m.Fields.Phase, At: time.UnixMilli(m.Time)})
	}
	return out, nil
}

// get reads an address as Ann.
func (t *Temper) get(ctx context.Context, address string, out any) error {
	token, err := t.keys.person(ann)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	return send(t.client, token, req, out)
}

// answered is an answer of Temper that is no success.
type answered struct {
	Status int    `json:"-"`
	Code   string `json:"code"`
	Words  string `json:"words"`
}

// Error is the answer in words.
func (a *answered) Error() string {
	if a.Words != "" {
		return a.Words
	}
	return fmt.Sprintf("Temper answered %d %s", a.Status, a.Code)
}

// worded turns a refusal of Temper into a Refusal and leaves every other error as it is. The policy of the app speaks
// of its statements by number, so that refusal says who may not do what instead.
func worded(err error, by Caller, move Move) error {
	var no *answered
	switch {
	case !errors.As(err, &no) || no.Status >= http.StatusInternalServerError:
		return err
	case no.Code == "not_allowed":
		return refuse("The policy on Temper does not let %s %s this.", by, move)
	}
	return &Refusal{Words: no.Error()}
}

// post sends a write with a key of its own, so that Temper takes it once.
func post(ctx context.Context, c *http.Client, token, address string, body, out any) error {
	return postOnce(ctx, c, token, rand.Text(), address, body, out)
}

// postOnce sends a write under a key. The same key again gives the first answer again and writes nothing.
func postOnce(ctx context.Context, c *http.Client, token, key, address string, body, out any) error {
	raw, isRaw := body.([]byte)
	if !isRaw {
		var err error
		if raw, err = json.Marshal(body); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Idempotency-Key", key)
	return send(c, token, req, out)
}

// send makes a request and reads the answer into out, when there is one to read.
func send(c *http.Client, token string, req *http.Request, out any) error {
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := c.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusOK {
		no := &answered{}
		_ = json.Unmarshal(raw, no)
		no.Status = res.StatusCode
		return no
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(raw, out)
}
