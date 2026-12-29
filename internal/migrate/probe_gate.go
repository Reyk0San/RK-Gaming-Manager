package migrate

import (
	"context"
	"sync"
)

// DBProbeGate serializes a probe tick against destructive restoration.
// Admission stays closed on a drain timeout and requires explicit Resume.
type DBProbeGate struct {
	mu      sync.Mutex
	paused  bool
	active  chan struct{}
	allowed func() bool
}

// NewDBProbeGate optionally checks an external admission predicate (HTTP
// maintenance). The predicate must not call back into this gate.
func NewDBProbeGate(allowed func() bool) *DBProbeGate {
	return &DBProbeGate{allowed: allowed}
}

func (g *DBProbeGate) TryRun(tick func()) bool {
	g.mu.Lock()
	if g.paused || g.active != nil || (g.allowed != nil && !g.allowed()) {
		g.mu.Unlock()
		return false
	}
	done := make(chan struct{})
	g.active = done
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		g.active = nil
		close(done)
		g.mu.Unlock()
	}()
	tick()
	return true
}

// Pause prevents new ticks immediately and waits for any admitted tick,
// including its recovery callback, to finish.
func (g *DBProbeGate) Pause(ctx context.Context) error {
	g.mu.Lock()
	g.paused = true
	done := g.active
	g.mu.Unlock()
	if done == nil {
		return ctx.Err()
	}
	select {
	case <-done:
		return ctx.Err()
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Resume is called only after a safe restore completion or pre-mutation abort.
func (g *DBProbeGate) Resume() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.paused = false
}
