// autorunfiles_test.go pins the match of repository paths against the autorun file list.
// It also pins which skill, agent and command files count by their content.

package autorunfiles_test

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/autorunfiles"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestPresentJudgesDefinitionsByContent(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const plain = "---\nname: style\ndescription: Explains hooks and mcpServers\n---\nWow!`x` and `!` run nothing.\n"
	const hooked = "---\nname: style\nhooks:\n  PreToolUse: []\n---\nText.\n"
	tests := []struct {
		name string
		// files are the worktree's files by path; every one is a changed path.
		files map[string]string
		// links are symlinks to an absent target, changed paths too.
		links []string
		// dirs are empty directories of the worktree.
		dirs []string
		// also are changed paths that files and links do not name: folders and deleted paths.
		also []string
		want []string
	}{
		{name: "PlainDefinitions", files: map[string]string{
			".claude/skills/style/SKILL.md":       plain,
			".claude/skills/style/scripts/run.sh": "run\n",
			".claude/skills/read/SKILL.md":        "---\nallowed-tools: Read, Grep\n---\n",
			".claude/agents/planner.md":           "---\npermissionMode: plan\n---\n",
			".claude/agents/team/reviewer.md":     plain,
			".claude/commands/go.md":              "No header.\n",
			".claude/skills/flat":                 "A file where a skill's folder was.\n",
			".codex/agents/reviewer.toml":         "name = \"reviewer\"\ndeveloper_instructions = \"hooks = 1\"\n",
			"docs/hooked.md":                      hooked,
		}, also: []string{".claude/skills/style", ".claude/skills/flat/SKILL.md"}},
		{name: "Hooks", files: map[string]string{
			".claude/agents/space.md":           "---\u00a0\nhooks: {}\n---\n",
			".claude/agents/team/a.md":          hooked,
			".claude/commands/crlf.md":          "\uFEFF---\r\n\"hooks\": {}\r\n---\r\n",
			".codex/agents/a.toml":              "[[hooks.Stop]]\n",
			"web/.Claude/Skills/style/skill.md": hooked,
		}, want: []string{".claude/agents/space.md", ".claude/agents/team/a.md", ".claude/commands/crlf.md", ".codex/agents/a.toml", "web/.Claude/Skills/style/skill.md"}},
		{name: "ServersAndGrants", files: map[string]string{
			".claude/agents/mode.md":   "---\npermissionMode: bypassPermissions\n---\n",
			".claude/agents/server.md": "---\nmcpServers:\n  - x: {command: run}\n---\n",
			".claude/commands/list.md": "---\nallowed-tools: [Read, Bash]\n---\n",
			".claude/commands/tool.md": "---\nallowed-tools: Bash(*)\n---\n",
			".codex/agents/a.toml":     "[mcp_servers.x]\ncommand = \"run\"\n",
		}, want: []string{".claude/agents/mode.md", ".claude/agents/server.md", ".claude/commands/list.md", ".claude/commands/tool.md", ".codex/agents/a.toml"}},
		{name: "InlineCommands", files: map[string]string{
			".claude/commands/fence.md":  "Text.\n\n```!\nrun\n```\n",
			".claude/commands/inline.md": "Status: !`run`\n",
			".claude/commands/start.md":  "!`run`\n",
		}, want: []string{".claude/commands/fence.md", ".claude/commands/inline.md", ".claude/commands/start.md"}},
		{name: "UnreadableHeader", files: map[string]string{
			".claude/agents/a.md":  "---\ndescription: Use when: always\n---\n",
			".codex/agents/a.toml": "name = \n",
		}, want: []string{".claude/agents/a.md", ".codex/agents/a.toml"}},
		{name: "Links", links: []string{".claude/commands", ".claude/skills/style"}, want: []string{".claude/commands", ".claude/skills/style"}},
		{name: "NestedRepositories", files: map[string]string{
			".claude/agents/cloned/.git": "gitdir: elsewhere\n",
			".claude/agents/cloned/a.md": plain,
		}, dirs: []string{".claude/agents/absent"},
			also: []string{".claude/agents/cloned", ".claude/agents/absent", ".claude/agents/absent/a.md"},
			want: []string{".claude/agents/cloned", ".claude/agents/absent"}},
		{name: "FilesOfAStartingSkill", files: map[string]string{
			".claude/skills/hooked/SKILL.md":                   hooked,
			".claude/skills/hooked/scripts/run.sh":             "run\n",
			".claude/skills/plugin/.claude-plugin/plugin.json": "{}\n",
			".claude/skills/plugin/hooks/hooks.json":           "{}\n",
			".claude/skills/style/scripts/run.sh":              "run\n",
		}, want: []string{".claude/skills/hooked/SKILL.md", ".claude/skills/hooked/scripts/run.sh", ".claude/skills/plugin/.claude-plugin/plugin.json", ".claude/skills/plugin/hooks/hooks.json"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			place := func(path string, write func(full string) error) {
				t.Helper()
				full := filepath.Join(root, filepath.FromSlash(path))
				if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := write(full); err != nil {
					t.Fatal(err)
				}
			}
			for path, content := range tt.files {
				place(path, func(full string) error { return os.WriteFile(full, []byte(content), 0o644) })
			}
			for _, path := range tt.links {
				place(path, func(full string) error { return os.Symlink("absent", full) })
			}
			for _, path := range tt.dirs {
				place(path, func(full string) error { return os.Mkdir(full, 0o755) })
			}
			changed := slices.Concat(slices.Sorted(maps.Keys(tt.files)), tt.links, tt.also)
			got, err := autorunfiles.Present(root, append(changed, ".claude/agents/deleted.md"))
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("Present(%q) = %q; want %q", changed, got, tt.want)
			}
		})
	}
}

func TestTouched(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		paths []string
		want  []string
	}{
		{"RootFiles", []string{".vscode/tasks.json", ".vscode/settings.json", ".envrc"}, []string{".vscode/tasks.json", ".vscode/settings.json", ".envrc"}},
		{"NestedFiles", []string{"web/.vscode/tasks.json", "tools/app/.envrc"}, []string{"web/.vscode/tasks.json", "tools/app/.envrc"}},
		{"IdeaDirectoryAtAnyDepth", []string{".idea/runConfigurations/app.xml", "svc/.idea/workspace.xml"}, []string{".idea/runConfigurations/app.xml", "svc/.idea/workspace.xml"}},
		{"ClaudeCodeFiles", []string{".claude/settings.json", ".claude/settings.local.json", ".claude/hooks/start.sh", ".mcp.json", "web/.claude/settings.json"}, []string{".claude/settings.json", ".claude/settings.local.json", ".claude/hooks/start.sh", ".mcp.json", "web/.claude/settings.json"}},
		{"CodexFiles", []string{".codex/config.toml", ".codex/hooks.json", ".codex/hooks/start.sh", ".codex/rules/default.rules", "web/.codex/config.toml"}, []string{".codex/config.toml", ".codex/hooks.json", ".codex/hooks/start.sh", ".codex/rules/default.rules", "web/.codex/config.toml"}},
		{"CaseInsensitive", []string{".VSCode/Tasks.json", ".EnvRC"}, []string{".VSCode/Tasks.json", ".EnvRC"}},
		{"DirectoryOfAFilePattern", []string{".vscode", "web/.VSCode", ".claude", ".codex"}, []string{".vscode", "web/.VSCode", ".claude", ".codex"}},
		{"OrderKept", []string{"main.go", ".envrc", "README.md", ".vscode/settings.json"}, []string{".envrc", ".vscode/settings.json"}},
		{"Lookalikes", []string{".vscode/extensions.json", ".vscode/launch.json", "docs/envrc", ".envrc.example", "my.idea/x.xml", "vscode/tasks.json", "tasks.json", "settings.json", ".claude/skills/style/SKILL.md", "docs/mcp.json", "hooks/start.sh", ".codex/agents/reviewer.toml"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := autorunfiles.Touched(tt.paths); !slices.Equal(got, tt.want) {
				t.Errorf("Touched(%q) = %q; want %q", tt.paths, got, tt.want)
			}
		})
	}
}
