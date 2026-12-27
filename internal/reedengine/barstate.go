// barstate.go sets the computed status bar fields in tmux user options:
// the hub's sync and farm fields, and each session's Slack and autonomy state lines.
// It also writes the signal that asks for them to be computed again at once.

package reedengine

import (
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
)

// BarSignalFileName is the name of the bar refresh signal file inside the hub scratch directory.
// It is written once a state the bar shows has changed, to ask for the bar's fields to be pushed again.
const BarSignalFileName = "reed-bar.signal"

// BarState is the text of the pushed status bar fields.
// The bar draws only these options, so a redraw starts no process.
type BarState struct {
	// Sync is the hub's sync field; empty draws none.
	Sync string
	// Farm is the hub's farm field; empty draws none.
	Farm string
	// Sessions maps the name of each session on the hub's server to its toggles' state lines.
	Sessions map[string]SessionBarState
}

// SessionBarState is the text of one session's toggle state lines.
type SessionBarState struct {
	// Slack is the Slack state line, and empty for a session with no orch.
	// It starts with SlackToggleLit or SlackToggleUnlit, and AwayToggleLit or AwayToggleUnlit follows.
	// AwayInheritedWord may close it.
	Slack string
	// Autonomy is the autonomy state line of the session's orch, and empty for a session with no orch.
	// It starts with AutonomyOffWord or AutonomyOnWord, and AutonomyBeamWord and AutonomyInheritedWord may follow.
	Autonomy string
}

// barPush is one tmux invocation of a bar push: the fields of the server or of one session.
type barPush struct {
	// session names the session whose options argv sets, and is empty for the server-global fields.
	session string
	argv    []string
}

// barStatePushes returns the tmux invocations that set every field of next that differs from pushed, in session order.
// The server-global fields that differ go first, in one invocation.
// A nil pushed knows no field, so every field of next is set.
// A session absent from pushed has both of its lines set.
// A session absent from next gets no invocation: its options die with it.
func barStatePushes(pushed *BarState, next BarState) []barPush {
	var pushes []barPush
	var global []string
	var before BarState
	if pushed != nil {
		before = *pushed
	}
	fields := []struct{ option, last, next string }{
		{syncStatusOption, before.Sync, next.Sync},
		{farmStatusOption, before.Farm, next.Farm},
	}
	for _, field := range fields {
		if pushed != nil && field.last == field.next {
			continue
		}
		if global != nil {
			global = append(global, ";")
		}
		global = append(global, "set-option", "-g", field.option, field.next)
	}
	if global != nil {
		pushes = append(pushes, barPush{argv: global})
	}
	for _, name := range slices.Sorted(maps.Keys(next.Sessions)) {
		state := next.Sessions[name]
		var before SessionBarState
		known := false
		if pushed != nil {
			before, known = pushed.Sessions[name]
		}
		target := exactSessionWindowTarget(name)
		var argv []string
		if !known || before.Slack != state.Slack {
			argv = append(argv, "set-option", "-t", target, slackStateOption, state.Slack)
		}
		if !known || before.Autonomy != state.Autonomy {
			if argv != nil {
				argv = append(argv, ";")
			}
			argv = append(argv, "set-option", "-t", target, autonomyStateOption, state.Autonomy)
		}
		if argv != nil {
			pushes = append(pushes, barPush{session: name, argv: argv})
		}
	}
	return pushes
}

// PushBarState sets every field of next that differs from pushed on the hub server at socketKey, through tmuxPath.
// A nil pushed knows no field, so every field is set.
// It returns the state the server now holds:
// a field whose set failed keeps its value from pushed, so the next push sets it again.
// A session that ended meanwhile fails no other session's fields.
// A failure is logged at Debug, since the bar is display only.
func PushBarState(tmuxPath, socketKey string, pushed *BarState, next BarState) BarState {
	held := BarState{Sessions: make(map[string]SessionBarState, len(next.Sessions))}
	if pushed != nil {
		held.Sync, held.Farm = pushed.Sync, pushed.Farm
		for name, state := range pushed.Sessions {
			if _, live := next.Sessions[name]; live {
				held.Sessions[name] = state
			}
		}
	}
	tmux := NewTmuxCmd(tmuxPath, socketKey)
	for _, push := range barStatePushes(pushed, next) {
		if err := tmux.run(push.argv...); err != nil {
			logger.Debug("reed: could not push a status bar field", "socket", socketKey, "session", push.session, "err", err)
			continue
		}
		if push.session == "" {
			held.Sync, held.Farm = next.Sync, next.Farm
			continue
		}
		held.Sessions[push.session] = next.Sessions[push.session]
	}
	return held
}

// RequestBarRefresh writes the bar refresh signal of the hub at hubPath,
// to have the bar's fields computed again and what changed pushed.
// A failed write is only logged at Debug:
// the periodic push still brings the change to the bar.
func RequestBarRefresh(hubPath string) {
	path := filepath.Join(fabriclayout.HubScratchDir(hubPath), BarSignalFileName)
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		logger.Debug("reed: could not write the bar refresh signal", "path", path, "err", err)
	}
}
