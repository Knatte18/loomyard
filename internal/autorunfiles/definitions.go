// definitions.go tells the skill, agent and command files that start something by themselves from plain instructions.
// Their paths alone do not show it, so it reads their content.

package autorunfiles

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
	"gopkg.in/yaml.v3"
)

// skillsDir is the directory whose folders each hold one Claude Code skill.
const skillsDir = ".claude/skills"

// definitionDirs are the directories of skill, agent and command files, each matching at any depth of a repository.
var definitionDirs = []string{skillsDir, ".claude/agents", ".claude/commands", ".codex/agents"}

// Entries of a skill's folder that decide whether the folder's files can start by themselves.
const (
	skillFileName = "SKILL.md"
	// pluginDirName marks the folder as a plugin, which can bring hooks and MCP servers in any of its files.
	pluginDirName = ".claude-plugin"
)

// startingKeys are the top-level keys that start a command or let one run without asking.
// They are in lower case, without hyphens and underscores.
var startingKeys = []string{"hooks", "mcpservers", "notify", "allowedtools", "permissionmode"}

// inlineCommand matches a command Claude Code runs while it renders a skill or command file:
// an exclamation mark before a code span, at a line's start or after white space, or one that opens a code fence.
var inlineCommand = regexp.MustCompile("(?m)(?:^|[\\s\\v\\p{Z}\\x{0085}\\x{FEFF}])!`|`{3,}[ \\t]*!")

// definitionStarts reports whether the path can start something by itself or lies in the folder of a skill that can.
// The path is under a definition directory of the worktree at root.
// mode is the path's own mode, with no link followed.
// A link, a nested repository and a file that does not parse count, since what they start cannot be told.
func definitionStarts(root, path string, mode fs.FileMode) (bool, error) {
	if !mode.IsRegular() {
		return true, nil
	}
	inSkill, err := inStartingSkill(root, path)
	if err != nil || inSkill {
		return inSkill, err
	}
	var starts func(content []byte) bool
	switch strings.ToLower(filepath.Ext(path)) {
	case ".md":
		starts = markdownStarts
	case ".toml":
		starts = tomlStarts
	default:
		return false, nil
	}
	content, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path)))
	if err != nil {
		return false, err
	}
	return starts(content), nil
}

// inStartingSkill reports whether the path lies in a skill's folder that can start something by itself.
// It is false for a path outside every skills directory.
func inStartingSkill(root, path string) (bool, error) {
	segments := strings.Split(path, "/")
	skills := strings.Split(skillsDir, "/")
	start := indexRun(segments, skills)
	if start < 0 {
		return false, nil
	}
	for end := len(segments) - 1; end > start+len(skills); end-- {
		folder := filepath.Join(root, filepath.Join(segments[:end]...))
		starts, err := skillFolderStarts(folder)
		if err != nil || starts {
			return starts, err
		}
	}
	return false, nil
}

// skillFolderStarts reports whether the folder is a plugin or its skill file starts something by itself.
func skillFolderStarts(folder string) (bool, error) {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		if strings.EqualFold(entry.Name(), pluginDirName) {
			return true, nil
		}
		if !strings.EqualFold(entry.Name(), skillFileName) {
			continue
		}
		if !entry.Type().IsRegular() {
			return true, nil
		}
		content, err := os.ReadFile(filepath.Join(folder, entry.Name()))
		if err != nil {
			return false, err
		}
		if markdownStarts(content) {
			return true, nil
		}
	}
	return false, nil
}

// markdownStarts reports whether a markdown definition holds an inline command or a starting key in its frontmatter.
// Frontmatter that does not parse counts as starting.
func markdownStarts(content []byte) bool {
	if inlineCommand.Match(content) {
		return true
	}
	lines := strings.Split(string(bytes.TrimLeft(content, "\uFEFF \t\r\n")), "\n")
	isMarker := func(line string) bool { return strings.TrimRight(line, " \t\r") == "---" }
	if !isMarker(lines[0]) {
		return false
	}
	front := lines[1:]
	if end := slices.IndexFunc(front, isMarker); end >= 0 {
		front = front[:end]
	}
	var fields map[string]any
	if err := yaml.Unmarshal([]byte(strings.Join(front, "\n")), &fields); err != nil {
		return true
	}
	return hasStartingKey(fields)
}

// tomlStarts reports whether a TOML definition holds a starting key. One that does not parse counts as starting.
func tomlStarts(content []byte) bool {
	var fields map[string]any
	if err := toml.Unmarshal(content, &fields); err != nil {
		return true
	}
	return hasStartingKey(fields)
}

// hasStartingKey reports whether a top-level key of fields is a starting key.
// Case, hyphens and underscores make no difference.
func hasStartingKey(fields map[string]any) bool {
	plain := strings.NewReplacer("-", "", "_", "")
	for key := range fields {
		if slices.Contains(startingKeys, plain.Replace(strings.ToLower(key))) {
			return true
		}
	}
	return false
}
