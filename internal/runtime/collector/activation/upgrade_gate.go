package agentlifecycle

import (
	"context"
	"sync"
)

// SupervisorUpgradeGate coordinates temporary stops/restarts of the managed OpAMP Supervisor
// while UpgradeLoop swaps the ar-imms-otelcol binary and verifies startup health.
type SupervisorUpgradeGate struct {
	mu           sync.Mutex
	pauseNotify  chan struct{}
	pausedDone   chan struct{}
	resumeCh     chan struct{}
	activating   bool
	paused       bool
	activationCh chan error
}

// NewSupervisorUpgradeGate constructs a pause/resume gate for zero-lock binary swaps.
func NewSupervisorUpgradeGate() *SupervisorUpgradeGate {
	return &SupervisorUpgradeGate{
		pauseNotify:  make(chan struct{}, 1),
		activationCh: make(chan error, 1),
	}
}

// Pause requests the running Supervisor to stop so executable file locks are released,
// waiting until the Supervisor process tree exits or ctx is canceled.
func (g *SupervisorUpgradeGate) Pause(ctx context.Context) error {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	if g.paused {
		g.mu.Unlock()
		return nil
	}
	doneCh := make(chan struct{})
	resumeCh := make(chan struct{})
	g.pausedDone = doneCh
	g.resumeCh = resumeCh
	g.paused = true
	select {
	case g.pauseNotify <- struct{}{}:
	default:
	}
	g.mu.Unlock()

	select {
	case <-doneCh:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Resume allows runManagedSupervisor to start a fresh OpAMP Supervisor after binary swap or rollback.
func (g *SupervisorUpgradeGate) Resume() {
	if g == nil {
		return
	}
	g.mu.Lock()
	resumeCh := g.resumeCh
	g.resumeCh = nil
	g.paused = false
	// Drain stale activation errors before starting.
	for len(g.activationCh) > 0 {
		<-g.activationCh
	}
	g.mu.Unlock()
	if resumeCh != nil {
		close(resumeCh)
	}
}

// SetActivating marks whether UpgradeLoop is inside its post-swap health verification window.
func (g *SupervisorUpgradeGate) SetActivating(active bool) {
	if g == nil {
		return
	}
	g.mu.Lock()
	g.activating = active
	g.mu.Unlock()
}

func (g *SupervisorUpgradeGate) isActivating() bool {
	if g == nil {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.activating
}

func (g *SupervisorUpgradeGate) pauseChannel() <-chan struct{} {
	if g == nil {
		return nil
	}
	return g.pauseNotify
}

func (g *SupervisorUpgradeGate) waitWhilePaused(ctx context.Context) error {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	if !g.paused {
		g.mu.Unlock()
		return nil
	}
	doneCh := g.pausedDone
	g.pausedDone = nil
	resumeCh := g.resumeCh
	g.mu.Unlock()
	if doneCh != nil {
		close(doneCh)
	}
	if resumeCh == nil {
		return nil
	}
	select {
	case <-resumeCh:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (g *SupervisorUpgradeGate) reportActivationError(err error) bool {
	if g == nil || !g.isActivating() || err == nil {
		return false
	}
	select {
	case g.activationCh <- err:
	default:
	}
	return true
}

// ActivationErrors surfaces unexpected Supervisor exits occurring during upgrade verification.
func (g *SupervisorUpgradeGate) ActivationErrors() <-chan error {
	if g == nil {
		return nil
	}
	return g.activationCh
}
