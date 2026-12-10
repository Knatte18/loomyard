// targetviews.go renders the files beside HEDDLE.md at the Bolt checkout's root.
// Each shows what one kind of target receives.
// It also lists every file heddle renders there, for the writers that render them together.

package heddleengine

import (
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentconfig"
)

// The files beside the overview that each show what one kind of target receives.
const (
	// AgentFilesFileName shows what a worktree's agent instruction files receive.
	AgentFilesFileName = "AGENT-FILES.md"
	// SessionPromptsFileName shows the passages appended to the prompt of every Claude and Codex session.
	SessionPromptsFileName = "SESSION-PROMPTS.md"
	// BoardPolicyFileName shows the board-policy skill as a worktree receives it.
	BoardPolicyFileName = "BOARD-POLICY.md"
	// ClaudeSettingsFileName shows the Claude settings heddle merges into a worktree.
	ClaudeSettingsFileName = "CLAUDE-SETTINGS.md"
)

// viewIntro follows the line under a target view's title that says what the file shows.
const viewIntro = "lym rewrites this file whole at every heddle write; change an entry with `lym heddle set`, never this file.\n" +
	"`" + OverviewFileName + "` lists every entry shown here by order and source, beside the other files heddle renders here.\n"

// targetView is one file beside the overview that shows the entries reaching some targets.
// targets names the file's targets in table order, never a shared one:
// an entry aimed at a shared target shows under the targets it renders into.
// about says in one line what the file shows, under its title and in the overview's section for it.
// body renders what follows the file's intro; it is nil for the orch prompt file, which renders with the orch role.
// derivedNote marks the file that shows the derived entries, so the note on a derived entry left out shows there.
type targetView struct {
	name        string
	title       string
	about       string
	targets     []string
	body        func(view targetView, layers Layers) string
	derivedNote bool
}

// targetViews lists the files beside the overview in the order the overview names them.
// Each target of the table but a shared one is shown by exactly one of them.
var targetViews = []targetView{
	{
		name:    AgentFilesFileName,
		title:   "Agent files",
		about:   "What a worktree's `" + ClaudeLocalInstructionsFile + "` and `" + CodexOverrideInstructionsFile + "` receive.",
		targets: []string{claudeFileTarget, codexFileTarget},
		body:    placesBody,
	},
	{
		name:    SessionPromptsFileName,
		title:   "Session prompts",
		about:   "What lym appends to the prompt of every Claude and Codex session at its launch.",
		targets: []string{claudePromptTarget, codexPromptTarget},
		body:    placesBody,
	},
	{
		name:    OrchPromptFileName,
		about:   "What an orch session reads at its launch: the entries aimed at `" + OrchPromptTarget + "`, then the orch role and its side files.",
		targets: []string{OrchPromptTarget},
	},
	{
		name:    BoardPolicyFileName,
		title:   "Board policy",
		about:   "The `" + agentconfig.BoardPolicySkill + "` skill as a worktree receives it: lym's policy, then this hub's rules.",
		targets: []string{boardPolicySkillTarget},
		body:    boardPolicyBody,
	},
	{
		name:        ClaudeSettingsFileName,
		title:       "Claude settings",
		about:       "What heddle merges into a worktree's `" + ClaudeSettingsFile + "`.",
		targets:     []string{claudeSettingsTarget},
		body:        placesBody,
		derivedNote: true,
	},
}

// BoltFile is one file heddle renders at the Bolt checkout's root for a reader.
// Render rewrites it in the Bolt checkout it is given, from what heddle holds there.
// It reports whether the file's bytes changed.
// Render takes no lock; its caller holds the Bolt write lock.
type BoltFile struct {
	Name   string
	Render func(boltDir string) (bool, error)
}

// BoltFiles returns every file heddle renders at the Bolt checkout's root: the overview first, then the files it names.
// Each holds no state of its own, so every heddle write, Bolt replay and hub config reconcile renders them all afresh.
func BoltFiles() []BoltFile {
	files := []BoltFile{{Name: OverviewFileName, Render: RenderOverview}}
	for _, view := range targetViews {
		render := RenderOrchPrompt
		if view.body != nil {
			render = view.render
		}
		files = append(files, BoltFile{Name: view.name, Render: render})
	}
	return files
}

// render rewrites the view's file in the Bolt checkout boltDir from heddle's layers there and reports whether it changed.
// It shows the shipped entries with any override in force and the entries derived from the Bolt checkout's agents.yaml.
// It leaves the operator layer out, since the file is shared through the Bolt checkout and that layer is one machine's.
// It shows each entry whatever its condition.
func (view targetView) render(boltDir string) (bool, error) {
	layers, err := readBoltLayers(boltDir)
	if err != nil {
		return false, err
	}
	return writeChanged(boltDir, view.name, view.text(layers))
}

// text renders the view's file from layers.
// Its title, what it shows and the intro come first, then the warnings that bear on it, then its body.
func (view targetView) text(layers Layers) string {
	var out strings.Builder
	fmt.Fprintf(&out, "# %s\n\n%s\n%s", view.title, view.about, viewIntro)
	derivedWarning := ""
	if view.derivedNote {
		derivedWarning = layers.DerivedWarning
	}
	out.WriteString(warningNotes(layers.OverrideWarning, derivedWarning))
	out.WriteString(view.body(view, layers))
	return out.String()
}

// placesBody renders a section per place the view's entries land in, in table order.
// A text or prompt place shows its entries by source group;
// a JSON-object place shows the object its entries fold to, each key marked with the entries that set it.
// An entry that reaches several of the view's targets shows once, in the section naming them all.
func placesBody(view targetView, layers Layers) string {
	places := overviewPlaces(layers.Ordered(), view.targets)
	if len(places) == 0 {
		return "\nNo entry reaches these targets.\n"
	}
	var out strings.Builder
	for _, place := range places {
		fmt.Fprintf(&out, "\n## %s\n\n%s\n", placeTitle(place.targets), placeReach(place.targets, place.object()))
		if place.object() {
			out.WriteString(objectPlaceText(place))
			continue
		}
		out.WriteString(textPlaceText(place))
	}
	return out.String()
}

// boardPolicyBody renders the board-policy skill's file in a fenced block.
// It renders the file as a worktree whose repository meets every entry's condition receives it.
func boardPolicyBody(_ targetView, layers Layers) string {
	target, _ := LookupTarget(boardPolicySkillTarget)
	text, held, err := fileText(target, "", layers.Ordered())
	if err != nil {
		// Building a file's text reads the anchor only for an agent instructions file, never for a skill's.
		panic(fmt.Sprintf("heddleengine: the board-policy skill's text read a file: %v", err))
	}
	if !held {
		return "\nNo entry reaches the skill.\n"
	}
	return "\n## `" + target.File + "`\n\n" + fileReach(target, false) + "\n" +
		"It shows the file a repository meeting every entry's condition receives; `" + OverviewFileName + "` marks an entry that carries one.\n\n" +
		fenced("markdown", strings.Trim(text, "\n"))
}
