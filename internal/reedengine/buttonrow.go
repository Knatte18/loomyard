// buttonrow.go renders a session's status-bar buttons into session options.
// It writes the two drawn rows, and the spec and run directory a click reads.
// The render runs from the geometry pins, which boot and the attach pre-flight both run.

package reedengine

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shell"
)

const (
	// buttonSpecOption is the session user option holding the JSON spec that a click reads to find what to run.
	buttonSpecOption = "@lym_button_spec"

	// buttonDirOption is the session user option holding the run directory as one word quoted in reed's shell dialect.
	// The pinned click line reads it to change into the directory before the click verb starts.
	// A prime's or a beam's session that draws no button holds its own anchor here, for the toggles' clicks.
	buttonDirOption = "@lym_button_dir"

	// orchDirOption is the session user option holding the directory the autonomy toggle's click changes into.
	// The directory is one word quoted in reed's shell dialect.
	// It is the session's own anchor for the prime and a beam.
	// It holds no directory for a task, whose session draws no autonomy toggle.
	// Like the bar's other options it is display only, and no Go decision reads it.
	orchDirOption = "@lym_orch_dir"

	// buttonRangePrefix starts the user range name of every drawn button, followed by the button's index in the spec.
	// With a two-digit index the name stays within tmux's 15-byte limit for range=user|X.
	buttonRangePrefix = "lymbtn"
)

// buttonSpec is the JSON stored in buttonSpecOption: how to run a click and the buttons the row draws.
type buttonSpec struct {
	// Shell is the absolute path of reed's configured shell.
	Shell string `json:"shell"`
	// Flag is the flag that makes Shell run its next argument as a command line.
	Flag string `json:"flag"`
	// Dir is the run directory as rendered; a click runs in the current anchor of the worktree holding it.
	Dir string `json:"dir"`
	// Entries are the drawn buttons, entry N being drawn as the range buttonRangePrefix followed by N.
	Entries []buttonSpecEntry `json:"entries"`
}

// buttonSpecEntry is one drawn button in a buttonSpec.
type buttonSpecEntry struct {
	// Index is the entry's position in the row, the number its range carries.
	Index int `json:"index"`
	// Label is the text drawn on the button.
	Label string `json:"label"`
	// Run is the command line with the static placeholders filled; {strand} stays for the click.
	Run string `json:"run"`
	// Confirm is the prompt asked before Run, with the static placeholders filled; empty asks nothing.
	Confirm string `json:"confirm"`
	// Ask is the prompt whose answer fills {answer}, asked before Confirm, static placeholders filled; empty asks nothing.
	Ask string `json:"ask"`
	// AskDefault fills {answer} when the answer to Ask is empty.
	AskDefault string `json:"ask_default"`
	// Strand reports that Run, Confirm or Ask still holds {strand} after the static fill.
	Strand bool `json:"strand"`
}

// buttonRangeFormat is one drawn button: a user range named by index, labelled with the entry's label and styled unlit.
func buttonRangeFormat(index int, label string) string {
	return fmt.Sprintf("#[range=user|%s%d %s] %s #[norange list=on default] ", buttonRangePrefix, index, unlitButtonStyle, label)
}

// composeButtonRowLocked renders the session's buttons: the plain row, the agent row and the spec a click reads.
// It also returns the orch directory: the session's own anchor for the prime and a beam, and empty for a task.
// The plain row is drawn in a window whose active pane is no strand pane; the agent row is drawn in every window.
// A standalone geometry, a failed button context, an unresolvable shell or a failed beam lookup yields empty rows.
// In each case the spec is zero, and line 3 shows no action row.
// The orch directory is returned whenever the button context was read, with or without rows.
// Reed's entries come before the machine's, each valid entry numbered in that order.
// An entry using {beam} is left out, with a Warn, when the beam's directory is absent on this machine.
// An entry whose filled ask text holds a ',' is left out, with a Warn, since tmux splits a prompt at its commas.
func (e *Engine) composeButtonRowLocked() (plain, agent string, spec buttonSpec, orchDir string) {
	if e.geom.Buttons == nil {
		return "", "", buttonSpec{}, ""
	}
	ctx, err := e.geom.Buttons()
	if err != nil {
		logger.Warn("reed: could not read the button context, rendering no buttons", "socket", e.Socket(), "session", e.SessionName(), "err", err)
		return "", "", buttonSpec{}, ""
	}
	if ctx.Place != ButtonPlaceTask {
		orchDir = e.geom.AnchorPath
	}
	shellPath, err := ResolveShellPath(e.cfg.Shell)
	if err != nil {
		logger.Warn("reed: the shell does not resolve, rendering no buttons", "socket", e.Socket(), "session", e.SessionName(), "shell", e.cfg.Shell, "err", err)
		return "", "", buttonSpec{}, orchDir
	}

	entries := placeButtons(e.cfg.Buttons, ctx.Place, "reed.yaml (the hub base or the worktree file)")
	entries = append(entries, placeButtons(ctx.MachineButtons, ctx.Place, "desktop.machine.yaml")...)
	if len(entries) == 0 {
		return "", "", buttonSpec{}, orchDir
	}

	values := map[string]string{"slug": ctx.Slug, "worktree": ctx.Worktree, "session": ctx.Session}
	dir := e.geom.AnchorPath
	var beam ButtonBeam
	if ctx.Place == ButtonPlaceTask || usesBeamPlaceholder(entries) {
		beam, err = ctx.Beam()
		if err != nil {
			logger.Warn("reed: could not resolve the beam, rendering no buttons", "socket", e.Socket(), "session", e.SessionName(), "err", err)
			return "", "", buttonSpec{}, orchDir
		}
		if beam.Anchor != "" {
			values["beam"] = beam.Anchor
		}
		if ctx.Place == ButtonPlaceTask {
			dir = beam.Anchor
			if dir == "" {
				dir = beam.PrimeAnchor
			}
		}
	}

	sh := shell.ForGOOS()
	spec = buttonSpec{Shell: shellPath, Flag: sh.CommandFlag(), Dir: dir}
	for _, entry := range entries {
		if beam.Anchor == "" && entry.names("beam") {
			logger.Warn("reed: left out a button whose beam is not on this machine; take the beam onto this machine with lym adopt <beam>, and the row re-renders at the session's next attach",
				"socket", e.Socket(), "session", e.SessionName(), "label", entry.Label, "beam", beam.Name)
			continue
		}
		ask := fillPromptPlaceholders(entry.Ask, values)
		if strings.Contains(ask, ",") {
			logger.Warn("reed: left out a button whose ask text holds a ',' after its placeholders were filled, which tmux would split into several prompts",
				"socket", e.Socket(), "session", e.SessionName(), "label", entry.Label, "ask", ask)
			continue
		}
		index := len(spec.Entries)
		spec.Entries = append(spec.Entries, buttonSpecEntry{
			Index:      index,
			Label:      entry.Label,
			Run:        fillRunPlaceholders(sh, entry.Run, values),
			Confirm:    fillPromptPlaceholders(entry.Confirm, values),
			Ask:        ask,
			AskDefault: entry.AskDefault,
			Strand:     entry.names(buttonStrandKey),
		})
		fragment := buttonRangeFormat(index, entry.Label)
		agent += fragment
		if entry.Window != buttonWindowAgents {
			plain += fragment
		}
	}
	if len(spec.Entries) == 0 {
		return "", "", buttonSpec{}, orchDir
	}
	return plain, agent, spec, orchDir
}

// usesBeamPlaceholder reports whether any entry's run, confirm or ask text names {beam}.
func usesBeamPlaceholder(entries []buttonEntry) bool {
	for _, entry := range entries {
		if entry.names("beam") {
			return true
		}
	}
	return false
}

// pinButtonRowLocked sets the session's five button options on target.
// They are the two row options, the spec option, the run directory option and the orch directory option.
// It sets them in one tmux invocation, so no click sees a row and a spec from different renders.
// An empty render sets all five to the empty string.
// The two directory options are the exception: they still hold the orch directory when there is one.
// A failure is logged at Warn and ignored, like every status pin.
// Assumes the op lock is already held.
func (e *Engine) pinButtonRowLocked(target string) {
	plain, agent, spec, orchDir := e.composeButtonRowLocked()
	var specJSON, dirWord, orchDirWord string
	sh := shell.ForGOOS()
	if orchDir != "" {
		orchDirWord = sh.Quote(orchDir)
		dirWord = orchDirWord
	}
	if len(spec.Entries) > 0 {
		// A struct of strings, numbers and bools cannot fail to marshal.
		encoded, _ := json.Marshal(spec)
		specJSON = string(encoded)
		dirWord = sh.Quote(spec.Dir)
		orchDirWord = sh.Quote(orchDir)
	}
	argv := []string{
		"set-option", "-t", target, buttonRowPlainOption, plain, ";",
		"set-option", "-t", target, buttonRowAgentOption, agent, ";",
		"set-option", "-t", target, buttonSpecOption, specJSON, ";",
		"set-option", "-t", target, buttonDirOption, dirWord, ";",
		"set-option", "-t", target, orchDirOption, orchDirWord,
	}
	if err := e.tmux.run(argv...); err != nil {
		logger.Warn("reed: failed to pin the button row", "socket", e.Socket(), "session", e.SessionName(), "err", err)
	}
}
