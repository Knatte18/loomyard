// prepush.go judges a loom run against origin and its owners right before the run's work leaves the machine.
// That covers the pull request record's commit and push, PR-Review's task push and each push of the run's pusher.
// It stops a run whose owner or branches moved since the run last looked.
// The pusher's check stops no push but for another machine's ownership.
// It sends the run's tips to rescue branches when origin cannot take one of them.
// A push refused over a secret file pauses the run.

package loomcli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/tendercli"
)

// errPushStopped marks a push the pre-push check stopped, with a notice to the orch.
var errPushStopped = errors.New("loomcli: the push was stopped before it ran")

// pushStop is one stop of the pre-push check: its message is why alone, and it matches errPushStopped.
type pushStop struct{ reason string }

// Error returns why the push was stopped.
func (s pushStop) Error() string { return s.reason }

// Unwrap returns errPushStopped.
func (s pushStop) Unwrap() error { return errPushStopped }

// prePushCheck is the check the pull request record's commit and push, PR-Review's task push and the run's pusher pass.
// Its seams are injected so a test drives it from stubs.
type prePushCheck struct {
	// slug names the run in its notices.
	slug string
	// skip reports whether the push needs no check: pushes are off, the pair is the prime or the run stands at Finalize.
	// A pause covering the run skips it too, unless the check is the pusher's.
	skip func() (bool, error)
	// reconcile runs the run-scope origin reconcile and returns the report narrowed to the run's own entry.
	reconcile func() (fabriclayout.OriginReport, error)
	// parentBranch names the branch the run lands on, which the run-scope reconcile judges beside the run's own branches.
	parentBranch func() (string, error)
	// parentNoticed records key as posted and reports whether it already was, so each origin tip is announced once.
	parentNoticed func(key string) bool
	// landed reports whether the run's parent already holds the run's work.
	landed func() (bool, error)
	// pause pauses the run with a plain pair entry carrying reason as lym's own.
	// It reports false when a pause already covers the run.
	pause func(reason string) (paused bool, err error)
	// pauseRun is pause for a stop that must outlast a pause of the hub:
	// it reports false only when the run has a pause of its own.
	pauseRun func(reason string) (paused bool, err error)
	// notify posts one line to the nearest live orch.
	notify func(line string) error
	// rescue pushes the tips of the pair's branches on the named repository sides to rescue branches on origin.
	// It is set on the pusher's check alone, and returns each rescue branch with whether this push opened it.
	rescue func(repos []string) ([]rescued, error)
	// rescueFailureNoticed records key as posted and reports whether it already was,
	// so a rescue that keeps failing is announced once per divergence.
	// It is set on the pusher's check alone.
	rescueFailureNoticed func(key string) bool
}

// rescued is one rescue branch the pusher's check pushed, with whether this push opened it.
type rescued struct {
	fabriclayout.Rescue
	opened bool
}

// newPrePushCheck builds the pre-push check of the run runID in the pair at location over the hub's own seams.
// A pause of the run skips it.
// It performs no I/O: every seam reads at call time.
func newPrePushCheck(location *lymcwd.Location, runID string) prePushCheck {
	slug := seedSlug(location.WorktreeName)
	return prePushCheckOf(context.Background(), location, runID, func() bool { return pauseCovered(location)(slug) })
}

// newPusherPrePushCheck builds the check the pusher of the run runID passes before each push.
// It runs under a pause of the run too, since the pusher pushes a paused run's commits.
// A branch that diverged or that origin ended sends the pair's tips to rescue branches on origin and stops no push.
// Its reconcile and its rescues go out under network, and end with it.
func newPusherPrePushCheck(network context.Context, location *lymcwd.Location, runID string) prePushCheck {
	check := prePushCheckOf(network, location, runID, func() bool { return false })
	check.rescue = rescueRunTips(network, location, time.Now)
	check.rescueFailureNoticed = func(key string) bool {
		return announcedBefore(shedrun.RescueNoticeFile(location, runID), key)
	}
	return check
}

// rescueRunTips returns the pusher's rescue seam of the pair at location, which names a new rescue branch from now.
// Each named repository side pushes its tip to the rescue branch the pair's push-ledger entry records for it.
// A side with none yet opens one, and so does a side whose rescue branch origin rejects, its tip rewritten again.
// The rescue branches pushed are written back into the entry, and a failed side leaves the others to go.
// The pushes go out under network, and end with it.
func rescueRunTips(network context.Context, location *lymcwd.Location, clock func() time.Time) func(repos []string) ([]rescued, error) {
	key := pushledger.RecordsKey(fabricengine.RecordsWorktree(location))
	slug := seedSlug(location.WorktreeName)
	return func(repos []string) ([]rescued, error) {
		entry, _, err := pushledger.Read(location.HubPath, key)
		if err != nil {
			return nil, err
		}
		now := clock()
		var pushed []rescued
		var failures []error
		for _, repo := range repos {
			known := ""
			for _, held := range entry.Rescues {
				if held.Repo == repo {
					known = held.Name
				}
			}
			rescue, err := fabricengine.PushRescue(network, location, slug, repo, known, now)
			opened := known == ""
			if !opened && errors.Is(err, fabricengine.ErrRescueMoved) {
				rescue, err = fabricengine.PushRescue(network, location, slug, repo, "", now)
				opened = true
			}
			if err != nil {
				failures = append(failures, err)
				continue
			}
			pushed = append(pushed, rescued{Rescue: rescue, opened: opened})
		}
		if len(pushed) > 0 {
			err := pushledger.Update(location.HubPath, key, func(current pushledger.Entry, found bool) (pushledger.Entry, bool, error) {
				if !found {
					current.Worktree = location.WorktreePath()
					current.Slug = slug
				}
				for _, rescue := range pushed {
					current.Rescues = withRescue(current.Rescues, rescue.Rescue)
				}
				return current, true, nil
			})
			if err != nil {
				failures = append(failures, fmt.Errorf("record the rescue branches: %w", err))
			}
		}
		return pushed, errors.Join(failures...)
	}
}

// withRescue returns rescues with rescue in place of the one on its repository side, or added when there is none.
func withRescue(rescues []fabriclayout.Rescue, rescue fabriclayout.Rescue) []fabriclayout.Rescue {
	for i, held := range rescues {
		if held.Repo == rescue.Repo {
			rescues[i] = rescue
			return rescues
		}
	}
	return append(rescues, rescue)
}

// prePushCheckOf builds the pre-push check of the run runID in the pair at location.
// The check is skipped when skipOnPause reports a pause it yields to.
// A stop that would pause a run a pause already covers leaves the run as it is.
// A push refused over a secret file is the exception: it pauses a run that has no pause of its own.
// Its reconcile goes out under network, and ends with it.
func prePushCheckOf(network context.Context, location *lymcwd.Location, runID string, skipOnPause func() bool) prePushCheck {
	slug := seedSlug(location.WorktreeName)
	return prePushCheck{
		slug: slug,
		skip: func() (bool, error) {
			opts := fabricengine.EnvSyncOptions()
			return loomcore.PushCheckSkips(loomcore.PushSkipReads{
				PushesOff:   opts.SkipGit || opts.SkipPush,
				IsPrime:     func() (bool, error) { return fabricengine.IsPrimeWorktree(location) },
				PauseCovers: skipOnPause,
				CurrentRow: func() (string, bool, error) {
					status, _, err := state.ReadJSON[shedengine.Status](shedrun.StatusFile(location, runID), shedrun.StatusLock(location, runID))
					return status.CurrentProducer, status.State == shedengine.StateDone, err
				},
				FinalizeRow: loomshed.NameFinalize,
			})
		},
		reconcile:    runReconciler(network, location, slug),
		parentBranch: func() (string, error) { return readRecordedParentBranch(location) },
		parentNoticed: func(key string) bool {
			return announcedBefore(shedrun.ParentNoticeFile(location, runID), key)
		},
		landed: func() (bool, error) {
			prime, err := primeOfHub(location)
			if err != nil {
				return false, err
			}
			return fabricengine.ParentHoldsTaskWork(fabricengine.NewRepoHandles(), prime, location, slug)
		},
		pause: func(reason string) (bool, error) {
			if pauseCovered(location)(slug) {
				return false, nil
			}
			err := tendercli.PausePair(location, slug, reason)
			return err == nil, err
		},
		pauseRun: func(reason string) (bool, error) {
			geometry, err := hubgeom.PauseGeometry(location)
			if err != nil {
				return false, err
			}
			record, err := pauserecord.Read(geometry.RecordPath)
			if err != nil {
				return false, err
			}
			if slices.ContainsFunc(record.Live, func(entry pauserecord.Entry) bool { return entry.Scope == slug }) {
				return false, nil
			}
			err = tendercli.PausePair(location, slug, reason)
			return err == nil, err
		},
		notify: func(line string) error {
			_, err := orchcli.NotifyParentHalt(location, loomProgram, line)
			return err
		},
	}
}

// guard runs the check and returns nil when the work may go.
// It returns an error wrapping errPushStopped, naming why, when it stops the work.
// The work goes when the check is skipped or cannot tell whether it applies;
// when origin is unreachable or the origin reconcile fails, so the push's own failure is recorded;
// when a read of whether the parent holds the run's work fails; and when the run's entry reads active.
// An active entry whose own branches the reconcile moved posts one notice naming them.
// One whose parent branch origin moved past this machine's tip posts another naming it, once per origin tip.
// An entry another machine owns stops the push and pauses nothing, since the dobby's catch-up hands the run over;
// it names `lym adopt` with the verdict's subject, or the slug when it brought none.
// An entry origin ended stops the push unless its parent already holds the run's work, as after its own landing.
// An entry a branch stops names the stopped branches with their state;
// they are the run's own branches and its parent branch, or a branch every run shares when none did.
// An ended entry stops the push and pauses nothing.
// So does an entry with an own branch origin moved past, rewound, rewrote or no longer has.
// Any other branch stop pauses the run, and its notice gives the way forward and `lym tender resume`.
// Every stop posts one notice, which names a failed pause.
// A stop that pauses nothing posts its notice as stopped, not paused.
// So does a stop of a run a pause already covers, which the notice names as already paused.
// The pusher's check stops the push on another machine's ownership alone, and settles every other stop as it goes on.
func (c prePushCheck) guard() error {
	skip, err := c.skip()
	if err != nil {
		logger.Warn("loomcli: the pre-push check could not tell whether it applies; pushing unchecked", "slug", c.slug, "error", err)
		return nil
	}
	if skip {
		return nil
	}
	report, err := c.reconcile()
	if err != nil {
		logger.Warn("loomcli: the pre-push origin reconcile failed; pushing unchecked", "slug", c.slug, "error", err)
		return nil
	}
	if report.Unreachable {
		logger.Warn("loomcli: origin is unreachable before a push; pushing unchecked, so the push's own failure is recorded", "slug", c.slug)
		return nil
	}

	verdict := c.stopReason(report)
	if verdict.Reason == "" {
		if c.rescueFailureNoticed != nil {
			// No divergence stands, so the next one is announced even when it reads like the last.
			c.rescueFailureNoticed("")
		}
		if moved := c.movedBranches(report); len(moved) > 0 {
			c.post(fmt.Sprintf("%s: origin moved %s; the run took the new tips before its push", c.slug, strings.Join(moved, ", ")))
		}
		parent, found := c.parentOutcome(report)
		if found && (parent.State == fabriclayout.BranchFastForward || parent.State == fabriclayout.BranchDiverged) &&
			!c.parentNoticed(fmt.Sprintf("%s %s %s", parent.Branch, parent.State, parent.OriginHead)) {
			c.post(fmt.Sprintf("%s: origin moved the parent branch %s (%s) past this machine's tip", c.slug, parent.Branch, parent.State))
		}
		return nil
	}

	switch loomcore.PushStopActionOf(verdict, c.rescue != nil) {
	case loomcore.PushStopHalts:
		c.post(fmt.Sprintf("%s: stopped before its push: %s", c.slug, verdict.Reason))
		return pushStop{reason: verdict.Reason}
	case loomcore.PushStopGoesOn:
		return c.pushPastStop(verdict)
	}
	reason := verdict.WithResume(c.slug)
	paused, err := c.pause(verdict.PauseReason())
	c.post(loomcore.PrePushPauseNotice(c.slug, reason, paused, err))
	return pushStop{reason: reason}
}

// guardedCommit returns commit behind the check.
// A commit the check stops runs nothing and returns the check's error, which wraps errPushStopped,
// so the records origin has moved stay as they are.
// A caller that pushes after its commit reads that error as the stop of the push too.
func (c prePushCheck) guardedCommit(commit func(msg string) (bool, error)) func(msg string) (bool, error) {
	return func(msg string) (bool, error) {
		if err := c.guard(); err != nil {
			return false, err
		}
		return commit(msg)
	}
}

// guardedPush returns push behind the check.
// A push the check stops runs nothing and returns the check's error, which wraps errPushStopped.
func (c prePushCheck) guardedPush(push func() error) func() error {
	return func() error {
		if err := c.guard(); err != nil {
			return err
		}
		return push()
	}
}

// pauseOnSecretFile pauses the run when err refuses a push over a secret file.
// It posts the refusal with its way forward, unless the run already has a pause of its own.
// The pusher's check posts the notice of a failed pause once per refusal.
func (c prePushCheck) pauseOnSecretFile(err error) {
	if !errors.Is(err, fabricengine.ErrSecretFile) {
		return
	}
	stop := loomcore.PushStop{Reason: err.Error(), Resumes: true}
	paused, pauseErr := c.pauseRun(stop.PauseReason())
	if paused || (pauseErr != nil && (c.rescueFailureNoticed == nil || !c.rescueFailureNoticed(err.Error()))) {
		c.post(loomcore.PrePushPauseNotice(c.slug, stop.WithResume(c.slug), paused, pauseErr))
	}
}

// pushPastStop settles a stop of the pusher's check, never stopping the push.
// A stop naming sides to rescue pushes their tips to rescue branches.
// It pauses nothing, unless a rescue is refused over a secret file.
// It posts one alarm per rescue branch it opens, naming it and the way forward.
// It returns an error wrapping runpusher.ErrRescueOwed, so the pusher's next attempt pushes them again;
// a failed rescue is logged and returned the same way.
// A failure that opened no rescue branch also posts one alarm per divergence, unless the rescue was only deferred.
// Any other stop pauses the run, posting its notice when the pause is new, and lets the push go.
func (c prePushCheck) pushPastStop(verdict loomcore.PushStop) error {
	if len(verdict.Rescue) == 0 {
		paused, err := c.pause(verdict.PauseReason())
		if line := loomcore.PusherPauseNotice(c.slug, verdict.WithResume(c.slug), paused, err); line != "" {
			c.post(line)
		}
		return nil
	}
	rescues, err := c.rescue(verdict.Rescue)
	var names []string
	opened := false
	for _, rescue := range rescues {
		// A rescue branch origin holds under another ref than its branch name is named by that ref.
		name := cmp.Or(rescue.Ref, rescue.Name)
		names = append(names, name)
		if rescue.opened {
			opened = true
			c.post(fmt.Sprintf("%s: %s; this machine's %s is kept on origin's rescue branch %s, pushed again on each attempt until that is settled; the run is not paused",
				c.slug, verdict.Reason, rescue.Branch, name))
		}
	}
	if err != nil {
		logger.Warn("loomcli: a rescue failed, so the pusher's next attempt tries it again", "slug", c.slug, "error", err)
		c.pauseOnSecretFile(err)
		quiet := errors.Is(err, fabricengine.ErrRescueDeferred) || errors.Is(err, fabricengine.ErrSecretFile)
		if !opened && !quiet && !c.rescueFailureNoticed(verdict.Reason+verdict.OriginHeads) {
			c.post(fmt.Sprintf("%s: %s; the rescue failed (%v), and the pusher tries it again on each attempt; the run is not paused",
				c.slug, verdict.Reason, err))
		}
		return fmt.Errorf("%w: %s; the rescue failed: %w", runpusher.ErrRescueOwed, verdict.Reason, err)
	}
	return fmt.Errorf("%w: %s; kept on origin's rescue branch %s", runpusher.ErrRescueOwed, verdict.Reason, strings.Join(names, ", "))
}

// stopReason returns why the run's entry stops its push, the zero verdict when it does not.
// A failed read of whether the parent holds the run's work stops nothing;
// the push goes and its own failure is recorded.
// An entry origin ended names both repository sides to rescue.
// So does a stopped entry with a branch of its own that origin moved past, rewound, rewrote or no longer has,
// so the side origin could still take reaches it too.
// The pusher's check then gives those branches' own way forward, when they carry one.
func (c prePushCheck) stopReason(report fabriclayout.OriginReport) loomcore.PushStop {
	for _, entry := range report.Entries {
		if entry.Slug != c.slug {
			continue
		}
		switch entry.State {
		case fabriclayout.EntryOwnedElsewhere:
			subject := entry.AdoptSubject
			if subject == "" {
				subject = c.slug
			}
			return loomcore.PushStop{
				Reason: fmt.Sprintf("the run is owned by machine %q; take it over with `lym adopt %s` from this machine's prime", entry.Owner, subject),
				Owned:  true,
			}
		case fabriclayout.EntryEnded:
			landed, err := c.landed()
			if err != nil {
				logger.Warn("loomcli: could not tell whether the parent holds the run's work; pushing unchecked, so the push's own failure is recorded", "slug", c.slug, "error", err)
				return loomcore.PushStop{}
			}
			if landed {
				return loomcore.PushStop{}
			}
			return loomcore.PushStop{
				Reason: fmt.Sprintf("origin shows the run %s; `lym cleanup --apply` from the prime removes its pair", entry.How),
				Rescue: []string{fabriclayout.RepoCode, fabriclayout.RepoRecords},
			}
		case fabriclayout.EntryStopped:
			what := "a branch every run shares"
			if stopped := c.stoppedBranches(report); len(stopped) > 0 {
				what = strings.Join(stopped, ", ")
			}
			verdict := loomcore.PushStop{Resumes: true}
			var ways []string
			for _, branch := range c.ownBranches(report) {
				if !stoppedByOrigin(branch.State) {
					continue
				}
				verdict.Rescue = []string{fabriclayout.RepoCode, fabriclayout.RepoRecords}
				verdict.OriginHeads += " " + branch.OriginHead
				if branch.WayForward != "" && !slices.Contains(ways, branch.WayForward) {
					ways = append(ways, branch.WayForward)
				}
			}
			wayForward := entry.WayForward
			if c.rescue != nil && len(ways) > 0 {
				wayForward = strings.Join(ways, "; ")
			}
			verdict.Reason = fmt.Sprintf("origin moved %s: %s", what, wayForward)
			return verdict
		}
	}
	return loomcore.PushStop{}
}

// stoppedBranches returns each of the run's own branches whose state stops its entry, as the branch name with its state.
// It also returns the parent branch when origin's move of it stops the entry.
// A parent branch held back by this machine's own live pair, dirty path or lock is not named.
// Origin moved nothing there.
// The run's own busy records branch is not named either: its driver holds it, and the reconcile reads that as no stop.
func (c prePushCheck) stoppedBranches(report fabriclayout.OriginReport) []string {
	var stopped []string
	for _, branch := range c.ownBranches(report) {
		if branch.Repo == fabriclayout.RepoRecords && branch.State == fabriclayout.BranchBusy {
			continue
		}
		if branch.State.Stops() {
			stopped = append(stopped, fmt.Sprintf("%s (%s)", branch.Branch, branch.State))
		}
	}
	if parent, found := c.parentOutcome(report); found && stoppedByOrigin(parent.State) {
		stopped = append(stopped, fmt.Sprintf("%s (%s)", parent.Branch, parent.State))
	}
	return stopped
}

// stoppedByOrigin reports whether a branch in state stops its entry because of what origin did to the branch.
func stoppedByOrigin(state fabriclayout.BranchState) bool {
	switch state {
	case fabriclayout.BranchRewound, fabriclayout.BranchRewritten, fabriclayout.BranchDiverged, fabriclayout.BranchGone:
		return true
	}
	return false
}

// announcedBefore reports whether the file at path already holds key, and records key there when it does not.
// A file that cannot be read or written reads as not announced, so a notice is repeated rather than lost.
func announcedBefore(path, key string) bool {
	held, err := os.ReadFile(path)
	if err == nil && string(held) == key {
		return true
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		logger.Warn("loomcli: the pre-push notice record is unreadable, so its notice is posted again", "path", path, "error", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		logger.Warn("loomcli: the pre-push notice record cannot be written, so its notice may repeat", "path", path, "error", err)
		return false
	}
	if err := os.WriteFile(path, []byte(key), 0o644); err != nil {
		logger.Warn("loomcli: the pre-push notice record cannot be written, so its notice may repeat", "path", path, "error", err)
	}
	return false
}

// movedBranches returns the name of each of the run's own branches the reconcile moved.
func (c prePushCheck) movedBranches(report fabriclayout.OriginReport) []string {
	var names []string
	for _, branch := range c.ownBranches(report) {
		if branch.Moved {
			names = append(names, branch.Branch)
		}
	}
	return names
}

// ownBranches returns the verdicts on the run's own branches.
func (c prePushCheck) ownBranches(report fabriclayout.OriginReport) []fabriclayout.BranchOutcome {
	var own []fabriclayout.BranchOutcome
	for _, branch := range report.Branches {
		if branch.Slug == c.slug {
			own = append(own, branch)
		}
	}
	return own
}

// parentOutcome returns the reconcile's verdict on the run's parent branch.
// found is false when the reconcile judged none, or when the parent branch cannot be read.
// Only a branch of the code repository counts, since the hub's board branch may carry the same name.
func (c prePushCheck) parentOutcome(report fabriclayout.OriginReport) (fabriclayout.BranchOutcome, bool) {
	name, err := c.parentBranch()
	if err != nil {
		logger.Warn("loomcli: the run's parent branch is unreadable, so the pre-push check judges none", "slug", c.slug, "error", err)
		return fabriclayout.BranchOutcome{}, false
	}
	for _, branch := range report.Branches {
		if branch.Repo == fabriclayout.RepoCode && branch.Branch == name {
			return branch, true
		}
	}
	return fabriclayout.BranchOutcome{}, false
}

// post sends line to the orch, and a failed post only warns.
func (c prePushCheck) post(line string) {
	if err := c.notify(line); err != nil {
		logger.Warn("loomcli: the pre-push notice was not posted", "slug", c.slug, "line", line, "error", err)
	}
}
