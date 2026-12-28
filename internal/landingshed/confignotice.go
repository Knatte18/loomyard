// confignotice.go composes the landing's notice about the task's per-worktree config changes.
// It also chooses which changed config keys that notice names.

package landingshed

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
)

// namedConfigKeys returns the keys of one module's changed keys that may be meant for the parent, in their order.
// A beam key the worktree sets for itself is left out, such as its autonomy or its triage settings.
// A beam's landing also leaves out the beam's accounts and pull request setting,
// and every key neither the fork point nor the parent holds.
func namedConfigKeys(module string, keys []configengine.KeyChange, beamLanding bool) []configengine.KeyChange {
	ownKeys := []string{
		beamsetting.AutonomyKey, beamsetting.AutonomyCellsKey,
		beamsetting.TriageCadenceKey, beamsetting.TriageTypesKey, beamsetting.TriageQuietMinKey,
		beamsetting.TriageBatchMinKey, beamsetting.TriageBatchCountKey,
		beamsetting.TriageAgentKey, beamsetting.TriageAgentTimeoutMinKey,
		beamsetting.OrchWakeBatchedKey, beamsetting.ReportBatchMinKey,
		beamsetting.PiecerKey, beamsetting.PiecerTimeoutMinKey,
		beamsetting.AnswererKey, beamsetting.AnswererTimeoutMinKey,
	}
	if beamLanding {
		ownKeys = append(ownKeys, beamsetting.AccountKey, beamsetting.TaskAccountKey, beamsetting.PullRequestKey)
	}
	var named []configengine.KeyChange
	for _, key := range keys {
		ownKey := module == beamsetting.Module &&
			(slices.Contains(ownKeys, key.Key) || strings.HasPrefix(key.Key, beamsetting.AutonomyCellsKey+"."))
		if ownKey || beamLanding && key.Base == configengine.AbsentValue && key.Parent == configengine.AbsentValue {
			continue
		}
		named = append(named, key)
	}
	return named
}

// configChangeNotice composes the one-line notice about the task's per-worktree config changes, key by key.
// It returns "" when there is nothing to report or no seam is wired.
// The changes and their base are as of before the call's first merge of the parent, and the parent values are current.
// It names each key whose tip value differs from both the fork point and the parent, with all three values.
// A file the parent came to hold, a comments-only change and a key the parent already holds are not named.
// Nor is a key the worktree sets for itself.
// Finalize never carries those files, so the notice says to re-apply each change meant for the parent.
// A read or parse failure is logged and reported in the notice instead of stopping the landing.
func (fz *Finalize) configChangeNotice() string {
	if fz.deps.ConfigChanges == nil {
		return ""
	}
	fz.readConfigBeforeMerge()
	changes, err := fz.configBeforeMerge.changes, fz.configBeforeMerge.err
	var current fabriclayout.ConfigChanges
	if err == nil {
		current, err = fz.deps.ConfigChanges()
	}
	if err != nil {
		logger.Warn("landingshed: read config changes failed", "producer", finalizeName, "cause", err)
		line := fmt.Sprintf("loom: the config changes of task branch %q could not be read: %v; diff its config files against the parent branch %q by hand",
			fz.deps.TaskBranch, err, fz.deps.ParentBranch)
		return strings.Join(strings.Fields(line), " ")
	}

	beamLanding := fz.deps.PullRequest.BeamRecord != nil
	var keyed, unread []string
	for _, file := range changes.Files {
		now, differs := current.Contents[file]
		if !differs {
			continue
		}
		contents := changes.Contents[file]
		contents.Parent = now.Parent
		module := strings.TrimSuffix(path.Base(file), path.Ext(file))
		keys, err := configengine.ChangedKeys(contents.Base, contents.Tip, contents.Parent)
		if err != nil {
			logger.Warn("landingshed: compare config keys failed", "producer", finalizeName, "file", file, "cause", err)
			unread = append(unread, fmt.Sprintf("%s (module %s): %v", file, module, err))
			continue
		}
		var named []string
		for _, key := range namedConfigKeys(module, keys, beamLanding) {
			named = append(named, fmt.Sprintf("%s.%s: base %s, tip %s, parent %s", module, key.Key, key.Base, key.Tip, key.Parent))
		}
		if len(named) > 0 {
			keyed = append(keyed, fmt.Sprintf("%s (module %s): %s", file, module, strings.Join(named, "; ")))
		}
	}

	var parts []string
	if len(keyed) > 0 {
		parts = append(parts, fmt.Sprintf("task branch %q changed per-worktree config keys since it forked from %q: %s; landing does not carry them to the parent branch, so re-apply each change meant for the parent on the parent's copy of the same file",
			fz.deps.TaskBranch, fz.deps.ParentBranch, strings.Join(keyed, "; ")))
	}
	if len(unread) > 0 {
		parts = append(parts, fmt.Sprintf("the config files of task branch %q changed since it forked from %q could not be compared key by key: %s; diff them against the parent branch by hand",
			fz.deps.TaskBranch, fz.deps.ParentBranch, strings.Join(unread, "; ")))
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(strings.Fields("loom: "+strings.Join(parts, "; also, ")), " ")
}
