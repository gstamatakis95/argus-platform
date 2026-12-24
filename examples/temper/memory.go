// The version of Proposals that needs no server. It is the default, so the demo works fully without Temper.

package main

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"
)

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
