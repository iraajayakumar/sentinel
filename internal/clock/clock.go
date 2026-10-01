// Package clock provides real and controllable simulation clocks.
package clock

import (
	"sync"
	"time"
)

// Clock supplies the current time for application logic.
type Clock interface {
	Now() time.Time
}

// Real returns the wall clock's current time.
type Real struct{}

func (Real) Now() time.Time { return time.Now() }

// Simulated is a concurrency-safe clock controlled by tests and replay tools.
type Simulated struct {
	mu  sync.RWMutex
	now time.Time
}

// NewSimulated creates a simulated clock starting at start.
func NewSimulated(start time.Time) *Simulated { return &Simulated{now: start} }

// Now returns the current simulated time.
func (clock *Simulated) Now() time.Time {
	clock.mu.RLock()
	defer clock.mu.RUnlock()
	return clock.now
}

// Set replaces the current simulated time.
func (clock *Simulated) Set(value time.Time) {
	clock.mu.Lock()
	clock.now = value
	clock.mu.Unlock()
}

// Advance moves simulated time forward or backward by delta.
func (clock *Simulated) Advance(delta time.Duration) {
	clock.mu.Lock()
	clock.now = clock.now.Add(delta)
	clock.mu.Unlock()
}
