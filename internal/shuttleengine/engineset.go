// engineset.go defines EngineSet, a set of named engines.
// It also defines the lookup that resolves a spec's or a run record's engine name to its engine.

package shuttleengine

import (
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

// ErrEngineNotRegistered is the sentinel error for an unregistered engine name, matched with errors.Is.
var ErrEngineNotRegistered = errors.New("shuttle: the engine is not registered")

// EngineSet is the engines that can be resolved by name, with the name of the default engine.
// The zero value is an empty set that resolves nothing.
// It never changes once it is built, and it is safe for concurrent use.
type EngineSet struct {
	defaultName string
	engines     map[string]Engine
}

// NewEngineSet returns a set over a copy of engines whose default is defaultName.
// It does not check that defaultName is registered.
func NewEngineSet(defaultName string, engines map[string]Engine) EngineSet {
	copied := make(map[string]Engine, len(engines))
	for name, engine := range engines {
		copied[name] = engine
	}
	return EngineSet{defaultName: defaultName, engines: copied}
}

// Lookup returns the engine registered under name;
// an empty name resolves the default engine.
// An error for a name the set does not hold, an unregistered default included, wraps ErrEngineNotRegistered.
func (s EngineSet) Lookup(name string) (Engine, error) {
	if name == "" {
		name = s.defaultName
	}
	engine, ok := s.engines[name]
	if !ok {
		return nil, fmt.Errorf("%w: %q; registered engines: %s", ErrEngineNotRegistered, name, strings.Join(s.Names(), ", "))
	}
	return engine, nil
}

// engineOfRun resolves the engine rs was started with, the default engine for a record naming none.
// It reports false for a record naming an engine the set does not hold.
// That skip of the run in runDir is logged once per episode,
// and the recovery is logged once the engine resolves again.
func (s EngineSet) engineOfRun(runDir string, rs RunState) (Engine, bool) {
	key := filepath.Join(runDir, "engine")
	engine, err := s.Lookup(rs.Engine)
	if err != nil {
		unreadableFiles.Fail(key, "shuttle: skipping a run whose engine is not registered", "runDir", runDir, "cause", err)
		return nil, false
	}
	unreadableFiles.Recover(key, "shuttle: run engine registered again", "runDir", runDir)
	return engine, true
}

// engineFor resolves the engine rs names and the name it resolved to, the default's name for a record naming none.
func (r *Runner) engineFor(rs RunState) (Engine, string, error) {
	engine, err := r.engines.Lookup(rs.Engine)
	if err != nil {
		return nil, "", err
	}
	return engine, r.engines.EngineName(ModelChoice{Engine: rs.Engine}), nil
}

// EngineNamer resolves the name of the engine a model choice launches on.
// A spec whose prompt is rendered for that name takes it as its PromptEngine.
type EngineNamer interface {
	EngineName(choice ModelChoice) string
}

// EngineName returns the name of the engine choice launches on: the engine it names, or the set's default for none.
// It does not check that the name is registered.
func (s EngineSet) EngineName(choice ModelChoice) string {
	if choice.Engine == "" {
		return s.defaultName
	}
	return choice.Engine
}

// EngineName returns the name of the engine choice launches on under this runner's engine set.
func (r *Runner) EngineName(choice ModelChoice) string {
	return r.engines.EngineName(choice)
}

// Names returns the registered engine names, sorted.
func (s EngineSet) Names() []string {
	names := make([]string, 0, len(s.engines))
	for name := range s.engines {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// DefaultName returns the name of the engine an empty name resolves to, as it was given at construction.
func (s EngineSet) DefaultName() string {
	return s.defaultName
}
