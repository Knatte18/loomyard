// reset.go decides, read-only, what `lym webster reset` may do.
// PlanReset resolves the commit a reset moves the task branch to and the paths the run itself wrote.
// It refuses with a way forward before fabric is called.
// Webster runs no mutating git: every probe here is a read, and the reset itself belongs to fabric.

package websterengine

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gatefixer"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/webstercore"
)

// ResetTarget names the commit a reset moves the task branch to.
// No raw SHA is accepted: the target is always one the run recorded.
type ResetTarget string

const (
	// ResetToStart is the run's start commit.
	ResetToStart ResetTarget = "start"
	// ResetToPreFix is the HEAD the verify gate started its fixes from.
	ResetToPreFix ResetTarget = "pre-fix"
	// ResetToReportHead is the head_sha of the report the named in-flight batch's fork wrote, taking --batch.
	ResetToReportHead ResetTarget = "report-head"
	// ResetToLastBatchHead is the last batch head the run recorded.
	ResetToLastBatchHead ResetTarget = "last-batch-head"
	// ResetToBatchStart is the start commit the named batch recorded, taking --batch.
	ResetToBatchStart ResetTarget = "batch-start"
)

// ResetTargets lists every ResetTarget in the order the verb names them.
var ResetTargets = []ResetTarget{ResetToStart, ResetToPreFix, ResetToReportHead, ResetToLastBatchHead, ResetToBatchStart}

// ResetDeps is what PlanReset reads.
type ResetDeps struct {
	// Geom is the told geometry.
	Geom Geometry
	// State is the loaded state.json, nil when the run has none.
	State *State
	// Engines audits the run's sessions, each through its recorded engine, for the writes the dirt check exempts.
	Engines AuditEngines
	// Reed answers whether a recovery strand is live; nil leaves the live-strand refusal of report-head unchecked.
	Reed shuttleengine.ReedOps
	// ParentBranch names the branch the run merges its parent from; nil or an error skips the parent-branch refusal.
	ParentBranch ParentBranchFunc
	// Branch returns the task worktree's branch as fabric reads it; it errors on a detached HEAD or a foreign branch.
	Branch func() (string, error)
	// Standalone is set when the run has no task pair; git's keep form guards the uncommitted changes instead.
	Standalone bool
}

// ResetPlan is what a reset may do.
type ResetPlan struct {
	// Target is the target the plan resolved.
	Target ResetTarget
	// SHA is the commit the reset moves the task branch to.
	SHA string
	// OwnPaths lists the run's successful tracked writes as worktree-relative slash paths; the dirt check exempts them.
	OwnPaths []string
	// ArchiveOnly marks a reset to start that archives the run record and moves no branch.
	// SHA and OwnPaths are empty then.
	ArchiveOnly bool
	// Reason says why the start cannot be moved to, set with ArchiveOnly.
	Reason string
}

// errStartUnresolvable marks a recorded start that does not resolve to one commit.
// A reset to start answers it by archiving the run record without moving the branch.
var errStartUnresolvable = errors.New("the recorded start cannot be resolved")

// archiveOnlyPlan returns the plan of a reset to start that archives the run record and moves nothing.
// reason says why the start cannot be moved to.
func archiveOnlyPlan(reason string) ResetPlan {
	return ResetPlan{Target: ResetToStart, ArchiveOnly: true, Reason: reason}
}

// noStartToMoveTo returns why the recorded starts name no commit to move to, or "" when they do:
// no batch recorded a start, or a recorded start is missing from the repository.
func noStartToMoveTo(geom Geometry, bases runplan.EvidenceBases) string {
	var missing []string
	for _, start := range bases.Starts {
		if !geom.git().SHAExists(geom.WorktreeRoot, start) {
			missing = append(missing, start)
		}
	}
	return webstercore.ChooseResetTarget(webstercore.ResetTargetFacts{To: string(ResetToStart), Starts: bases.Starts, Missing: missing}).ArchiveReason
}

// wayForwardSteps renders an ordered step list as `way forward: 1) <a>; 2) <b>`, or `way forward: <a>` for one step.
// It returns "" for no steps.
// Each step must be a distinct action that does not restate another.
func wayForwardSteps(steps ...string) string {
	return webstercore.WayForwardSteps(steps...)
}

// resetRefusal builds a refusal of the reset to target, ending in its way forward.
func resetRefusal(to ResetTarget, reason, wayForward string) error {
	return &webstercore.ResetRefusal{To: string(to), Reason: reason, WayForward: wayForward}
}

// runActiveNoFollow reports whether a live `lym webster run` holds scratchDir's run.lock.
// It opens the lock file without following a link, for a scratch directory a confined session can write.
func runActiveNoFollow(scratchDir string) (bool, error) {
	fl, acquired, err := lock.TryAcquireWriteLockNoFollow(scratchDir, runLockName)
	if err != nil {
		return false, fmt.Errorf("webster: probe run.lock in %s: %w", scratchDir, err)
	}
	if acquired {
		_ = fl.Release()
		return false, nil
	}
	return true, nil
}

// PlanReset resolves to against the run's record and refuses, read-only, when a reset would be unsafe.
// batch is the --batch number, zero when none.
// The report-head and batch-start targets require it; every other target refuses it.
// Refusals are checked in a fixed order, from the batch pairing first to the dirty-path check last.
// A held run lock refuses every target except report-head, which Master runs inside its run.
// A reset to start skips the recorded-target, missing-commit and ancestor refusals, since they guard a branch move:
// when no start can be moved to, it returns an archive-only plan with the reason.
// It plans only a run-recorded commit that is an ancestor of HEAD.
// It exempts only paths the run's own transcripts record a successful write to.
// It never reads a force flag.
func PlanReset(deps ResetDeps, to ResetTarget, batch int) (ResetPlan, error) {
	geom := deps.Geom
	if err := refuseBatchPairing(to, batch); err != nil {
		return ResetPlan{}, err
	}
	rerun := fmt.Sprintf("re-run `%s`", resetVerb(to, batch))

	probe := RunActive
	if geom.NoFollow {
		probe = runActiveNoFollow
	}
	active, err := probe(geom.ScratchDir)
	if err != nil {
		return ResetPlan{}, err
	}
	if active && to != ResetToReportHead {
		return ResetPlan{}, fmt.Errorf("%w: %q (run.lock held); this reset runs only once the run has stopped, so a Webster session inside the run ends it as stuck instead; %s", ErrRunBusy, geom.ScratchDir,
			wayForwardSteps("the run's parent waits until `lym webster status` shows no run in progress", rerun))
	}
	if deps.State == nil {
		return ResetPlan{}, resetRefusal(to, "the run has no state.json", wayForwardSteps("run `lym webster run` first"))
	}
	if err := refuseMidMerge(geom.git(), geom.WorktreeRoot); err != nil {
		return ResetPlan{}, err
	}
	if err := refuseForeignBranch(deps, to, rerun); err != nil {
		return ResetPlan{}, err
	}

	bases, err := runplan.RunEvidenceBases(geom.runPlan(), &deps.State.State)
	if err != nil {
		return ResetPlan{}, err
	}
	switch to {
	case ResetToStart:
		// A start that cannot be moved to archives without moving, so it has no recorded-target refusal.
	case ResetToPreFix, ResetToLastBatchHead:
		if step := webstercore.RefuseResetRecordedTarget(resetRecordFacts(deps.State, to, batch)); step.Refusal != nil {
			return ResetPlan{}, step.Refusal
		}
	case ResetToBatchStart:
		if err := refuseBatchStart(deps.State, batch); err != nil {
			return ResetPlan{}, err
		}
	case ResetToReportHead:
		if err := refuseReportHeadBatch(deps, batch); err != nil {
			return ResetPlan{}, err
		}
	default:
		names := make([]string, len(ResetTargets))
		for i, target := range ResetTargets {
			names[i] = string(target)
		}
		return ResetPlan{}, fmt.Errorf("webster: reset target %q is not one of %s", to, strings.Join(names, ", "))
	}

	if to == ResetToStart {
		if reason := noStartToMoveTo(geom, bases); reason != "" {
			return archiveOnlyPlan(reason), nil
		}
	} else {
		facts := resetTargetFacts(deps.State, bases, to, batch)
		missing := bases.Missing
		facts.Missing = missing
		if to == ResetToPreFix {
			facts.PreFixExists = geom.git().SHAExists(geom.WorktreeRoot, deps.State.PreFixHead)
			missing = []string{deps.State.PreFixHead}
		}
		facts.MissingClause = runplan.MissingCommitsClause(missing)
		if choice := webstercore.ChooseResetTarget(facts); choice.Refusal != nil {
			return ResetPlan{}, choice.Refusal
		}
	}

	sha, err := resolveResetSHA(geom, deps.State, bases, to, batch)
	if errors.Is(err, errStartUnresolvable) {
		return archiveOnlyPlan(err.Error()), nil
	}
	if err != nil {
		return ResetPlan{}, err
	}
	head, err := geom.git().HeadSHA(geom.WorktreeRoot)
	if err != nil {
		return ResetPlan{}, err
	}
	reachable, err := geom.git().IsAncestor(geom.WorktreeRoot, sha, head)
	if err != nil {
		return ResetPlan{}, err
	}
	reach := webstercore.ResetReach(string(to), sha, head, reachable)
	if reach.ArchiveReason != "" {
		return archiveOnlyPlan(reach.ArchiveReason), nil
	}
	if reach.Refusal != nil {
		return ResetPlan{}, reach.Refusal
	}

	own, err := ownTrackedPaths(deps)
	if err != nil {
		return ResetPlan{}, err
	}
	if deps.Standalone {
		return ResetPlan{Target: to, SHA: sha, OwnPaths: own}, nil
	}
	dirty, err := dirtyTrackedPaths(geom.git(), geom.WorktreeRoot)
	if err != nil {
		return ResetPlan{}, err
	}
	if refusal := webstercore.ForeignDirt(string(to), dirty, own, rerun); refusal != nil {
		return ResetPlan{}, refusal
	}
	return ResetPlan{Target: to, SHA: sha, OwnPaths: own}, nil
}

// refuseForeignBranch refuses unless the worktree is on its task branch.
// It refuses when the checked-out branch is unknown or cannot be read, and when it is the parent branch.
func refuseForeignBranch(deps ResetDeps, to ResetTarget, rerun string) error {
	facts := webstercore.ResetBranchFacts{To: string(to), Rerun: rerun, HasReader: deps.Branch != nil}
	if deps.Branch != nil {
		branch, err := deps.Branch()
		if err != nil {
			facts.ReadError = err.Error()
		} else if deps.ParentBranch != nil {
			if parent, perr := deps.ParentBranch(); perr == nil {
				facts.Parent = parent
			}
		}
		facts.Branch = branch
	}
	if refusal := webstercore.RefuseResetBranch(facts); refusal != nil {
		return refusal
	}
	return nil
}

// resetVerb returns the reset command for to, with --batch when batch is positive.
func resetVerb(to ResetTarget, batch int) string {
	return webstercore.ResetVerb(string(to), batch)
}

// refuseBatchPairing refuses a --batch value that does not fit the target.
// report-head and batch-start need a batch; every other known target takes none.
// An unknown target passes here and is refused by name later in the reset.
func refuseBatchPairing(to ResetTarget, batch int) error {
	if refusal := webstercore.RefuseResetBatchPairing(string(to), batch); refusal != nil {
		return refusal
	}
	return nil
}

// recordedTerminalHead reports whether bs is a terminal batch that recorded a head commit.
func recordedTerminalHead(bs *BatchState) bool {
	return bs != nil && bs.Terminal && bs.Digest != nil && bs.Digest.HeadSHA != ""
}

// recordedBatchesAfter returns the numbers of the batches after batch that satisfy keep.
// They follow the recorded partition's order.
// Without a partition that holds batch, they follow batch number order.
func recordedBatchesAfter(st *State, batch int, keep func(*BatchState) bool) []int {
	var after []int
	index := slices.IndexFunc(st.Partition, func(pb PartitionBatch) bool { return cardNumberInt(pb.Cards[0]) == batch })
	if index >= 0 {
		for _, pb := range st.Partition[index+1:] {
			after = append(after, cardNumberInt(pb.Cards[0]))
		}
	} else {
		for number := range st.Batches {
			if number > batch {
				after = append(after, number)
			}
		}
		sort.Ints(after)
	}
	return slices.DeleteFunc(after, func(number int) bool {
		bs := st.Batches[number]
		return bs == nil || !keep(bs)
	})
}

// refuseBatchStart refuses a batch-start reset when batch recorded no start commit.
// It also refuses when a later batch recorded one, since the reset would discard that batch's commits.
func refuseBatchStart(st *State, batch int) error {
	if step := webstercore.RefuseResetRecordedTarget(resetRecordFacts(st, ResetToBatchStart, batch)); step.Refusal != nil {
		return step.Refusal
	}
	return nil
}

// resetRecordFacts returns what st records about a reset to to that names batch.
func resetRecordFacts(st *State, to ResetTarget, batch int) webstercore.ResetRecordFacts {
	facts := webstercore.ResetRecordFacts{
		To:             string(to),
		Batch:          webstercore.ResetBatch{Number: batch},
		PreFixRecorded: st.PreFixHead != "",
		HeadRecorded:   slices.ContainsFunc(slices.Collect(maps.Values(st.Batches)), recordedTerminalHead),
		LaterStarted:   recordedBatchesAfter(st, batch, func(bs *BatchState) bool { return bs.StartSHA != "" }),
		LaterBegun:     recordedBatchesAfter(st, batch, func(*BatchState) bool { return true }),
	}
	if bs := st.Batches[batch]; bs != nil {
		facts.Batch = webstercore.ResetBatch{
			Number: batch, Begun: true, Terminal: bs.Terminal, Status: bs.Status,
			StartSHA: bs.StartSHA, Kind: bs.Kind, StrandGUID: bs.StrandGUID,
		}
	}
	return facts
}

// refuseReportHeadBatch refuses a report-head reset unless batch is begun and not terminal.
// It also refuses unless batch is the last begun batch of the partition and no recovery strand of it is live.
func refuseReportHeadBatch(deps ResetDeps, batch int) error {
	facts := resetRecordFacts(deps.State, ResetToReportHead, batch)
	facts.ReedWired = deps.Reed != nil
	step := webstercore.RefuseResetRecordedTarget(facts)
	if step.ReadStrandLiveness {
		live, err := gatefixer.StrandLive(deps.Reed, facts.Batch.StrandGUID)
		if err != nil {
			return err
		}
		facts.StrandLive = &live
		step = webstercore.RefuseResetRecordedTarget(facts)
	}
	if step.Refusal != nil {
		return step.Refusal
	}
	return nil
}

// reportHeadSHA returns the head_sha of batch's report on disk.
// It refuses when the report is unreadable or its head is missing from the repository.
// It also refuses when that head does not descend from the batch's start.
func reportHeadSHA(geom Geometry, st *State, batch int) (string, error) {
	bs := st.Batches[batch]
	facts := webstercore.ReportHeadFacts{Batch: batch, BatchStart: bs.StartSHA}
	reportPath := filepath.Join(geom.ReportsDir, ReportFileName(batch, bs.Slug))
	report, err := readResetReport(geom, reportPath)
	if err != nil {
		facts.ReadError = err.Error()
		return "", webstercore.RefuseReportHead(facts)
	}
	facts.ReportRead = true
	git := geom.git()
	facts.Head, err = resolveReportHead(git, geom.WorktreeRoot, reportPath, report.HeadSHA)
	if errors.Is(err, ErrHeadSHAUnresolved) {
		return "", fmt.Errorf("webster: reset --to %s refused: %w", ResetToReportHead, err)
	}
	if err != nil {
		return "", err
	}
	facts.HeadExists = git.SHAExists(geom.WorktreeRoot, facts.Head)
	if !facts.HeadExists {
		facts.MissingClause = runplan.MissingCommitsClause([]string{facts.Head})
	} else if facts.Descends = facts.Head == bs.StartSHA; !facts.Descends {
		if facts.Descends, err = git.IsAncestor(geom.WorktreeRoot, bs.StartSHA, facts.Head); err != nil {
			return "", err
		}
	}
	if refusal := webstercore.RefuseReportHead(facts); refusal != nil {
		return "", refusal
	}
	return facts.Head, nil
}

// readResetReport parses the batch report at path, following no link to it when geom says so.
func readResetReport(geom Geometry, path string) (*Report, error) {
	if !geom.NoFollow {
		return ParseReport(path)
	}
	data, err := fabricengine.ReadTentFile(filepath.Dir(path), filepath.Base(path))
	if err != nil {
		return nil, err
	}
	return runplan.ParseReportData(path, data)
}

// resolveResetSHA returns the commit to reset to.
// The start target is the oldest recorded start.
// When no recorded start is the oldest of all, it is the octopus merge-base of the recorded starts.
// The other targets read their commit from the state.
// report-head reads it from the batch's report under the geometry's reports directory.
func resolveResetSHA(geom Geometry, st *State, bases runplan.EvidenceBases, to ResetTarget, batch int) (string, error) {
	if to == ResetToReportHead {
		return reportHeadSHA(geom, st, batch)
	}
	choice := webstercore.ChooseResetTarget(resetTargetFacts(st, bases, to, batch))
	if choice.Refusal != nil {
		return "", choice.Refusal
	}
	if !choice.OctopusDue {
		return choice.SHA, nil
	}
	base, err := octopusMergeBase(geom.WorktreeRoot, bases.Starts)
	if err != nil {
		return "", fmt.Errorf("%w: the recorded start commits %s share no single oldest commit and no common ancestor (%v)", errStartUnresolvable, strings.Join(bases.Starts, ", "), err)
	}
	return base, nil
}

// resetTargetFacts returns what st and bases record of the commit a reset to to moves to.
// Every recorded commit counts as present.
func resetTargetFacts(st *State, bases runplan.EvidenceBases, to ResetTarget, batch int) webstercore.ResetTargetFacts {
	facts := webstercore.ResetTargetFacts{
		To:           string(to),
		Starts:       bases.Starts,
		PreFixHead:   st.PreFixHead,
		PreFixExists: true,
		OldestStart:  bases.Start,
		LatestHead:   bases.Last,
	}
	if bs := st.Batches[batch]; bs != nil {
		facts.BatchStart = bs.StartSHA
	}
	return facts
}

// ownTrackedPaths returns the sorted, deduplicated worktree-relative tracked paths the run wrote successfully.
// A failed write is not evidence: the exemption is by path, not content.
func ownTrackedPaths(deps ResetDeps) ([]string, error) {
	if deps.Engines == nil {
		return nil, nil
	}
	writes, err := loadRunWrites(deps.Engines, deps.State, deps.Geom.PaneCwd)
	if err != nil {
		return nil, err
	}
	var recorded []webstercore.OwnWrite
	for _, ev := range slices.Concat(writes.Master, writes.Forks, writes.Recoveries) {
		write := webstercore.OwnWrite{Succeeded: ev.Succeeded}
		if ev.Succeeded {
			rel, ok, err := runplan.TrackedRel(deps.Geom.git(), deps.Geom.PaneCwd, deps.Geom.WorktreeRoot, ev.Path)
			if err != nil {
				return nil, err
			}
			if ok {
				write.Path = rel
			}
		}
		recorded = append(recorded, write)
	}
	return webstercore.OwnTrackedPaths(recorded), nil
}
