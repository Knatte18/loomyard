// judge.go is the side outside the tent: it admits or refuses the words a tent sends, for the agent the tent is of.

package tentdoor

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/tentconfig"
)

// Caller is the agent whose tent sends a call, as the outside has made it out.
type Caller struct {
	Name agentname.Name
	// Roots are the folders whose paths the agent may name, with their links followed:
	// its own code and records worktrees, and for an orch the folder of its hub.
	Roots []string
	// Dir is the folder the call is made in, with its links followed.
	Dir string
}

// IsOrch reports whether the caller is an orch.
func (c Caller) IsOrch() bool {
	return agentname.MatchesRole(c.Name.Role, agentname.RoleOrch)
}

// owns reports whether path, whose links are followed, is one of the caller's roots or lies in one.
func (c Caller) owns(path string) bool {
	return slices.ContainsFunc(c.Roots, func(root string) bool {
		relative, err := filepath.Rel(root, path)
		return err == nil && filepath.IsLocal(relative)
	})
}

// ground names the caller's roots in a refusal.
func (c Caller) ground() string {
	if c.IsOrch() {
		return "your hub"
	}
	return "your own worktree"
}

// ask is what the caller does about a call it has no right to.
func (c Caller) ask() string {
	if c.IsOrch() {
		return "ask the operator to run it in a shell outside any lym session"
	}
	return "ask your parent for it with `lym creel post --parent --expect-reply \"<what you need and why>\"`"
}

// Facts are what the judge reads of the hub, each only when a call needs it.
type Facts struct {
	// GatesInTents reports whether what a gate runs starts in a tent of its own.
	GatesInTents func() (bool, error)
	// BoardEntry returns the entry that selector, a slug, an id or a handle, names, and whether there is one.
	BoardEntry func(selector any) (boardengine.Task, bool, error)
}

// Judge returns the words after `lym` to run for words, which the tent of caller sends, or a refusal.
// Each refusal names its way forward.
func Judge(caller Caller, words []string, facts Facts) ([]string, error) {
	row, rest, found := findRow(words)
	if !found {
		return nil, fmt.Errorf("tent: `lym %s` is not one of the commands that leave a tent; way forward: run it in the tent as it is, and when it does not work there, %s",
			strings.Join(words[:min(len(words), 2)], " "), caller.ask())
	}
	if !row.roles.admits(caller.Name) {
		return nil, fmt.Errorf("tent: the role %s may not use `lym %s`; way forward: %s", caller.Name.Role, row.Command, caller.ask())
	}
	read, err := readCall(row, rest)
	if err != nil {
		return nil, fmt.Errorf("tent: `lym %s`: %w; way forward: give only flags that leave a tent, which `lym %s --help` describes", row.Command, err, row.Command)
	}
	most := Open
	if caller.IsOrch() {
		most = OrchOnly
	}
	if err := read.refusedFlag(most); err != nil {
		return nil, err
	}
	if !caller.owns(caller.Dir) {
		return nil, fmt.Errorf("tent: `lym %s` was called in %s, which lies outside %s; way forward: call it in %[3]s", row.Command, caller.Dir, caller.ground())
	}
	if row.RunsCode {
		inTents, err := facts.GatesInTents()
		if err != nil {
			return nil, fmt.Errorf("tent: whether the hub's gates run in tents cannot be read: %w; way forward: the operator fixes the cause it names", err)
		}
		if !inTents {
			return nil, fmt.Errorf("tent: `lym %s` runs what an agent wrote, and the hub's gates run outside tents; way forward: the operator sets %s to true", row.Command, configengine.KeyName(tentconfig.ModuleName, tentconfig.GatesKey))
		}
	}
	if err := read.judgeValues(caller, facts); err != nil {
		return nil, err
	}
	return read.words(), nil
}

// judgeValues refuses the call's first flag value or argument that is not what its kind allows.
func (c call) judgeValues(caller Caller, facts Facts) error {
	dir := caller.Dir
	for _, flag := range c.flags {
		what := "--" + flag.Name
		if err := c.judgeValue(caller, facts, caller.Dir, what, flag.Kind, flag.value); err != nil {
			return err
		}
		if flag.Kind == OwnPath {
			// The command runs in the last such folder, so its arguments start there.
			dir, _ = followed(caller.Dir, flag.value)
		}
	}
	for i, argument := range c.arguments {
		kind := c.row.Argument
		if c.dash >= 0 && i >= c.dash {
			// The words after `--` go to the test runner; those before its first flag are further paths.
			if kind != OwnPath {
				return fmt.Errorf("tent: `lym %s` takes no words after `--` from inside a tent; way forward: leave out the `--`", c.row.Command)
			}
			if slices.ContainsFunc(c.arguments[c.dash:i+1], func(word string) bool { return strings.HasPrefix(word, "-") }) {
				break
			}
		}
		if err := c.judgeValue(caller, facts, dir, "its argument", kind, argument); err != nil {
			return err
		}
	}
	return nil
}

// judgeValue refuses value, which the call gives for what, when it is not what kind allows.
// A path starts from the folder dir.
func (c call) judgeValue(caller Caller, facts Facts, dir, what string, kind Kind, value string) error {
	refuse := func(reason, wayForward string) error {
		return fmt.Errorf("tent: `lym %s`: %s %s; way forward: %s", c.row.Command, what, reason, wayForward)
	}
	switch kind {
	case Switch, InputSwitch, Count, Text, TextOrInput:
		return nil
	case None:
		return refuse(fmt.Sprintf("%q is one too many", value), "leave it out")
	case Word:
		if strings.HasPrefix(value, "-") {
			return refuse(fmt.Sprintf("%q opens with a dash", value), "give a value that does not")
		}
		return nil
	case OwnPath:
		if strings.HasPrefix(value, "-") {
			return refuse(fmt.Sprintf("%q opens with a dash", value), "write ./ before it")
		}
		path, err := followed(dir, value)
		if err != nil {
			return refuse(fmt.Sprintf("%q cannot be told to lie in %s: %v", value, caller.ground(), err), "name the path without links and without .. in its middle")
		}
		if !caller.owns(path) {
			return refuse(fmt.Sprintf("%q lies outside %s", value, caller.ground()), "name a path in "+caller.ground())
		}
		return nil
	case OwnSlug:
		if caller.IsOrch() {
			return c.judgeValue(caller, facts, dir, what, Word, value)
		}
		if value != caller.Name.Slug {
			return refuse(fmt.Sprintf("%q is not your own task", value), "leave the slug out, or name "+caller.Name.Slug)
		}
		return nil
	case Content:
		// An empty name is no file, and the command takes it as it does outside a tent.
		if value != inputPath && value != "" {
			return refuse(fmt.Sprintf("names the file %q, and no command outside a tent reads a file for an agent", value), "run `lym "+c.row.Command+"` in the tent, which sends the file's content")
		}
		return nil
	case Entry, Entries:
		return c.judgeEntries(caller, facts, kind, value)
	}
	panic(fmt.Sprintf("tentdoor: %s has the kind %d, which is not judged", what, kind))
}

// judgeEntries refuses a JSON payload that names another task's or project's entry, unless the caller keeps the board.
func (c call) judgeEntries(caller Caller, facts Facts, kind Kind, payload string) error {
	// A map keeps the exact names of the keys, as the board reads them; a struct would take "SLUG" for "slug".
	var object map[string]any
	if err := json.Unmarshal([]byte(payload), &object); err != nil {
		return fmt.Errorf("tent: the payload of `lym %s` cannot be read: %w; way forward: give one valid JSON object", c.row.Command, err)
	}
	if hasRole(caller.Name, boardKeepers) {
		return nil
	}
	entries := []any{object}
	if kind == Entries {
		entries, _ = object["tasks"].([]any)
	}
	for _, entry := range entries {
		fields, _ := entry.(map[string]any)
		selectors := []any{fields["slug"], fields["id"]}
		if handle, isText := fields["handle"].(string); isText {
			selectors = append(selectors, boardengine.Handle(handle))
		}
		for _, selector := range selectors {
			if selector == nil {
				continue
			}
			found, exists, err := facts.BoardEntry(selector)
			if err != nil {
				return fmt.Errorf("tent: the board cannot be read: %w; way forward: run the same command again", err)
			}
			if exists && found.Kind != boardengine.KindNote && found.Slug != caller.Name.Slug {
				return fmt.Errorf("tent: `lym %s` would change %q, which is neither a note nor your own task; way forward: %s", c.row.Command, found.Slug, caller.ask())
			}
		}
	}
	return nil
}

// followed returns the path that value names from the folder dir, with the links of the part that exists followed.
// value may end in a pattern or name a test inside a file.
func followed(dir, value string) (string, error) {
	climbing := true
	for _, element := range strings.Split(filepath.ToSlash(value), "/") {
		if element == ".." && !climbing {
			return "", errors.New("it holds a .. after the name of a folder")
		}
		climbing = climbing && (element == ".." || element == ".")
	}
	path := value
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	for {
		resolved, err := filepath.EvalSymlinks(path)
		if err == nil {
			return resolved, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		if _, err := os.Lstat(path); err == nil {
			return "", errors.New("it is a link that leads nowhere")
		}
		path = filepath.Dir(path)
	}
}
