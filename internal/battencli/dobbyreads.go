// dobbyreads.go reads over the hub what the dobby of a worktree drives and may start:
// the batten runs that worktree drives, their landings, and the board's tasks.
// A worktree drives the runs whose parent it is, and those whose parent is a root-driven beam it drives.

package battencli

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/summaryparser"
)

// dobbyRun is one batten run the dobby's own worktree drives, with its status as last written.
type dobbyRun struct {
	slug   string
	status shedengine.Status
	// unreadable is why the status does not read, naming its file, and status is then empty.
	unreadable error
}

// dobbyParentRuns lists the batten runs of the prime that geom's worktree drives, whatever each run's state.
// A run whose status does not read is left out.
// The root-driven beams are read from the local board at geom.BoardDir.
func dobbyParentRuns(prime *lymcwd.Location, geom dobbyengine.Geometry, parents *DobbyParents) ([]dobbyRun, error) {
	slugs, err := shedrun.List(prime)
	if err != nil {
		return nil, err
	}
	tasks, err := boardengine.ReadTasks(geom.BoardDir)
	if err != nil {
		return nil, fmt.Errorf("read the board: %w", err)
	}
	runs, err := battenRunsWhere(prime, parents, &unreadableRunParent, boardengine.RootDrivenBeams(tasks), slugs, func(driver string) bool { return driver == geom.Slug })
	return slices.DeleteFunc(runs, func(run dobbyRun) bool { return run.unreadable != nil }), err
}

// battenRunsWhere lists the batten runs of the prime among slugs whose driving worktree's slug keep accepts,
// whatever each run's state.
// A run is driven by its parent worktree, or by the one driving its parent when rootDriven marks the parent,
// and the prime's slug is "".
// A slug with no batten run in the prime is left out.
// A run whose seed or parent cannot be read is left out with a Warn, so one broken run never stops the rest.
// A run whose status cannot be read is listed with the error and an empty status, with a Warn.
// An invalid anchor marker in a run's pair makes its parent unreadable.
// An unreadable parent warns once per episode of episodes.
// Calls that pass different rootDriven maps must not share it, since they can climb to different parents.
func battenRunsWhere(prime *lymcwd.Location, parents *DobbyParents, episodes *logger.EpisodeSet, rootDriven map[string]bool, slugs []string, keep func(driver string) bool) ([]dobbyRun, error) {
	var runs []dobbyRun
	for _, slug := range slugs {
		seed, found, err := shedrun.ReadSeed(prime, slug)
		if err != nil {
			logger.Warn("battencli: a run's seed is unreadable and the run is left out", "slug", slug, "error", err)
			continue
		}
		if !found || seed.Recipe != shedrun.RecipeBatten {
			continue
		}
		driver, err := parents.DriverOf(slug, rootDriven)
		if err != nil {
			episodes.Fail(slug, "battencli: a run's parent is unreadable and the run is left out", "slug", slug, "error", err)
			continue
		}
		episodes.Recover(slug, "battencli: a run's parent reads again", "slug", slug)
		if !keep(driver) {
			continue
		}
		status, found, err := readDobbyRunStatus(shedrun.StatusFile(prime, slug))
		if err != nil {
			logger.Warn("battencli: a run's status is unreadable", "slug", slug, "error", err)
			runs = append(runs, dobbyRun{slug: slug, unreadable: fmt.Errorf("read the run's status: %w", err)})
			continue
		}
		if found {
			runs = append(runs, dobbyRun{slug: slug, status: status})
		}
	}
	return runs, nil
}

// readDobbyRunStatus reads the status file at path, reporting false when it does not exist.
func readDobbyRunStatus(path string) (shedengine.Status, bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return shedengine.Status{}, false, nil
	}
	if err != nil {
		return shedengine.Status{}, false, err
	}
	status, err := shedengine.ParseStatusTolerant(data)
	if err != nil {
		return shedengine.Status{}, false, fmt.Errorf("decode %s: %w", path, err)
	}
	return status, true, nil
}

// unreadableReachedParent keeps one failure episode per paused run whose reached-parent judgment does not read.
// It is keyed by slug, so a persistent failure logs one Warn, not one line per dobby tick.
var unreadableReachedParent logger.EpisodeSet

// unreadableRunParent keeps one failure episode per run left out because the run's parent does not read.
// It serves the listings that pass the board's root-driven beams.
// It is keyed by slug, so a persistent failure logs one Warn, not one line per dobby tick.
var unreadableRunParent logger.EpisodeSet

// unreadableLandingParent keeps one failure episode per run left out of the machine-wide landing listing.
// Such a run's parent does not read.
// It is keyed by slug, so a persistent failure logs one Warn, not one line per dobby tick.
var unreadableLandingParent logger.EpisodeSet

// unreadableRunRecords keeps one failure episode per run a listing sets aside because it cannot judge the run:
// its pair, records, act inputs or child status do not read, or the child status keeps being written.
// It serves a run listed as unread too.
// It is keyed by slug, so a persistent failure logs one Warn, not one line per dobby tick.
var unreadableRunRecords logger.EpisodeSet

// unsettledCodeTip keeps one failure episode per run whose code tip does not settle.
// It is keyed by slug, so a persistent failure logs one Warn, not one line per dobby tick.
var unsettledCodeTip logger.EpisodeSet

// unreadableRunWait keeps one failure episode per run whose network wait does not read.
// It is keyed by slug, so a persistent failure logs one Warn, not one line per dobby tick.
var unreadableRunWait logger.EpisodeSet

// unjudgedHandOverMark keeps one failure episode per run with a hand-over mark that does not settle:
// it cannot be compared with its takeover entry, or it is stale and cannot be removed.
// It is keyed by slug, so a persistent failure logs one Warn, not one line per dobby tick.
var unjudgedHandOverMark logger.EpisodeSet

// readRunWait records on view the network wait of its run.
// That is the child driver's wait in a pair that stands here, or else batten's own wait in the prime.
// A child whose status failed on the network under a held driver lock waits too.
func readRunWait(view *dobbyengine.RunView, prime, pair *lymcwd.Location) error {
	if view.PairPresent {
		if err := readDriverWait(view, pair, shedrun.SelfRunID); err != nil || view.Waiting || view.WaitDied {
			return err
		}
		status, found, err := readDobbyRunStatus(shedrun.StatusFile(pair, shedrun.SelfRunID))
		if err != nil {
			return err
		}
		class := shedengine.TransientClass(status.Transient)
		if found && status.State == shedengine.StateFailed && (class == shedengine.TransientGitTransport || class == shedengine.TransientGitHubAPI) {
			held, err := lock.Held(shedrun.DriverLock(pair, shedrun.SelfRunID))
			if err != nil {
				return err
			}
			if held {
				view.Waiting, view.WaitProducer, view.WaitClass = true, status.CurrentProducer, status.Transient
				return nil
			}
		}
	}
	return readDriverWait(view, prime, view.Slug)
}

// RunWaits reports whether the run of slug of the hub of prime waits out a network failure.
// A wait that does not read reads as none, with one Warn per episode.
func RunWaits(prime *lymcwd.Location, slug string) bool {
	view := dobbyengine.RunView{Slug: slug}
	pair, err := lymcwd.NamedWorktree(prime.HubPath, slug)
	if err == nil {
		view.PairPresent, err = markerExists(pair.WorktreePath())
	}
	if err == nil {
		err = readRunWait(&view, prime, pair)
	}
	if err != nil {
		unreadableRunWait.Fail(slug, "battencli: a run's network wait is unreadable and the run reads as not waiting", "slug", slug, "error", err)
		return false
	}
	unreadableRunWait.Recover(slug, "battencli: a run's network wait reads again", "slug", slug)
	return view.Waiting
}

// readDriverWait records on view the wait record of the run runID under l, when one stands.
func readDriverWait(view *dobbyengine.RunView, l *lymcwd.Location, runID string) error {
	wait, standing, driverGone, err := sheddriver.ReadDriveWait(shedrun.DriveWaitRecord(l, runID), shedrun.DriverLock(l, runID))
	if err != nil || !standing {
		return err
	}
	view.Waiting, view.WaitDied = !driverGone, driverGone
	view.WaitProducer, view.WaitClass, view.WaitSince = wait.Producer, wait.Class, wait.Since
	return nil
}

// DobbyRuns builds the RunView of every batten run geom's worktree drives.
// Each is read as a run named to DobbyRunsOf is.
func DobbyRuns(prime *lymcwd.Location, geom dobbyengine.Geometry, parents *DobbyParents, pauseRecord string, startPusher func(runpusher.Target) (bool, error)) ([]dobbyengine.RunView, error) {
	slugs, err := shedrun.List(prime)
	if err != nil {
		return nil, err
	}
	return DobbyRunsOf(prime, geom, parents, pauseRecord, startPusher, slugs)
}

// readDobbyRuns builds the RunView of every batten run geom's worktree drives, as DobbyRuns reads it.
// It starts no pusher and settles no code tip, so it acts on no run.
func readDobbyRuns(prime *lymcwd.Location, geom dobbyengine.Geometry, parents *DobbyParents, pauseRecord string) ([]dobbyengine.RunView, error) {
	slugs, err := shedrun.List(prime)
	if err != nil {
		return nil, err
	}
	return dobbyRunViews(prime, geom, parents, pauseRecord, nil, slugs)
}

// runActs is what a run listing does to each run this machine owns with its pair here:
// it hands the pair to startPusher, then settles the run's code tip through codeTip.
type runActs struct {
	startPusher func(runpusher.Target) (bool, error)
	codeTip     codeTipDeps
}

// DobbyRunsOf builds the RunView of each batten run among slugs that geom's worktree drives.
// A slug that names no such run is left out.
// The pause coverage is read from the record at pauseRecord.
// Each run also carries its FSM state and the verdict on what to do with it, judged with nothing set aside.
// Every run is judged against the same state of the board, its owners and this machine's name.
// A run whose pair, records, act inputs or child status do not read cannot be judged.
// A run whose pair holds an invalid anchor marker is one of them.
// So is a run whose child status keeps being written while the run is judged.
// Such a run stays in the call, with one Warn per episode.
// Its view carries the reason in SetAside beside its status and board readings.
// startPusher is first given the pair of each run this machine owns with its pair here, except a review pair,
// and decides whether the pair needs a pusher.
// A failed start is only logged, and the run stays in the call.
// The code tip of each run this machine owns with its pair here is then settled:
// a tip missing from origin is pushed or, past its grace, given up, and a code branch origin moved past is brought level.
// A run whose code tip does not settle stays in the call with the reason in SetAside, with one Warn per episode.
// The tip of a run whose landing has its worktree on a detached HEAD is left alone, and the run is listed as any other.
// A run whose verdict waited on its code tip is judged again once the tip settled, and its view carries that judgment.
// Each run carries where it stands against its Land row,
// and a landed run carries the landing commit its landing recorded, empty when none is readable.
// It carries whether its child ran the motif recipe.
// Its entry is read from the local board at geom.BoardDir.
// By it, the run carries whether it only waits on other entries and whether it reviews a branch.
// It also carries whether the entry ended, done or gone from the board,
// whether a dependency in its current depends_on is pending, and whether the entry carries a plan-ahead mark.
// A parked run also carries whether its child's driver lock is held.
// A running run carries whether its child drives.
// Such a child's status reads running and its driver lock or its run lock is held.
// No parent lock record names its run, and its batten-watched marker is as a pass would leave it.
// A halted run carries whether its child's halt is quiet.
// Such a child is blocked or failed, and the record batten's Run-Shed row keeps shows nothing for a pass to do yet.
// The same lock record and marker readings hold for it.
// A read of any of these that fails leaves the child not driving and its halt not quiet, with one Warn per episode.
// It carries whether its pair is present, which means its task worktree's path exists.
// It also carries whether a cancel kept its pair and when that cancel finished.
// It carries whether the registry reads its owner as another machine and whether a Bolt hold holds it.
// It carries whether this machine's hand-over mark names it and still holds.
// A mark from before this machine took the run back is removed.
// A mark that cannot be compared or removed holds, with one Warn per episode.
// A run stays in the call, with a Warn, when one of these does not read:
// its status, locks, status time, cancel, child recipe, worktree path or hand-over mark.
// Its view then carries in Unread the error, which names the file, beside what was read before it.
// It also carries what its driver locks read as, and which of them does not read, whichever read failed.
// Nothing is done to its pair.
// It carries whether a driver of the run waits out a network failure, or died while it did;
// a wait that does not read leaves the run not waiting, with one Warn per episode.
// A paused run also carries whether its work already reached its parent, by the child's status in the task worktree.
// A failed read of that status leaves the run unreached, with one Warn, so the run stays paused.
func DobbyRunsOf(prime *lymcwd.Location, geom dobbyengine.Geometry, parents *DobbyParents, pauseRecord string, startPusher func(runpusher.Target) (bool, error), slugs []string) ([]dobbyengine.RunView, error) {
	return dobbyRunViews(prime, geom, parents, pauseRecord, &runActs{startPusher: startPusher, codeTip: hubCodeTipDeps(prime)}, slugs)
}

// dobbyRunViews builds the RunView of each batten run among slugs that geom's worktree drives, as DobbyRunsOf does.
// A nil acts starts no pusher, settles no code tip and removes no hand-over mark, and leaves in every run it judges.
func dobbyRunViews(prime *lymcwd.Location, geom dobbyengine.Geometry, parents *DobbyParents, pauseRecord string, acts *runActs, slugs []string) ([]dobbyengine.RunView, error) {
	board, err := boardengine.Read(geom.BoardDir)
	if err != nil {
		return nil, fmt.Errorf("read the board: %w", err)
	}
	entries := board.Tasks
	runs, err := battenRunsWhere(prime, parents, &unreadableRunParent, boardengine.RootDrivenBeams(entries), slugs, func(driver string) bool { return driver == geom.Slug })
	if err != nil {
		return nil, err
	}
	record, err := pauserecord.Read(pauseRecord)
	if err != nil {
		return nil, err
	}
	entryOf := make(map[string]boardengine.Task, len(entries))
	for _, entry := range entries {
		entryOf[entry.Slug] = entry
	}
	dependencies := board.Waits()
	now := time.Now()
	receiver := noticeReceiver(prime, geom.WorktreeName)
	listing := pairteardown.NewRunListing(prime, parents.Of, entryOf)
	parentLocks := &parentlock.Store{Dir: parentlock.Dir(fabriclayout.BoltDir(prime.HubPath))}
	views := make([]dobbyengine.RunView, 0, len(runs))
	for _, run := range runs {
		slug := run.slug
		entry, onBoard := entryOf[slug]
		view := statusRunView(slug, run.status, record.CoverageOf(slug, now), receiver)
		view.WaitsOnOthers, view.EntryEnded, view.Review = waitsOnOthers(entries, entry), entryEnded(entry, onBoard), entry.OriginBranch != ""
		if run.unreadable != nil {
			view.Unread = run.unreadable.Error()
			views = append(views, view)
			continue
		}
		outcome := battenrecipe.LandOutcomeOf(run.status)
		view.PastLand, view.Landed = outcome != battenrecipe.LandOutcomeAhead, outcome == battenrecipe.LandOutcomeLanded
		var judged judgedRun
		pair, err := lymcwd.NamedWorktree(prime.HubPath, slug)
		if err == nil {
			judged, err = judgeRun(listing, slug, shedrun.StatusFile(pair, shedrun.SelfRunID))
		}
		if err != nil {
			unreadableRunRecords.Fail(slug, "battencli: a run cannot be judged and is set aside for this tick", "slug", slug, "error", err)
			view.SetAside = fmt.Sprintf("the run cannot be judged: %v", err)
			views = append(views, view)
			continue
		}
		records, inputs, reading, verdict := judged.records, judged.inputs, judged.reading, judged.verdict
		view.Run, view.Verdict, view.ChildStatusModified = reading.State, verdict, judged.childModified
		if onBoard {
			view.DependencyPending = len(dependencies.Pending(entry)) > 0
			view.AheadMarked = len(entry.AheadOf) > 0
			view.Dossier = boardengine.IsDossier(entry.Kind, entry.Labels)
		}
		view.PairKept, view.KeptSince = reading.PairKept, keptSince(reading, records.Batten)
		view.OwnedElsewhere, view.BoltHeld = inputs.OwnedElsewhere, inputs.Held
		if err := readRunMarks(&view, prime, pair, acts == nil); err != nil {
			unreadableRunRecords.Fail(slug, "battencli: a run does not read and is listed as unread", "slug", slug, "error", err)
			view.Unread = err.Error()
			views = append(views, view)
			continue
		}
		unreadableRunRecords.Recover(slug, "battencli: a run reads again", "slug", slug)
		readChildActivity(&view, prime, pair, judged, parentLocks, now)
		readLanding(&view, prime)
		view.ReachedParent = readReachedParent(prime, run)
		if err := readRunWait(&view, prime, pair); err != nil {
			unreadableRunWait.Fail(slug, "battencli: a run's network wait is unreadable and the run reads as not waiting", "slug", slug, "error", err)
		} else {
			unreadableRunWait.Recover(slug, "battencli: a run's network wait reads again", "slug", slug)
		}
		if acts != nil && !inputs.OwnedElsewhere && view.PairPresent {
			if review, err := pairteardown.IsReview(prime, slug); err != nil {
				logger.Warn("battencli: whether a run's pair reviews a branch is unreadable, so its pusher is not started", "slug", slug, "error", err)
			} else if !review {
				restartPusher(pair, slug, acts.startPusher)
			}
			if err := settleCodeTip(acts.codeTip, slug, verdict, now); err != nil {
				unsettledCodeTip.Fail(slug, "battencli: a run's code tip does not settle and the run is set aside for this tick", "slug", slug, "error", err)
				view.SetAside = fmt.Sprintf("the code tip does not settle: %v", err)
				views = append(views, view)
				continue
			}
			unsettledCodeTip.Recover(slug, "battencli: a run's code tip settles again", "slug", slug)
			if verdict.Reason == runfsm.ReasonCodeTip {
				// The settle may have fetched the tip onto origin, so the verdict is judged again from what it left.
				// A judgment that fails keeps the first one.
				if again, err := judgeRun(listing, slug, shedrun.StatusFile(pair, shedrun.SelfRunID)); err == nil {
					view.Run, view.Verdict, view.ChildStatusModified = again.reading.State, again.verdict, again.childModified
				}
			}
		}
		views = append(views, view)
	}
	return views, nil
}

// readRunMarks records on view the locks, the status time and the marks of its run, whose pair is pair.
// The dobby must know each of them before it acts on the run.
// The first that does not read is returned as an error naming its file.
// The driver locks are recorded whichever read fails.
// readOnly leaves a stale hand-over mark in place.
func readRunMarks(view *dobbyengine.RunView, prime, pair *lymcwd.Location, readOnly bool) error {
	slug := view.Slug
	err := readInOrder([]markRead{
		// The loop lock is read before the status time, so a free lock means that time holds the loop's last write.
		{shedrun.LoopLock(prime, slug), func(path string) (err error) { view.LoopLockHeld, err = lock.Held(path); return }},
		{shedrun.StatusFile(prime, slug), func(path string) (err error) { view.StatusModified, err = modTimeOf(path); return }},
		{shedrun.StatusFile(prime, slug), func(string) error {
			reading, err := readCancelMarker(prime, slug)
			view.CancelMarker = reading.Present
			return err
		}},
	})
	// A parked run's slot rests on the driver locks, so they are read after a failed read too.
	if err := cmp.Or(err, readDriverLocks(view, prime, pair)); err != nil {
		return err
	}
	return readInOrder([]markRead{
		{shedrun.ChildRecipeFile(prime, slug), func(string) error {
			recipe, err := shedrun.ReadChildRecipe(prime, slug)
			view.Motif = recipe == shedrun.RecipeMotif
			return err
		}},
		{pair.WorktreePath(), func(path string) (err error) { view.PairPresent, err = markerExists(path); return }},
		{fabriclayout.HandOverMarkPath(prime.HubPath, slug), func(string) error { return readHandOverMark(view, prime, pair, readOnly) }},
	})
}

// markRead is one read of a run's file or lock at path.
type markRead struct {
	path string
	read func(path string) error
}

// readInOrder makes each of reads up to the first that fails, whose error it returns naming the path.
func readInOrder(reads []markRead) error {
	for _, r := range reads {
		if err := r.read(r.path); err != nil {
			return fmt.Errorf("read %s: %w", r.path, err)
		}
	}
	return nil
}

// readDriverLocks records on view whether the driver lock of its run is held, and that of the child in pair when parked.
// A lock that does not read is recorded as unread, and the first such error is returned, naming the lock.
func readDriverLocks(view *dobbyengine.RunView, prime, pair *lymcwd.Location) error {
	held := func(path string) (bool, bool, error) {
		held, err := lock.Held(path)
		if err != nil {
			return false, true, fmt.Errorf("read %s: %w", path, err)
		}
		return held, false, nil
	}
	var err, childErr error
	view.DriverLockHeld, view.DriverLockUnread, err = held(shedrun.DriverLock(prime, view.Slug))
	if view.Run == runfsm.Parked {
		view.ChildDriverLockHeld, view.ChildDriverLockUnread, childErr = held(shedrun.DriverLock(pair, shedrun.SelfRunID))
	}
	return cmp.Or(err, childErr)
}

// readHandOverMark records on view whether this machine's hand-over mark of its run, whose pair is pair, still holds.
// A mark that cannot be judged or removed holds, with one Warn per episode, and one that does not read is an error.
func readHandOverMark(view *dobbyengine.RunView, prime, pair *lymcwd.Location, readOnly bool) error {
	stands, err := handOverMarkStands(pair, view.Slug, prime.HubPath, readOnly)
	if err != nil && !stands {
		return err
	}
	view.HandOverMarked = stands
	if err != nil {
		unjudgedHandOverMark.Fail(view.Slug, "battencli: a run's hand-over mark cannot be compared with its takeover entry or removed, so the mark stands", "slug", view.Slug, "error", err)
		return nil
	}
	unjudgedHandOverMark.Recover(view.Slug, "battencli: a run's hand-over mark is judged again", "slug", view.Slug)
	return nil
}

// readChildActivity records on view whether the child in pair of its run, judged as judged, drives or has a quiet halt.
// A read that fails leaves the child not driving or its halt not quiet, with one Warn per episode.
func readChildActivity(view *dobbyengine.RunView, prime, pair *lymcwd.Location, judged judgedRun, locks *parentlock.Store, now time.Time) {
	slug := view.Slug
	driving, err := childDriving(prime, view.Run, judged.records, locks, pair, slug, now)
	if err != nil {
		unreadableChildDriving.Fail(slug, "battencli: whether a running run's child drives is unreadable, so it keeps its probe passes", "slug", slug, "error", err)
	} else {
		unreadableChildDriving.Recover(slug, "battencli: whether a running run's child drives reads again", "slug", slug)
		view.ChildDriving = driving
	}
	quiet, err := childHaltQuiet(prime, view.Run, judged.records, judged.childModified, locks, pair, slug, now)
	if err != nil {
		unreadableChildHalt.Fail(slug, "battencli: whether a halted run's child halt is quiet is unreadable, so it keeps its probe passes", "slug", slug, "error", err)
		return
	}
	unreadableChildHalt.Recover(slug, "battencli: whether a halted run's child halt is quiet reads again", "slug", slug)
	view.ChildHaltQuiet = quiet
}

// readLanding records on view what the landing of its run recorded, when the run landed.
// A record that does not read leaves the landing commit empty, with a Warn.
func readLanding(view *dobbyengine.RunView, prime *lymcwd.Location) {
	if !view.Landed {
		return
	}
	landed, err := shedrun.ReadLandedCommit(prime, view.Slug)
	if err != nil {
		logger.Warn("battencli: a landed run's landing commit is unreadable and stays unknown", "slug", view.Slug, "error", err)
		return
	}
	view.LandingCommit, view.EmptyLanding = landed.Commit, landed.EmptyDiff
	if landed.EmptyDiff {
		view.ChangeDescription = filepath.ToSlash(filepath.Join(loomengine.LandingDirRel(), summaryparser.FileName))
	}
}

// readReachedParent reports whether the work of run, when paused, already reached its parent.
// A read that fails reports false, with one Warn per episode.
func readReachedParent(prime *lymcwd.Location, run dobbyRun) bool {
	if run.status.State != shedengine.StatePaused {
		unreadableReachedParent.Recover(run.slug, "battencli: the run left paused, so whether its work reached its parent is no longer read", "slug", run.slug)
		return false
	}
	reached, err := hubChildReachedParent(prime, run.slug)(run.status, true)
	if err != nil {
		unreadableReachedParent.Fail(run.slug, "battencli: whether a paused run's work reached its parent is unreadable, so the run stays paused", "slug", run.slug, "error", err)
		return false
	}
	unreadableReachedParent.Recover(run.slug, "battencli: whether a paused run's work reached its parent reads again", "slug", run.slug)
	return reached
}

// handOverMarkStands reports whether this machine's hand-over mark of slug's run, whose pair is pair, still holds.
// A stale mark is removed unless readOnly is set.
// It reports true beside the error when there is a mark that could not be judged or removed.
func handOverMarkStands(pair *lymcwd.Location, slug, hubPath string, readOnly bool) (bool, error) {
	here := func() (fabriclayout.MachineNames, error) { return pairteardown.ThisMachine(hubPath) }
	if readOnly {
		stands, _, err := fabricengine.JudgeHandOverMark(pair, slug, here)
		return stands, err
	}
	return fabricengine.HandOverMarkStands(pair, slug, here)
}

// unreadableChildDriving keeps one failure episode per running run whose driving child does not read.
// It is keyed by slug, so a persistent failure logs one Warn, not one line per dobby tick.
var unreadableChildDriving logger.EpisodeSet

// unreadableChildHalt keeps one failure episode per halted run whose child halt does not read.
// It is keyed by slug, so a persistent failure logs one Warn, not one line per dobby tick.
var unreadableChildHalt logger.EpisodeSet

// childDriving reports whether the child in pair of slug's run, in state run, drives at now.
// It does when the run is running, the child's status in records reads running,
// and the child's driver lock or its run lock is held, or its loop waiter's beat is live.
// The beat is live while a loop waiter runs, and for the stale window after.
// No parent lock record in locks may name its run, and the run's batten-watched marker must be in step.
// A child that drives needs no batten pass until a status write, since a pass would only find it at work.
func childDriving(prime *lymcwd.Location, run runfsm.State, records runfsm.Records, locks *parentlock.Store, pair *lymcwd.Location, slug string, now time.Time) (bool, error) {
	// A later fact is read only once every earlier one holds, since childDrives consults it only then.
	facts := driveFacts{running: run == runfsm.Running, childRunning: records.ChildFound && records.Child.State == shedengine.StateRunning}
	if !facts.running || !facts.childRunning {
		return childDrives(facts), nil
	}
	for _, path := range []string{shedrun.DriverLock(pair, shedrun.SelfRunID), shedrun.RunLock(pair, shedrun.SelfRunID)} {
		held, err := lock.Held(path)
		if err != nil {
			return false, err
		}
		if held {
			facts.lockHeld = true
			break
		}
	}
	if !facts.lockHeld {
		live, err := battenshed.DriverLive(shedrun.DriverBeat(pair, shedrun.SelfRunID), now)
		if err != nil || !live {
			return false, err
		}
		facts.driverLive = true
	}
	watchesNothing, err := passWatchesNothing(prime, locks, pair, slug)
	if err != nil {
		return false, err
	}
	facts.watchesNothing = watchesNothing
	return childDrives(facts), nil
}

// childHaltQuiet reports whether the blocked or failed child in pair of slug's run, in state run, has a quiet halt.
// It has when the run is halted and the record batten's Run-Shed row keeps shows nothing for a pass to do at now.
// No parent lock record in locks may name its run, and the run's batten-watched marker must be in step.
// A quiet halt needs no batten pass until a status write or until its binary or resume re-step is due.
func childHaltQuiet(prime *lymcwd.Location, run runfsm.State, records runfsm.Records, childModified time.Time, locks *parentlock.Store, pair *lymcwd.Location, slug string, now time.Time) (bool, error) {
	if run != runfsm.Halted || !records.ChildFound {
		return false, nil
	}
	quiet, err := battenshed.HaltQuiet(shedrun.ScratchDir(prime, slug), battenrecipe.NameRunShed, records.Child, childModified, now)
	if err != nil || !quiet {
		return false, err
	}
	return passWatchesNothing(prime, locks, pair, slug)
}

// passWatchesNothing reports whether a pass of slug's run, whose child is in pair, has no lock record or marker to tend.
// No parent lock record in locks may name the child's run, and the run's batten-watched marker must be in step.
func passWatchesNothing(prime *lymcwd.Location, locks *parentlock.Store, pair *lymcwd.Location, slug string) (bool, error) {
	_, named, err := runLockRecord(locks, slug, pair.WorktreePath())
	if err != nil || named {
		return false, err
	}
	return battenWatchedInStep(prime, pair, slug)
}

// maxJudgePasses is how many times a run is judged in search of a pass its child status is not written during.
const maxJudgePasses = 3

// judgedRun is one judgment of a run, with nothing set aside, and what it was made from.
type judgedRun struct {
	records runfsm.Records
	inputs  runfsm.Inputs
	reading runfsm.Reading
	verdict runfsm.Verdict
	// childModified is the modification time of the child status file throughout the judgment, zero for no file.
	childModified time.Time
}

// judgeRun reads and judges the run of slug while the modification time of the child status file at childStatus holds,
// so a reader of that file at that time sees the child the run was judged from.
func judgeRun(listing *pairteardown.RunListing, slug, childStatus string) (judgedRun, error) {
	before, err := modTimeOf(childStatus)
	if err != nil {
		return judgedRun{}, err
	}
	for range maxJudgePasses {
		records, inputs, err := listing.Read(slug)
		if err != nil {
			return judgedRun{}, err
		}
		reading, verdict := runfsm.Judge(records, inputs, runfsm.Aside{})
		after, err := modTimeOf(childStatus)
		if err != nil {
			return judgedRun{}, err
		}
		if statusSteady(before, after) {
			return judgedRun{records: records, inputs: inputs, reading: reading, verdict: verdict, childModified: after}, nil
		}
		before = after
	}
	return judgedRun{}, fmt.Errorf("the child status %s was written during each of %d judgments", childStatus, maxJudgePasses)
}

// keptSince returns when the cancel that kept a run's pair finished, read from the batten record's cancel intent.
// It is zero for a run whose pair no cancel kept, and for a finish time that does not parse.
func keptSince(reading runfsm.Reading, batten shedengine.Status) time.Time {
	if !reading.PairKept || batten.Cancel == nil || batten.Cancel.Finish == nil {
		return time.Time{}
	}
	at, err := time.Parse(time.RFC3339, batten.Cancel.Finish.EndedAt)
	if err != nil {
		return time.Time{}
	}
	return at
}

// waitsOnOthers reports whether the run behind task stands at a row where it only waits on other entries:
// a beam project whose status is a run status and whose run does not hold the beam,
// or a run at Finalize whose landing an action of entries holds.
// A pawl run waits on its members at Worktree-Create, Preflight, Record-Write, Beam-Up and Beam-Await.
// It has no hold there.
func waitsOnOthers(entries []boardengine.Task, task boardengine.Task) bool {
	return landingHeld(entries, task) || task.Kind == boardengine.KindProject && task.Beam && boardengine.IsRunStatus(task.Status) && !boardengine.RunHolds(task)
}

// entryEnded reports whether a run's board entry ended:
// entry is done, or onBoard is false because the board no longer holds it.
func entryEnded(entry boardengine.Task, onBoard bool) bool {
	return !onBoard || boardengine.IsDoneStatus(entry.Status)
}

// modTimeOf returns the modification time of path, the zero time when it does not exist.
func modTimeOf(path string) (time.Time, error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	return info.ModTime(), nil
}

// DobbyLandings lists the slugs of the runs geom's worktree drives.
// A run is listed when its batten history holds a Land that finished under one of machines.
// machines holds this machine's current and former names, none of them empty.
// A landing finished just before a rename therefore still reads as this machine's.
func DobbyLandings(prime *lymcwd.Location, geom dobbyengine.Geometry, parents *DobbyParents, machines []string) ([]string, error) {
	runs, err := dobbyParentRuns(prime, geom, parents)
	if err != nil {
		return nil, err
	}
	return landedSlugs(runs, machines), nil
}

// MachineLandings lists the slugs of the batten runs of the prime that hold a Land that finished under one of machines.
// A run counts whatever its parent worktree is, so a landing into any beam of the machine is listed.
// machines holds this machine's current and former names, none of them empty.
func MachineLandings(prime *lymcwd.Location, parents *DobbyParents, machines []string) ([]string, error) {
	slugs, err := shedrun.List(prime)
	if err != nil {
		return nil, err
	}
	runs, err := battenRunsWhere(prime, parents, &unreadableLandingParent, nil, slugs, func(string) bool { return true })
	if err != nil {
		return nil, err
	}
	return landedSlugs(runs, machines), nil
}

// landedSlugs lists the slugs of runs whose batten history holds a Land that finished under one of machines.
func landedSlugs(runs []dobbyRun, machines []string) []string {
	var landed []string
	for _, run := range runs {
		if slices.ContainsFunc(run.status.History, func(entry shedengine.HistoryEntry) bool {
			return entry.Producer == battenrecipe.NameLand && entry.Outcome == shedengine.Done && slices.Contains(machines, entry.Machine)
		}) {
			landed = append(landed, run.slug)
		}
	}
	return landed
}

// unreadableDoneRunStart keeps one failure episode per released task whose done run record's start judgment does not read.
// It is keyed by slug, so a persistent failure logs one Warn, not one line per dobby tick.
var unreadableDoneRunStart logger.EpisodeSet

// unreadableGoalOwner keeps one failure episode per project with a goal whose owner an invalid anchor marker hides.
// It is keyed by slug, so a persistent failure logs one Warn, not one line per dobby tick.
var unreadableGoalOwner logger.EpisodeSet

// readTaskPlacement reads the worktree whose dobby drives slug, over rootDriven, and whether another machine owns slug.
// The driver is the prime's own worktree name when the prime drives slug.
func readTaskPlacement(prime *lymcwd.Location, parents *DobbyParents, rootDriven map[string]bool, owners boardengine.Owners, here machinename.Identity, slug string) (driver string, ownedElsewhere bool, err error) {
	driver, err = parents.DriverOf(slug, rootDriven)
	if err != nil {
		return "", false, fmt.Errorf("read the parent of %s: %w", slug, err)
	}
	if driver == "" {
		driver = prime.WorktreeName
	}
	ownership, err := owners.OwnershipOf(slug, here, parents.Of)
	if err != nil {
		return "", false, err
	}
	return driver, ownership.Elsewhere, nil
}

// laneBeam returns the slug of the beam whose dobby starts project's member tasks, empty for the prime:
// project itself while it is an open self-driven beam, and otherwise the beam that drives it.
func laneBeam(tasks []boardengine.Task, project boardengine.Task) string {
	if project.Beam && !project.RootDriven && !boardengine.IsDoneStatus(project.Status) {
		return project.Slug
	}
	return boardengine.DrivingBeam(tasks, project.Slug)
}

// unreadableStartClaim keeps one failure episode per claimed task whose run files do not say whether its start died.
// It is keyed by slug, so a persistent failure logs one Warn, not one line per dobby tick.
var unreadableStartClaim logger.EpisodeSet

// diedClaims returns the slugs of the tasks of tasks that a start claimed before it died without a run status.
// A task whose run files do not read is left out, with one Warn per episode.
func diedClaims(prime *lymcwd.Location, tasks []boardengine.Task) map[string]bool {
	died, judged := map[string]bool{}, map[string]bool{}
	for _, task := range tasks {
		producer, _ := boardengine.RunStatusProducer(task.Status)
		if task.Kind != boardengine.KindTask || producer != battenrecipe.NameWorktreeCreate {
			continue
		}
		judged[task.Slug] = true
		dead, err := startDied(prime, task.Slug)
		if err != nil {
			unreadableStartClaim.Fail(task.Slug, "battencli: whether a claimed task's start died is unreadable, so the task is not started again", "slug", task.Slug, "error", err)
			continue
		}
		unreadableStartClaim.Recover(task.Slug, "battencli: whether a claimed task's start died reads again", "slug", task.Slug)
		if dead {
			died[task.Slug] = true
		}
	}
	for slug := range unreadableStartClaim.Ticks() {
		if !judged[slug] {
			unreadableStartClaim.Recover(slug, "battencli: whether a claimed task's start died is no longer judged", "slug", slug)
		}
	}
	return died
}

// startDied reports whether the start that claimed slug's board entry ended before it wrote the run's status:
// the run has a batten seed and no status, and no process is writing one.
// The claim must have been read from the board before the call.
func startDied(prime *lymcwd.Location, slug string) (bool, error) {
	seed, found, err := shedrun.ReadSeed(prime, slug)
	if err != nil || !found || seed.Recipe != shedrun.RecipeBatten {
		return false, err
	}
	// A start holds this lock from before its claim until its status is written.
	// So the lock is read before the status: a free lock and then no status mean that the start is gone.
	starting, err := lock.Held(shedrun.StatusLock(prime, slug))
	if err != nil || starting {
		return false, err
	}
	_, begun, err := readDobbyRunStatus(shedrun.StatusFile(prime, slug))
	return err == nil && !begun, err
}

// startOrder returns tasks in the order they start in:
// those named in died, whose start had begun, and then the board's release-queue order.
func startOrder(tasks []boardengine.Task, died map[string]bool) []boardengine.Task {
	var again, rest []boardengine.Task
	for _, task := range boardengine.QueueOrder(tasks) {
		if died[task.Slug] {
			again = append(again, task)
		} else {
			rest = append(rest, task)
		}
	}
	return append(again, rest...)
}

// DobbyTasks reads the local board under boardDir as TaskViews.
// A released task is a task with an empty status, or one a start claimed before it died without a run status.
// A released task carries the worktree whose dobby drives it and whether another machine owns it.
// That worktree is its parent's, or the one driving its parent when the board marks the parent root-driven.
// The other entries carry neither.
// Every entry carries its board parent: the nearest open self-driven beam above it, passing root-driven ones,
// and the prime's worktree when there is none.
// A released task also carries the machine of the adopt hold that holds it, none for the fix task of an adopt-fix hold.
// It carries the reason of the park it stands under too, its own or its project's.
// A released task whose run record under the prime is done carries a start refusal.
// The exception is a done motif run of a task whose recipe the board resolves to raddle.
// Its start clears the run.
// A released task whose record is cancelled carries the cancelled refusal, since only a cancel with --remove clears it.
// A run status that does not read holds no start.
// A dependency is pending until its entry is done, whatever its kind.
// A plain project is also pending until every landing member of it is done.
// A released task that waits on a project removed without landing carries a start refusal naming it,
// and that wait is not among its pending dependencies.
// A dependency on another hub's entry is pending until the board's record of those entries holds it done.
// A released task with a dependency pending also carries whether it may start ahead of them.
// A released task carries the limits reached by a budget that holds its start, or the operator's steps that hold it.
// A project whose goal stands carries the operator's steps it waits for and the park it stands under.
// A project carries those of its own budget, a done one only while that budget holds a released task.
// A project in a lane carries its lane and the beam whose dobby starts its member tasks.
// A released task whose placement an invalid anchor marker hides carries its board parent and a start refusal.
// A project whose owner such a marker hides reads as owned elsewhere, so the dobby evaluates no goal of it.
// The views come in the order tasks start in.
// The tasks whose start died come first, then the other released tasks, oldest release first, then every other entry.
func DobbyTasks(prime *lymcwd.Location, boardDir string, parents *DobbyParents) ([]dobbyengine.TaskView, error) {
	board, err := boardengine.Read(boardDir)
	if err != nil {
		return nil, err
	}
	here, err := machinename.ReadIdentity()
	if err != nil {
		return nil, err
	}
	tasks, owners := board.Tasks, board.Owners
	dependencies, parks, goals, now := board.Waits(), board.Parks(), board.Goals(), time.Now()
	rootDriven := boardengine.RootDrivenBeams(tasks)
	ahead := &planAheadReader{prime: prime, tasks: tasks, entryOf: make(map[string]boardengine.Task, len(tasks))}
	for _, task := range tasks {
		ahead.entryOf[task.Slug] = task
	}
	views := make([]dobbyengine.TaskView, 0, len(tasks))
	// holding maps each project whose budget holds a released task to the limits it has reached.
	holding := map[string][]boardengine.ReachedLimit{}
	died := diedClaims(prime, tasks)
	for _, task := range startOrder(tasks, died) {
		view := dobbyengine.TaskView{Slug: task.Slug, Kind: task.Kind, Status: task.Status, Front: task.Front, Review: task.OriginBranch != "", Project: task.Project}
		view.BoardParent = boardengine.DrivingBeam(tasks, task.Slug)
		if view.BoardParent == "" {
			view.BoardParent = prime.WorktreeName
		}
		if task.Kind == boardengine.KindProject && task.Lane != "" {
			view.Lane, view.LaneBeam = task.Lane, laneBeam(tasks, task)
		}
		if task.GoalStands() {
			view.GoalStands, view.BudgetReached, view.GoalBeam, view.Round = true, boardengine.ReachedLimits(task, now), laneBeam(tasks, task), goals.RoundOf(task, now)
			view.OperatorSteps, view.GoalApproved, view.GoalIdle = goals.OperatorSteps(task, now), task.GoalApproved, task.GoalIdle
			view.Parked, _ = parks.Of(task.Slug)
			ownership, err := owners.OwnershipOf(task.Slug, here, parents.Of)
			switch {
			case errors.Is(err, lymcwd.ErrInvalidAnchor):
				unreadableGoalOwner.Fail(task.Slug, "battencli: an invalid anchor marker hides a project's owner, so the dobby evaluates no goal of it", "slug", task.Slug, "error", err)
				view.OwnedElsewhere = true
			case err != nil:
				return nil, err
			default:
				unreadableGoalOwner.Recover(task.Slug, "battencli: a project's owner reads again", "slug", task.Slug)
				view.OwnedElsewhere = ownership.Elsewhere
			}
		}
		view.PendingDependencies = dependencies.Pending(task)
		released := task.Kind == boardengine.KindTask && boardengine.IsEmptyStatus(task.Status) || died[task.Slug]
		if released {
			parent, ownedElsewhere, err := readTaskPlacement(prime, parents, rootDriven, owners, here, task.Slug)
			switch {
			case errors.Is(err, lymcwd.ErrInvalidAnchor):
				parent = view.BoardParent
				view.StartRefusal = fmt.Sprintf("%v; way forward: correct the anchor marker file it names and commit it", err)
			case err != nil:
				return nil, err
			}
			view.Parent, view.OwnedElsewhere = parent, ownedElsewhere
			view.Parked, _ = parks.Of(task.Slug)
			if refusal := goals.StartRefusal(task, now); refusal != nil {
				view.BudgetReached, view.OperatorSteps = refusal.Reached, refusal.Steps
				if len(refusal.Reached) > 0 {
					holding[refusal.Project] = refusal.Reached
				}
			}
			if hold, held := owners.HoldOf(task.Slug); held {
				view.HeldBy = hold.Machine
			}
			status, found, err := readDobbyRunStatus(shedrun.StatusFile(prime, task.Slug))
			if err != nil {
				logger.Warn("battencli: a released task's run status is unreadable and holds no start", "slug", task.Slug, "error", err)
			}
			bar := renameFree
			if died[task.Slug] {
				bar = renameBarredByClaim
			}
			if refusal := slugStartRefusal(task.Slug, bar); refusal != nil && err == nil && !found {
				view.StartRefusal = refusal.Error()
			}
			if err == nil && found && status.State == shedengine.StateCancelled {
				view.StartRefusal = cancelledRunRefusal(task.Slug).Error()
			}
			if err == nil && found && status.State == shedengine.StateDone {
				clears, err := startClearsMotifRun(prime, task)
				if err != nil {
					unreadableDoneRunStart.Fail(task.Slug, "battencli: whether a done run's start clears it is unreadable, so the run holds the start", "slug", task.Slug, "error", err)
				} else {
					unreadableDoneRunStart.Recover(task.Slug, "battencli: whether a done run's start clears it reads again", "slug", task.Slug)
				}
				if !clears {
					view.StartRefusal = doneSlugRefusal(prime, task.Slug).Error()
				}
			}
			if removed := dependencies.RemovedWait(task); removed != nil {
				view.StartRefusal = cmp.Or(view.StartRefusal, removed.Error())
				view.PendingDependencies = slices.DeleteFunc(view.PendingDependencies, func(dep string) bool { return slices.Contains(removed.Removed, dep) })
			}
			if len(view.PendingDependencies) > 0 {
				view.PlanAhead = ahead.admits(task, view.PendingDependencies)
			}
		}
		if !released || len(view.PendingDependencies) == 0 {
			endPlanAheadEpisode(task.Slug)
		}
		encoded, err := json.Marshal(task)
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(encoded)
		view.Fingerprint = hex.EncodeToString(sum[:8])
		views = append(views, view)
	}
	// A done project's goal stands no longer, so its budget is carried only now that the tasks it holds are known.
	for i := range views {
		if reached, held := holding[views[i].Slug]; held {
			views[i].BudgetReached, views[i].GoalBeam = reached, laneBeam(tasks, ahead.entryOf[views[i].Slug])
		}
	}
	for slug := range unreadablePlanAhead.Ticks() {
		if _, onBoard := ahead.entryOf[slug]; !onBoard {
			endPlanAheadEpisode(slug)
		}
	}
	return views, nil
}
