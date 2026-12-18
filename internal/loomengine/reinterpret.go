// reinterpret.go carries a hub's loom.yaml across the change of what loom.code.auto_accept: true does at a spent budget.
// It also flags each place that sets loom.raddle.auto_approve or motif.discussion.interactive to true.
// Both now apply at every autonomy level.

package loomengine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/configengine"
)

// RaddleAutoApproveEveryLevelReinterpretationID names the change that has loom.raddle.auto_approve apply at every level.
const RaddleAutoApproveEveryLevelReinterpretationID = "loom-raddle-auto-approve-every-level"

// DiscussionInteractiveEveryLevelReinterpretationID names the change to motif.discussion.interactive.
// The key now applies at every level.
const DiscussionInteractiveEveryLevelReinterpretationID = "motif-discussion-interactive-every-level"

// FlagRaddleAutoApprove flags each loom.yaml in the hub that sets loom.raddle.auto_approve to true.
// Such a value now files a raddle proposal with no approval at both autonomy levels.
// It reads the hub file's bytes and each told worktree's own and local files, and every value is kept.
func FlagRaddleAutoApprove(existing []byte, worktrees []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	return flagTrueKey(existing, worktrees, LoomModule, RaddleAutoApproveKey,
		"which now files a raddle proposal with no approval at both autonomy levels, where halts and full had the run's parent approve it")
}

// FlagDiscussionInteractive flags each motif.yaml in the hub that sets motif.discussion.interactive to true.
// Such a value now has every Discussion interview the operator at both autonomy levels.
// It reads the hub file's bytes and each told worktree's own and local files, and every value is kept.
func FlagDiscussionInteractive(existing []byte, worktrees []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	return flagTrueKey(existing, worktrees, MotifModule, DiscussionInteractiveKey,
		"which now has every Discussion interview the operator at both autonomy levels, where halts and full ran it with no interview")
}

// flagTrueKey returns one flag line per file of module that sets the key at the dotted path to true, saying meaning.
// It reads the hub file's bytes, nil for an absent file, and each told worktree's own and local files.
// A worktree file that does not read is flagged and never fails the call; the hub file's bytes come back unchanged.
func flagTrueKey(existing []byte, worktrees []configengine.HubWorktree, module, path, meaning string) (rewritten []byte, rewrote, flagged []string, err error) {
	set, err := setsTrue(existing, path)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("parse the %s config: %w", module, err)
	}
	if set {
		flagged = append(flagged, fmt.Sprintf("sets %s: true, %s; way forward: to keep the earlier behaviour, run `lym config %s --layer default --set %s=false` from the prime",
			FullKeyName(path), meaning, module, path))
	}
	for _, worktree := range worktrees {
		for _, file := range []struct {
			path, command string
		}{
			{configengine.ConfigFile(worktree.Anchor, module), "lym config " + module},
			{configengine.LocalFile(worktree.Anchor, module), "lym config " + module + " --layer local"},
		} {
			data, err := os.ReadFile(file.path)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err == nil {
				set, err = setsTrue(data, path)
			}
			if err != nil {
				flagged = append(flagged, fmt.Sprintf("%s could not be read for %s: %v; way forward: fix the file the error names", file.path, FullKeyName(path), err))
				continue
			}
			if set {
				flagged = append(flagged, fmt.Sprintf("%s sets %s: true, %s; way forward: to keep the earlier behaviour, run `%s --set %s=false` in that worktree",
					file.path, FullKeyName(path), meaning, file.command, path))
			}
		}
	}
	return existing, nil, flagged, nil
}

// setsTrue reports whether the YAML document sets the dotted path to the boolean true.
func setsTrue(document []byte, path string) (bool, error) {
	var node any
	if err := yaml.Unmarshal(document, &node); err != nil {
		return false, err
	}
	for _, segment := range strings.Split(path, ".") {
		mapping, isMapping := node.(map[string]any)
		if !isMapping {
			return false, nil
		}
		node = mapping[segment]
	}
	return node == true, nil
}

// CodeAutoAcceptBlockingReinterpretationID names the change to loom.code.auto_accept.
// The setting stopped accepting a round with an open BLOCKING finding at a spent budget.
const CodeAutoAcceptBlockingReinterpretationID = "loom-code-auto-accept-escalates-blocking"

// FlagCodeAutoAccept carries a hub loom.yaml across a change to what loom.code.auto_accept: true does.
// It no longer accepts a round with an open BLOCKING finding at a spent budget.
// Such a round now escalates to the run's parent, which accepts it or orders another round.
// A file that sets loom.code.auto_accept to true is flagged with that way forward, and left unchanged.
// So is a file that sets none, and an absent file (nil existing), since both take the template's default of true.
// A file that sets it to false is neither changed nor flagged.
// The worktrees argument is unused, as the check judges the file alone.
func FlagCodeAutoAccept(existing []byte, _ []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	var areas struct {
		Code map[string]yaml.Node `yaml:"code"`
	}
	if err := yaml.Unmarshal(existing, &areas); err != nil {
		return nil, nil, nil, fmt.Errorf("parse the loom config: %w", err)
	}
	if node, set := areas.Code[leafAutoAccept]; set {
		var enabled bool
		if err := node.Decode(&enabled); err != nil {
			return nil, nil, nil, fmt.Errorf("read %s of the loom config: %w", FullKeyName(codeAutoAcceptKey), err)
		}
		if !enabled {
			return existing, nil, nil, nil
		}
	}
	return existing, nil, []string{fmt.Sprintf(
		"has %s: true, set here or taken from the template default, "+
			"which no longer accepts a round with an open BLOCKING finding at a spent budget "+
			"unless the perch's recipe row sets blocking_escalates to false, as no shipped row does; "+
			"such a round now escalates to the run's parent with cause budget, which accepts it or orders another round, "+
			"and the value stays as it is",
		FullKeyName(codeAutoAcceptKey))}, nil
}
