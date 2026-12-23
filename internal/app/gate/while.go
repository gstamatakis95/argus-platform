// Requests that stay open: what let them in is asked again while they run.

package gate

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/gstamatakis95/argus-core/ports/scope"
)

// recheck is how often a request that is still running is asked about.
const recheck = 30 * time.Second

// right is an action on a scope.
type right struct {
	scope  scope.Scope
	action string
}

// granted are the rights one request was let in with.
type granted struct {
	mu     sync.Mutex
	rights []right
}

// add notes a right once. A request nobody watches has no list.
func (g *granted) add(r right) {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if !slices.Contains(g.rights, r) {
		g.rights = append(g.rights, r)
	}
}

// all is a copy of the list.
func (g *granted) all() []right {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.rights)
}

// while is a context that ends once the caller has lost a right the request was let in with. An access service that is
// silent ends nothing. The caller of while stops the asking when the request is over.
func (g *Gate) while(ctx context.Context, c caller) (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(ctx)
	go func() {
		tick := time.NewTicker(g.again)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			if err := g.still(ctx, c); err != nil {
				cancel(err)
				return
			}
		}
	}()
	return ctx, func() { cancel(nil) }
}

// still returns the refusal of the first right that is gone.
func (g *Gate) still(ctx context.Context, c caller) error {
	for _, r := range c.granted.all() {
		var no *Denied
		if err := g.Allow(ctx, r.scope, r.action); errors.As(err, &no) {
			return no
		}
	}
	return nil
}
