// pushsummary.go posts the prime's summaries of what stayed owed to origin past the threshold.
// It also posts one all-clear once nothing stays owed past the threshold any more.
//
// The push summary:
//
//   - A failed push sends no mail of its own.
//     The prime's dobby, the one wired with Deps.PushSummary.Ledger, reads each tick what is owed to origin:
//     the push ledger's owed entries, every run of the hub whose driver waits on the network,
//     and the catch-up of its own and of every live beam dobby while it waits on origin.
//     Only an anchor change stops the read.
//   - The owed period starts at the earliest thing owed and lasts while anything is owed,
//     and once a notice went out only while something is owed past the threshold.
//     Each thing owed is measured by its own time, so a branch pushed soon is never listed on a board that always owes.
//     A wake restarts the threshold so pushers catch up, unless a push is refused or two thresholds were spent awake.
//     Once something has been owed for PushSummaryDeps.Threshold,
//     a notice lists all that has and that the period has not listed yet.
//     It gives each branch with the time it became owed, its minutes and why its pusher does not push it:
//     a refused one with its way forward,
//     a gone worktree, the reason the push ledger records, the last failure of a push or its pusher or no attempt yet,
//     the board's naming the board sync as its way forward.
//     It also lists each waiting run with its producer, and each catch-up waiting on origin with its minutes.
//     It says lym retries by itself only when every branch it lists is retried; otherwise each other branch needs its step.
//     Each thing owed is listed once while it stays owed past the threshold.
//   - An entry holding only held records, dropped landings or owed hand-overs is listed as held.
//     It opens and holds no period, so it does not block the all-clear.
//   - Once nothing is owed past the threshold after a summary, one notice says so, and the period ends.
//     What is still owed for a shorter time opens the next one.
//   - A failed post is tried again on the next tick and logged once per episode.

package dobbyengine

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/pushledger"
)

// PushSummaryDeps are the reads of the push summary; a nil Ledger posts nothing.
type PushSummaryDeps struct {
	// Ledger lists the hub's push ledger entries.
	Ledger func() (map[pushledger.Key]pushledger.Entry, error)
	// Refused returns the way forward of the refused push standing on the target of key, and whether one stands.
	// A nil Refused reads no target as refused.
	Refused func(key pushledger.Key, entry pushledger.Entry) (wayForward string, refused bool, err error)
	// Waits lists every run of the hub whose driver waits on the network, with Slug, WaitProducer and WaitSince filled.
	// A nil Waits lists none.
	Waits func() ([]RunView, error)
	// BeamCatchUpWaits lists the catch-up from origin each live beam dobby of the hub waits on, keyed by beam slug.
	// A nil BeamCatchUpWaits lists none.
	BeamCatchUpWaits func() (map[string]CatchUpWait, error)
	// Threshold reads how long something stays owed before the summary reports it.
	// A wake of the machine starts that time again, unless a refused push stands or twice that time has passed awake.
	Threshold func() (time.Duration, error)
	// BoardSync is the step that pushes the board, shown as the way forward of the board's line while no pusher has tried it.
	// An empty BoardSync names no step there.
	BoardSync string
}

// pushSummary posts a summary of the pushes and network waits that have each stayed owed for the threshold.
// It lists each once while it stays owed that long.
// The threshold starts again when the machine wakes from a sleep, unless a refused push stands.
// Sleeps hold one back only while it has been owed for less than two thresholds of awake time.
// A catch-up waiting on origin, the dobby's own or a beam dobby's, counts as a network wait.
// It posts one all-clear once nothing has been owed for the threshold after such a summary.
// A failed read or post is logged once per episode and tried again on the next tick.
func (d *daemon) pushSummary(ctx context.Context, now time.Time) {
	if d.deps.PushSummary.Ledger == nil || d.deps.Notice == nil {
		return
	}
	if err := d.summarisePushes(ctx, now); err != nil {
		d.pushSummaryFailures.Fail("dobbyengine: the push summary failed and is tried again", "worktree", d.geom.WorktreeName, "error", err)
		return
	}
	d.pushSummaryFailures.Recover("dobbyengine: the push summary succeeds again", "worktree", d.geom.WorktreeName)
}

// owedItem is one push or network wait that stands owed, with its text in the summary.
type owedItem struct {
	// key names the thing owed, the same on every read and unlike the key of any other.
	key string
	// since is when it became owed, zero when that is unknown.
	since time.Time
	text  string
	// push marks an owed push, whose pusher retries it by itself where retried is set and was refused where refused is.
	push, retried, refused bool
}

// summarisePushes reads what is owed, keeps the owed period in the state record and posts the line the period calls for.
func (d *daemon) summarisePushes(ctx context.Context, now time.Time) error {
	record, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		return err
	}
	items, held, err := d.owedPushes(now)
	if err != nil {
		return err
	}
	waits, err := d.networkWaits(record, now)
	if err != nil {
		return err
	}
	items = append(items, waits...)
	period := record.PushPeriod
	if len(items) == 0 {
		return d.endPushPeriod(ctx, period, "every branch is pushed to origin and nothing waits on the network")
	}

	since := now
	refusedStands := false
	for _, item := range items {
		if !item.since.IsZero() && item.since.Before(since) {
			since = item.since
		}
		refusedStands = refusedStands || item.refused
	}
	if period == nil || since.Before(period.Since) {
		rebuilt := &PushPeriod{Since: since}
		if period != nil {
			rebuilt.Posted, rebuilt.Listed = period.Posted, period.Listed
		}
		period = rebuilt
		if err := d.recordPushPeriod(period); err != nil {
			return err
		}
	}
	threshold, err := d.deps.PushSummary.Threshold()
	if err != nil {
		return err
	}
	var past, due []owedItem
	for _, item := range items {
		began := item.since
		if began.IsZero() {
			began = period.Since
		}
		if now.Sub(began) < threshold {
			continue
		}
		past = append(past, item)
		if refusedStands || !pauserecord.WokeWithin(threshold, now, record.Sleeps) ||
			pauserecord.AwakeSince(began, now, record.Sleeps) >= 2*threshold {
			due = append(due, item)
		}
	}
	// A thing no longer owed past the threshold leaves the list, so it is listed again when it passes it anew.
	// That covers one pushed and owed again between two ticks.
	listed := slices.DeleteFunc(slices.Clone(period.Listed), func(key string) bool {
		return !slices.ContainsFunc(past, func(item owedItem) bool { return item.key == key })
	})
	if len(listed) != len(period.Listed) {
		period.Listed = listed
		if err := d.recordPushPeriod(period); err != nil {
			return err
		}
	}
	unlisted := slices.DeleteFunc(due, func(item owedItem) bool { return slices.Contains(period.Listed, item.key) })
	switch {
	case period.Posted && len(past) == 0:
		return d.endPushPeriod(ctx, period, "no branch and no network wait stands owed past the notice threshold any more")
	case len(unlisted) == 0:
		return nil
	}
	if err := d.deps.Notice(ctx, d.geom.WorktreeName+": "+pushSummaryText(unlisted, held)); err != nil {
		return err
	}
	for _, item := range unlisted {
		period.Listed = append(period.Listed, item.key)
	}
	period.Posted = true
	return d.recordPushPeriod(period)
}

// owedPushes returns each owed push of the ledger in key order, and the names of the targets the ledger only holds.
func (d *daemon) owedPushes(now time.Time) (owed []owedItem, held []string, err error) {
	entries, err := d.deps.PushSummary.Ledger()
	if err != nil {
		return nil, nil, err
	}
	for _, key := range slices.Sorted(maps.Keys(entries)) {
		entry := entries[key]
		switch {
		case entry.Owed():
			first := entry.OwedSince()
			line, retried, refused, err := d.owedLine(key, entry, first, now)
			if err != nil {
				return nil, nil, err
			}
			owed = append(owed, owedItem{key: string(key), since: first, text: line, push: true, retried: retried, refused: refused})
		case entry.HeldRecords != "" || len(entry.Dropped) > 0 || len(entry.HandOvers) > 0:
			held = append(held, targetName(key, entry))
		}
	}
	return owed, held, nil
}

// networkWaits returns each run whose driver waits on the network, then each catch-up that waits on origin.
// The catch-ups are the dobby's own, which record holds, and those of the beam dobbies.
func (d *daemon) networkWaits(record State, now time.Time) ([]owedItem, error) {
	seams := d.deps.PushSummary
	var waiting []owedItem
	if seams.Waits != nil {
		waits, err := seams.Waits()
		if err != nil {
			return nil, err
		}
		for _, wait := range waits {
			// The colon keeps the key apart from every ledger key.
			waiting = append(waiting, owedItem{key: "wait:" + wait.Slug, since: wait.WaitSince,
				text: fmt.Sprintf("%s at %s for %dm", wait.Slug, wait.WaitProducer, minutesSince(wait.WaitSince, now))})
		}
	}
	addCatchUp := func(whose string, wait CatchUpWait) {
		if wait.Reason != CatchUpWaitOrigin {
			return
		}
		began := wait.waitingSince()
		waiting = append(waiting, owedItem{key: "catch-up:" + whose, since: began,
			text: fmt.Sprintf("%s catch-up from origin for %dm", whose, minutesSince(began, now))})
	}
	if record.CatchUp != nil {
		addCatchUp("the dobby's", *record.CatchUp)
	}
	if seams.BeamCatchUpWaits != nil {
		beamCatchUps, err := seams.BeamCatchUpWaits()
		if err != nil {
			return nil, err
		}
		for _, beam := range slices.Sorted(maps.Keys(beamCatchUps)) {
			addCatchUp(beam+"'s", beamCatchUps[beam])
		}
	}
	return waiting, nil
}

// pushSummaryText words the summary of the items of due and the targets of held.
func pushSummaryText(due []owedItem, held []string) string {
	var owed, waiting []string
	everyOwedRetried := true
	for _, item := range due {
		if !item.push {
			waiting = append(waiting, item.text)
			continue
		}
		owed = append(owed, item.text)
		everyOwedRetried = everyOwedRetried && item.retried
	}
	var parts []string
	if len(owed) > 0 {
		parts = append(parts, "not yet on origin: "+strings.Join(owed, "; "))
	}
	if len(waiting) > 0 {
		parts = append(parts, "waiting on the network: "+strings.Join(waiting, "; "))
	}
	if len(held) > 0 {
		parts = append(parts, "held, until its pair goes or its commit leaves the parent: "+strings.Join(held, "; "))
	}
	if everyOwedRetried {
		parts = append(parts, "lym retries by itself, so only a refused push needs a step")
	} else {
		parts = append(parts, "lym retries only a branch whose pusher retries it, so each other one needs the step its reason names")
	}
	return strings.Join(parts, ". ")
}

// endPushPeriod ends period, nil for none, and posts allClear when the period's summary was posted.
func (d *daemon) endPushPeriod(ctx context.Context, period *PushPeriod, allClear string) error {
	if period == nil {
		return nil
	}
	if period.Posted {
		if err := d.deps.Notice(ctx, d.geom.WorktreeName+": "+allClear); err != nil {
			return err
		}
	}
	return d.recordPushPeriod(nil)
}

// recordPushPeriod writes the owed period into the state record, nil ending it.
func (d *daemon) recordPushPeriod(period *PushPeriod) error {
	return UpdateState(d.geom.StatePath, func(s *State) error {
		s.PushPeriod = period
		return nil
	})
}

// owedSinceLayout is the layout of the time an owed line gives for when its push became owed.
const owedSinceLayout = "2006-01-02 15:04 MST"

// owedLine names one owed target, since when and how long it has been owed, and why its pusher does not push it.
// That is a gone worktree, a refused push with its way forward or the reason the ledger records.
// Failing those, it is the last failure of a push or of its pusher, or that no pusher tried it yet.
// The board's no-pusher line names the board sync as its way forward when the seams carry one.
// retried reports whether its pusher retries it by itself, which is so only when it is none of these but a failure.
// refused reports whether the line names a refused push.
func (d *daemon) owedLine(key pushledger.Key, entry pushledger.Entry, first, now time.Time) (line string, retried, refused bool, err error) {
	line = fmt.Sprintf("%s, owed since %s (%dm)", targetName(key, entry), first.In(now.Location()).Format(owedSinceLayout), minutesSince(first, now))
	if len(entry.Landings) > 0 && entry.Worktree != "" {
		_, err := os.Stat(entry.Worktree)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return line + ", its worktree " + entry.Worktree + " is gone", false, false, nil
		case err != nil:
			return "", false, false, err
		}
	}
	if d.deps.PushSummary.Refused != nil {
		wayForward, stands, err := d.deps.PushSummary.Refused(key, entry)
		if err != nil {
			return "", false, false, err
		}
		if stands {
			return line + ", refused (way forward: " + wayForward + ")", false, true, nil
		}
	}
	switch {
	case entry.Declined != "":
		return line + ", not pushed: " + entry.Declined, false, false, nil
	case entry.LastFailure != "":
		return line + ", retried after its last failure: " + entry.LastFailure, true, false, nil
	case entry.LastAttempt.IsZero() && key == pushledger.BoardKey && d.deps.PushSummary.BoardSync != "":
		return line + ", no pusher has tried it yet (way forward: " + d.deps.PushSummary.BoardSync + ")", false, false, nil
	case entry.LastAttempt.IsZero():
		return line + ", no pusher has tried it yet", false, false, nil
	default:
		return line, true, false, nil
	}
}

// targetName names the branches of one push target as the summary shows them.
func targetName(key pushledger.Key, entry pushledger.Entry) string {
	switch {
	case key == pushledger.BoardKey:
		return "the board"
	case key == pushledger.LandingKey:
		return "the prime's code branch"
	case entry.Worktree == "":
		return string(key)
	default:
		return "the branches of " + filepath.Base(entry.Worktree)
	}
}

// minutesSince returns the whole minutes from at to now, zero for an unknown at.
func minutesSince(at, now time.Time) int {
	if at.IsZero() {
		return 0
	}
	return int(now.Sub(at) / time.Minute)
}
