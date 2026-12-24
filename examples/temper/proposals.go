// What the demo is about: proposals of follow-up tasks, who may move them and how. Two versions of Proposals exist, one
// in memory and one on Temper, and both pass the same test.

package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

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
