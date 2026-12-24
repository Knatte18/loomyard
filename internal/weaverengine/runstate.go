// runstate.go reads Weaver's run state, and builds the way forward for a state file that cannot be read.

package weaverengine

import (
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/gatefixer"
	"github.com/Knatte18/loomyard/internal/runplan"
)

// Title is Weaver's display name.
const Title = "Weaver"

// BatchStrandRole is the role in an agent name that marks Weaver's batch strands.
const BatchStrandRole = "weaver"

// ErrStateRefused is wrapped by every refusal to read the run's state.
var ErrStateRefused = errors.New("weaver: the run's state cannot be read")

// StateVersion is one committed version of Weaver's state file.
type StateVersion struct {
	// Commit is the records-repository commit the version was read from.
	Commit string
	Data   []byte
}

// StateDeps holds the anchor and the reads that repair advice draws on.
type StateDeps struct {
	// AnchorRoot is the anchor Weaver's run directory hangs off.
	AnchorRoot string
	// StateHistory returns the state file's versions on the records branch's first-parent line, newest first.
	StateHistory func() ([]StateVersion, error)
	// TaskHead returns the task branch's HEAD.
	TaskHead func() (string, error)
	// LiveStrands returns the names of the live strands.
	// A nil StateHistory, TaskHead or LiveStrands makes the repair advice name `lym weaver reset` alone.
	LiveStrands func() ([]string, error)
}

// RunState returns the run-plan state of the run, nil when its state file is missing.
// An error wrapping `ErrStateRefused` carries the way forward when the state file fails to load.
// A corrupt file never counts as missing.
func RunState(deps StateDeps) (*runplan.State, error) {
	st, err := LoadState(Dir(deps.AnchorRoot), ScratchDir(deps.AnchorRoot))
	if err != nil {
		return nil, fmt.Errorf("%w: %w; way forward: %s", ErrStateRefused, err, repairAdvice(deps))
	}
	if st == nil {
		return nil, nil
	}
	return &st.State, nil
}

// repairAdvice returns the way forward for a state file that fails to load.
// It names the restore of a committed version when one can be restored,
// and otherwise starting the run over with `lym weaver reset`.
func repairAdvice(deps StateDeps) string {
	version, ok := restorableVersion(deps)
	if !ok {
		return "start the run over with `lym weaver reset`"
	}
	return fmt.Sprintf("restore %s from records commit %s with git;"+
		" that version holds because the next begin captures HEAD as the start, so no attempt may have committed since and none may be in flight,"+
		" and neither has; or start the run over with `lym weaver reset`", StateRel(), version.Commit)
}

// restorableVersion returns the newest committed version of Weaver's state file that parses,
// and reports whether it can be restored.
// It can be restored only when its LastEnd equals the task branch's HEAD and no strand of Weaver's roles is live:
// the next begin captures HEAD as the start, so no attempt may have committed since, and none may be in flight.
func restorableVersion(deps StateDeps) (StateVersion, bool) {
	if deps.StateHistory == nil || deps.TaskHead == nil || deps.LiveStrands == nil {
		return StateVersion{}, false
	}
	versions, err := deps.StateHistory()
	if err != nil {
		return StateVersion{}, false
	}
	head, err := deps.TaskHead()
	if err != nil {
		return StateVersion{}, false
	}
	live, err := deps.LiveStrands()
	if err != nil {
		return StateVersion{}, false
	}

	for _, version := range versions {
		parsed, err := ParseState(version.Data)
		if err != nil {
			continue
		}
		if parsed.LastEnd != head || weaverStrandLive(live) {
			return StateVersion{}, false
		}
		return version, true
	}
	return StateVersion{}, false
}

// weaverStrandLive reports whether any of the named strands holds a batch strand or verify fixer role.
func weaverStrandLive(names []string) bool {
	for _, name := range names {
		parsed, err := agentname.Parse(name)
		if err != nil {
			continue
		}
		if agentname.MatchesRole(parsed.Role, BatchStrandRole) || agentname.MatchesRole(parsed.Role, gatefixer.RoleVerifyFixer) {
			return true
		}
	}
	return false
}
