// The page of the demo: what waits for a decision, what was decided, and what the agent did.

package main

import (
	"context"
	_ "embed"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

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
