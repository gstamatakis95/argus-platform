// What the agent reads. Argus is reached over MCP, the way any agent reaches it, and nothing in argus knows this demo.

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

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
