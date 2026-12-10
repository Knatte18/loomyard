// overview_test.go drives the renders of the Bolt checkout's files over temporary directories standing in for it.

package heddleengine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// renderBoltFiles renders every file BoltFiles lists into bolt and returns the text of each file the renders left there.
// It fails the test on a render error, and on a render that reports no change unless wantChanged is false.
func renderBoltFiles(t *testing.T, bolt string, wantChanged bool) map[string]string {
	t.Helper()
	texts := map[string]string{}
	for _, file := range BoltFiles() {
		changed, err := file.Render(bolt)
		if err != nil {
			t.Fatalf("render %s: %v", file.Name, err)
		}
		data, err := os.ReadFile(filepath.Join(bolt, file.Name))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			continue
		case err != nil:
			t.Fatalf("read %s: %v", file.Name, err)
		}
		if changed != wantChanged {
			t.Errorf("render %s reported a change = %v; want %v", file.Name, changed, wantChanged)
		}
		texts[file.Name] = string(data)
	}
	return texts
}

// TestRenderBoltFiles pins the overview's index and the files beside it.
// Each file shows the places its targets' entries land in.
// The store holds text entries aimed at claude-file, at the shared agents-file and at orch-prompt.
// It also holds a claude-settings entry and one whose text is no object, and a board-policy-skill entry.
// It also holds an agents-prompt entry, which reaches the prompts of two engines,
// and an entry aimed at claude-file and claude-prompt, which reaches the targets of two files.
// It pins every target but a shared one shown by exactly one file, and the index naming the files in order.
// It pins an index row per entry and file, by order, source and slug.
// It pins the repository's texts in full and lym's own folded under a summary.
// It pins a shared entry shown once, in one section naming every file or prompt it reaches.
// That section comes just after the first file's own.
// It pins the widened fence of a backtick run and an escaped table pipe.
// It pins the settings object with its setters marked, a note for the entry that holds no object,
// and the board-policy skill fenced as a worktree receives it.
// It pins a place no entry reaches left out, no ORCH.md with no orch role reader, and a second render changing nothing.
func TestRenderBoltFiles(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	shipped := shippedStore.Ordered()[0]
	bolt := t.TempDir()
	saveStore(t, bolt, Store{Entries: []Entry{
		entryFor("house-rules", "Be kind.", 10, claudeFileTarget),
		entryFor("shared-rules", "Be brief.", 15, agentsFileTarget),
		entryFor("my-settings", `{"model": "opus"}`, 20, claudeSettingsTarget),
		entryFor("fenced-rules", "Use ```go fences | always.", 30, claudeFileTarget),
		entryFor("loose-settings", "not json", 40, claudeSettingsTarget),
		entryFor("orch-notes", "# Orch notes\n\nStay calm.", 50, OrchPromptTarget),
		entryFor("prompt-notes", "Mind the prompt.", 60, agentsPromptTarget),
		entryFor("hub-board-rule", "File one note per finding.", 70, boardPolicySkillTarget),
		entryFor("split-rules", "Say it twice.", 80, claudeFileTarget, claudePromptTarget),
	}})

	for _, target := range targetTable {
		if len(target.RendersInto) > 0 {
			continue
		}
		var showing []string
		for _, view := range targetViews {
			for _, name := range view.targets {
				if name == target.Name {
					showing = append(showing, view.name)
				}
			}
		}
		if len(showing) != 1 {
			t.Errorf("target %s is shown by %v; want exactly one file", target.Name, showing)
		}
	}

	texts := renderBoltFiles(t, bolt, true)
	if _, written := texts[OrchPromptFileName]; written {
		t.Errorf("%s was written with no orch role reader installed", OrchPromptFileName)
	}
	const skillFile = ".claude/skills/board-policy/SKILL.md"
	wants := map[string][]string{
		OverviewFileName: {
			"| 10 | **repo** | `house-rules` | `CLAUDE.local.md` | Be kind. |\n",
			"| 15 | **repo** | `shared-rules` | `CLAUDE.local.md` and `AGENTS.override.md` | Be brief. |\n",
			"| 30 | **repo** | `fenced-rules` | `CLAUDE.local.md` | Use ```go fences \\| always. |\n",
			"| 80 | **repo** | `split-rules` | `CLAUDE.local.md` | Say it twice. |\n",
			"| 80 | **repo** | `split-rules` | System prompt of every claude session | Say it twice. |\n",
			"| 60 | **repo** | `prompt-notes` | System prompt of every claude session and every codex session | Mind the prompt. |\n",
			"| 50 | **repo** | `orch-notes` | System prompt of every orch session | Orch notes |\n",
			"| 70 | **repo** | `hub-board-rule` | `" + skillFile + "` | File one note per finding. |\n",
			"| 20 | **repo** | `my-settings` | `.claude/settings.local.json` | `model` |\n",
			"| 40 | **repo** | `loose-settings` | `.claude/settings.local.json` | holds no JSON object |\n",
			fmt.Sprintf("| %d | derived | `%s` | `.claude/settings.local.json` | `effortLevel`, `env` |\n", agentDefaultsOrder, AgentDefaultsSlug),
		},
		AgentFilesFileName: {
			"## `CLAUDE.local.md`\n\nRendered at every worktree's anchor.\n\n### From this repository\n\n" +
				"#### `house-rules`\n\n```markdown\nBe kind.\n```\n\n" +
				"#### `fenced-rules`\n\n````markdown\nUse ```go fences | always.\n````\n\n" +
				"#### `split-rules`\n\n```markdown\nSay it twice.\n```\n\n" +
				"## `CLAUDE.local.md` and `AGENTS.override.md`\n\nRendered at every worktree's anchor.\n\n### From this repository\n\n" +
				"#### `shared-rules`\n\n```markdown\nBe brief.\n```\n\n### From lym\n",
			"\n<details>\n<summary><code>" + shipped.Slug + "</code> — ",
		},
		SessionPromptsFileName: {
			"## System prompt of every claude session\n\nAppended to the system prompt of every claude session at its launch.\n\n" +
				"### From this repository\n\n#### `split-rules`\n\n```markdown\nSay it twice.\n```\n",
			"## System prompt of every claude session and every codex session\n\n" +
				"Appended to the system prompt of every claude session and every codex session at its launch.\n\n" +
				"### From this repository\n\n#### `prompt-notes`\n\n```markdown\nMind the prompt.\n```\n",
		},
		BoardPolicyFileName: {
			"## `" + skillFile + "`\n\n",
			"```markdown\n---\nname: board-policy\n",
			"\n" + repositoryHeading + "\n\nFile one note per finding.\n```\n",
		},
		ClaudeSettingsFileName: {
			"\nNote: the text of entry \"loose-settings\" holds no JSON object",
			"\n\n  // my-settings (repo)\n  \"model\": \"opus\"\n}\n```\n",
		},
	}
	for name, fileWants := range wants {
		for _, want := range fileWants {
			if !strings.Contains(texts[name], want) {
				t.Errorf("%s lacks %q:\n%s", name, want, texts[name])
			}
		}
	}

	var last int
	for _, name := range []string{
		AgentFilesFileName, SessionPromptsFileName, OrchPromptFileName, BoardPolicyFileName, ClaudeSettingsFileName,
	} {
		heading := "\n## `" + name + "`\n"
		index := strings.Index(texts[OverviewFileName], heading)
		if index <= last {
			t.Errorf("%s holds %q at %d; want it after the file before it, at %d", OverviewFileName, heading, index, last)
		}
		last = index
	}
	for name, once := range map[string]string{
		AgentFilesFileName:     "#### `shared-rules`",
		OverviewFileName:       "| `shared-rules` |",
		SessionPromptsFileName: "#### `split-rules`",
	} {
		if got := strings.Count(texts[name], once); got != 1 {
			t.Errorf("%s holds %q %d times; want once:\n%s", name, once, got, texts[name])
		}
	}
	if got := strings.Count(texts[AgentFilesFileName], "<code>"+shipped.Slug+"</code>"); got != 1 {
		t.Errorf("%s folds %s %d times; want once", AgentFilesFileName, shipped.Slug, got)
	}
	for name, absent := range map[string]string{
		AgentFilesFileName:     "## `AGENTS.override.md`\n",
		SessionPromptsFileName: "## System prompt of every codex session\n",
		OverviewFileName:       "Say it twice.\n",
	} {
		if strings.Contains(texts[name], absent) {
			t.Errorf("%s shows %q, which it must leave out:\n%s", name, absent, texts[name])
		}
	}

	renderBoltFiles(t, bolt, false)
}

// TestRenderOverviewSaysWhenTheEffortDefaultsAreLeftOut pins the files of a hub whose agents.yaml fails to load.
// The renders succeed, and the overview and the settings file say the effort defaults are left out.
// Neither shows the derived entry.
// The agent files file carries no such note.
func TestRenderOverviewSaysWhenTheEffortDefaultsAreLeftOut(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	bolt := t.TempDir()
	writeAgentsConfig(t, bolt, invalidAgentsConfig)

	texts := renderBoltFiles(t, bolt, true)
	note := "\nNote: the effort defaults are left out of " + ClaudeSettingsFile + ": "
	for _, name := range []string{OverviewFileName, ClaudeSettingsFileName} {
		if !strings.Contains(texts[name], note) {
			t.Errorf("%s lacks the left-out note:\n%s", name, texts[name])
		}
		if strings.Contains(texts[name], "`"+AgentDefaultsSlug+"`") {
			t.Errorf("%s shows %s; want it left out:\n%s", name, AgentDefaultsSlug, texts[name])
		}
	}
	if strings.Contains(texts[AgentFilesFileName], note) {
		t.Errorf("%s carries the left-out note of the settings:\n%s", AgentFilesFileName, texts[AgentFilesFileName])
	}
}

// TestRenderOverviewNamesAnOverriddenShippedEntry pins the files of a shipped entry the hub overrides.
// Its index row says so in bold, and its file shows the override's text in full under its own group.
func TestRenderOverviewNamesAnOverriddenShippedEntry(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	shipped := shippedStore.Ordered()[0]
	bolt := t.TempDir()
	writeHeddleConfig(t, bolt, LymOverrideKey+": true\n")
	var overrides Store
	if err := overrides.SetOverride(shipped.Slug, "tuned text"); err != nil {
		t.Fatal(err)
	}
	if err := SaveOverrides(bolt, overrides); err != nil {
		t.Fatal(err)
	}

	texts := renderBoltFiles(t, bolt, true)
	for name, want := range map[string]string{
		OverviewFileName:   fmt.Sprintf("| %d | **lym, overridden** | `%s` | `CLAUDE.local.md` and `AGENTS.override.md` | tuned text |\n", shipped.Order, shipped.Slug),
		AgentFilesFileName: "\n### From lym, overridden by this hub\n\n#### `" + shipped.Slug + "`\n\n```markdown\ntuned text\n```\n",
	} {
		if !strings.Contains(texts[name], want) {
			t.Errorf("%s lacks %q:\n%s", name, want, texts[name])
		}
	}
}
