// state.go holds the orch module's persisted state: State, the Paths it reads, and PendingStep.
//
// State is persisted before each side effect, so that a restart resumes from it.
// Every path is told through Paths and derived nowhere here (Told-Geometry Invariant).

package orchengine

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/movedpath"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/slackengine"
	"github.com/Knatte18/loomyard/internal/state"
)

// Paths holds the absolute paths orch operates on, filled by the caller.
type Paths struct {
	Dir              string // Directory holding every orch file.
	StatePath        string // Persisted State JSON.
	StateLockPath    string // Advisory lock guarding StatePath.
	WatchLockPath    string // Lock held for the watcher's life.
	StartLockPath    string // Lock serializing `start`.
	StopLockPath     string // Lock held while the worktree's orch and dobby are being stopped.
	CycleRequestPath string // Marker file a `refresh` or `distill` request writes.
	ResumeMarkPath   string // Mark that the session-start hook delivered the resume pointer.
	HandoffsDir      string // One timestamped handoff file per cycle.
	WatchLogPath     string // Detached watcher's stdout and stderr.

	RolePath         string // Role file rendered from the orch role before every delivery.
	NoteTemplatePath string // Note template file rendered before every note request.

	// Away is the hub's record of the orchs the operator is away from.
	// A record with no path leaves the pointers without the line that says where the operator is.
	Away slackengine.AwayRecord
	// CreelName is the orch's creel name, by which Away knows it.
	CreelName string
}

// PendingStep is one post or inject to creel, persisted before it is sent.
type PendingStep struct {
	// Mail is true for a post of Text as mail and false for an inject.
	Mail bool `json:"mail"`
	// Command and Argument name a command inject; both are empty for mail and for a text inject.
	Command  string `json:"command"`
	Argument string `json:"argument"`
	// Text is the mail body or the text inject's line; empty for a command inject.
	Text string `json:"text"`
	// PersistedAt is when the step was persisted; nothing creel journaled for the step is older.
	PersistedAt time.Time `json:"persisted_at"`
	// ID is the id creel answered for the call that sent the step; zero until it answered.
	ID int64 `json:"id"`
}

// Phase is a step of a cycle: a phase of the clear cycle, or the compact cycle's one non-idle phase.
type Phase string

// The cycle phases.
const (
	PhaseIdle             Phase = "idle"
	PhaseHandoffRequested Phase = "handoff-requested"
	PhaseClearing         Phase = "clearing"
	PhaseResuming         Phase = "resuming"
	PhaseCompacting       Phase = "compacting"
)

// The triggers that start a cycle, recorded in State.CycleTrigger.
const (
	TriggerSoft      = "soft"      // The context reading passed the soft threshold at a natural break.
	TriggerHard      = "hard"      // The context reading reached the hard cap.
	TriggerRequested = "requested" // An operator or session asked for a cycle.
)

// Refusal is where the newest refusal mailed to the orch during the note phase stands:
// that of a `defer` reply to a cycle that cannot be declined, or that of a handoff over the size limit.
type Refusal string

// The standings of a refusal.
const (
	// RefusalNone means no refusal is owed or outstanding.
	RefusalNone Refusal = ""
	// RefusalOwed means a `defer` was read and its refusal is not yet posted.
	RefusalOwed Refusal = "owed"
	// RefusalSent means the refusal was handed to creel.
	RefusalSent Refusal = "sent"
)

// State is the persisted orch record.
type State struct {
	Strand string `json:"strand"` // Guid of the orch strand.

	// SessionID is the provider session id of the session Strand runs:
	// set at every fresh launch and kept current after it;
	// cleared when start binds another live strand.
	// It is optional on read: a state file an older binary wrote decodes with it empty.
	SessionID string `json:"session_id"`
	// RunDir is the shuttle run directory of the launch that started Strand.
	// Its record names the account the session runs under.
	// It is set at every launch, and a resume of SessionID must name it to stay on that account.
	// It is empty when start bound a live strand it did not launch, and in a state file an older binary wrote.
	RunDir string `json:"run_dir"`
	// ExitRelaunch is true when the session Strand runs is an exit relaunch:
	// launched after the session before it ended in its pane, or by a watcher restart that replaced such a session.
	// A watcher restart of such a session joins the exit note to a fresh launch's prompt and keeps the mark.
	// An orch whose resume the session refuses at its first turn end so still tells the operator how to end the beam and hub.
	// Every other launch or bind clears it, as does a new session on the same strand.
	// A state file an older binary wrote decodes with it false.
	ExitRelaunch bool `json:"exit_relaunch"`

	Phase             Phase     `json:"phase"`               // Persisted cycle phase.
	PhaseEnteredAt    time.Time `json:"phase_entered_at"`    // When the phase was entered.
	PhaseEventsOffset int64     `json:"phase_events_offset"` // Events-file position the phase's events count from.
	PhaseInjected     bool      `json:"phase_injected"`      // Whether the phase's step was sent and its inject typed.
	// CompactSendingAt is the newest sending record of the compacting phase's typed `/compact`;
	// zero before it was typed and outside the phase.
	// A turn end read after it with no compaction boundary found means the compact ended without completing.
	CompactSendingAt time.Time `json:"compact_sending_at"`

	// Pending is the step persisted to send to the orch and not yet settled; nil when none.
	// Its ID is zero from the moment it is persisted until creel answers the call that sent it.
	Pending *PendingStep `json:"pending_step"`
	// RequestID is the id creel gave the newest mail asking for the note: the note request, or a refusal posted after it.
	// It is zero while none was posted.
	// Only a reply to this id is acted on.
	RequestID int64 `json:"request_id"`
	// RequestReadAt is when the orch read the cycle's note request; zero while it is unread or none was posted.
	// The handoff timeout counts from it.
	// The refusal of a `defer` does not move it; after the refusal of a handoff's size it is when the orch read that refusal.
	RequestReadAt time.Time `json:"request_read_at"`
	// Refusal is where the newest refusal of the handoff-requested phase stands.
	// Its key names a defer alone, since a state file an older binary wrote holds the refusal under that key.
	Refusal Refusal `json:"defer_refusal"`
	// HandoffRefused is true once the cycle refused a handoff for its size, so the next one is taken whatever its size.
	HandoffRefused bool `json:"handoff_refused"`

	PendingHandoff string `json:"pending_handoff"` // Handoff path the handoff-requested phase asked for.
	PendingResume  string `json:"pending_resume"`  // Resume prompt rendered for PendingHandoff; the away state is added when it is typed.
	LastHandoff    string `json:"last_handoff"`    // Last completed handoff.

	LastInjectionOffset int64 `json:"last_injection_offset"` // Events position read through at the last return to idle.
	LastContextTokens   int   `json:"last_context_tokens"`   // Latest context reading.
	LastContextKnown    bool  `json:"last_context_known"`    // Whether LastContextTokens is a real reading.

	// ReadingTurnEnd is the turn end the current reading was taken through.
	// It is nil when none.
	ReadingTurnEnd *shuttleengine.Event `json:"reading_turn_end"`

	CycleCount      int    `json:"cycle_count"`       // Cycles that reached /clear, plus compactions that completed.
	LastAbortReason string `json:"last_abort_reason"` // Why the last cycle aborted.
	// RestAfterAbort is true when a compact cycle aborted on a compact that never completed, and no cycle has started since.
	// No turn end may follow such an abort, so a pending request starts without one.
	RestAfterAbort bool `json:"rest_after_abort"`
	// Stuck is the stall reason creel last reported for the pending inject, or the creel failure holding the cycle;
	// empty while neither stands.
	Stuck string `json:"stuck"`
	// StuckByCreel is true when Stuck is a creel failure rather than a stall reason;
	// a tick whose creel calls all succeed clears both.
	StuckByCreel bool `json:"stuck_by_creel"`
	// FreshLaunchFailure is the error text of a withdraw or release `start` made around a fresh launch that failed;
	// empty when none did.
	// While it is set, both are retried on every tick and nothing is posted or queued.
	FreshLaunchFailure string `json:"fresh_launch_failure"`
	// ResumeLineWithdrawn is true when a withdraw removed the resume line but did not clear the pause record's noticed mark.
	// It stands in for the removed line until that clear succeeds.
	ResumeLineWithdrawn bool   `json:"resume_line_withdrawn"`
	WatcherExit         string `json:"watcher_exit"` // Why the last watcher exited; empty while one runs.
	// WatcherStopping is set by a watcher that has received SIGINT or SIGTERM and not yet released watch.lock,
	// so that it is waited for instead of read as live.
	WatcherStopping bool `json:"watcher_stopping"`
	// WatcherSoftThresholdTokens and WatcherThresholdTokens are the context thresholds the running watcher acts on.
	// Both are zero from a watcher's start until its first tick over a live strand records them.
	WatcherSoftThresholdTokens int `json:"watcher_soft_threshold_tokens"`
	WatcherThresholdTokens     int `json:"watcher_threshold_tokens"`

	CycleTrigger string    `json:"cycle_trigger"` // Trigger that started the current or last cycle: TriggerSoft, TriggerHard or TriggerRequested.
	LastDeferral time.Time `json:"last_deferral"` // When the last deferral reply was read; zero when none.

	CycleMode        string    `json:"cycle_mode"`         // Mode of the current or last cycle: CycleClear or CycleCompact.
	CycleRequestedAt time.Time `json:"cycle_requested_at"` // When the request that started the cycle was made; zero for an automatic trigger.

	// LaunchedAt is when the current orch session was launched or adopted; zero in a state file an older binary wrote.
	// A hub pause that began at or before it never interrupts this session.
	LaunchedAt time.Time `json:"launched_at"`
	// RoleRereadOwed is true while the session may not hold the current role, so a restart pointer must name it.
	// A launch whose pointer names the role sets it.
	// A clear and a compaction set it too, since they drop the role from the context.
	// A turn end showing that the session read a pointer naming the role clears it.
	// So does the session-start hook delivering that pointer.
	RoleRereadOwed bool `json:"role_reread_owed"`
	// RoleRereadOnLaunch is true when the launch LaunchedAt records handed the owed reread in its own pointer.
	// The launched session's first turn end after LaunchedAt that no usage limit stopped then settles it.
	RoleRereadOnLaunch bool `json:"role_reread_on_launch"`

	// CompactionBaseline is the time of the newest compaction boundary already handled, or the launch time of the session;
	// only a boundary after it triggers a reload.
	CompactionBaseline time.Time `json:"compaction_baseline"`
	// PointerMarkSince is the earliest time a session-start hook's resume mark counts as delivering PendingResume.
	// It is the compaction baseline as it stood before the reload moved it, or the baseline itself after `/clear`.
	// It is zero outside a reload.
	// The hook runs before the compaction boundary is written, so the new baseline is later than its mark;
	// every earlier compaction's hook ran before the previous one.
	PointerMarkSince time.Time `json:"pointer_mark_since"`
	// ReloadStep is the resuming phase's current step:
	// ReloadStepPlugins, ReloadStepSkills, ReloadStepRetry, or any other value for the pointer step.
	ReloadStep int `json:"reload_step"`
	// ReloadTypedAt is when the current step was first queued; zero while it has not been.
	// It is kept across every requeue and restart, and the step's timeout counts from it.
	ReloadTypedAt time.Time `json:"reload_typed_at"`
	// ReloadRetry is the skills the retry step still loads; empty outside it.
	ReloadRetry []string `json:"reload_retry"`

	// UsageLimitAt is when the orch's newest turn end was first read as the provider's usage limit;
	// zero while no limit stands.
	// While it is set, the orch's creel deliveries are held and no cycle starts.
	UsageLimitAt time.Time `json:"usage_limit_at"`
	// UsageLimitResetsAt is when that limit resets as the limit message states; zero when it states no readable time.
	UsageLimitResetsAt time.Time `json:"usage_limit_resets_at"`
	// UsageLimitWakeAt is when the wake line is next due to be typed into the orch; zero while no limit stands.
	UsageLimitWakeAt time.Time `json:"usage_limit_wake_at"`
	// LimitSwitched is true when a usage limit moved the run to another account and the resume onto it was refused,
	// so the session Strand runs is still on the limited account.
	// While it is set, no usage limit of that session is switched again, not even a later one.
	// The run's record names the account it moved to, and a switch would block that one.
	// Every fresh launch or bind clears it.
	// A state file an older binary wrote decodes with it false.
	LimitSwitched bool `json:"limit_switched"`
}

// The resuming phase's steps, persisted in State.ReloadStep.
// Any other persisted value is read as the pointer step.
const (
	ReloadStepPlugins = -2
	ReloadStepSkills  = 0
	ReloadStepRetry   = -1
	ReloadStepPointer = 1
)

// LoadState reads the persisted state, returning a zero State in phase idle when the file is absent.
func LoadState(p Paths) (State, error) {
	s, found, err := state.ReadJSON[State](p.StatePath, p.StateLockPath)
	if err != nil {
		return State{}, fmt.Errorf("orch: load state: %w", err)
	}
	if !found {
		return State{Phase: PhaseIdle}, nil
	}
	return s, nil
}

// PeekState reads the persisted state without taking p.StateLockPath and without creating any directory or file,
// so polling it never blocks a writer.
// Reading without the lock is safe because the file is written atomically.
// An absent file returns a zero State, false and no error.
func PeekState(p Paths) (State, bool, error) {
	data, err := os.ReadFile(p.StatePath)
	if errors.Is(err, os.ErrNotExist) {
		return State{}, false, nil
	}
	if err != nil {
		return State{}, false, fmt.Errorf("orch: peek state: %w", err)
	}
	var s State
	if err := json.Unmarshal(data, &s); err != nil {
		return State{}, false, fmt.Errorf("orch: peek state: %w", err)
	}
	return s, true, nil
}

// SaveState writes the state, creating p.Dir first.
func SaveState(p Paths, s State) error {
	if err := os.MkdirAll(p.Dir, 0o755); err != nil {
		return fmt.Errorf("orch: create state dir: %w", err)
	}
	if err := state.WriteJSON(p.StatePath, p.StateLockPath, s); err != nil {
		return fmt.Errorf("orch: save state: %w", err)
	}
	return nil
}

// SaveFreshLaunch writes next, the state of a freshly launched or adopted orch session.
// The persisted WatcherStopping is kept, since next may come from a state loaded before the signal to stop arrived.
func SaveFreshLaunch(p Paths, next State) error {
	return updateState(p, func(cur State) State {
		next.WatcherStopping = cur.WatcherStopping
		return next
	})
}

// errStrandReplaced reports that the persisted state was bound to another strand after the caller loaded it.
var errStrandReplaced = errors.New("orch: state was bound to another strand since it was loaded")

// saveStateForStrand writes s only while the persisted record still names s.Strand, checked and written under one lock,
// so it never overwrites the binding that a concurrent `start` recorded.
// The persisted WatcherStopping is kept, since s may have been loaded before the signal to stop arrived.
func saveStateForStrand(p Paths, s State) error {
	err := state.UpdateJSON(p.StatePath, p.StateLockPath, func(cur State, found bool) (State, error) {
		if found && cur.Strand != s.Strand {
			return cur, errStrandReplaced
		}
		if found {
			s.WatcherStopping = cur.WatcherStopping
		}
		return s, nil
	})
	if err != nil && !errors.Is(err, errStrandReplaced) {
		return fmt.Errorf("orch: save state: %w", err)
	}
	return err
}

// updateState applies mutate to the persisted state under one lock.
// When the file is absent, mutate starts from a zero State in phase idle.
func updateState(p Paths, mutate func(State) State) error {
	err := state.UpdateJSON(p.StatePath, p.StateLockPath, func(cur State, found bool) (State, error) {
		if !found {
			cur = State{Phase: PhaseIdle}
		}
		return mutate(cur), nil
	})
	if err != nil {
		return fmt.Errorf("orch: update state: %w", err)
	}
	return nil
}

// MendMovedState makes the persisted state name the present place of the hub that move moved.
// It reports whether the state changed; an absent state is no change.
// No watcher of the orch may run.
func MendMovedState(p Paths, move movedpath.Move) (bool, error) {
	rewritten, err := state.RewriteFile(p.StatePath, p.StateLockPath, move.InJSON)
	if err != nil {
		return false, fmt.Errorf("orch: mend the state of a moved hub: %w", err)
	}
	return rewritten, nil
}

// CycleRequest is the recorded content of the cycle request marker.
type CycleRequest struct {
	Mode        string    `json:"mode"`         // CycleClear or CycleCompact.
	RequestedAt time.Time `json:"requested_at"` // When the request was made.
}

// errMarkerChanged reports that the cycle request marker no longer holds the request a cycle start read.
var errMarkerChanged = errors.New("orch: the cycle request changed since it was read")

// RequestCycle writes the cycle request marker recording mode and the request time at.
// It holds the orch state lock and replaces the marker atomically, so a locked reader never sees a truncated marker.
func RequestCycle(p Paths, mode string, at time.Time) error {
	data, err := json.Marshal(CycleRequest{Mode: mode, RequestedAt: at})
	if err != nil {
		return fmt.Errorf("orch: encode cycle request: %w", err)
	}
	l, err := lockMarker(p)
	if err != nil {
		return fmt.Errorf("orch: write cycle request: %w", err)
	}
	defer l.Release()
	if err := fsx.AtomicWriteBytes(p.CycleRequestPath, append(data, '\n')); err != nil {
		return fmt.Errorf("orch: write cycle request: %w", err)
	}
	return nil
}

// CycleRequested returns the pending cycle request and whether one is pending.
// A marker that does not parse, or names no known mode, is pending with a zero request.
// Its age is then unbounded, so it counts as stale.
func CycleRequested(p Paths) (CycleRequest, bool, error) {
	data, err := os.ReadFile(p.CycleRequestPath)
	if errors.Is(err, os.ErrNotExist) {
		return CycleRequest{}, false, nil
	}
	if err != nil {
		return CycleRequest{}, false, fmt.Errorf("orch: read cycle request: %w", err)
	}
	var req CycleRequest
	if err := json.Unmarshal(data, &req); err != nil || (req.Mode != CycleClear && req.Mode != CycleCompact) {
		return CycleRequest{}, true, nil
	}
	return req, true, nil
}

// lockMarker creates p.Dir when it is absent and takes the orch state lock.
// Every writer and remover of the cycle request marker holds that lock.
func lockMarker(p Paths) (*lock.FileLock, error) {
	if err := os.MkdirAll(p.Dir, 0o755); err != nil {
		return nil, fmt.Errorf("create request dir: %w", err)
	}
	return lock.AcquireWriteLock(p.StateLockPath)
}

// WithdrawCycleRequest removes the cycle request under the orch state lock and reports whether one was pending.
// An absent request answers false and no error.
func WithdrawCycleRequest(p Paths) (bool, error) {
	l, err := lockMarker(p)
	if err != nil {
		return false, fmt.Errorf("orch: withdraw cycle request: %w", err)
	}
	defer l.Release()
	if err := os.Remove(p.CycleRequestPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("orch: withdraw cycle request: %w", err)
	}
	return true, nil
}

// RemoveCycleRequestIf removes the cycle request under the orch state lock only while it still holds req.
// It reports whether it removed the request.
// A request written after req was read is left in place.
func RemoveCycleRequestIf(p Paths, req CycleRequest) (bool, error) {
	l, err := lockMarker(p)
	if err != nil {
		return false, fmt.Errorf("orch: remove cycle request: %w", err)
	}
	defer l.Release()
	matches, err := markerMatchesUnlocked(p, req, true)
	if err != nil || !matches {
		return false, err
	}
	if err := os.Remove(p.CycleRequestPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("orch: remove cycle request: %w", err)
	}
	return true, nil
}

// markerMatchesUnlocked reports whether the cycle request marker still is as the caller read it:
// its pending flag equals pending and its request equals req (same mode, equal RequestedAt).
// It takes no lock: the caller must hold the orch state lock.
// An unparseable marker reads as pending with the zero request on both reads, so such a marker still matches.
func markerMatchesUnlocked(p Paths, req CycleRequest, pending bool) (bool, error) {
	current, currentPending, err := CycleRequested(p)
	if err != nil {
		return false, err
	}
	return currentPending == pending && current.Mode == req.Mode && current.RequestedAt.Equal(req.RequestedAt), nil
}

// saveCycleStart persists s, the first state of a cycle, and then consumes the cycle request marker.
// req and pending are the marker as the caller read it; the marker is removed only while it still holds them.
// A write that fails leaves the marker pending, and a removal that fails after the write is only logged.
// When the record names another strand, it answers errStrandReplaced and leaves the marker pending.
// Otherwise it keeps the persisted WatcherStopping.
// When the marker changed and s.CycleTrigger is TriggerRequested it writes nothing and answers errMarkerChanged;
// for a hard or soft trigger it writes s and leaves the newer marker pending for the next idle.
func saveCycleStart(p Paths, s State, req CycleRequest, pending bool) error {
	consumes := false
	err := state.UpdateJSON(p.StatePath, p.StateLockPath, func(cur State, found bool) (State, error) {
		if found && cur.Strand != s.Strand {
			return cur, errStrandReplaced
		}
		if found {
			s.WatcherStopping = cur.WatcherStopping
		}
		matches, err := markerMatchesUnlocked(p, req, pending)
		if err != nil {
			return cur, err
		}
		if !matches && s.CycleTrigger == TriggerRequested {
			return cur, errMarkerChanged
		}
		consumes = matches && pending
		return s, nil
	})
	if errors.Is(err, errStrandReplaced) || errors.Is(err, errMarkerChanged) {
		return err
	}
	if err != nil {
		return fmt.Errorf("orch: save state: %w", err)
	}
	if consumes {
		if _, err := RemoveCycleRequestIf(p, req); err != nil {
			logger.Warn("orch: the request of a started cycle could not be removed and stays pending", "err", err)
		}
	}
	return nil
}

// ResumeMark is the recorded delivery of the resume pointer by the session-start hook.
type ResumeMark struct {
	At   time.Time `json:"at"`   // When the pointer was rendered.
	Text string    `json:"text"` // The pointer the hook delivered.
}

// WriteResumeMark writes the delivery mark atomically, so no reader sees it half written.
func WriteResumeMark(p Paths, mark ResumeMark) error {
	data, err := json.Marshal(mark)
	if err != nil {
		return fmt.Errorf("orch: encode resume mark: %w", err)
	}
	if err := fsx.AtomicWriteBytes(p.ResumeMarkPath, append(data, '\n')); err != nil {
		return fmt.Errorf("orch: write resume mark: %w", err)
	}
	return nil
}

// ReadResumeMark returns the delivery mark and whether one exists; an absent mark reads as none.
func ReadResumeMark(p Paths) (ResumeMark, bool, error) {
	data, err := os.ReadFile(p.ResumeMarkPath)
	if errors.Is(err, os.ErrNotExist) {
		return ResumeMark{}, false, nil
	}
	if err != nil {
		return ResumeMark{}, false, fmt.Errorf("orch: read resume mark: %w", err)
	}
	var mark ResumeMark
	if err := json.Unmarshal(data, &mark); err != nil {
		return ResumeMark{}, false, fmt.Errorf("orch: parse resume mark: %w", err)
	}
	return mark, true, nil
}

// ClearResumeMark removes the delivery mark; an absent mark is not an error.
func ClearResumeMark(p Paths) error {
	if err := os.Remove(p.ResumeMarkPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("orch: clear resume mark: %w", err)
	}
	return nil
}

// NewHandoffPath returns a handoff file path under HandoffsDir, named by now's UTC time to the second.
func NewHandoffPath(p Paths, now time.Time) string {
	return filepath.Join(p.HandoffsDir, "handoff-"+now.UTC().Format("20060102T150405Z")+".md")
}

// ResetForFreshLaunch returns s prepared for a newly launched session on strand.
// A non-idle phase is recorded in LastAbortReason as abandoned;
// the offsets are zeroed because a new run has a new events file.
// The pending step, the pointer mark bound, the note request's id and a refusal's standing are cleared too.
// The stuck reason and the recorded fresh-launch failure are cleared as well:
// they belong to the abandoned phase or an earlier launch.
// A usage limit is cleared, and so is the mark of an account switch made for one.
// The context reading and the turn end it was taken through are cleared, since they describe the previous session.
// CompactionBaseline and LaunchedAt become launchedAt,
// so a compaction boundary the session already carried never triggers a reload.
// LastHandoff, CycleCount, CycleTrigger, LastDeferral, SessionID, ExitRelaunch and RoleRereadOwed survive;
// the caller sets SessionID and ExitRelaunch for the session it launched or bound.
// RoleRereadOnLaunch is cleared, since no pointer of the new launch is known to name the role;
// a caller whose launch typed such a pointer sets both reread fields.
func ResetForFreshLaunch(s State, strand string, launchedAt time.Time) State {
	s.CompactionBaseline = launchedAt
	s.LaunchedAt = launchedAt
	s.RoleRereadOnLaunch = false
	s.ReloadStep, s.ReloadTypedAt, s.ReloadRetry = ReloadStepSkills, time.Time{}, nil
	s.LastContextTokens, s.LastContextKnown = 0, false
	s.ReadingTurnEnd = nil
	if s.Phase != "" && s.Phase != PhaseIdle {
		s.LastAbortReason = fmt.Sprintf("fresh launch abandoned phase %s", s.Phase)
	}
	s.Phase = PhaseIdle
	s.Strand = strand
	s.PhaseEventsOffset = 0
	s.LastInjectionOffset = 0
	s.PhaseInjected, s.CompactSendingAt, s.RestAfterAbort = false, time.Time{}, false
	s.PendingHandoff = ""
	s.PendingResume = ""
	s.PointerMarkSince = time.Time{}
	s.Pending, s.RequestID, s.RequestReadAt = nil, 0, time.Time{}
	s.Refusal, s.HandoffRefused = RefusalNone, false
	s.Stuck, s.StuckByCreel = "", false
	s.FreshLaunchFailure, s.ResumeLineWithdrawn = "", false
	s.UsageLimitAt, s.UsageLimitResetsAt, s.UsageLimitWakeAt = time.Time{}, time.Time{}, time.Time{}
	s.LimitSwitched = false
	s.WatcherExit = ""
	return s
}

// storeReading records reading in st, taken through turnEnd; an unknown reading is stored as zero tokens.
func storeReading(st *State, reading shuttleengine.ContextReading, turnEnd shuttleengine.Event) {
	st.ReadingTurnEnd = &turnEnd
	st.LastContextTokens, st.LastContextKnown = reading.Tokens, reading.Known
	if !reading.Known {
		st.LastContextTokens = 0
	}
}

// oweRoleReread records that the session may have lost the role, as a clear or a compaction drops it.
// The reread stays owed until the session reads the reload's pointer.
func oweRoleReread(st *State) {
	st.RoleRereadOwed, st.RoleRereadOnLaunch = true, false
}

// settleRoleReread records that the session read a pointer naming the role, so no reread is owed.
func settleRoleReread(st *State) {
	st.RoleRereadOwed, st.RoleRereadOnLaunch = false, false
}

// settleLaunchReread settles a reread the launch's own pointer handed once turnEnd shows the session answered it.
// Only a turn end after LaunchedAt that limit does not mark as a usage limit counts:
// a turn end at or before LaunchedAt may end the launch's skill-load turn, which precedes the pointer.
func settleLaunchReread(st *State, turnEnd shuttleengine.Event, limit shuttleengine.UsageLimit) {
	if st.RoleRereadOnLaunch && !limit.Limited && turnEnd.At.After(st.LaunchedAt) {
		settleRoleReread(st)
	}
}
