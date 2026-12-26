// dobbyreads.go reads over the hub what the dobby of a worktree drives and may start:
// the batten runs that worktree drives, their landings, and the board's tasks.
// A worktree drives the runs whose parent it is, and those whose parent is a root-driven beam it drives.

package battencli

import (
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
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomrecipe"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/shedbuild"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/summaryparser"
)

// dobbyRun is one batten run the dobby's own worktree drives, with its status as last written.
type dobbyRun struct {
	slug   string
	status shedengine.Status
}

// dobbyParentRuns lists the batten runs of the prime that geom's worktree drives, whatever each run's state.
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
	return battenRunsWhere(prime, parents, boardengine.RootDrivenBeams(tasks), slugs, func(driver string) bool { return driver == geom.Slug })
}

// battenRunsWhere lists the batten runs of the prime among slugs whose driving worktree's slug keep accepts,
// whatever each run's state.
// A run is driven by its parent worktree, or by the one driving its parent when rootDriven marks the parent,
// and the prime's slug is "".
// A slug with no batten run in the prime is left out.
// A run whose seed, parent or status cannot be read is left out with one Warn, so one broken run never stops the rest.
// An invalid anchor marker in a run's pair is not skipped like a read failure:
// the call returns an error naming the pair and wrapping lymcwd.ErrInvalidAnchor.
func battenRunsWhere(prime *lymcwd.Location, parents *DobbyParents, rootDriven map[string]bool, slugs []string, keep func(driver string) bool) ([]dobbyRun, error) {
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
		if errors.Is(err, lymcwd.ErrInvalidAnchor) {
			return nil, err
		}
		if err != nil {
			logger.Warn("battencli: a run's parent is unreadable and the run is left out", "slug", slug, "error", err)
			continue
		}
		if !keep(driver) {
			continue
		}
		status, found, err := readDobbyRunStatus(shedrun.StatusFile(prime, slug))
		if err != nil {
			logger.Warn("battencli: a run's status is unreadable and the run is left out", "slug", slug, "error", err)
			continue
		}
		if found {
			runs = append(runs, dobbyRun{slug: slug, status: status})
		}
	}
	return runs, nil
}

// HubSlots returns the prime's beam.hub_max_runs setting and the count of runs the hub's other dobbies drive here.
// A counted run is a batten run of the prime that geom's worktree does not drive and that takes a slot.
// Its entry on the local board at geom.BoardDir is neither done nor gone, and no action holds it at Finalize.
// It is no pawl run without its landing hold, and the board reads no other machine as its owner.
// A run in state done takes a slot only while its driver lock is held, and one in state cancelled takes none.
// A parked run takes none while a dependency of its entry is pending.
// It takes none either once none is pending, while neither its batten nor its child driver lock is held.
// A run whose seed, parent, status, owner or driver lock does not read is left out, with one Warn.
// A run whose records or locks do not read for the parked judgment is counted, with one Warn.
// An invalid anchor marker in a pair fails the whole read instead, wrapping lymcwd.ErrInvalidAnchor.
func HubSlots(prime *lymcwd.Location, geom dobbyengine.Geometry, parents *DobbyParents) (dobbyengine.HubSlots, error) {
	cfg, err := dobbyengine.LoadConfig(fabricengine.ConfigDirs(prime))
	if err != nil {
		return dobbyengine.HubSlots{}, fmt.Errorf("load the prime's beam.yaml: %w", err)
	}
	slugs, err := shedrun.List(prime)
	if err != nil {
		return dobbyengine.HubSlots{}, err
	}
	entries, err := boardengine.ReadTasks(geom.BoardDir)
	if err != nil {
		return dobbyengine.HubSlots{}, fmt.Errorf("read the board: %w", err)
	}
	runs, err := battenRunsWhere(prime, parents, boardengine.RootDrivenBeams(entries), slugs, func(driver string) bool { return driver != geom.Slug })
	if err != nil {
		return dobbyengine.HubSlots{}, err
	}
	entryOf := make(map[string]boardengine.Task, len(entries))
	for _, entry := range entries {
		entryOf[entry.Slug] = entry
	}
	owners, err := boardengine.ReadOwners(geom.BoardDir)
	if err != nil {
		return dobbyengine.HubSlots{}, err
	}
	here, err := machinename.ReadIdentity()
	if err != nil {
		return dobbyengine.HubSlots{}, err
	}
	dependencies := boardengine.DependenciesAt(geom.BoardDir, entries)
	listing := pairteardown.NewRunListing(prime, parents.Of, entryOf)
	others := 0
	for _, run := range runs {
		entry, onBoard := entryOf[run.slug]
		// Each early exit leaves a run countsInHubSlots rejects on the facts read so far, so no later read is made.
		facts := hubSlotFacts{precheck: slotPrecheckOf(entries, entry, onBoard, run.status.State)}
		if facts.precheck == slotPrecheckLeavesOut {
			continue
		}
		if facts.precheck == slotPrecheckNeedsDriverLock {
			held, err := lockHeld(shedrun.DriverLock(prime, run.slug))
			if err != nil {
				logger.Warn("battencli: a done run's driver lock is unreadable and the run is left out of the hub count", "slug", run.slug, "error", err)
				continue
			}
			if !held {
				continue
			}
			facts.driverLockHeld = true
		}
		owner, err := owners.Effective(run.slug, parents.Of)
		if errors.Is(err, lymcwd.ErrInvalidAnchor) {
			return dobbyengine.HubSlots{}, err
		}
		if err != nil {
			logger.Warn("battencli: a run's owner is unreadable and the run is left out of the hub count", "slug", run.slug, "error", err)
			continue
		}
		if boardengine.OwnedElsewhere(owner, owners.Registry, here) {
			continue
		}
		facts.ownedHere = true
		facts.parkedFree, err = parkedHoldsNoSlot(prime, listing, run.slug, len(dependencies.Pending(entry)) > 0)
		if err != nil {
			logger.Warn("battencli: whether a run is parked is unreadable and the run counts in the hub count", "slug", run.slug, "error", err)
		}
		if countsInHubSlots(facts) {
			others++
		}
	}
	return dobbyengine.HubSlots{MaxRuns: cfg.HubMaxRuns, OtherRuns: others}, nil
}

// parkedHoldsNoSlot reports whether the run of slug is parked and holds no slot, judged from outside its dobby.
// pending says whether a dependency of its entry is pending.
func parkedHoldsNoSlot(prime *lymcwd.Location, listing *pairteardown.RunListing, slug string, pending bool) (bool, error) {
	records, inputs, err := listing.Read(slug)
	if err != nil {
		return false, err
	}
	reading, _ := runfsm.Judge(records, inputs, runfsm.Aside{})
	view := dobbyengine.RunView{Run: reading.State, DependencyPending: pending}
	if view.Run != runfsm.Parked || pending {
		return dobbyengine.ParkedHoldsNoSlot(view), nil
	}
	pair, err := lymcwd.NamedWorktree(prime.HubPath, slug)
	if err != nil {
		return false, err
	}
	if view.DriverLockHeld, err = lockHeld(shedrun.DriverLock(prime, slug)); err != nil {
		return false, err
	}
	if view.ChildDriverLockHeld, err = lockHeld(shedrun.DriverLock(pair, shedrun.SelfRunID)); err != nil {
		return false, err
	}
	return dobbyengine.ParkedHoldsNoSlot(view), nil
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

// unreadableRunRecords keeps one failure episode per run a listing leaves out because it cannot judge the run:
// its pair, records, act inputs or child status do not read, or the child status keeps being written.
// It is keyed by slug, so a persistent failure logs one Warn, not one line per dobby tick.
var unreadableRunRecords logger.EpisodeSet

// unsettledCodeTip keeps one failure episode per run whose code tip does not settle.
// It is keyed by slug, so a persistent failure logs one Warn, not one line per dobby tick.
var unsettledCodeTip logger.EpisodeSet

// unreadableRunWait keeps one failure episode per run whose network wait does not read.
// It is keyed by slug, so a persistent failure logs one Warn, not one line per dobby tick.
var unreadableRunWait logger.EpisodeSet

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
			held, err := lockHeld(shedrun.DriverLock(pair, shedrun.SelfRunID))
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
// A run whose records, act inputs or child status do not read is left out of the call, with one Warn per episode.
// So is a run whose child status keeps being written while the run is judged.
// An invalid anchor marker in a run's pair fails the call with an error wrapping lymcwd.ErrInvalidAnchor.
// startPusher is first given the pair of each run this machine owns with its pair here, except a review pair,
// and decides whether the pair needs a pusher.
// A failed start is only logged, and the run stays in the call.
// The code tip of each run this machine owns with its pair here is then settled:
// a tip missing from origin is pushed or, past its grace, given up, and a code branch origin moved past is brought level.
// A run whose code tip does not settle is left out of the call, with one Warn per episode.
// A run whose verdict waited on its code tip is judged again once the tip settled, and its view carries that judgment.
// Each run carries where it stands against its Land row,
// and a landed run carries the landing commit its landing recorded, empty when none is readable.
// It carries whether its child ran the motif recipe.
// By the local board at geom.BoardDir, it carries whether it takes no slot,
// whether its entry ended, done or gone from the board,
// whether a dependency in its current depends_on is pending, and whether the entry carries a plan-ahead mark.
// A parked run with a dependency pending takes no slot.
// A parked run also carries whether its child's driver lock is held.
// A running run carries whether its child drives.
// Such a child's status reads running and its Go driver lock or its run lock is held.
// No parent lock record names its run, and its batten-watched marker is as a pass would leave it.
// A halted run carries whether its child's halt is quiet.
// Such a child is blocked or failed, and the record batten's Run-Shed row keeps shows nothing for a pass to do yet.
// The same lock record and marker readings hold for it.
// A read of any of these that fails leaves the child not driving and its halt not quiet, with one Warn per episode.
// It carries whether its pair is present, which means its task worktree's path exists.
// It also carries whether a cancel kept its pair and when that cancel finished.
// It carries whether the registry reads its owner as another machine and whether a Bolt hold holds it.
// It carries whether this machine's hand-over mark names it.
// It carries whether a driver of the run waits out a network failure, or died while it did;
// a wait that does not read leaves the run not waiting, with one Warn per episode.
// A paused run also carries whether its work already reached its parent, by the child's status in the task worktree.
// A failed read of that status leaves the run unreached, with one Warn, so the run stays paused.
func DobbyRunsOf(prime *lymcwd.Location, geom dobbyengine.Geometry, parents *DobbyParents, pauseRecord string, startPusher func(runpusher.Target) (bool, error), slugs []string) ([]dobbyengine.RunView, error) {
	return dobbyRunViews(prime, geom, parents, pauseRecord, &runActs{startPusher: startPusher, codeTip: hubCodeTipDeps(prime)}, slugs)
}

// dobbyRunViews builds the RunView of each batten run among slugs that geom's worktree drives, as DobbyRunsOf does.
// A nil acts starts no pusher and settles no code tip, and leaves in every run it judges.
func dobbyRunViews(prime *lymcwd.Location, geom dobbyengine.Geometry, parents *DobbyParents, pauseRecord string, acts *runActs, slugs []string) ([]dobbyengine.RunView, error) {
	entries, err := boardengine.ReadTasks(geom.BoardDir)
	if err != nil {
		return nil, fmt.Errorf("read the board: %w", err)
	}
	runs, err := battenRunsWhere(prime, parents, boardengine.RootDrivenBeams(entries), slugs, func(driver string) bool { return driver == geom.Slug })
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
	dependencies := boardengine.DependenciesAt(geom.BoardDir, entries)
	now := time.Now()
	listing := pairteardown.NewRunListing(prime, parents.Of, entryOf)
	parentLocks := &parentlock.Store{Dir: parentlock.Dir(fabriclayout.BoltDir(prime.HubPath))}
	views := make([]dobbyengine.RunView, 0, len(runs))
	for _, run := range runs {
		slug := run.slug
		entry, onBoard := entryOf[slug]
		view := statusRunView(slug, run.status, record.CoverageOf(slug, now))
		view.NoSlot, view.EntryEnded, view.Review = runTakesNoSlot(entries, entry), entryEnded(entry, onBoard), entry.OriginBranch != ""
		outcome := battenrecipe.LandOutcomeOf(run.status)
		view.PastLand, view.Landed = outcome != battenrecipe.LandOutcomeAhead, outcome == battenrecipe.LandOutcomeLanded
		var judged judgedRun
		pair, err := lymcwd.NamedWorktree(prime.HubPath, slug)
		if errors.Is(err, lymcwd.ErrInvalidAnchor) {
			return nil, fmt.Errorf("locate the pair %s: %w", slug, err)
		}
		if err == nil {
			judged, err = judgeRun(listing, slug, shedrun.StatusFile(pair, shedrun.SelfRunID))
		}
		if err != nil {
			unreadableRunRecords.Fail(slug, "battencli: a run does not read and is left out of this tick", "slug", slug, "error", err)
			continue
		}
		unreadableRunRecords.Recover(slug, "battencli: a run reads again", "slug", slug)
		records, inputs, reading, verdict := judged.records, judged.inputs, judged.reading, judged.verdict
		view.Run, view.Verdict, view.ChildStatusModified = reading.State, verdict, judged.childModified
		if onBoard {
			view.DependencyPending = len(dependencies.Pending(entry)) > 0
			view.AheadMarked = len(entry.AheadOf) > 0
			view.Dossier = boardengine.IsDossier(entry.Kind, entry.Labels)
		}
		reachedParent := false
		view.PairKept, view.KeptSince = reading.PairKept, keptSince(reading, records.Batten)
		view.OwnedElsewhere, view.BoltHeld = inputs.OwnedElsewhere, inputs.Held
		reads := []func() error{
			// The loop lock is read before the status time, so a free lock means that time holds the loop's last write.
			func() (err error) { view.LoopLockHeld, err = lockHeld(shedrun.LoopLock(prime, slug)); return },
			func() (err error) { view.StatusModified, err = modTimeOf(shedrun.StatusFile(prime, slug)); return },
			func() error {
				reading, err := readCancelMarker(prime, slug)
				view.CancelMarker = reading.Present
				return err
			},
			func() (err error) { view.DriverLockHeld, err = lockHeld(shedrun.DriverLock(prime, slug)); return },
			func() (err error) {
				if view.Run != runfsm.Parked {
					return nil
				}
				view.ChildDriverLockHeld, err = lockHeld(shedrun.DriverLock(pair, shedrun.SelfRunID))
				return
			},
			func() error {
				driving, err := childDriving(prime, view.Run, records, parentLocks, pair, slug, now)
				if err != nil {
					unreadableChildDriving.Fail(slug, "battencli: whether a running run's child drives is unreadable, so it keeps its probe passes", "slug", slug, "error", err)
					return nil
				}
				unreadableChildDriving.Recover(slug, "battencli: whether a running run's child drives reads again", "slug", slug)
				view.ChildDriving = driving
				return nil
			},
			func() error {
				quiet, err := childHaltQuiet(prime, view.Run, records, judged.childModified, parentLocks, pair, slug, now)
				if err != nil {
					unreadableChildHalt.Fail(slug, "battencli: whether a halted run's child halt is quiet is unreadable, so it keeps its probe passes", "slug", slug, "error", err)
					return nil
				}
				unreadableChildHalt.Recover(slug, "battencli: whether a halted run's child halt is quiet reads again", "slug", slug)
				view.ChildHaltQuiet = quiet
				return nil
			},
			func() error {
				recipe, err := shedrun.ReadChildRecipe(prime, slug)
				view.Motif = recipe == shedrun.RecipeMotif
				return err
			},
			func() (err error) { view.PairPresent, err = markerExists(pair.WorktreePath()); return },
			func() (err error) {
				_, view.HandOverMarked, err = fabricengine.ReadHandOverMark(prime.HubPath, slug)
				return
			},
			func() error {
				if !view.Landed {
					return nil
				}
				landed, err := shedrun.ReadLandedCommit(prime, slug)
				if err != nil {
					logger.Warn("battencli: a landed run's landing commit is unreadable and stays unknown", "slug", slug, "error", err)
					return nil
				}
				view.LandingCommit, view.EmptyLanding = landed.Commit, landed.EmptyDiff
				if landed.EmptyDiff {
					view.ChangeDescription = filepath.ToSlash(filepath.Join(loomengine.LandingDirRel(), summaryparser.FileName))
				}
				return nil
			},
			func() error {
				if run.status.State != shedengine.StatePaused {
					unreadableReachedParent.Recover(slug, "battencli: the run left paused, so whether its work reached its parent is no longer read", "slug", slug)
					return nil
				}
				reached, err := hubChildReachedParent(prime, slug)(run.status, true)
				if err != nil {
					unreadableReachedParent.Fail(slug, "battencli: whether a paused run's work reached its parent is unreadable, so the run stays paused", "slug", slug, "error", err)
					return nil
				}
				unreadableReachedParent.Recover(slug, "battencli: whether a paused run's work reached its parent reads again", "slug", slug)
				reachedParent = reached
				return nil
			},
		}
		for _, read := range reads {
			if err := read(); err != nil {
				return nil, fmt.Errorf("read the run %s: %w", slug, err)
			}
		}
		noSlot, reached := runViewFlags(view.Run == runfsm.Parked, view.DependencyPending, run.status.State == shedengine.StatePaused, reachedParent)
		view.NoSlot, view.ReachedParent = view.NoSlot || noSlot, reached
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
				unsettledCodeTip.Fail(slug, "battencli: a run's code tip does not settle and the run is left out of this tick", "slug", slug, "error", err)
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

// unreadableChildDriving keeps one failure episode per running run whose driving child does not read.
// It is keyed by slug, so a persistent failure logs one Warn, not one line per dobby tick.
var unreadableChildDriving logger.EpisodeSet

// unreadableChildHalt keeps one failure episode per halted run whose child halt does not read.
// It is keyed by slug, so a persistent failure logs one Warn, not one line per dobby tick.
var unreadableChildHalt logger.EpisodeSet

// childDriving reports whether the child in pair of slug's run, in state run, drives at now.
// It does when the run is running, the child's status in records reads running,
// and the child's Go driver lock or its run lock is held, or its driver records are live.
// A step of an llm driver holds the run lock.
// The records are live while a loop waiter runs or the llm driver session writes, and for the stale window after.
// No parent lock record in locks may name its run, and the run's batten-watched marker must be in step.
// A child that drives needs no batten pass until a status write, since a pass would only find it at work.
func childDriving(prime *lymcwd.Location, run runfsm.State, records runfsm.Records, locks *parentlock.Store, pair *lymcwd.Location, slug string, now time.Time) (bool, error) {
	// A later fact is read only once every earlier one holds, since childDrives consults it only then.
	facts := driveFacts{running: run == runfsm.Running, childRunning: records.ChildFound && records.Child.State == shedengine.StateRunning}
	if !facts.running || !facts.childRunning {
		return childDrives(facts), nil
	}
	for _, path := range []string{shedrun.DriverLock(pair, shedrun.SelfRunID), shedrun.RunLock(pair, shedrun.SelfRunID)} {
		held, err := lockHeld(path)
		if err != nil {
			return false, err
		}
		if held {
			facts.lockHeld = true
			break
		}
	}
	if !facts.lockHeld {
		live, err := battenshed.DriverLive(childDriverRecords(pair), now)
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
	quiet, err := battenshed.HaltQuiet(shedrun.ScratchDir(prime, slug), battenrecipe.NameRunShed, records.Child, childModified, childDriverRecords(pair), now)
	if err != nil || !quiet {
		return false, err
	}
	return passWatchesNothing(prime, locks, pair, slug)
}

// childDriverRecords returns the records the driver of the child in pair writes:
// its loop waiter's beat, and the run files the pair's driver strand sessions write.
func childDriverRecords(pair *lymcwd.Location) battenshed.DriverRecords {
	return battenshed.DriverRecords{
		Beat: shedrun.DriverBeat(pair, shedrun.SelfRunID),
		Session: func() (time.Time, bool, error) {
			cfg, err := shuttleengine.LoadConfig(fabricengine.ConfigDirs(pair), shuttleengine.ConfigSpec().Name)
			if err != nil {
				return time.Time{}, false, err
			}
			return shuttleengine.ReadStrandSessionWrites(cfg, pair.AnchorPath(), loomengine.IsDriverStrand)
		},
	}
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

// runTakesNoSlot reports whether the run behind task takes no slot under its dobby's beam.max_runs:
// a beam project whose status is a run status and whose run does not hold the beam.
// A pawl run stands at Worktree-Create, Preflight, Record-Write, Beam-Up or Beam-Await with no hold.
// It waits on its members there, and takes a slot from Finalize on.
// A review task takes none either, since its run waits on the operator for as long as origin holds the branch.
// Nor does a run at Finalize whose landing an action of entries holds, so what the action waits on can start.
func runTakesNoSlot(entries []boardengine.Task, task boardengine.Task) bool {
	return task.OriginBranch != "" || landingHeld(entries, task) || task.Kind == boardengine.KindProject && task.Beam && boardengine.IsRunStatus(task.Status) && !boardengine.RunHolds(task)
}

// slotPrecheck is what a run's board entry and state alone say about whether it holds a hub slot.
type slotPrecheck int

const (
	// slotPrecheckOpen means the entry and state leave the question to the run's owner and its parked judgment.
	slotPrecheckOpen slotPrecheck = iota
	// slotPrecheckLeavesOut means the run holds no slot.
	slotPrecheckLeavesOut
	// slotPrecheckNeedsDriverLock means the run holds a slot only while its driver lock is held.
	slotPrecheckNeedsDriverLock
)

// slotPrecheckOf judges whether a run holds a hub slot from the board's entries, its own entry and its state alone.
// A run whose entry ended or takes no slot holds none, and neither does a cancelled run.
// A done run holds one only while its driver lock is held.
func slotPrecheckOf(entries []boardengine.Task, entry boardengine.Task, onBoard bool, state shedengine.State) slotPrecheck {
	switch {
	case entryEnded(entry, onBoard), runTakesNoSlot(entries, entry), state == shedengine.StateCancelled:
		return slotPrecheckLeavesOut
	case state == shedengine.StateDone:
		return slotPrecheckNeedsDriverLock
	}
	return slotPrecheckOpen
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

// lockHeld reports whether the lock at path is held, tried without blocking and released at once when it was free.
// A lock whose directory does not exist has never been taken.
func lockHeld(path string) (bool, error) {
	if _, err := os.Stat(filepath.Dir(path)); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	held, acquired, err := lock.TryAcquireWriteLock(path)
	if err != nil {
		return false, err
	}
	if !acquired {
		return true, nil
	}
	return false, held.Release()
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
	runs, err := battenRunsWhere(prime, parents, nil, slugs, func(string) bool { return true })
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
	owner, err := owners.Effective(slug, parents.Of)
	if err != nil {
		return "", false, fmt.Errorf("read the owner of %s: %w", slug, err)
	}
	return driver, boardengine.OwnedElsewhere(owner, owners.Registry, here), nil
}

// laneBeam returns the slug of the beam whose dobby starts project's member tasks, empty for the prime:
// project itself while it is an open self-driven beam, and otherwise the beam that drives it.
func laneBeam(tasks []boardengine.Task, project boardengine.Task) string {
	if project.Beam && !project.RootDriven && !boardengine.IsDoneStatus(project.Status) {
		return project.Slug
	}
	return boardengine.DrivingBeam(tasks, project.Slug)
}

// DobbyTasks reads the local board under boardDir as TaskViews.
// A released task is a task with an empty status.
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
// A dependency no longer on the board was pruned as done.
// A dependency on another hub's entry is pending until the board's record of those entries holds it done.
// A released task with a dependency pending also carries whether it may start ahead of them.
// A released task carries the limits reached by a budget that holds its start.
// A project carries those of its own budget, a done one only while that budget holds a released task.
// A project in a lane carries its lane and the beam whose dobby starts its member tasks.
// The views come in the board's release-queue order, the order tasks start in:
// the released tasks first, oldest release first, then every other entry.
func DobbyTasks(prime *lymcwd.Location, boardDir string, parents *DobbyParents) ([]dobbyengine.TaskView, error) {
	tasks, err := boardengine.ReadTasks(boardDir)
	if err != nil {
		return nil, err
	}
	owners, err := boardengine.ReadOwners(boardDir)
	if err != nil {
		return nil, err
	}
	here, err := machinename.ReadIdentity()
	if err != nil {
		return nil, err
	}
	dependencies := boardengine.DependenciesAt(boardDir, tasks)
	parks := boardengine.NewParks(tasks)
	goals, now := boardengine.NewGoals(tasks), time.Now()
	rootDriven := boardengine.RootDrivenBeams(tasks)
	ahead := &planAheadReader{prime: prime, tasks: tasks, entryOf: make(map[string]boardengine.Task, len(tasks))}
	for _, task := range tasks {
		ahead.entryOf[task.Slug] = task
	}
	views := make([]dobbyengine.TaskView, 0, len(tasks))
	// holding maps each project whose budget holds a released task to the limits it has reached.
	holding := map[string][]boardengine.ReachedLimit{}
	for _, task := range boardengine.QueueOrder(tasks) {
		view := dobbyengine.TaskView{Slug: task.Slug, Kind: task.Kind, Status: task.Status, Front: task.Front, Review: task.OriginBranch != "", Project: task.Project}
		view.BoardParent = boardengine.DrivingBeam(tasks, task.Slug)
		if view.BoardParent == "" {
			view.BoardParent = prime.WorktreeName
		}
		if task.Kind == boardengine.KindProject && task.Lane != "" {
			view.Lane, view.LaneBeam = task.Lane, laneBeam(tasks, task)
		}
		if task.GoalStands() {
			view.GoalStands, view.BudgetReached, view.GoalBeam = true, boardengine.ReachedLimits(task, now), laneBeam(tasks, task)
		}
		view.PendingDependencies = dependencies.Pending(task)
		released := task.Kind == boardengine.KindTask && boardengine.IsEmptyStatus(task.Status)
		if released {
			parent, ownedElsewhere, err := readTaskPlacement(prime, parents, rootDriven, owners, here, task.Slug)
			if err != nil {
				return nil, err
			}
			view.Parent, view.OwnedElsewhere = parent, ownedElsewhere
			view.Parked, _ = parks.Of(task.Slug)
			if refusal := goals.StartRefusal(task, now); refusal != nil {
				view.BudgetReached = refusal.Reached
				holding[refusal.Project] = refusal.Reached
			}
			if hold, held := owners.HoldOf(task.Slug); held {
				view.HeldBy = hold.Machine
			}
			status, found, err := readDobbyRunStatus(shedrun.StatusFile(prime, task.Slug))
			if err != nil {
				logger.Warn("battencli: a released task's run status is unreadable and holds no start", "slug", task.Slug, "error", err)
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

// unreadablePlanAhead keeps one failure episode per released task whose plan-ahead start does not read.
// It is keyed by slug, so a persistent failure logs one Warn, not one line per dobby tick.
var unreadablePlanAhead logger.EpisodeSet

// endPlanAheadEpisode ends the failure episode of slug, whose plan-ahead start is no longer judged:
// no dependency is pending, the task is not released, or its entry left the board.
// A later failure for the same slug then warns again.
func endPlanAheadEpisode(slug string) {
	unreadablePlanAhead.Recover(slug, "battencli: whether a task starts ahead of its dependencies is no longer judged", "slug", slug)
}

// planAheadReader judges from one board reading whether a released task may start ahead of its pending dependencies.
type planAheadReader struct {
	prime *lymcwd.Location
	// tasks is the board reading, which each task's settings chain is built from.
	tasks   []boardengine.Task
	entryOf map[string]boardengine.Task
	board   *boardengine.Board
}

// admits reports whether task may start ahead of its pending dependencies.
// A judgment that does not read admits nothing, with one Warn per episode.
func (r *planAheadReader) admits(task boardengine.Task, pending []string) bool {
	admitted, err := r.judge(task, pending)
	if err != nil {
		unreadablePlanAhead.Fail(task.Slug, "battencli: whether a released task starts ahead of its dependencies is unreadable, so they hold its start", "slug", task.Slug, "error", err)
		return false
	}
	unreadablePlanAhead.Recover(task.Slug, "battencli: whether a released task starts ahead of its dependencies reads again", "slug", task.Slug)
	return admitted
}

// judge reports whether task may start ahead of its pending dependencies.
// For that, its recipe's rows must hold a Dependency-Await row and need no Discussion for the entry as it stands.
// Each pending dependency must also count as planned, and its beam.plan_ahead must be on.
func (r *planAheadReader) judge(task boardengine.Task, pending []string) (bool, error) {
	recipe, err := r.rows(task)
	if err != nil || !recipe.HoldsRow(loomshed.NameDependencyAwait) || recipe.WritesDiscussion(task.Discussed) {
		return false, err
	}
	for _, slug := range pending {
		if planned, err := r.planned(slug); err != nil || !planned {
			return false, err
		}
	}
	chain, err := hubgeom.TaskSettingChainFromBoard(r.prime, r.tasks, task.Slug)
	if err != nil {
		return false, err
	}
	return dobbyengine.LookupPlanAhead(chain)
}

// planned reports whether the dependency slug counts as planned.
// Such a dependency is a task entry with no plan-ahead mark, and its recipe's rows hold a Plan-Write row.
// Its run status also names a row on that recipe's main line past the plan's approval.
func (r *planAheadReader) planned(slug string) (bool, error) {
	entry := r.entryOf[slug]
	producer, running := boardengine.RunStatusProducer(entry.Status)
	if entry.Kind != boardengine.KindTask || len(entry.AheadOf) > 0 || !running {
		return false, nil
	}
	recipe, err := r.rows(entry)
	if err != nil {
		return false, err
	}
	return recipe.HoldsRow(loomshed.NamePlanWrite) && slices.Contains(recipe.PlannedRows(), producer), nil
}

// rows returns the expanded rows of the recipe entry runs, as the hub's board resolves it.
func (r *planAheadReader) rows(entry boardengine.Task) (shedbuild.Recipe, error) {
	if r.board == nil {
		board, err := boardengine.OpenHub(r.prime.HubPath)
		if err != nil {
			return shedbuild.Recipe{}, err
		}
		r.board = board
	}
	return loomrecipe.Expanded(boardRecipe(r.board, entry))
}
