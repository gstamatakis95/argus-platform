// The agent. It reads argus, proposes tasks and carries out what a person approved. It follows plain rules and asks no
// model, so the demo costs nothing and gives the same answer each time. A model could take the place of draft.

package main

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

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
