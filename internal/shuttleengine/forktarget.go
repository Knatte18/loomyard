// forktarget.go records the git state of a run's target around its forks and compares it.
// The marks lie in the run directory's hook folder, so they outlive a session that is resumed.

package shuttleengine

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/gitmark"
	"github.com/Knatte18/loomyard/internal/lensreport"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shellguard"
	"github.com/Knatte18/loomyard/internal/state"
)

// ForkTargetHookVerb is the name of the hidden `lym shuttle` verb for a before-tool hook on a subagent spawn.
// It marks the run's target when the spawn is a fork's.
const ForkTargetHookVerb = "hook-fork-target"

// ForkSpawnReader is an optional capability of an engine:
// telling the spawn of a fork from every other call in its before-tool hook's input.
type ForkSpawnReader interface {
	// IsForkSpawn reports whether the hook input payload describes a call by which the session forks itself.
	IsForkSpawn(payload []byte) (bool, error)
}

// ForkTarget is what became of a run's target while its forks ran.
type ForkTarget struct {
	// Root is the absolute path of the target's root, empty when the marks of the target could not be read.
	Root string
	// Changes holds the differences between the start and the end of the forks.
	Changes []gitmark.Change
	// EndUnmarked reports that the end of the last forks was not marked while the session ran.
	EndUnmarked bool
	// ChangesByRunEnd holds the differences between the start of those last forks and the end of the run.
	// What the session itself did after its forks is among them.
	ChangesByRunEnd []gitmark.Change
	// PassedFiles holds the untracked files that came and went, slash-separated and relative to the target's root.
	// Neither the start of the first forks nor the end of the run holds them, and no change above names them.
	// It is empty when HEAD, the index or a tracked file differs between those two moments.
	PassedFiles []string
	// Uncompared says, one entry per point, what could not be compared and why.
	Uncompared []string
}

// forkTargetFileName names the run-directory file that holds the marks of the run's target.
const forkTargetFileName = "fork-target.json"

// forkTargetOriginDeadline bounds the read of origin in one mark.
const forkTargetOriginDeadline = 15 * time.Second

// ScratchDirName is the directory of a worktree that holds throwaway files.
const ScratchDirName = shellguard.ScratchDirName

// forkTargetMark is one mark of the target, or why it could not be taken.
type forkTargetMark struct {
	Mark   gitmark.Mark `json:"mark"`
	Failed string       `json:"failed,omitempty"`
}

// forkWave is the forks spawned between two waits on forks.
type forkWave struct {
	Before forkTargetMark `json:"before"`
	// After is nil until a wait on the forks has ended.
	After *forkTargetMark `json:"after,omitempty"`
}

// forkTargetRecord is the content of the run-directory file that holds the marks of the run's target.
// The file lies where the session's hooks write, so the agent of the run can write the marks itself.
type forkTargetRecord struct {
	// Dir is the absolute root of the marked worktree.
	Dir   string     `json:"dir"`
	Waves []forkWave `json:"waves"`
}

// open reports whether the last wave's end is not marked yet.
func (r forkTargetRecord) open() bool {
	return len(r.Waves) > 0 && r.Waves[len(r.Waves)-1].After == nil
}

// takeForkTargetMark marks the worktree at dir.
func takeForkTargetMark(dir string) forkTargetMark {
	mark, err := gitmark.Take(dir, forkTargetOriginDeadline)
	if err != nil {
		return forkTargetMark{Failed: err.Error()}
	}
	return forkTargetMark{Mark: mark}
}

// MarkForkStart marks the git worktree at dir as the target of the forks the run of runDir is about to spawn.
// A call while earlier forks of the run still await their end mark keeps the mark taken for them.
func MarkForkStart(runDir, dir string) error {
	path := filepath.Join(HookDir(runDir), forkTargetFileName)
	return state.UpdateJSON(path, path+".lock", func(record forkTargetRecord, _ bool) (forkTargetRecord, error) {
		if !record.open() {
			record.Dir = dir
			record.Waves = append(record.Waves, forkWave{Before: takeForkTargetMark(dir)})
		}
		return record, nil
	})
}

// markForkEnd marks the target of the run of runDir once its forks have finished.
// It does nothing for a run whose target was never marked or whose last end is marked already.
func markForkEnd(runDir string) error {
	path := filepath.Join(HookDir(runDir), forkTargetFileName)
	record, found, err := state.ReadJSON[forkTargetRecord](path, path+".lock")
	if err != nil || !found || !record.open() {
		return err
	}
	return state.UpdateJSON(path, path+".lock", func(record forkTargetRecord, _ bool) (forkTargetRecord, error) {
		if record.open() {
			after := takeForkTargetMark(record.Dir)
			record.Waves[len(record.Waves)-1].After = &after
		}
		return record, nil
	})
}

// auditForks audits the run's forks through auditor.
// It adds what each wrote into the run's target and what became of that target while they ran.
func (run *Run) auditForks(auditor ForkAuditor) (ForkAudit, error) {
	audit, err := auditor.AuditForks(run.sessions().turned, run.runner.paneCwd)
	if err != nil {
		return ForkAudit{}, err
	}
	if dir := run.record().ForkTargetDir; dir != "" {
		ignored := ignoredInForkTarget(dir, run.record().OutputFiles)
		for i := range audit.Forks {
			audit.Forks[i].TargetWritePaths = pathsInTarget(dir, audit.Forks[i].WritePaths, ignored)
		}
	}
	audit.Target = compareForkTarget(run.runDir, run.record().OutputFiles)
	if audit.Target == nil && len(audit.Forks) > 0 && run.record().ForkTargetDir != "" {
		audit.Target = &ForkTarget{Uncompared: []string{"the marks of the target: none was taken"}}
	}
	return audit, nil
}

// ignoredInForkTarget returns a predicate over the slash-separated paths under dir.
// It reports whether a path is no part of the target at dir.
// The outputFiles, the lens reports beside them and anything under a scratch directory are none.
func ignoredInForkTarget(dir string, outputFiles []string) func(rel string) bool {
	return func(rel string) bool {
		path := filepath.Join(dir, filepath.FromSlash(rel))
		isLensReport := slices.ContainsFunc(outputFiles, func(output string) bool {
			stem, _, _ := strings.Cut(lensreport.PathPattern(output), "<lens>")
			return strings.HasPrefix(path, stem) && strings.HasSuffix(path, ".md")
		})
		return slices.Contains(strings.Split(rel, "/"), ScratchDirName) || slices.Contains(outputFiles, path) || isLensReport
	}
}

// compareForkTarget compares the marks in runDir, nil when the run's target was never marked.
// The run's own outputFiles, the lens reports beside them and scratch directories are left out.
func compareForkTarget(runDir string, outputFiles []string) *ForkTarget {
	path := filepath.Join(HookDir(runDir), forkTargetFileName)
	record, found, err := state.ReadJSON[forkTargetRecord](path, path+".lock")
	if err != nil {
		logger.Warn("shuttle: the marks of the forks' target are unreadable", "path", path, "error", err)
		return &ForkTarget{Uncompared: []string{"the marks of the target: " + err.Error()}}
	}
	if !found || len(record.Waves) == 0 {
		return nil
	}
	ignored := ignoredInForkTarget(record.Dir, outputFiles)
	target := &ForkTarget{Root: record.Dir}
	atRunEnd := sync.OnceValue(func() forkTargetMark { return takeForkTargetMark(record.Dir) })
	for _, wave := range record.Waves {
		into, after := &target.Changes, wave.After
		if after == nil {
			end := atRunEnd()
			target.EndUnmarked, into, after = true, &target.ChangesByRunEnd, &end
		}
		changes, uncompared := wave.Before.compare(record.Dir, *after, ignored)
		*into = append(*into, changes...)
		target.Uncompared = append(target.Uncompared, uncompared...)
	}
	changesFiles := func(change gitmark.Change) bool { return len(change.Paths) > 0 }
	if slices.ContainsFunc(target.Changes, changesFiles) || slices.ContainsFunc(target.ChangesByRunEnd, changesFiles) {
		target.takeOutPassedFiles(record.Dir, record.Waves[0].Before, atRunEnd(), ignored)
	}
	return target
}

// takeOutPassedFiles moves the untracked files that came and went from the target's changes to its PassedFiles.
// start and end are the marks of the worktree at dir before its first forks and at the end of the run.
// A mark that could not be taken leaves every change where it is.
func (t *ForkTarget) takeOutPassedFiles(dir string, start, end forkTargetMark, ignored func(string) bool) {
	// The comparison of the first forks has already reported a start mark that could not be taken.
	if start.Failed != "" {
		return
	}
	const point = "the files left at the end of the run: "
	if failed := cmp.Or(end.Failed, end.Mark.IndexError, end.Mark.TreeError); failed != "" {
		t.Uncompared = append(t.Uncompared, point+failed)
		return
	}
	for _, changes := range []*[]gitmark.Change{&t.Changes, &t.ChangesByRunEnd} {
		lasting, passed, err := gitmark.SplitPassing(dir, *changes, start.Mark, end.Mark, ignored)
		if err != nil {
			t.Uncompared = append(t.Uncompared, point+err.Error())
			return
		}
		*changes = lasting
		t.PassedFiles = append(t.PassedFiles, passed...)
	}
	slices.Sort(t.PassedFiles)
	t.PassedFiles = slices.Compact(t.PassedFiles)
}

// pathsInTarget returns those of the absolute paths that lie in dir and are not ignored.
// Each is relative to dir, with forward slashes.
func pathsInTarget(dir string, paths []string, ignored func(rel string) bool) []string {
	var inside []string
	for _, path := range paths {
		rel, err := filepath.Rel(dir, path)
		if err != nil || !filepath.IsLocal(rel) {
			continue
		}
		if rel = filepath.ToSlash(rel); !ignored(rel) {
			inside = append(inside, rel)
		}
	}
	return inside
}

// compare names what changed at dir between the mark and after, and what could not be compared.
func (m forkTargetMark) compare(dir string, after forkTargetMark, ignored func(string) bool) (changes []gitmark.Change, uncompared []string) {
	for _, failed := range []string{m.Failed, after.Failed} {
		if failed != "" {
			return nil, []string{"the target's git state: " + failed}
		}
	}
	for _, failed := range []string{m.Mark.OriginError, after.Mark.OriginError} {
		if failed != "" {
			uncompared = []string{fmt.Sprintf("the head of branch %s on origin: %s", m.Mark.Branch, failed)}
			break
		}
	}
	for _, point := range []struct{ name, before, after string }{
		{"the target's index", m.Mark.IndexError, after.Mark.IndexError},
		{"the target's working tree", m.Mark.TreeError, after.Mark.TreeError},
	} {
		if failed := cmp.Or(point.before, point.after); failed != "" {
			uncompared = append(uncompared, point.name+": "+failed)
		}
	}
	changes, err := gitmark.Compare(dir, m.Mark, after.Mark, ignored)
	if err != nil {
		return nil, append(uncompared, "the target's git state: "+err.Error())
	}
	return changes, uncompared
}
