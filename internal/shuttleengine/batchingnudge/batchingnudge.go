// Package batchingnudge holds the engine-neutral rules of the batching nudge:
// the line that reminds a session to batch its calls when its recent messages break lym's batching rules.
// It offers the nudge's settings, the count and cap of nudges per chain, the wait for a call to reach the chain's record,
// and the breaches a message can make.
// An engine brings the format of its own state file and records, and the wording of its lines.
//
// A chain is a run's session, or one of its subagents, forks or child threads.
// A message is one step of a chain that can hold several calls at once.
package batchingnudge

import (
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/state"
)

// Config is the switches and thresholds of the after-tool-call hook that nudges a session back to batching its calls.
type Config struct {
	// Enabled installs the hook; off, a launch carries no batching hook and the run gets no state file.
	Enabled bool `yaml:"enabled" json:"enabled"`
	// LookupChain switches the single-lookup chain breach.
	LookupChain bool `yaml:"lookup_chain" json:"lookup_chain"`
	// ReadSlice switches the read-slice breach.
	ReadSlice bool `yaml:"read_slice" json:"read_slice"`
	// EditChain switches the edit-only chain breach.
	EditChain bool `yaml:"edit_chain" json:"edit_chain"`
	// ContextTokens is the calling chain's own context size, in tokens, below which the hook stays silent.
	ContextTokens int `yaml:"context_tokens" json:"context_tokens"`
	// LookupRun is the number of consecutive single-lookup messages that fires the single-lookup chain breach.
	LookupRun int `yaml:"lookup_run" json:"lookup_run"`
	// EditRun is the number of consecutive edit-only messages that fires the edit-only chain breach.
	EditRun int `yaml:"edit_run" json:"edit_run"`
	// SliceLines is the line count under which reading part of a file is a breach.
	SliceLines int `yaml:"slice_lines" json:"slice_lines"`
	// MaxNudges is the most nudges each chain of a run gets,
	// so a session that ignores the line is not nagged on every turn.
	MaxNudges int `yaml:"max_nudges" json:"max_nudges"`
}

// LowThreshold is a threshold set below the least value a run can use.
type LowThreshold struct {
	// Key is the threshold's key within the block, such as `lookup_run`.
	Key          string
	Value, Least int
}

// LowThreshold returns the first threshold of c below its least value, and false when there is none.
// A block that is off has none, since no run reads its thresholds.
func (c Config) LowThreshold() (LowThreshold, bool) {
	if !c.Enabled {
		return LowThreshold{}, false
	}
	for _, threshold := range []LowThreshold{
		{Key: "context_tokens", Value: c.ContextTokens, Least: 0},
		{Key: "lookup_run", Value: c.LookupRun, Least: 1},
		{Key: "edit_run", Value: c.EditRun, Least: 1},
		{Key: "slice_lines", Value: c.SliceLines, Least: 1},
		{Key: "max_nudges", Value: c.MaxNudges, Least: 1},
	} {
		if threshold.Value < threshold.Least {
			return threshold, true
		}
	}
	return LowThreshold{}, false
}

// Count is the nudges one chain of a run got.
type Count struct {
	Nudges int
	// Nudged is the id of the message the latest nudge answered,
	// so the parallel calls of one message nudge at most once.
	Nudged string
}

// State is the content of a run's nudge state file, in the format S an engine gives it.
type State[S any] interface {
	// NudgeSettings returns the settings the run started with.
	NudgeSettings() Config
	// NudgeCount returns the count of the named chain, zero for a chain that got none.
	NudgeCount(chain string) Count
	// WithNudgeCount returns the state with the count of the named chain set, and leaves its receiver unchanged.
	WithNudgeCount(chain string, count Count) S
}

// LockPath returns the lock file guarding the state file at statePath.
func LockPath(statePath string) string {
	return statePath + ".lock"
}

// errNoNudge ends a state update that nudges nothing, so the state file is left unwritten.
var errNoNudge = errors.New("no nudge")

// Call is one tool call to judge.
type Call[S State[S]] struct {
	// StatePath is the run's nudge state file.
	StatePath string
	// Chain is the calling chain's name in the state.
	Chain string
	// Await returns the tail of the chain's record to judge, or false when the call gets no nudge.
	Await func(settings Config) (tail []byte, ok bool)
	// Judge returns the id of the call's message and the line for the breach it makes; an empty line is no breach.
	// lastNudged is the id of the message that the chain's latest nudge answered.
	Judge func(settings Config, tail []byte, lastNudged string) (messageID, line string)
}

// Nudge returns the line the call is due, or "" when it is due none, and counts a returned line in the state file.
// A run with no state file and a chain at its cap get none, and never wait for the chain's record.
func (c Call[S]) Nudge() (string, error) {
	seeded, found, err := state.ReadJSON[S](c.StatePath, LockPath(c.StatePath))
	if err != nil {
		return "", fmt.Errorf("read the batching nudge state %s: %w", c.StatePath, err)
	}
	if !found || c.atCap(seeded) {
		return "", nil
	}
	tail, ok := c.Await(seeded.NudgeSettings())
	if !ok {
		return "", nil
	}

	var line string
	err = state.UpdateJSON(c.StatePath, LockPath(c.StatePath), func(current S, found bool) (S, error) {
		if !found || c.atCap(current) {
			return current, errNoNudge
		}
		count := current.NudgeCount(c.Chain)
		var messageID string
		messageID, line = c.Judge(current.NudgeSettings(), tail, count.Nudged)
		if line == "" {
			return current, errNoNudge
		}
		return current.WithNudgeCount(c.Chain, Count{Nudges: count.Nudges + 1, Nudged: messageID}), nil
	})
	if errors.Is(err, errNoNudge) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("update the batching nudge state %s: %w", c.StatePath, err)
	}
	return line, nil
}

// atCap reports whether the calling chain got every nudge s allows it.
func (c Call[S]) atCap(s S) bool {
	return s.NudgeCount(c.Chain).Nudges >= s.NudgeSettings().MaxNudges
}
