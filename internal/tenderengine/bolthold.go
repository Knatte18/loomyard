// bolthold.go settles one dobby's runs against the adopt hold a Bolt records.
// It works through the pause record's bolt-hold entries.

package tenderengine

import (
	"errors"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/pauserecord"
)

// BoltHoldState is what the local Bolt records about the hub's adopt hold.
type BoltHoldState struct {
	// Standing is true while a hold stands.
	Standing bool
	// Machine is the machine that wrote the hold.
	Machine string
	// FixTask is the slug of the fix task an adopt-fix hold stands over, empty when the hold covers every slug.
	FixTask string
}

// BoltHoldRequest names what one dobby settles against the hold.
type BoltHoldRequest struct {
	// Machine is the hold's machine, recorded on each bolt-hold entry written.
	Machine string
	// Standing is true while the hold stands.
	// Once false, every bolt-hold entry of Scope is lifted, bar one carrying a hold reason, which becomes a hold entry.
	Standing bool
	// Hold lists the slugs the hold holds: those the act rule answers wait with reason held for.
	Hold []string
	// Scope lists every slug the caller drives, the only slugs whose entries are written or lifted.
	Scope []string
	// Grace is the grace a written entry's pause waits for busy sessions and network operations.
	Grace time.Duration
	// HoldsParentLock, when set, reports whether a slug's run holds its parent lock.
	// A slug that does gets no entry and has its bolt-hold entry lifted,
	// so the gate does not hold its step in flight while the act rule still starts no producer for it.
	// An entry carrying a hold reason becomes a hold entry instead.
	// A nil seam reads no slug as holding its lock.
	HoldsParentLock func(slug string) (bool, error)
}

// BoltHoldReport lists what SyncBoltHold changed.
type BoltHoldReport struct {
	// Written holds the slugs given a bolt-hold entry, or whose entry was rewritten to record the hold's machine.
	Written []string `json:"written"`
	// Dropped holds the slugs whose bolt-hold entry was lifted.
	Dropped []string `json:"dropped"`
	// Holds holds the slugs whose bolt-hold entry carried a hold reason and so became a hold entry instead of lifting.
	Holds []string `json:"holds"`
}

// boltHoldSuccessorCaller is the Caller of the hold entry that a bolt-hold entry carrying a hold reason becomes.
// The entry changes once the adopt's hold clears.
// The dobby that settles the hold then owns the entry, which only a resume naming its slug lifts.
const boltHoldSuccessorCaller = "dobby"

// SyncBoltHold brings the bolt-hold entries of req.Scope in line with the hold.
// While the hold stands, each slug of req.Hold with no live entry of its own scope gets a bolt-hold entry through Pause,
// so its sessions and network calls are held.
// Each bolt-hold entry of a Scope slug that left Hold, or holds its parent lock, is lifted;
// so is every one once the hold stands no longer.
// A bolt-hold entry that records another machine than req.Machine is replaced by one that records req.Machine.
// One carrying a hold reason is instead rewritten in place to record req.Machine.
// The rewrite keeps its pause time, sessions and reason.
// A bolt-hold entry that carries a hold reason is never lifted: it becomes a hold entry, its sessions still held,
// so the run stays held until a resume names its slug.
// Only bolt-hold entries are written or lifted, so an operator's hub entry or slug entry stands.
// A failed read or write for one slug is joined into the returned error and leaves that slug's entries as they are.
func SyncBoltHold(deps Deps, req BoltHoldRequest) (BoltHoldReport, error) {
	report := BoltHoldReport{Written: []string{}, Dropped: []string{}, Holds: []string{}}
	held := make(map[string]bool, len(req.Hold))
	for _, slug := range req.Hold {
		held[slug] = true
	}
	record, err := pauserecord.Read(deps.RecordPath)
	if err != nil {
		return report, err
	}

	var failures []error
	for _, slug := range req.Scope {
		holdsLock := false
		if req.HoldsParentLock != nil {
			if holdsLock, err = req.HoldsParentLock(slug); err != nil {
				failures = append(failures, fmt.Errorf("bolt hold: read whether %s holds its parent lock: %w", slug, err))
				continue
			}
		}
		own, hasOwn := ownEntry(record, slug)
		switch {
		case req.Standing && held[slug] && !holdsLock:
			if hasOwn && !(own.Caller == pauserecord.BoltHoldCaller && own.Machine != req.Machine) {
				continue
			}
			if hasOwn && own.HoldReason != "" {
				// Lifting a hold to pause again would give its sessions resume lines, and a failed pause would lose it.
				changed, err := rewriteBoltHold(deps, own, func(entry *pauserecord.Entry) { entry.Machine = req.Machine })
				if err != nil {
					failures = append(failures, fmt.Errorf("bolt hold: move the hold of %s: %w", slug, err))
					continue
				}
				if changed {
					report.Written = append(report.Written, slug)
				}
				continue
			}
			if hasOwn {
				// The hold moved to another machine: replace the entry so the refusals name the current one.
				if _, err := Lift(deps, EntryRef{Scope: slug, Caller: pauserecord.BoltHoldCaller, PausedAt: own.PausedAt}); err != nil {
					failures = append(failures, fmt.Errorf("bolt hold: lift the entry of %s: %w", slug, err))
					continue
				}
			}
			paused, err := Pause(deps, PauseRequest{Slug: slug, Grace: req.Grace, Caller: pauserecord.BoltHoldCaller, HoldMachine: req.Machine})
			if err != nil {
				failures = append(failures, fmt.Errorf("bolt hold: hold %s: %w", slug, err))
				continue
			}
			if !paused.AlreadyPaused {
				report.Written = append(report.Written, slug)
			}
		case hasOwn && own.Caller == pauserecord.BoltHoldCaller && own.HoldReason != "":
			changed, err := rewriteBoltHold(deps, own, func(entry *pauserecord.Entry) {
				entry.Caller, entry.Machine = boltHoldSuccessorCaller, ""
			})
			if err != nil {
				failures = append(failures, fmt.Errorf("bolt hold: keep the hold of %s: %w", slug, err))
				continue
			}
			if changed {
				report.Holds = append(report.Holds, slug)
			}
		case hasOwn && own.Caller == pauserecord.BoltHoldCaller:
			lifted, err := Lift(deps, EntryRef{Scope: slug, Caller: pauserecord.BoltHoldCaller, PausedAt: own.PausedAt})
			if err != nil {
				failures = append(failures, fmt.Errorf("bolt hold: lift the entry of %s: %w", slug, err))
				continue
			}
			if len(lifted.Resumed) > 0 {
				report.Dropped = append(report.Dropped, slug)
			}
		}
	}
	return report, errors.Join(failures...)
}

// rewriteBoltHold applies change to the live bolt-hold entry own, in place under the record lock.
// It reports whether it applied the change.
// The entry stays live, so no session is given a resume line.
// An entry no longer live, or no longer a bolt-hold one, is left as it is.
func rewriteBoltHold(deps Deps, own pauserecord.Entry, change func(entry *pauserecord.Entry)) (changed bool, err error) {
	_, err = pauserecord.Update(deps.RecordPath, deps.Now(), func(record *pauserecord.Record) error {
		for i := range record.Live {
			live := &record.Live[i]
			if sameEntry(*live, own) && live.Caller == pauserecord.BoltHoldCaller {
				change(live)
				changed = true
			}
		}
		return nil
	})
	return changed && err == nil, err
}

// ownEntry returns the live entry of record whose scope is slug.
func ownEntry(record pauserecord.Record, slug string) (pauserecord.Entry, bool) {
	for _, live := range record.Live {
		if live.Scope == slug {
			return live, true
		}
	}
	return pauserecord.Entry{}, false
}

// readBoltHold returns the hold deps reads, none when the seam is unset.
func readBoltHold(deps Deps) (BoltHoldState, error) {
	if deps.BoltHold == nil {
		return BoltHoldState{}, nil
	}
	return deps.BoltHold()
}

// boltHoldRefusal returns the refusal of a resume of slug while the hold stands.
// The slug's only covering entry is a bolt-hold entry.
func boltHoldRefusal(slug, machine string) error {
	if machine == "" {
		machine = "another machine"
	}
	return fmt.Errorf("tender: %s is held by an adopt on machine %s; way forward: wait for that adopt's hold to clear, "+
		"and the worktree's dobby lifts its entry at its next tick (with no dobby running, run lym beam start); "+
		"an entry carrying a hold reason becomes a hold instead, which \"lym tender resume %s\" lifts once the adopt's hold has cleared; "+
		"if machine %s has stopped, ask the operator", slug, machine, slug, machine)
}

// replacementHoldEntries returns the bolt-hold entries that take the place of the slug entries in lifted.
// It returns none unless the hold stands.
// A hub entry and the hold's fix task get none.
func replacementHoldEntries(hold BoltHoldState, lifted []pauserecord.Entry, now time.Time) []pauserecord.Entry {
	if !hold.Standing {
		return nil
	}
	var entries []pauserecord.Entry
	for _, entry := range lifted {
		if entry.Scope == pauserecord.ScopeHub || entry.Scope == hold.FixTask {
			continue
		}
		entries = append(entries, pauserecord.Entry{
			Scope: entry.Scope, PausedAt: now, GraceEnd: now, Caller: pauserecord.BoltHoldCaller,
			Sessions: []pauserecord.Session{}, Machine: hold.Machine,
		})
	}
	return entries
}
