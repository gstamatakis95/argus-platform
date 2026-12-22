// What the access service answered, kept in memory for a short time under a hash. A token is never kept.

package gate

import (
	"sync"
	"time"
)

// keepAnswers is how many answers a cache keeps before it forgets them all.
const keepAnswers = 10000

// answer is one answer and when it stops counting.
type answer[T any] struct {
	value T
	until time.Time
}

// cache keeps answers of one sort. The zero cache is empty and ready.
type cache[T any] struct {
	mu    sync.Mutex
	known map[[32]byte]answer[T]
}

// get is the answer kept under a key, and false when there is none or it is too old.
func (c *cache[T]) get(key [32]byte) (T, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	a, ok := c.known[key]
	if !ok || time.Now().After(a.until) {
		var none T
		return none, false
	}
	return a.value, true
}

// put keeps an answer for a while.
func (c *cache[T]) put(key [32]byte, value T, keep time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.known == nil || len(c.known) >= keepAnswers {
		c.known = map[[32]byte]answer[T]{}
	}
	c.known[key] = answer[T]{value: value, until: time.Now().Add(keep)}
}
