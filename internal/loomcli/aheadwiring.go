// aheadwiring.go builds the deps of the plan-ahead rows for a worktree: Ahead-Check, Ahead-Await and Dependency-Await.
// The deps read the run's dependencies from the board and a dependency's snapshot through fabric.
// They count a row's Stucks in the run's status history.
// They also write the board's plan-ahead mark and commit the plan-ahead record.
// Dependency-Await's re-align entries are recorded here through the decision verb's in-process call.
// It also holds the goto guard that refuses Ahead-Check once the task's code branch holds a commit of its own,
// and the goto admission of a parked run.

package loomcli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomrecipe"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
)

// aheadCheckDeps returns the Ahead-Check row's deps for the worktree at l.
// Building it opens nothing: the board and fabric are read on each call.
func aheadCheckDeps(l *lymcwd.Location) loomshed.AheadCheckDeps {
	return loomshed.AheadCheckDeps{
		RecordPath:     loomengine.PlanAheadRecordPath(l),
		RecordLockPath: loomengine.PlanAheadRecordLockPath(l),
		SnapshotsDir:   loomengine.AheadSnapshotsDir(l),
		VerdictPath:    loomengine.AheadVerdictPath(l),
		Dependencies:   func() ([]loomshed.AheadDependency, error) { return aheadDependencies(l) },
		Snapshot:       func(slug string) (loomshed.AheadSnapshot, error) { return aheadSnapshot(l, slug) },
		SetAheadOf:     aheadOfSetter(l),
	}
}

// dependencyAwaitDeps returns the deps of the Ahead-Await and Dependency-Await rows of run runID in the worktree at l.
// The entry fills the merge, aligned-tip, re-capture, plan gate, re-align fixer and re-align cap seams.
// Building it opens nothing: the board, the status, the code checkout and the records checkout are read on each call.
func dependencyAwaitDeps(l *lymcwd.Location, runID string) loomshed.DependencyAwaitDeps {
	rel := loomengine.PlanAheadRecordRel()
	return loomshed.DependencyAwaitDeps{
		StuckCount: func(row string) (int, error) {
			status, _, err := state.ReadJSON[shedengine.Status](shedrun.StatusFile(l, runID), shedrun.StatusLock(l, runID))
			if err != nil {
				return 0, fmt.Errorf("read the run's status: %w", err)
			}
			stucks := 0
			for _, entry := range status.History {
				if entry.Producer == row && entry.Outcome == shedengine.Stuck {
					stucks += 1 + entry.Repeats
				}
			}
			return stucks, nil
		},
		RecordPath:     loomengine.PlanAheadRecordPath(l),
		RecordLockPath: loomengine.PlanAheadRecordLockPath(l),
		SnapshotsDir:   loomengine.AheadSnapshotsDir(l),
		AmendmentPath:  loomengine.LoomAmendmentRecord(l),
		LandingCommits: func(from, to string, slugs []string) (map[string][]string, error) {
			handle, err := fabricengine.Open(l)
			if err != nil {
				return nil, err
			}
			landings, err := handle.LandingCommitsBetween(from, to)
			if err != nil {
				return nil, err
			}
			wanted := make(map[string][]string, len(slugs))
			for _, slug := range slugs {
				wanted[slug] = landings[slug]
			}
			return wanted, nil
		},
		RecordRealign: func(entries []loomshed.RealignEntry) (string, error) { return recordAheadAlignEntries(l, entries) },
		Pending:       func() ([]string, error) { return pendingDependencies(l) },
		CommittedRecord: func() (loomshed.PlanAheadRecord, bool, error) {
			data, found, err := fabricengine.CommittedAnchoredFile(l, rel)
			if err != nil || !found {
				return loomshed.PlanAheadRecord{}, false, err
			}
			record, err := loomshed.ParsePlanAhead(data)
			return record, err == nil, err
		},
		CommitRecord: func(message string) error {
			_, _, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), l, []string{rel}, message, fabricengine.EnvSyncOptions())
			return err
		},
		SetAheadOf: aheadOfSetter(l),
	}
}

// recordAheadAlignEntries records entries in the decision record of the run at l under the ahead-align label.
// Each entry amends the plan, and the call goes through the add verb's checks, commit, board copy and notices.
// It is the Dependency-Await row's in-process call, the one call the label is admitted to,
// and it is made as no strand, as the operator's own shell is.
// Its commit also carries the plan-ahead record, so the row's realigned mark lands with the entries.
// It returns the verb's refusal text, or empty once the entries are committed.
func recordAheadAlignEntries(l *lymcwd.Location, entries []loomshed.RealignEntry) (string, error) {
	recipe, err := seedRecipe(l)
	if err != nil {
		return "", fmt.Errorf("read the run's seed: %w", err)
	}
	deps, err := newDecisionDeps(l, recipe, "")
	if err != nil {
		return "", err
	}
	deps.commit = func() error {
		pathspec := append(discussionCommitPathspec(l), loomengine.PlanAheadRecordRel())
		_, _, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), l, pathspec, fmt.Sprintf("loom: re-align entries for %s", seedSlug(l.WorktreeName)), fabricengine.EnvSyncOptions())
		return err
	}
	calls := make([]decisionEntry, len(entries))
	for i, entry := range entries {
		calls[i] = decisionEntry{Title: entry.Title, Decision: entry.Decision, Rationale: entry.Rationale}
	}
	var out bytes.Buffer
	if decisionVerb(&out, l.WorktreeName, deps, decisionInput{by: decisionByAheadAlign, amendsPlan: true, aheadAlign: calls}) == 0 {
		return "", nil
	}
	var refusal struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(out.Bytes(), &refusal); err != nil || refusal.Error == "" {
		return strings.TrimSpace(out.String()), nil
	}
	return refusal.Error, nil
}

// aheadOfPushAttempts is how many times the plan-ahead mark's write is made while a held board lock defers its push.
const aheadOfPushAttempts = 4

// aheadOfPushRetryWait is how long the plan-ahead mark's board write waits before it is made again after a deferred push.
const aheadOfPushRetryWait = 10 * time.Second

// aheadOfSetter returns the seam that writes the plan-ahead mark of the board entry of the run at l; nil clears it.
// A clear for a run with no board entry writes nothing and is no error.
// A write whose push a held board lock deferred is made again after a wait, a bounded number of times.
func aheadOfSetter(l *lymcwd.Location) func(slugs []string) error {
	return func(slugs []string) error {
		board, err := boardengine.OpenHub(l.HubPath)
		if err != nil {
			return fmt.Errorf("open the board: %w", err)
		}
		slug := seedSlug(l.WorktreeName)
		if len(slugs) == 0 {
			// The local mark is not read: the write compares against origin's board, which can hold one this copy lacks.
			_, found, err := board.GetTask(slug)
			if err != nil {
				return fmt.Errorf("read the board entry: %w", err)
			}
			if !found {
				return nil
			}
		}
		return writeThroughDeferredPush(func() error { return board.SetAheadOf(slug, slugs) }, time.Sleep)
	}
}

// writeThroughDeferredPush makes write, and makes it again after sleep while a held board lock defers its push.
// A push defers while another board write or pull holds the board write lock, and that hold passes by itself.
// It also defers while a file the replay touches holds an uncommitted change.
// A write made again commits nothing new and pushes the commit that stands.
// It makes at most aheadOfPushAttempts writes and returns the last one's error;
// that error wraps boardengine.ErrPushDeferred when every push stayed deferred.
// No cancel ends the waits, so a cancelled run can still wait aheadOfPushRetryWait before each further write.
func writeThroughDeferredPush(write func() error, sleep func(time.Duration)) error {
	for attempt := 1; ; attempt++ {
		err := write()
		if attempt == aheadOfPushAttempts || !errors.Is(err, boardengine.ErrPushDeferred) {
			return err
		}
		sleep(aheadOfPushRetryWait)
	}
}

// pendingDependencies returns the dependencies of the board entry of the run at l that the board counts as pending.
// It reads the entry's dependencies as they stand now, so one added after the run started is waited on too.
// A run with no board entry has none.
func pendingDependencies(l *lymcwd.Location) ([]string, error) {
	board, err := boardengine.OpenHub(l.HubPath)
	if err != nil {
		return nil, fmt.Errorf("open the board: %w", err)
	}
	entries, err := board.ListTasksFull()
	if err != nil {
		return nil, fmt.Errorf("list the board: %w", err)
	}
	for _, entry := range entries {
		if entry.Slug == seedSlug(l.WorktreeName) {
			return board.Dependencies(entries).Pending(entry), nil
		}
	}
	return nil, nil
}

// aheadCheckGotoGuard refuses a goto onto Ahead-Check while the task's code branch holds a commit of its own.
// holdsOwnCommit reports whether it does.
// The refusal stands because the row's merge and capture rest on a branch with none.
// Every other target is admitted without a read, and a read error is returned, which refuses the move.
// The guard only decides; it moves no run and writes no file.
func aheadCheckGotoGuard(holdsOwnCommit func() (bool, error)) shedengine.GotoGuard {
	return func(target string) (string, error) {
		if target != loomshed.NameAheadCheck {
			return "", nil
		}
		holds, err := holdsOwnCommit()
		if err != nil || !holds {
			return "", err
		}
		return fmt.Sprintf("the task's code branch holds a commit of its own, and %s decides on a branch with none; "+
			"way forward: \"lym loom goto --to %s\", or to a later row, then \"lym loom resume\" in the task worktree",
			loomshed.NameAheadCheck, loomshed.NamePlanWrite), nil
	}
}

// parkedGotoAdmission returns the goto admission of a running run, which admits a parked one.
// A run is parked when the plan-ahead record at its records checkout's committed HEAD holds a park mark.
// It is admitted only when its driver lock and batten's run lock in the prime are both free,
// and the admission holds both until the returned release runs,
// so no resume pass or driver starts while the goto moves the run.
// A receiver with no location returns nil, which admits no running run.
func (c *loomCLI) parkedGotoAdmission() func() (bool, func(), error) {
	if c.location == nil {
		return nil
	}
	return func() (bool, func(), error) {
		mark, err := pairteardown.CommittedParkMark(c.location)
		if err != nil || mark == "" {
			return false, nil, err
		}
		prime, err := primeOfHub(c.location)
		if err != nil {
			return false, nil, err
		}
		releaseDriver, err := tryHoldLockAt(shedrun.DriverLock(c.location, c.runID))
		if err != nil || releaseDriver == nil {
			return false, nil, err
		}
		releaseBatten, err := tryHoldLockAt(shedrun.RunLock(prime, seedSlug(c.location.WorktreeName)))
		if err != nil || releaseBatten == nil {
			releaseDriver()
			return false, nil, err
		}
		return true, func() {
			releaseBatten()
			releaseDriver()
		}, nil
	}
}

// codeBranchHoldsOwnCommit returns a reader for the code HEAD of the worktree at l.
// The reader reports whether that HEAD holds a commit its branch point lacks.
// Each call reads the branch point anew by the branch point rule.
func codeBranchHoldsOwnCommit(l *lymcwd.Location) func() (bool, error) {
	branchPoint := pairMergeBase(l)
	return func() (bool, error) {
		base, err := branchPoint()
		if err != nil {
			return false, err
		}
		handle, err := fabricengine.Open(l)
		if err != nil {
			return false, err
		}
		return handle.HeadHoldsCommitsNotIn(base)
	}
}

// aheadDependencies returns the dependencies of the board entry of the run at l, in the entry's order.
// A dependency the board no longer counts as pending has landed; any other is judged by countsAsPlanned.
// A run with no board entry has no dependencies.
func aheadDependencies(l *lymcwd.Location) ([]loomshed.AheadDependency, error) {
	board, err := boardengine.OpenHub(l.HubPath)
	if err != nil {
		return nil, fmt.Errorf("open the board: %w", err)
	}
	entries, err := board.ListTasksFull()
	if err != nil {
		return nil, fmt.Errorf("list the board: %w", err)
	}
	bySlug := make(map[string]boardengine.Task, len(entries))
	for _, entry := range entries {
		bySlug[entry.Slug] = entry
	}
	own, found := bySlug[seedSlug(l.WorktreeName)]
	if !found {
		return nil, nil
	}
	pending := board.Dependencies(entries).Pending(own)
	dependencies := make([]loomshed.AheadDependency, 0, len(own.DependsOn))
	for _, slug := range own.DependsOn {
		if !slices.Contains(pending, slug) {
			dependencies = append(dependencies, loomshed.AheadDependency{Slug: slug, Landed: true})
			continue
		}
		planned, err := countsAsPlanned(bySlug[slug], board.RecipeOf(bySlug[slug]))
		if err != nil {
			return nil, fmt.Errorf("judge the dependency %q: %w", slug, err)
		}
		dependencies = append(dependencies, loomshed.AheadDependency{Slug: slug, Planned: planned})
	}
	return dependencies, nil
}

// countsAsPlanned reports whether dependency's run stands past its plan's approval with no plan-ahead mark of its own.
// Its status must name a row that recipe, the one the entry runs, reaches from the plan's approval,
// and its entry must carry no ahead_of.
func countsAsPlanned(dependency boardengine.Task, recipe string) (bool, error) {
	if dependency.Kind != boardengine.KindTask || len(dependency.AheadOf) > 0 {
		return false, nil
	}
	producer, ok := boardengine.RunStatusProducer(dependency.Status)
	if !ok {
		return false, nil
	}
	return loomrecipe.PastPlanApproval(recipe, producer)
}

// aheadSnapshot reads the decision record and the top-level plan files of slug's records branch through fabric.
// It reads the local tip while slug's pair stands here and origin's otherwise;
// a tip it cannot read is an error wrapping loomshed.ErrAheadSnapshotUnreadable.
func aheadSnapshot(l *lymcwd.Location, slug string) (loomshed.AheadSnapshot, error) {
	cfg, err := fabricengine.LoadConfig(fabricengine.ConfigDirs(l))
	if err != nil {
		return loomshed.AheadSnapshot{}, fmt.Errorf("load the fabric config: %w", err)
	}
	recordRel := filepath.ToSlash(loomengine.DiscussionDecisionRecordRel())
	planRel := planparser.PlanDirRel()
	read, err := fabricengine.NewTopology(cfg).PairRecordsSnapshot(l, slug, []string{recordRel}, []string{planRel})
	if errors.Is(err, fabricengine.ErrRecordsTipUnreadable) {
		return loomshed.AheadSnapshot{}, fmt.Errorf("%w: %w", loomshed.ErrAheadSnapshotUnreadable, err)
	}
	if err != nil {
		return loomshed.AheadSnapshot{}, err
	}
	plan := map[string][]byte{}
	for rel, data := range read.Files {
		if name, inPlan := strings.CutPrefix(rel, planRel+"/"); inPlan && !strings.Contains(name, "/") {
			plan[name] = data
		}
	}
	return loomshed.AheadSnapshot{Tip: read.Tip, Record: read.Files[recordRel], Plan: plan}, nil
}
