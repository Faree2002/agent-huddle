// Package providers is the explicit registry of compiled-in adapters. Adding a provider means
// adding its package and one line to `adapters`; the core is not modified.
package providers

import (
	"fmt"
	"sort"

	"github.com/Faree2002/agent-huddle/internal/core"
	"github.com/Faree2002/agent-huddle/internal/providers/claudecode"
	"github.com/Faree2002/agent-huddle/internal/providers/codex"
	"github.com/Faree2002/agent-huddle/internal/providers/copilot"
	"github.com/Faree2002/agent-huddle/internal/providers/gemini"
)

var adapters = []core.Adapter{
	claudecode.New(),
	codex.New(),
	copilot.New(),
	gemini.New(),
}

var byID = func() map[string]core.Adapter {
	m := map[string]core.Adapter{}
	for _, a := range adapters {
		m[a.Info().ID] = a
	}
	return m
}()

// Get returns the adapter registered under id.
func Get(id string) (core.Adapter, bool) {
	a, ok := byID[id]
	return a, ok
}

// All returns the registered adapters sorted by id.
func All() []core.Adapter {
	out := append([]core.Adapter(nil), adapters...)
	sort.Slice(out, func(i, j int) bool { return out[i].Info().ID < out[j].Info().ID })
	return out
}

// Validate checks every adapter declaration and that ids are unique. Called at startup and in tests.
func Validate() error {
	seen := map[string]bool{}
	for _, a := range adapters {
		if err := core.ValidateAdapter(a); err != nil {
			return err
		}
		id := a.Info().ID
		if seen[id] {
			return fmt.Errorf("proveedor duplicado %q", id)
		}
		seen[id] = true
	}
	if _, ok := byID[core.LegacyProvider]; !ok {
		return fmt.Errorf("falta el proveedor heredado %q", core.LegacyProvider)
	}
	return nil
}

// LegacyEventTypes maps schema-v1 event names (all Claude Code) to canonical types. Used once,
// by the database migration v1 → v2.
func LegacyEventTypes() map[string]core.EventType { return claudecode.EventTypes() }

// Registry adapts this package to pipeline.Registry.
type Registry struct{}

func (Registry) Get(id string) (core.Adapter, bool) { return Get(id) }
func (Registry) All() []core.Adapter                { return All() }
