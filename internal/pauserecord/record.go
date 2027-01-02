// record.go declares the pause record's types and constants, its locked updates, and its coverage and interval queries.

package pauserecord

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"time"

	"github.com/Knatte18/loomyard/internal/state"
)

// RecordFileName is the pause record's file name within its directory.
const RecordFileName = "record.json"

// ScopeHub is the scope of an entry that covers every pair and the prime.
const ScopeHub = "hub"

// BoltHoldCaller is the Caller of the slug entry a machine writes for one of its runs while a Bolt hold stands.
// It holds the run's processes and network calls on that machine, and that machine lifts it once the hold clears.
// An entry carrying a hold reason becomes a hold instead.
// That hold lifts on a resume naming its slug, or on the landing of a board entry it waits for.
const BoltHoldCaller = "bolt-hold"

// Retention is how long a resumed entry stays in the record.
// It lets a reader that was away across a pause still see its interval.
const Retention = 7 * 24 * time.Hour

// ResumeLine is the one line a session interrupted by a pause is given when the pause ends.
const ResumeLine = "[lym] A pause interrupted your last turn and is now over. Carry on where you stopped: rerun the tool call or fork the pause cut. If nothing was cut, end your turn."

// Geometry is what every reader of the record is handed: the record's file and the reader's own pair slug.
type Geometry struct {
	// RecordPath is the record file.
	RecordPath string
	// Slug is the reading process's own pair slug, empty in the prime and in standalone mode.
	Slug string
}

// Session is one session an entry owns.
type Session struct {
	// Strand is the reed strand name.
	Strand string `json:"strand"`
	GUID   string `json:"guid"`
	// Slug is empty for the orch.
	Slug string `json:"slug"`
	Orch bool   `json:"orch"`
	// ResumeNoticed is set once the orch's resume line has been queued.
	ResumeNoticed bool `json:"resume_noticed"`
	// LineOwed is set on a session of a resumed entry until its resume line is sent or found not to be sendable.
	// It is never set on the orch's session or on a session of a live entry.
	LineOwed bool `json:"line_owed"`
}

// Holder identifies the process of a program that pauses for its own work and lifts the pause itself.
type Holder struct {
	PID       int    `json:"pid"`
	StartTime string `json:"start_time"`
}

// Entry is one pause: its scope, its timing and the sessions it interrupted.
type Entry struct {
	// Scope is ScopeHub or the covered pair's slug.
	Scope    string    `json:"scope"`
	PausedAt time.Time `json:"paused_at"`
	GraceEnd time.Time `json:"grace_end"`
	// Caller is the pausing strand name, or EXTERNAL.
	Caller   string    `json:"caller"`
	Sessions []Session `json:"sessions"`
	// ResumedAt is zero while the entry is live.
	ResumedAt time.Time `json:"resumed_at"`
	// Machine is the machine of the hold the entry stands for, set on a BoltHoldCaller entry.
	Machine string `json:"machine,omitempty"`
	// HoldReason is set on a slug entry the orch set as a hold of the run, and says why it holds the run.
	// Such an entry stands through a resume with no slug;
	// it lifts on a resume naming the slug, or on the landing of a board entry it waits for.
	// A run whose pause was a hold is never resumed when the pause lifts.
	HoldReason string `json:"hold_reason,omitempty"`
	// HoldLift names what lifts the hold, zero on a hold that names nothing and on an entry that is no hold.
	HoldLift HoldLift `json:"hold_lift,omitzero"`
	// LymReason is set on a slug entry lym wrote on its own judgment, which no one chose, and says why lym paused the run.
	// A run such an entry alone covers counts as stalled once the pause stands;
	// a chosen pause keeps it from counting as stalled.
	LymReason string `json:"lym_reason,omitempty"`
	// Holder is the process that lifts the entry itself, nil when none is recorded.
	Holder *Holder `json:"holder,omitempty"`
}

// HoldLift names what lifts a hold.
// At most one field is set, and the zero value names nothing.
type HoldLift struct {
	// Landed is the slug of the board entry whose landing lifts the hold.
	Landed string `json:"landed,omitempty"`
	// Step is the step of the operator the hold waits for.
	Step string `json:"step,omitempty"`
	// At is the time the hold waits for.
	At time.Time `json:"at,omitzero"`
}

// Record is the whole file: at most one live entry per scope.
type Record struct {
	Live    []Entry `json:"live"`
	Resumed []Entry `json:"resumed"`
}

// Interval is a span of time, from Start to End.
type Interval struct {
	Start time.Time
	End   time.Time
}

// Coverage is what a record says about one slug.
type Coverage struct {
	// Covered reports whether a live entry covers the slug.
	Covered bool
	// Entry is the covering live entry, zero when uncovered.
	Entry Entry
	// Intervals holds every interval of every entry covering the slug, live and resumed.
	Intervals []Interval
	// Held reports whether a live entry of the slug's own scope carries BoltHoldCaller.
	// It is set even when another entry is the covering one.
	Held bool
	// HoldMachine is the Machine of the BoltHoldCaller entry that set Held, empty when none did.
	HoldMachine string
	// HoldReason is the HoldReason of a live entry covering the slug that carries one, empty when none does.
	HoldReason string
	// HoldLift is the HoldLift of the entry HoldReason comes from.
	HoldLift HoldLift
	// HoldLiftedAt is the latest resume of a retained entry covering the slug that carried a hold reason, zero when none did.
	HoldLiftedAt time.Time
	// LymReason is the covering entry's LymReason when every live entry covering the slug is one lym set on its own:
	// it carries a lym reason and no hold reason.
	// It is empty while any live entry covering the slug is one someone chose.
	LymReason string
}

// Read returns the record at path, or the empty record when the file does not exist.
func Read(path string) (Record, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Record{}, nil
	}
	if err != nil {
		return Record{}, fmt.Errorf("read pause record %s: %w", path, err)
	}
	var record Record
	if err := json.Unmarshal(data, &record); err != nil {
		return Record{}, fmt.Errorf("decode pause record %s: %w", path, err)
	}
	return record, nil
}

// Update applies mutate to the record at path under the write lock beside it.
// It drops resumed entries older than Retention before now,
// and it replaces the file atomically, keeping every key of the replaced file that the record types do not declare.
func Update(path string, now time.Time, mutate func(*Record) error) (Record, error) {
	var updated Record
	err := state.UpdateJSON(path, path+".lock", func(current Record, _ bool) (Record, error) {
		if err := mutate(&current); err != nil {
			return Record{}, err
		}
		current.Resumed = withoutExpired(current.Resumed, now)
		updated = current
		return current, nil
	})
	if err != nil {
		return Record{}, fmt.Errorf("update pause record %s: %w", path, err)
	}
	return updated, nil
}

// withoutExpired returns the entries resumed within Retention before now.
func withoutExpired(entries []Entry, now time.Time) []Entry {
	cutoff := now.Add(-Retention)
	var kept []Entry
	for _, entry := range entries {
		if !entry.ResumedAt.Before(cutoff) {
			kept = append(kept, entry)
		}
	}
	return kept
}

// covers reports whether an entry of this scope covers slug;
// an empty slug is covered by a hub entry only.
func (e Entry) covers(slug string) bool {
	return e.Scope == ScopeHub || (slug != "" && e.Scope == slug)
}

// Covering returns the oldest live entry covering slug.
func (r Record) Covering(slug string) (Entry, bool) {
	var oldest Entry
	found := false
	for _, entry := range r.Live {
		if !entry.covers(slug) {
			continue
		}
		if !found || entry.PausedAt.Before(oldest.PausedAt) {
			oldest = entry
			found = true
		}
	}
	return oldest, found
}

// LatestResumed returns the resumed entry covering slug that resumed last.
// It lets a reader that was away learn of a pause it never saw, for as long as the entry is retained.
func (r Record) LatestResumed(slug string) (Entry, bool) {
	var latest Entry
	found := false
	for _, entry := range r.Resumed {
		if entry.covers(slug) && (!found || entry.ResumedAt.After(latest.ResumedAt)) {
			latest = entry
			found = true
		}
	}
	return latest, found
}

// Owner returns the live entry whose sessions include guid.
func (r Record) Owner(guid string) (Entry, bool) {
	for _, entry := range r.Live {
		for _, session := range entry.Sessions {
			if session.GUID == guid {
				return entry, true
			}
		}
	}
	return Entry{}, false
}

// ClaimSession records session in the oldest live entry covering slug, under the record lock.
// That entry's resume gives the session its resume line.
// An uncovered slug records nothing and returns the zero entry and false.
// A covered slug returns true and the entry that owns the session after the call;
// a session a live entry already owns is recorded nowhere again, and that owning entry is returned.
func ClaimSession(path, slug string, session Session, now time.Time) (Entry, bool, error) {
	var owner Entry
	var covered bool
	_, err := Update(path, now, func(r *Record) error {
		covering, found := r.Covering(slug)
		if !found {
			return nil
		}
		covered = true
		if existing, owned := r.Owner(session.GUID); owned {
			owner = existing
			return nil
		}
		for i := range r.Live {
			if r.Live[i].Scope == covering.Scope {
				r.Live[i].Sessions = append(r.Live[i].Sessions, session)
				owner = r.Live[i]
				return nil
			}
		}
		return nil
	})
	if err != nil {
		return Entry{}, false, err
	}
	return owner, covered, nil
}

// CoverageOf returns the covering live entry for slug and the interval of every entry covering it.
// A live entry's interval runs from its pause to now, a resumed one's to its resume.
func (r Record) CoverageOf(slug string, now time.Time) Coverage {
	var coverage Coverage
	coverage.Entry, coverage.Covered = r.Covering(slug)
	lymOnly := true
	for _, entry := range r.Live {
		if slug != "" && entry.Scope == slug && entry.Caller == BoltHoldCaller {
			coverage.Held = true
			coverage.HoldMachine = entry.Machine
		}
		if entry.covers(slug) {
			coverage.Intervals = append(coverage.Intervals, Interval{Start: entry.PausedAt, End: now})
			if entry.HoldReason != "" {
				coverage.HoldReason, coverage.HoldLift = entry.HoldReason, entry.HoldLift
			}
			if entry.LymReason == "" || entry.HoldReason != "" {
				lymOnly = false
			}
		}
	}
	if coverage.Covered && lymOnly {
		coverage.LymReason = coverage.Entry.LymReason
	}
	for _, entry := range r.Resumed {
		if entry.covers(slug) {
			coverage.Intervals = append(coverage.Intervals, Interval{Start: entry.PausedAt, End: entry.ResumedAt})
			if entry.HoldReason != "" && entry.ResumedAt.After(coverage.HoldLiftedAt) {
				coverage.HoldLiftedAt = entry.ResumedAt
			}
		}
	}
	return coverage
}

// ReadCoverage reads the record at path and returns its coverage of slug at now.
func ReadCoverage(path, slug string, now time.Time) (Coverage, error) {
	record, err := Read(path)
	if err != nil {
		return Coverage{}, err
	}
	return record.CoverageOf(slug, now), nil
}

// Excluded returns the length of the union of intervals clipped to [from, to], so overlapping intervals count once.
func Excluded(intervals []Interval, from, to time.Time) time.Duration {
	var clipped []Interval
	for _, interval := range intervals {
		start, end := interval.Start, interval.End
		if start.Before(from) {
			start = from
		}
		if end.After(to) {
			end = to
		}
		if end.After(start) {
			clipped = append(clipped, Interval{Start: start, End: end})
		}
	}
	sort.Slice(clipped, func(i, j int) bool { return clipped[i].Start.Before(clipped[j].Start) })

	var total time.Duration
	var reached time.Time
	for _, interval := range clipped {
		start := interval.Start
		if start.Before(reached) {
			start = reached
		}
		if interval.End.After(start) {
			total += interval.End.Sub(start)
			reached = interval.End
		}
	}
	return total
}

// holdMachineName returns the machine of a BoltHoldCaller entry, "another machine" when the entry records none.
func holdMachineName(e Entry) string {
	if e.Machine == "" {
		return "another machine"
	}
	return e.Machine
}

// CoveredError renders the refusal for a run that an entry covers.
// The refusal names the resume that lifts the hold and the retry to make after it.
// An entry carrying BoltHoldCaller reads as an adopt's hold on its machine instead, even when it carries a hold reason:
// the refusal names no resume to run while the adopt's hold stands, since that resume is refused.
// With no hold reason the entry lifts when the adopt's hold clears;
// with one, the refusal names the reason and the resume of its slug to run after the adopt's hold clears.
// Any other entry carrying a hold reason names that reason and the resume of its slug, the one resume that lifts it.
// A hold that waits for a board entry names that entry's landing too.
func CoveredError(e Entry, slug, retry string) error {
	if e.Caller == BoltHoldCaller {
		machine := holdMachineName(e)
		if e.HoldReason != "" {
			return fmt.Errorf("pause: an adopt on machine %s holds this run since %s (held for: %s); way forward: wait for that adopt's hold to clear, "+
				"then run \"lym tender resume %s\", then %s; if machine %s has stopped, ask the operator",
				machine, e.PausedAt.Format(time.RFC3339), e.HoldReason, e.Scope, retry, machine)
		}
		return fmt.Errorf("pause: an adopt on machine %s holds this run since %s; way forward: wait for that adopt's hold to clear, "+
			"which lifts this entry at the next tick of the worktree's dobby (with no dobby running, `lym beam start` starts one), "+
			"then %s; if machine %s has stopped, ask the operator",
			machine, e.PausedAt.Format(time.RFC3339), retry, machine)
	}
	if e.HoldReason != "" {
		lift := fmt.Sprintf(`run "lym tender resume %s"`, e.Scope)
		if e.HoldLift.Landed != "" {
			lift += fmt.Sprintf(" or wait until %s has landed", e.HoldLift.Landed)
		}
		return fmt.Errorf("pause: a hold of %s has held this run since %s: %s; way forward: %s, then %s",
			e.Scope, e.PausedAt.Format(time.RFC3339), e.HoldReason, lift, retry)
	}
	pause, resume := "a hub-wide pause", `"lym tender resume"`
	if e.Scope != ScopeHub {
		pause, resume = fmt.Sprintf("the pause of %s", slug), fmt.Sprintf(`"lym tender resume %s"`, slug)
	}
	return fmt.Errorf("pause: %s has held this run since %s; way forward: run %s, then %s",
		pause, e.PausedAt.Format(time.RFC3339), resume, retry)
}
