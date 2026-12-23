// runstate.go is the one seam every loom reader of Weaver's run state goes through.
// It refuses with the way forward when the state file cannot be read.

package weaverengine

import (
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/gatefixer"
	"github.com/Knatte18/loomyard/internal/runplan"
)

// Title is Weaver's name as the board and the overview show it beside the implementer row.
const Title = "Weaver"

// BatchStrandRole is the reed role of Weaver's batch strands.
const BatchStrandRole = "weaver"

// ErrStateRefused is wrapped by every refusal to read the run's state.
var ErrStateRefused = errors.New("weaver: the run's state cannot be read")

// StateVersion is one committed version of Weaver's state file.
type StateVersion struct {
	// Commit is the records-repository commit the version was read from.
	Commit string
	// Data is the version's bytes.
	Data []byte
}

// StateDeps carries what RunState reads.
type StateDeps struct {
	// AnchorRoot is the anchor Weaver's run directory hangs off.
	AnchorRoot string
	// StateHistory returns the state file's versions on the records branch's first-parent line, newest first.
	StateHistory func() ([]StateVersion, error)
	// TaskHead returns the task branch's HEAD.
	TaskHead func() (string, error)
	// LiveStrands returns the names of the strands `lym reed status` lists live.
	// A nil StateHistory, TaskHead or LiveStrands makes the repair advice name `lym weaver reset` alone.
	LiveStrands func() ([]string, error)
}

// RunState returns the run-plan state of the run, nil when its state file is missing.
// A state file that fails to load is refused with an error that wraps ErrStateRefused and ends in its way forward.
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

// repairAdvice names how to repair a state file that fails to load.
// It names the committed version restorableVersion picks, and `lym weaver reset` when it picks none.
func repairAdvice(deps StateDeps) string {
	version, ok := restorableVersion(deps)
	if !ok {
		return "start the run over with `lym weaver reset`"
	}
	return fmt.Sprintf("restore %s from records commit %s with git;"+
		" that version holds because the next begin captures HEAD as the start, so no attempt may have committed since and none may be in flight,"+
		" and neither has; or start the run over with `lym weaver reset`", StateRel(), version.Commit)
}

// restorableVersion picks the newest committed version of Weaver's state file that parses.
// It picks it only when its LastEnd equals the task branch's HEAD and no strand of Weaver's roles is live.
// A restored state then holds, because the next begin captures HEAD as the start.
// So no attempt may have committed since, and none may be in flight.
// A read that is not wired or that fails picks none.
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
