// entries_implementer.go implements the "Implementer" registry entry.
// It builds a recipe's implementer row with the engine that a config setting names.
// It also holds the closed table of implementer engines the setting chooses from,
// and the row's guard pass, which runs once the implementer reports Done.

package shedrecipe

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// implementerSettingKey is the row Config key holding the `module.key` reference of the setting that names the implementer.
const implementerSettingKey = "implementer_setting"

// implementerGuardsEntry is the name of the element of the row's "gates" list that carries the guard pass.
// The element is the row's own and never reaches the implementer, whose gates run inside its sessions.
const implementerGuardsEntry = "guards"

// guardsElementKeys are the keys the guards element may carry.
var guardsElementKeys = []string{"name", "attempts", gateFixerKey, gateGuardsKey}

// implementers maps each value the implementer setting may hold to the Constructor that builds the implementer row.
// Every implementer builds the same row with the same edges, so a choice never skips a row or enters one conditionally.
var implementers = map[string]Constructor{
	"webster": websterEntry,
	"weaver":  weaverEntry,
}

// implementerEntry is the Constructor for the "Implementer" registry row.
// It reads the setting that the row's implementer_setting key names, through Env.Setting.
// It builds the row with that implementer's Constructor.
// The Constructor gets every other key of the row's Config, bar the guards element of its "gates" list.
// The built row runs the format step once it reports Done, and then the guard pass that element asks for.
// It refuses a row whose implementer_setting is absent, empty or not a string.
// It also refuses a setting that holds anything but one implementer name.
// Each refusal names the way forward.
func implementerEntry(row RowIdentity, cfg Config, env Env) (shedengine.ShedProducer, error) {
	if raw, present := cfg[implementerSettingKey]; present {
		text, isString := raw.(string)
		if !isString {
			return nil, fmt.Errorf("shedrecipe: Implementer: row %q: config key %q holds %#v, want a module.key string; way forward: set %s to a module.key string such as %q", row.Name, implementerSettingKey, raw, implementerSettingKey, "arras.implementer")
		}
		if text == "" {
			return nil, fmt.Errorf("shedrecipe: Implementer: row %q: config key %q is empty; way forward: set %s to the module.key setting naming the implementer, such as %q", row.Name, implementerSettingKey, implementerSettingKey, "arras.implementer")
		}
	}
	value, ref, named, err := readSetting("Implementer", row, cfg, implementerSettingKey, env)
	if err != nil {
		return nil, err
	}
	if !named {
		return nil, fmt.Errorf("shedrecipe: Implementer: row %q: config key %q is absent; way forward: set %s to the module.key setting naming the implementer, such as %q", row.Name, implementerSettingKey, implementerSettingKey, "arras.implementer")
	}
	name, _ := value.(string)
	build, ok := implementers[name]
	if !ok {
		accepted := strings.Join(slices.Sorted(maps.Keys(implementers)), ", ")
		return nil, fmt.Errorf("shedrecipe: Implementer: row %q: setting %q (%s) holds %#v, want one of %s; way forward: run \"lym config %s --set %s=<implementer>\" with one of %s", row.Name, ref.Text, ref, value, accepted, ref.Module, ref.Key, accepted)
	}
	rest := maps.Clone(cfg)
	delete(rest, implementerSettingKey)
	rest, guards, err := splitImplementerGuards(row, rest, env)
	if err != nil {
		return nil, err
	}
	producer, err := build(row, rest, env)
	if err != nil {
		return nil, err
	}
	return guardPassWhenDone(formatWhenDone(producer, row, env), row, guards, env)
}

// formatWhenDone returns a build row's producer with the format step run once it reports Done.
// An env with no format step or no merge base reader gets producer back.
func formatWhenDone(producer shedengine.ShedProducer, row RowIdentity, env Env) shedengine.ShedProducer {
	if env.FormatStep == nil || env.VerifyMergeBase == nil {
		return producer
	}
	return loomshed.WithFormatStepOnDone(producer, row.Name, env.VerifyMergeBase, env.FormatStep, env.NotifyParent)
}

// implementerGuards is the guard pass the row's guards element asks for.
type implementerGuards struct {
	// request is the element's fixer request, nil when the row runs no guard pass.
	request *GateFixerRequest
	// attempts is the element's attempts: the pass spawns at most attempts plus one fixers.
	attempts int
}

// splitImplementerGuards takes the guards element out of cfg's "gates" list and returns cfg without it.
// The element carries "name", "attempts", "fixer" and "guards", each required.
// "fixer" and "guards" read as on any gate element that carries them.
// They name the setting of the fixer's model-spec and the gate key of the pass.
// A setting that holds "" turns the fixer off and so the pass, and the returned request is then nil.
// A cfg with no such element comes back unchanged.
// A malformed "gates" key is left for the implementer's own gate resolution to report.
// Every refusal names the row and the way forward.
func splitImplementerGuards(row RowIdentity, cfg Config, env Env) (Config, implementerGuards, error) {
	elems, present, err := configMapList(cfg, "gates")
	if err != nil || !present {
		return cfg, implementerGuards{}, nil
	}
	at := slices.IndexFunc(elems, func(elem Config) bool { return elem["name"] == implementerGuardsEntry })
	if at < 0 {
		return cfg, implementerGuards{}, nil
	}
	elem := elems[at]
	fail := func(format string, args ...any) error {
		return fmt.Errorf("shedrecipe: Implementer: row %q: config key %q element %d (%s): %s", row.Name, "gates", at, implementerGuardsEntry, fmt.Sprintf(format, args...))
	}
	if err := configRejectUnknown(elem, guardsElementKeys...); err != nil {
		return nil, implementerGuards{}, fail("%v; way forward: keep only %s on the element", err, strings.Join(guardsElementKeys, ", "))
	}
	for _, key := range []string{gateFixerKey, gateGuardsKey} {
		if _, carries := elem[key]; !carries {
			return nil, implementerGuards{}, fail("carries no %q; way forward: set %q and %q on the element, or remove the element to run no guard pass", key, gateFixerKey, gateGuardsKey)
		}
	}
	attempts, err := configInt(elem, "attempts", true)
	if err != nil {
		return nil, implementerGuards{}, fail("%v; way forward: set %q to the fixers the pass may spawn past its first", err, "attempts")
	}
	if attempts < 0 {
		return nil, implementerGuards{}, fail("config key %q must not be negative, got %d; way forward: set it to 0 or more", "attempts", attempts)
	}
	_, request, err := splitGateFixer("Implementer", Config{"gates": []any{map[string]any(elem)}}, env)
	if err != nil {
		return nil, implementerGuards{}, err
	}
	kept := make([]any, 0, len(elems)-1)
	for i, other := range elems {
		if i != at {
			kept = append(kept, map[string]any(other))
		}
	}
	out := maps.Clone(cfg)
	if len(kept) == 0 {
		delete(out, "gates")
	} else {
		out["gates"] = kept
	}
	return out, implementerGuards{request: request, attempts: attempts}, nil
}

// guardPassWhenDone returns producer with the row's guard pass run once it reports Done.
// It returns producer as it is when guards asks for no pass or env.GateFixer is nil.
// So it does when the hub declares no such gate key.
// The pass is a gate entry whose own closure always passes.
// It is handed to env.GateFixer with the guard tests as its guard pass.
// The guard tests run once, and each failure goes to a cold fixer alone, within the entry's attempts.
// A failure the fixers leave is posted to the run's parent through env.NotifyParent, and the row is still Done.
func guardPassWhenDone(producer shedengine.ShedProducer, row RowIdentity, guards implementerGuards, env Env) (shedengine.ShedProducer, error) {
	if guards.request == nil || env.GateFixer == nil {
		return producer, nil
	}
	gate, err := resolveGuardsGate(row.Name, guards.request.GuardsKey, env)
	if err != nil {
		return nil, err
	}
	if gate == nil {
		return producer, nil
	}
	var failed atomic.Bool
	recorded := recordGuardsFailure(gate, &failed)
	pass := func() (shuttleengine.GateResult, error) { return shuttleengine.GateResult{Passed: true}, nil }
	request := *guards.request
	request.Row = row.Name
	request.Spec = shuttleengine.GateSpec{{Name: request.Entry, Gate: pass, Attempts: guards.attempts}}
	request.Guards = recorded
	wrapped, err := env.GateFixer(request)
	if err != nil {
		return nil, fmt.Errorf("shedrecipe: %s: gate fixer: %w", row.Name, err)
	}
	return loomshed.WithGuardPassOnDone(producer, row.Name+" guard pass", wrapped[0].Gate, failed.Load, env.NotifyParent), nil
}

// recordGuardsFailure returns gate with failed set after each call.
// failed holds whether the guard tests failed in a way a fixer can act on.
// A call error, a pending result and a terminal result leave the pass no fixer to run,
// so they never read as failed tests.
func recordGuardsFailure(gate shuttleengine.Gate, failed *atomic.Bool) shuttleengine.Gate {
	return func() (shuttleengine.GateResult, error) {
		result, err := gate()
		failed.Store(err == nil && !result.Passed && !result.Pending && !result.Terminal)
		return result, err
	}
}
