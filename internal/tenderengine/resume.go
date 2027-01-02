// resume.go implements the resume sequence, the revive sequence beside it and the status read.

package tenderengine

import (
	"cmp"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// ResumeRequest selects which live entries a resume lifts.
type ResumeRequest struct {
	// Slug is the pair to resume; empty resumes every live entry.
	Slug string
	// Landed, when set, limits the resume of Slug to a hold that names this board entry as what lifts it.
	// Any other entry of the slug stays as it is, and the resume then lifts nothing and succeeds.
	Landed string
	// Verdict, when set, is asked first for the act rule's answer over the run.
	// Any answer but act refuses the resume with nothing lifted, a terminal wait aside:
	// a landed or cancelled run's entry is lifted, since a resume drives nothing.
	Verdict func() (runfsm.Verdict, error)
	// Clear, when set, clears the run's pause intent after the verdict and before the lift.
	// An error refuses the resume with nothing lifted.
	Clear func() error
	// IntentOf, when set, gives a resume with no slug the seams of the run of each slug entry it would lift.
	// The run's pause intent is cleared before the lift, bar one of a run another machine owns.
	// An entry whose intent cannot be cleared stays live and is reported as kept.
	IntentOf func(slug string) RunIntent
}

// ResumeReport reports what a resume lifted and how each interrupted session was handled.
type ResumeReport struct {
	// Resumed holds the scope of each entry lifted.
	Resumed []string `json:"resumed"`
	// Kept holds the slug entries a resume with no slug left live because the run's pause intent could not be cleared.
	// Each has the reason and names no strand.
	Kept []SessionNote `json:"kept"`
	// Moved holds the sessions handed to another live entry that still covers them, which get no line.
	Moved []string `json:"moved"`
	// Lines holds the strands given the resume line.
	Lines []string `json:"lines"`
	// NoLine holds the sessions given no line, each with the reason.
	NoLine []SessionNote `json:"no_line"`
	// OrchLeftToWatcher reports that a resumed entry owned the orch's session, which the orch watcher gives its line.
	OrchLeftToWatcher bool `json:"orch_left_to_watcher"`
	// Spawned holds the detached pushes and sync the lift spawned: `pair:<slug>`, `prime-records` and `board-sync`.
	Spawned []string `json:"spawned"`
	// SpawnFailed holds the spawns that failed or could not be judged, each with the reason; none fails the lift.
	SpawnFailed []SessionNote `json:"spawn_failed"`
	// TakenBy is the caller the entry a lift by identity named belongs to by now, which therefore stays live;
	// empty when no such entry stands.
	TakenBy string `json:"taken_by,omitempty"`
}

// StatusReport describes the hub's pauses: what they hold, and what runs, waits, stalls or runs stale.
type StatusReport struct {
	// Live holds the live entries.
	Live []pauserecord.Entry `json:"live"`
	// NetOps holds the network operations in flight.
	NetOps []NetOpReport `json:"net_ops"`
	// Holds holds the parent locks the covered runs hold or wait in.
	Holds holdReport `json:"holds"`
	// Sessions holds every live session of the hub's task pairs and of the prime.
	Sessions []SessionStatus `json:"sessions"`
	// Skipped holds each pair, the prime included, whose sessions were not read because it has no reed session.
	Skipped []SessionNote `json:"skipped"`
	// Stale holds the processes running a replaced binary.
	Stale StaleReport `json:"stale"`
	// Processes holds the registered run processes, the orphans among them, and the lym processes no record owns.
	Processes ProcessReport `json:"processes"`
	// Owners holds each local pair with its effective owner, and each run-held entry owned elsewhere with no local pair.
	Owners []PairOwner `json:"owners"`
	// OwnersError is the error of a failed owners reading, empty when it read.
	OwnersError string `json:"owners_error,omitempty"`
}

// PairOwner is one pair, or one run-held board entry with no local pair, with the machine that owns it.
type PairOwner struct {
	Slug string `json:"slug"`
	// Owner is the machine the entry reads as owned by, empty when no other machine owns it.
	Owner string `json:"owner"`
	// Local is true when this machine holds the pair.
	Local bool `json:"local"`
	// OwnedHere is true when no other machine owns it.
	OwnedHere bool `json:"owned_here"`
}

// SessionStatus is one live session with the state read from its run's files.
type SessionStatus struct {
	Slug   string `json:"slug"`
	Strand string `json:"strand"`
	// State is the session state's name, "unknown" when the reading failed.
	State string `json:"state"`
	// Cause says why the session is in the state, or the error of a failed reading.
	Cause string `json:"cause"`
	// Background is the kind of each outstanding task of a busy state whose cause is background, empty otherwise.
	Background []string `json:"background,omitempty"`
	// Since is when the causing line or reading happened, in RFC 3339, empty when it has no time.
	Since string `json:"since"`
	// Prime is true for a session of the prime.
	Prime bool `json:"prime"`
	// Paused is true when a live entry covers the session's slug.
	Paused bool `json:"paused"`
}

// StaleReport lists the processes running a binary that was replaced on disk.
type StaleReport struct {
	// Supported is false where the platform cannot list processes.
	Supported bool `json:"supported"`
	// Processes holds each process running a replaced lym inside the hub.
	Processes []StaleProcess `json:"processes"`
	// Error is the message of a failed process reading, empty otherwise.
	Error string `json:"error,omitempty"`
}

// StaleProcess is one process running a replaced binary.
type StaleProcess struct {
	PID       int      `json:"pid"`
	StartTime string   `json:"start_time"`
	Argv      []string `json:"argv"`
}

// Resume lifts live entries and gives each session they interrupted one line.
// Resuming nothing succeeds.
// It also gives each session it covers the line an earlier resume or lift ended without sending.
// A resume with no slug leaves every entry that carries a hold reason standing; a resume naming its slug lifts it.
// A request with Landed lifts only a hold of its slug that waits for that board entry.
// While the board's adopt hold stands, a resume leaves every bolt-hold slug entry standing.
// It replaces each other slug entry it lifts with a bolt-hold entry, bar the hold's fix task.
// A hold an adopt writes while the resume runs counts too, together with the bolt-hold entries it adds.
// A resume with no slug whose request has IntentOf leaves a slug entry added while it runs live.
func Resume(deps Deps, req ResumeRequest) (ResumeReport, error) {
	retry := fmt.Sprintf("%q", "lym tender resume "+req.Slug)
	if req.Verdict != nil {
		if err := refuseByVerdict(req.Slug, retry, req.Verdict); err != nil {
			return ResumeReport{}, err
		}
	}
	if deps.PullBolt != nil {
		if err := deps.PullBolt(); err != nil {
			return ResumeReport{}, fmt.Errorf("resume: bring the board up to date to read its adopt hold: %w; way forward: fix the cause, then run %s again", err, retry)
		}
	}
	if req.Slug != "" {
		// Judged here first so a refused slug has nothing cleared;
		// the lift judges the hold again under the record lock, where an adopt that lands meanwhile is seen.
		record, err := pauserecord.Read(deps.RecordPath)
		if err != nil {
			return ResumeReport{}, err
		}
		if !holdsForLanding(record, req) {
			return ResumeReport{}, nil
		}
		if _, err := readResumeHold(deps, record, req.Slug, retry); err != nil {
			return ResumeReport{}, err
		}
	}
	if req.Clear != nil {
		if err := clearIntent(req.Slug, retry, req.Clear); err != nil {
			return ResumeReport{}, err
		}
	}
	judgesIntents := req.Slug == "" && req.IntentOf != nil
	var liftable []pauserecord.Entry
	intentsKept := []SessionNote{}
	if judgesIntents {
		var notes []SessionNote
		var err error
		if liftable, notes, err = clearLiftedIntents(deps, req.IntentOf); err != nil {
			return ResumeReport{}, err
		}
		intentsKept = append(intentsKept, notes...)
	}
	now := deps.Now()
	report, err := liftEntries(deps, func(record *pauserecord.Record) ([]pauserecord.Entry, error) {
		if !holdsForLanding(*record, req) {
			return nil, nil
		}
		hold, err := readResumeHold(deps, *record, req.Slug, retry)
		if err != nil {
			return nil, err
		}
		var targets, kept []pauserecord.Entry
		for _, live := range record.Live {
			intentStands := judgesIntents && live.Scope != pauserecord.ScopeHub && !containsEntry(liftable, live)
			if intentStands || !resumeLifts(hold, live, req.Slug) {
				kept = append(kept, live)
				continue
			}
			targets = append(targets, live)
		}
		if len(targets) == 0 {
			if _, covered := record.Covering(req.Slug); req.Slug != "" && covered {
				return nil, fmt.Errorf("pause: %q has no pause of its own, and a hub-wide pause covers it; way forward: run \"lym tender resume\" to lift the hub pause", req.Slug)
			}
			return nil, nil
		}
		record.Live = append(kept, replacementHoldEntries(hold, targets, now)...)
		return targets, nil
	}, func(_ pauserecord.Entry, held pauserecord.Session) bool {
		return req.Slug == "" || held.Slug == req.Slug
	})
	report.Kept = intentsKept
	return report, err
}

// holdsForLanding reports whether record holds what req may lift:
// for a request with Landed, a hold of its slug that waits for that entry, and for any other, whatever it holds.
func holdsForLanding(record pauserecord.Record, req ResumeRequest) bool {
	if req.Landed == "" {
		return true
	}
	own, found := ownEntry(record, req.Slug)
	return found && own.HoldLift.Landed == req.Landed
}

// readResumeHold reads the adopt hold that a resume of slug judges against record.
func readResumeHold(deps Deps, record pauserecord.Record, slug, retry string) (BoltHoldState, error) {
	hold, err := readBoltHold(deps)
	if err != nil {
		return BoltHoldState{}, fmt.Errorf("resume: read the adopt hold of the board to decide what %s lifts: %w; way forward: fix the cause, then run %s again", retry, err, retry)
	}
	if !hold.Standing || slug == "" {
		return hold, nil
	}
	if own, found := ownEntry(record, slug); found && own.Caller == pauserecord.BoltHoldCaller {
		return BoltHoldState{}, boltHoldRefusal(slug, cmp.Or(own.Machine, hold.Machine))
	}
	return hold, nil
}

// EntryRef names one pause entry by its scope, caller and pause time.
type EntryRef struct {
	Scope    string    `json:"scope"`
	Caller   string    `json:"caller"`
	PausedAt time.Time `json:"paused_at"`
}

// refOf returns the ref that names entry.
func refOf(entry pauserecord.Entry) EntryRef {
	return EntryRef{Scope: entry.Scope, Caller: entry.Caller, PausedAt: entry.PausedAt}
}

// names reports whether entry is the one ref names.
func (ref EntryRef) names(entry pauserecord.Entry) bool {
	return entry.Scope == ref.Scope && entry.Caller == ref.Caller && entry.PausedAt.Equal(ref.PausedAt)
}

// takeFrom removes the entry ref names from the live entries of record and returns what it removed.
func (ref EntryRef) takeFrom(record *pauserecord.Record) []pauserecord.Entry {
	var taken, kept []pauserecord.Entry
	for _, live := range record.Live {
		if ref.names(live) {
			taken = append(taken, live)
		} else {
			kept = append(kept, live)
		}
	}
	record.Live = kept
	return taken
}

// Lift lifts the live entry ref names and gives the sessions it owns one resume line each.
// An entry that is no longer live, a newer entry of the same scope, and an entry another caller added match nothing;
// the call then lifts nothing and succeeds.
// The report names the caller an entry ref once named has passed to.
// An entry already lifted whose sessions are still owed their line has those lines sent.
func Lift(deps Deps, ref EntryRef) (ResumeReport, error) {
	takenBy := ""
	report, err := liftEntries(deps, func(record *pauserecord.Record) ([]pauserecord.Entry, error) {
		for _, live := range record.Live {
			if live.Scope == ref.Scope && live.PausedAt.Equal(ref.PausedAt) && live.Caller != ref.Caller {
				takenBy = live.Caller
			}
		}
		return ref.takeFrom(record), nil
	}, func(entry pauserecord.Entry, _ pauserecord.Session) bool { return ref.names(entry) })
	report.TakenBy = takenBy
	return report, err
}

// liftEntries moves the entries pick selects from the record to its resumed list under the record lock.
// Then it gives each session of a resumed entry that is owed the resume line, and that inScope accepts, that line.
// pick may refuse, which ends the lift with its error and changes nothing.
func liftEntries(deps Deps, pick func(record *pauserecord.Record) ([]pauserecord.Entry, error), inScope func(entry pauserecord.Entry, held pauserecord.Session) bool) (ResumeReport, error) {
	report := ResumeReport{Resumed: []string{}, Kept: []SessionNote{}, Moved: []string{}, Lines: []string{}, NoLine: []SessionNote{}, Spawned: []string{}, SpawnFailed: []SessionNote{}}
	now := deps.Now()
	var resumed []pauserecord.Entry
	updated, err := pauserecord.Update(deps.RecordPath, now, func(record *pauserecord.Record) error {
		targets, err := pick(record)
		if err != nil {
			return err
		}
		for _, target := range targets {
			target.ResumedAt = now
			var owned []pauserecord.Session
			for _, held := range target.Sessions {
				if moveToCoveringEntry(record, held) {
					report.Moved = append(report.Moved, held.Strand)
					continue
				}
				if held.Orch {
					report.OrchLeftToWatcher = true
				} else {
					held.LineOwed = true
				}
				owned = append(owned, held)
			}
			target.Sessions = owned
			record.Resumed = append(record.Resumed, target)
			resumed = append(resumed, target)
			report.Resumed = append(report.Resumed, target.Scope)
		}
		return nil
	})
	if err != nil {
		return report, err
	}

	sendOwedLines(deps, updated, inScope, &report)
	if len(resumed) > 0 {
		spawnOwed(deps, updated, resumed, &report)
	}
	return report, nil
}

// linesLockSuffix names, after the record's path, the lock held while owed resume lines are sent.
const linesLockSuffix = ".lines.lock"

// sendOwedLines gives each session of record's resumed entries that is owed a line, and that inScope accepts, that line.
// It records each outcome in report.
// A line that is sent or found not to be sendable is no longer owed by any resumed entry that holds its session.
// A line it could not try, or whose send was not judged, stays owed.
// Two concurrent calls give a session one line.
func sendOwedLines(deps Deps, record pauserecord.Record, inScope func(entry pauserecord.Entry, held pauserecord.Session) bool, report *ResumeReport) {
	owed := owedSessions(record, inScope)
	if len(owed) == 0 {
		return
	}
	sending, err := lock.AcquireWriteLock(deps.RecordPath + linesLockSuffix)
	if err != nil {
		reportUntriedLines(owed, fmt.Errorf("lock the sending of the resume lines: %w", err), report)
		return
	}
	defer sending.Release()
	// The holder waited for may have sent some of these lines.
	current, err := pauserecord.Read(deps.RecordPath)
	if err != nil {
		reportUntriedLines(owed, err, report)
		return
	}
	for _, held := range owedSessions(current, inScope) {
		if staysOwed := giveResumeLine(deps, held, report); !staysOwed {
			settleSessionLine(deps, current, held)
		}
	}
}

// owedSessions returns the sessions of record's resumed entries that are owed a line and that inScope accepts.
// It returns one session for each GUID.
func owedSessions(record pauserecord.Record, inScope func(entry pauserecord.Entry, held pauserecord.Session) bool) []pauserecord.Session {
	var owed []pauserecord.Session
	listed := map[string]bool{}
	for _, entry := range record.Resumed {
		for _, held := range entry.Sessions {
			if held.LineOwed && !listed[held.GUID] && inScope(entry, held) {
				listed[held.GUID] = true
				owed = append(owed, held)
			}
		}
	}
	return owed
}

// reportUntriedLines logs cause and notes in report that each session of owed got no line and is still owed one.
func reportUntriedLines(owed []pauserecord.Session, cause error, report *ResumeReport) {
	logger.Warn("tender: the owed resume lines were not sent and stay owed", "error", cause)
	for _, held := range owed {
		reason := fmt.Sprintf("not tried: %v; the line stays owed and \"lym tender resume\" sends it", cause)
		report.NoLine = append(report.NoLine, SessionNote{held.Strand, held.Slug, reason})
	}
}

// giveResumeLine sends held its resume line, records the outcome in report and reports whether the line stays owed.
func giveResumeLine(deps Deps, held pauserecord.Session, report *ResumeReport) (staysOwed bool) {
	held.LineOwed = false
	reason, claimed, staysOwed := sendResumeLine(deps, held)
	switch {
	case claimed:
		report.Moved = append(report.Moved, held.Strand)
	case reason != "":
		report.NoLine = append(report.NoLine, SessionNote{held.Strand, held.Slug, reason})
	default:
		report.Lines = append(report.Lines, held.Strand)
	}
	return staysOwed
}

// settleSessionLine marks the line of held as no longer owed in each resumed entry of record that owes it.
// A mark that cannot be written is logged and stands.
func settleSessionLine(deps Deps, record pauserecord.Record, held pauserecord.Session) {
	for _, entry := range record.Resumed {
		if !slices.ContainsFunc(entry.Sessions, func(session pauserecord.Session) bool { return session.GUID == held.GUID && session.LineOwed }) {
			continue
		}
		if err := settleOwedLine(deps, entry, held.GUID); err != nil {
			logger.Warn("tender: a handled resume line stays marked as owed, so the next resume may repeat it", "strand", held.Strand, "slug", held.Slug, "error", err)
		}
	}
}

// settleOwedLine marks the line of the session guid as no longer owed in the resumed entry that matches entry.
func settleOwedLine(deps Deps, entry pauserecord.Entry, guid string) error {
	_, err := pauserecord.Update(deps.RecordPath, deps.Now(), func(record *pauserecord.Record) error {
		for i := range record.Resumed {
			if !sameEntry(record.Resumed[i], entry) {
				continue
			}
			for j := range record.Resumed[i].Sessions {
				if session := &record.Resumed[i].Sessions[j]; session.GUID == guid {
					session.LineOwed = false
				}
			}
		}
		return nil
	})
	return err
}

// spawnOwed spawns the pushes and the board sync that the lift uncovers.
// It records each spawn in report.
// A pair is pushed when a lifted entry covered it and no live entry of record still covers it.
// It is pushed only when no other machine owns it, it holds commits origin lacks, and the hub still holds it;
// a pair that is gone had its owed push go with it.
// An owners reading that fails spawns no pair push, since an owner it cannot read may be another machine.
// A failed spawn is recorded in report and never fails the lift; a spawn skipped on purpose records nothing.
func spawnOwed(deps Deps, record pauserecord.Record, lifted []pauserecord.Entry, report *ResumeReport) {
	var slugs []string
	if deps.PushPair != nil {
		slugs = pairsToPush(deps, record, lifted, report)
	}
	for _, slug := range slugs {
		recordSpawn(report, "pair:"+slug, slug, deps.PushPair(slug))
	}
	if deps.PushPrimeRecords != nil {
		recordSpawn(report, "prime-records", "", deps.PushPrimeRecords())
	}
	if deps.SyncBoardIfOwed != nil {
		recordSpawn(report, "board-sync", "", deps.SyncBoardIfOwed())
	}
}

// pairsToPush returns the slugs of the hub's pairs that a lifted entry covered and that nothing still holds back.
// They come in deps.Pairs order.
// An owners error is recorded in report and returns no pair.
func pairsToPush(deps Deps, record pauserecord.Record, lifted []pauserecord.Entry, report *ResumeReport) []string {
	var owners []PairOwner
	if deps.Owners != nil {
		var err error
		if owners, err = deps.Owners(); err != nil {
			report.SpawnFailed = append(report.SpawnFailed, SessionNote{Strand: "pair-pushes", Reason: "the owners reading failed: " + err.Error()})
			return nil
		}
	}
	var slugs []string
	for _, pair := range deps.Pairs {
		slug := pair.Slug()
		if !slices.ContainsFunc(lifted, func(entry pauserecord.Entry) bool { return entry.Scope == pauserecord.ScopeHub || entry.Scope == slug }) {
			continue
		}
		if _, stillCovered := record.Covering(slug); stillCovered {
			continue
		}
		if slices.ContainsFunc(owners, func(owner PairOwner) bool { return owner.Slug == slug && owner.Local && !owner.OwnedHere }) {
			continue
		}
		if deps.PushOwed != nil {
			owed, err := deps.PushOwed(slug)
			if err != nil {
				report.SpawnFailed = append(report.SpawnFailed, SessionNote{Strand: "pair:" + slug, Slug: slug, Reason: "reading what the pair owes failed: " + err.Error()})
				continue
			}
			if !owed {
				continue
			}
		}
		slugs = append(slugs, slug)
	}
	return slugs
}

// ErrSpawnSkipped is what a push seam returns when it starts no pusher on purpose, leaving the push to a later tick.
// A lift lists such a spawn neither as spawned nor as failed.
var ErrSpawnSkipped = errors.New("tenderengine: the push is left to a later tick")

// recordSpawn adds name to report.Spawned when err is nil, and otherwise a note carrying err under report.SpawnFailed.
// An err that is ErrSpawnSkipped records nothing.
func recordSpawn(report *ResumeReport, name, slug string, err error) {
	if errors.Is(err, ErrSpawnSkipped) {
		return
	}
	if err != nil {
		report.SpawnFailed = append(report.SpawnFailed, SessionNote{Strand: name, Slug: slug, Reason: err.Error()})
		return
	}
	report.Spawned = append(report.Spawned, name)
}

// moveToCoveringEntry hands held to the oldest live entry of record that covers its pair, and reports whether one did.
func moveToCoveringEntry(record *pauserecord.Record, held pauserecord.Session) bool {
	cover, covered := record.Covering(held.Slug)
	if !covered {
		return false
	}
	for i := range record.Live {
		if sameEntry(record.Live[i], cover) {
			record.Live[i].Sessions = append(record.Live[i].Sessions, held)
			return true
		}
	}
	return false
}

// sendResumeLine gives held the resume line and returns why it did not, empty when it did.
// A prime session has the empty slug.
//
// claimed is true, and reason empty, when a live pause entry added after the entries were lifted refuses the send
// and takes the session into that entry.
// The later resume of that entry then gives the session its line.
// A send refused by a pause that has since ended is made once more, and never a third time.
//
// staysOwed is true when the send was not judged: the liveness reading or the claim failed,
// or a second pause that has since ended held the send.
func sendResumeLine(deps Deps, held pauserecord.Session) (reason string, claimed, staysOwed bool) {
	pair := resumePair(deps, held.Slug)
	if pair == nil {
		return "the pair is gone", false, false
	}
	live, err := pair.Live(held.GUID)
	if err != nil {
		return "liveness reading failed: " + err.Error(), false, true
	}
	if !live {
		return "the strand is not live", false, false
	}
	err = pair.Send(held.GUID, pauserecord.ResumeLine)
	var paused *shuttleengine.PausedError
	if !errors.As(err, &paused) {
		return sendFailureReason(err), false, false
	}
	owned, reason := claimPausedSession(deps, paused, held)
	if owned || reason != "" {
		return reason, owned, !owned
	}
	err = pair.Send(held.GUID, pauserecord.ResumeLine)
	if !errors.As(err, &paused) {
		return sendFailureReason(err), false, false
	}
	owned, reason = claimPausedSession(deps, paused, held)
	if !owned && reason == "" {
		reason = "the send was held by a pause that has since ended and a second one"
	}
	return reason, owned, !owned
}

// resumePair returns the pair that holds sessions of slug, deps.Prime for the empty slug, and nil when there is none.
func resumePair(deps Deps, slug string) Pair {
	if slug == "" {
		return deps.Prime
	}
	for _, candidate := range deps.Pairs {
		if candidate.Slug() == slug {
			return candidate
		}
	}
	return nil
}

// claimPausedSession records held in the live entry covering paused.Slug.
// It reports owned when that entry owns the session after the call;
// reason is empty unless the claim failed, and then names the failure.
func claimPausedSession(deps Deps, paused *shuttleengine.PausedError, held pauserecord.Session) (owned bool, reason string) {
	_, covered, err := pauserecord.ClaimSession(deps.RecordPath, paused.Slug, held, deps.Now())
	if err != nil {
		return false, "the send was held by a pause and the claim failed: " + err.Error()
	}
	return covered, ""
}

// sendFailureReason names why a send of the resume line failed, empty for a send that landed (a nil err).
func sendFailureReason(err error) string {
	var busy *shuttleengine.SessionBusyError
	switch {
	case err == nil:
		return ""
	case errors.As(err, &busy):
		return busy.Reason
	default:
		return "the send failed: " + err.Error()
	}
}

// ReviveLine is the line sent into a session stalled on an API error.
const ReviveLine = "[lym] Your last turn stopped on an API error. Carry on where you stopped: rerun the tool call that failed. If nothing was cut, end your turn."

// Orch results a revive reports.
const (
	orchInjected = "injected"
	orchPending  = "pending"
	orchPaused   = "paused"
	orchSkipped  = "skipped"
)

// ReviveRequest selects the sessions a revive covers: one pair by slug, or the whole hub when Slug is empty.
type ReviveRequest struct {
	// Slug is the pair to revive; empty covers the whole hub.
	Slug string
}

// ReviveReport is the outcome of one revive, sorted by what became of each session.
type ReviveReport struct {
	// Sent holds the strands given the line, with a turn start seen after it.
	Sent []string `json:"sent"`
	// SentNoTurnStart holds the strands whose line landed with no turn start seen within the wait.
	SentNoTurnStart []string `json:"sent_no_turn_start"`
	// NotLanded holds the sessions whose line did not land, each with the reason.
	NotLanded []SessionNote `json:"not_landed"`
	// Paused holds the sessions a live entry covers, which resume gives their line.
	Paused []SessionNote `json:"paused"`
	// Skipped holds the sessions that did not read stalled on an API error, each with the state read.
	// It also holds each pair in scope with no reed session, with no strand named.
	Skipped []SessionNote `json:"skipped"`
	// Refused holds the sessions whose state reading or guarded send was refused, each with the reason.
	Refused []SessionNote `json:"refused"`
	// Stopped holds each session of the lists above that stands stopped with no live entry covering it.
	// Each names why it got no line and the way out.
	Stopped []StoppedSession `json:"stopped"`
	// Orchs holds the result for each orch of the hub that records a strand; empty for a pair revive.
	Orchs []OrchRevive `json:"orchs,omitempty"`
}

// OrchRevive says what became of one orch's carry-on line.
type OrchRevive struct {
	// Strand is the orch strand the result is about.
	Strand string `json:"strand"`
	// Result is injected, pending, paused or skipped.
	Result string `json:"result"`
	// InjectID is the id of the creel inject an injected result made.
	InjectID int64 `json:"inject_id,omitempty"`
	// Reason is the state read for a skipped orch.
	Reason string `json:"reason,omitempty"`
}

// Revive gives ReviveLine to each live session stalled on an API error, across the whole hub or one pair.
// The whole-hub scope also injects the line into each orch when that orch is stalled the same way;
// it does so only when no hub entry is live and no earlier revive inject of tender's to it still waits for its outcome.
// A session a live entry covers is left to resume, and no send is retried.
func Revive(deps Deps, req ReviveRequest) (ReviveReport, error) {
	report := ReviveReport{
		Sent: []string{}, SentNoTurnStart: []string{}, NotLanded: []SessionNote{}, Paused: []SessionNote{}, Skipped: []SessionNote{}, Refused: []SessionNote{},
		Stopped: []StoppedSession{},
	}
	scope := pauserecord.ScopeHub
	if req.Slug != "" {
		scope = req.Slug
	}
	sessions, noSession, err := coveredSessions(deps, scope)
	if err != nil {
		return report, err
	}
	report.Skipped = append(report.Skipped, noSession...)
	for _, s := range sessions {
		if err := reviveSession(deps, s, &report); err != nil {
			return report, err
		}
	}
	if scope != pauserecord.ScopeHub {
		return report, nil
	}
	report.Orchs, err = reviveOrch(deps)
	return report, err
}

// reviveSession gives s the revive line when it reads idle-stalled with cause api-error and no live entry covers it.
// It records the outcome in report.
// A pause added during the send waits for it and then finds the session's state as the send left it.
// Every refusal of the session is a note in report.
func reviveSession(deps Deps, s session, report *ReviveReport) error {
	state, err := s.pair.State(s.GUID)
	if err != nil {
		report.Refused = append(report.Refused, SessionNote{s.Strand, s.Slug, "state reading failed: " + err.Error()})
		return nil
	}
	if !stalledOnAPIError(state) {
		report.Skipped = append(report.Skipped, SessionNote{s.Strand, s.Slug, describeState(state)})
		stop, stopped, err := skippedStop(deps, s, state)
		if stopped {
			report.Stopped = append(report.Stopped, stop)
		}
		return err
	}
	var (
		covered     bool
		turnStarted bool
		sendErr     error
	)
	_, err = pauserecord.Update(deps.RecordPath, deps.Now(), func(record *pauserecord.Record) error {
		if _, covered = record.Covering(s.Slug); covered {
			return nil
		}
		turnStarted, sendErr = s.pair.SendConditioned(s.GUID, ReviveLine, shuttleengine.SendCondition{State: shuttleengine.SessionIdleStalled, Cause: shuttleengine.SessionCauseAPIError})
		return nil
	})
	if err != nil {
		return err
	}
	var busy *shuttleengine.SessionBusyError
	switch {
	case covered:
		report.Paused = append(report.Paused, SessionNote{s.Strand, s.Slug, "a live pause entry covers it; resume gives it its line"})
	case sendErr == nil && turnStarted:
		report.Sent = append(report.Sent, s.Strand)
	case sendErr == nil:
		report.SentNoTurnStart = append(report.SentNoTurnStart, s.Strand)
	case errors.Is(sendErr, shuttleengine.ErrSubmissionNotLanded):
		report.NotLanded = append(report.NotLanded, SessionNote{s.Strand, s.Slug, sendErr.Error()})
		report.Stopped = append(report.Stopped, sendStop(s, sendErr.Error(), sendErr))
	case errors.Is(sendErr, shuttleengine.ErrSendConditionUnmet):
		report.Skipped = append(report.Skipped, SessionNote{s.Strand, s.Slug, "the session changed state before the send"})
	case errors.As(sendErr, &busy):
		report.Refused = append(report.Refused, SessionNote{s.Strand, s.Slug, busy.Reason})
		report.Stopped = append(report.Stopped, sendStop(s, busy.Reason, sendErr))
	default:
		report.Refused = append(report.Refused, SessionNote{s.Strand, s.Slug, sendErr.Error()})
		report.Stopped = append(report.Stopped, sendStop(s, sendErr.Error(), sendErr))
	}
	return nil
}

// reviveOrch injects the carry-on line into each orch that reads stalled on an API error;
// it does so only when no hub entry is live and no revive inject of tender's to the orch still waits for its outcome.
// Two concurrent revives inject at most once per orch.
// It returns nothing for a hub with no orch recording a strand, and reads no other prime session.
func reviveOrch(deps Deps) ([]OrchRevive, error) {
	if deps.Orchs == nil {
		return nil, nil
	}
	orchs, err := deps.Orchs()
	if err != nil {
		return nil, fmt.Errorf("revive: list the orchs: %w", err)
	}
	var revives []OrchRevive
	for _, orch := range orchs {
		if orch.Pair == nil || orch.Strand == "" {
			continue
		}
		revive, err := reviveOneOrch(deps, orch)
		if err != nil {
			return revives, err
		}
		revives = append(revives, revive)
	}
	return revives, nil
}

// reviveOneOrch reports what became of one orch's carry-on line.
func reviveOneOrch(deps Deps, orch Orch) (OrchRevive, error) {
	state, err := orch.Pair.State(orch.Strand)
	if err != nil {
		return OrchRevive{}, fmt.Errorf("revive: read the orch's state (%s): %w", orch.Name, err)
	}
	if !stalledOnAPIError(state) {
		return OrchRevive{Strand: orch.Name, Result: orchSkipped, Reason: describeState(state)}, nil
	}
	var (
		revive    OrchRevive
		reviveErr error
	)
	_, err = pauserecord.Update(deps.RecordPath, deps.Now(), func(record *pauserecord.Record) error {
		if slices.ContainsFunc(record.Live, func(entry pauserecord.Entry) bool { return entry.Scope == pauserecord.ScopeHub }) {
			revive = OrchRevive{Strand: orch.Name, Result: orchPaused}
			return nil
		}
		pending, err := orch.RevivePending()
		if err != nil {
			reviveErr = fmt.Errorf("revive: look up the orch's revive inject (%s): %w", orch.Name, err)
			return nil
		}
		if pending {
			revive = OrchRevive{Strand: orch.Name, Result: orchPending}
			return nil
		}
		id, err := orch.InjectRevive(ReviveLine)
		if err != nil {
			reviveErr = fmt.Errorf("revive: inject the orch's carry-on line (%s): %w", orch.Name, err)
			return nil
		}
		revive = OrchRevive{Strand: orch.Name, Result: orchInjected, InjectID: id}
		return nil
	})
	if err != nil {
		return OrchRevive{}, err
	}
	return revive, reviveErr
}

// stalledOnAPIError reports whether state is idle-stalled with cause api-error.
func stalledOnAPIError(state shuttleengine.SessionState) bool {
	return state.Name == shuttleengine.SessionIdleStalled && state.Cause == shuttleengine.SessionCauseAPIError
}

// describeState renders state as its name and cause.
func describeState(state shuttleengine.SessionState) string {
	return fmt.Sprintf("%s (%s)", state.Name, state.Cause)
}

// Status changes nothing.
// It reports the live entries, the holds, and every live session's state.
// It reports the processes running a replaced binary and the processes registered to runs, with the orphans among them.
// It reports the owners of the pairs.
// A failed state, process or owners reading is reported inside its own part and leaves the rest of the report intact.
func Status(deps Deps) (StatusReport, error) {
	record, err := pauserecord.Read(deps.RecordPath)
	if err != nil {
		return StatusReport{}, err
	}
	report := StatusReport{Live: append([]pauserecord.Entry{}, record.Live...), Stale: StaleReport{Supported: true, Processes: []StaleProcess{}}, Processes: ProcessReport{Owned: []OwnedProcess{}, Unregistered: []StaleProcess{}, UnregisteredSupported: true}, Owners: []PairOwner{}}
	if report.Sessions, report.Skipped, err = sessionStatuses(deps, record); err != nil {
		return report, err
	}
	if deps.Owners != nil {
		owners, err := deps.Owners()
		if err != nil {
			report.OwnersError = err.Error()
		} else {
			report.Owners = append(report.Owners, owners...)
		}
	}
	var (
		processes    []proc.Process
		processesErr error
	)
	if deps.Processes != nil {
		processes, processesErr = deps.Processes()
		switch {
		case errors.Is(processesErr, errors.ErrUnsupported):
			report.Stale.Supported = false
		case processesErr != nil:
			report.Stale.Error = processesErr.Error()
		default:
			report.Stale.Processes = staleProcesses(processes, deps.HubPath, deps.Executable)
		}
	}
	report.Processes = readProcesses(deps, processes, processesErr)
	if report.NetOps, err = netOpReports(deps, func(string) bool { return true }); err != nil {
		return report, err
	}
	report.Holds, err = readHolds(deps, record)
	return report, err
}

// sessionStatuses lists every live session of every task pair and then of the prime, each with its state.
// A session whose state reading fails is listed with the state "unknown" and the error as its cause.
// A pair with no reed session lists no session; it is returned in skipped instead.
func sessionStatuses(deps Deps, record pauserecord.Record) (statuses []SessionStatus, skipped []SessionNote, err error) {
	// scope is one pair whose sessions are listed; prime is true for the prime.
	type scope struct {
		pair  Pair
		prime bool
	}
	var scopes []scope
	for _, pair := range deps.Pairs {
		scopes = append(scopes, scope{pair: pair})
	}
	if deps.Prime != nil {
		scopes = append(scopes, scope{pair: deps.Prime, prime: true})
	}
	statuses, skipped = []SessionStatus{}, []SessionNote{}
	for _, covered := range scopes {
		sessions, err := covered.pair.Sessions()
		if errors.Is(err, reedengine.ErrNoSession) {
			skipped = append(skipped, noReedSessionNote(covered.pair.Slug(), err))
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		for _, session := range sessions {
			_, paused := record.Covering(session.Slug)
			status := SessionStatus{Slug: session.Slug, Strand: session.Strand, Prime: covered.prime, Paused: paused}
			state, err := covered.pair.State(session.GUID)
			if err != nil {
				status.State, status.Cause = string(shuttleengine.SessionUnknown), err.Error()
			} else {
				status.State, status.Cause = string(state.Name), state.Cause
				if !state.Since.IsZero() {
					status.Since = state.Since.UTC().Format(time.RFC3339)
				}
				for _, task := range state.Outstanding {
					status.Background = append(status.Background, string(task.Kind))
				}
			}
			statuses = append(statuses, status)
		}
	}
	return statuses, skipped, nil
}

// deletedSuffix is what the kernel appends to an exe or cwd link whose target was removed.
const deletedSuffix = " (deleted)"

// staleProcesses keeps each process whose exe is a deleted file named as executable.
// Its cwd must be hubPath or inside it, a deleted working directory included.
// An empty executable keeps nothing.
func staleProcesses(processes []proc.Process, hubPath, executable string) []StaleProcess {
	stale := []StaleProcess{}
	if executable == "" {
		return stale
	}
	wantName := filepath.Base(strings.TrimSuffix(executable, deletedSuffix))
	for _, process := range processes {
		exe, deleted := strings.CutSuffix(process.Exe, deletedSuffix)
		if !deleted || filepath.Base(exe) != wantName {
			continue
		}
		relative, err := filepath.Rel(hubPath, strings.TrimSuffix(process.Cwd, deletedSuffix))
		if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			continue
		}
		stale = append(stale, StaleProcess{PID: process.PID, StartTime: process.StartTime, Argv: process.Argv})
	}
	return stale
}
