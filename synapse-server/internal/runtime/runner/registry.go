package runner

import (
	"fmt"
	"strings"
	"sync"

	"github.com/Karlsk/synapse-os/internal/core/apperror"
	"github.com/Karlsk/synapse-os/internal/core/model"
	"github.com/Karlsk/synapse-os/internal/core/spi"
)

// Registry is a concurrency-safe plugin registry mapping AgentType to
// spi.AgentRunner implementations while preserving deterministic registration
// order for capability discovery.
type Registry struct {
	mu      sync.RWMutex
	runners map[model.AgentType]spi.AgentRunner
	order   []model.AgentType
}

// NewRegistry creates an empty runner Registry.
func NewRegistry() *Registry {
	return &Registry{
		runners: make(map[model.AgentType]spi.AgentRunner),
	}
}

// Register adds r under r.Type(). Returns apperror.InvalidArg if r is nil or
// has an empty AgentType, and apperror.Conflict if an adapter for that type is
// already registered.
func (r *Registry) Register(runner spi.AgentRunner) error {
	if runner == nil {
		return apperror.InvalidArg("runner must not be nil")
	}
	typ := runner.Type()
	if strings.TrimSpace(string(typ)) == "" {
		return apperror.InvalidArg("runner agent type must not be empty")
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.runners[typ]; exists {
		return apperror.Conflict(fmt.Sprintf("runner for agent type %q is already registered", typ))
	}
	r.runners[typ] = runner
	r.order = append(r.order, typ)
	return nil
}

// Get returns the runner registered for t, if present.
func (r *Registry) Get(t model.AgentType) (spi.AgentRunner, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	got, ok := r.runners[t]
	return got, ok
}

// Capabilities returns a snapshot of all registered runners' capabilities in
// deterministic registration order.
func (r *Registry) Capabilities() []spi.RunnerCapabilities {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]spi.RunnerCapabilities, 0, len(r.order))
	for _, typ := range r.order {
		out = append(out, r.runners[typ].Capabilities())
	}
	return out
}
