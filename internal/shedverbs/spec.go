// spec.go declares the arming contract every verb body reads:
// the resolution-dependent values, the module-specific hooks, the build-time help texts
// and what status reports for an absent status file.

package shedverbs

import (
	"context"

	"github.com/Knatte18/loomyard/internal/shedengine"
)

// AbsentDisposition is what status reports when its status file does not exist.
// With Refuse true it reports RefuseMessage on the error envelope,
// as for a never-bootstrapped task, where the refusal names the bootstrap remedy.
// With Refuse false it reports "found: false" and "status_path" on the success envelope,
// as for a slug that has never run on this machine, which is a determined answer, not an error.
type AbsentDisposition struct {
	Refuse bool
	// RefuseMessage is the error envelope's message when Refuse is true.
	RefuseMessage string
}

// InterruptPolicyReinvoke and InterruptPolicyHandback are the two interrupt policy words, a closed set.
// The empty string is no third word: it means a row carries no entry at all.
const (
	// InterruptPolicyReinvoke means an external supervisor may safely re-step immediately after an interruption:
	// a re-step reattaches to a still-live agent and never double-spawns.
	InterruptPolicyReinvoke = "reinvoke"
	// InterruptPolicyHandback means an external supervisor should hand the stop back rather than re-stepping:
	// a re-step kills a leftover agent and restarts in-flight work instead of resuming it.
	InterruptPolicyHandback = "handback"
)

// WaitNote names, in one line, what a running run is waiting on.
// The zero WaitNote means the run waits on nothing.
type WaitNote struct {
	// Text is the note status shows, elapsed times included.
	Text string
	// Steady is the same note with every elapsed time held fixed, so it changes only when what the run waits on changes.
	// A change in Text alone makes --watch print no line.
	Steady string
}

// Hooks carries the module-specific extension points of the generic verb bodies.
// Every field is nil by default and skipped when nil,
// so a module that needs none of them may leave the whole struct at its zero value.
type Hooks struct {
	// PreRun runs at the start of run, before BuildShed is called.
	// A non-nil error is reported on the error envelope and the run never starts.
	PreRun func(ctx context.Context) error
	// PostRun runs unconditionally after the shed's run returns, including when runErr is non-nil,
	// and before either envelope is written.
	// Never skip it when runErr is non-nil: it must see every hard-error return,
	// and a resumed run can never recover an in-memory crash observation once this process exits.
	// PostRun's returned map is merged onto the success envelope,
	// and onto the error envelope when runErr is non-nil.
	// A module that wants its error envelope unchanged returns nil when it is handed a non-nil runErr.
	PostRun func(ctx context.Context, result shedengine.Result, runErr error) map[string]any
	// PreStep runs at the start of step, before BuildShed is called.
	// A non-nil error is reported on the error envelope, with the returned kind on the envelope's "kind" field,
	// and BuildShed is never called.
	PreStep func(ctx context.Context) (kind string, err error)
	// PostStep runs after a successful step and before the envelope is written, never on an error path:
	// the handoff voucher it exists for records a clean handoff, and a step that failed produced none.
	// A completed step's persisted aftermath is byte-identical to a mid-run driver death,
	// and that voucher is the one thing letting the next run's entry observation tell the two apart,
	// so its call can move neither above the step nor below the envelope.
	PostStep func(res shedengine.StepResult)
	// AfterStep runs once the shed's step has returned, on every path:
	// on success after PostStep, and on every step error before the refusal envelope is written.
	// The busy error is passed through, so the hook applies its own busy skip.
	// It is not called when PreStep or BuildShed refuses, since no step ran,
	// and it runs after the producer call and the lock release, never before a step.
	// Its return is the envelope's friction key on the success envelope and on the error envelope of a step error alike;
	// a nil hook yields the empty string.
	AfterStep func(ctx context.Context, res shedengine.StepResult, stepErr error) string
	// InterruptPolicyFor returns the interrupt policy for the producer named row:
	// InterruptPolicyReinvoke or InterruptPolicyHandback.
	// A nil hook yields the empty string, which is the "no entry" signal and never a third policy word,
	// so a recipe with no policy table yields an empty next_interrupt_policy.
	InterruptPolicyFor func(row string) string
	// StatusExtras returns a module's own keys to add onto status's generic core, from the decoded status st.
	// A non-nil error it returns is reported verbatim on the error envelope with no re-prefixing:
	// the hook owns its whole string.
	// StatusExtras never runs against a zero shedengine.Status:
	// the absent-file envelope carries only the generic found/trace_dir
	// (plus status_path on the non-refusing disposition), never an extras key.
	StatusExtras func(st shedengine.Status) (map[string]any, error)
	// PreGoto runs during goto, after the --to check and before the goto is written.
	// A non-nil error is reported verbatim on the error envelope and the status file is not touched.
	PreGoto func(ctx context.Context, target string) error
	// Waiting names what a running run is waiting on; an empty Text means it waits on nothing.
	// It receives the status file's content,
	// so a product can name the current producer.
	// It runs for status only when the status file's state is running,
	// and a non-empty Text adds a waiting key to the envelope,
	// replaces the plain running state in the human header and extends the --watch line.
	// A non-nil error is reported verbatim on the error envelope, like StatusExtras;
	// the --watch line drops the note on an error rather than ending the tail.
	// A hook that needs a location closes over the one the arming module was told, so shedverbs stays path-free.
	Waiting func(st shedengine.Status) (WaitNote, error)
	// AfterInterrupt runs when the loop stops on a child step that ended without an envelope,
	// after the failed stop is written and before its envelope is written, so it reads the status the stop leaves.
	// It receives the stop row, the one the status file names once the child exited,
	// the cause and the first trace file of the child, or its captured stderr when it left no trace.
	// Its return is the envelope's friction key, like AfterStep's.
	// At a stop on the status read, absent or unreadable, no child ran and the trace file is the loop log.
	AfterInterrupt func(ctx context.Context, producer, cause, traceFile string) string
	// ConsumeAttempt runs during step, on `--until-stop --arbiter-attempt <attempt>`, before the loop starts.
	// It consumes the named attempt for the arming module.
	// An error wrapping shedengine.ErrShedBusy is reported with the spec's StepBusyKind,
	// any other error with kind bootstrap, and no loop starts.
	// It is nil for a recipe that consumes no attempt, and the flag is then refused.
	ConsumeAttempt func(ctx context.Context, attempt string) error
	// BarePause runs during a flagless pause, after the absent-file check, with the status file's content.
	// A non-nil error is reported verbatim on the error envelope and the status file is not written.
	// When BarePause is nil, pause sets pause_requested.
	BarePause func(st shedengine.Status) error
}

// VerbTexts carries each verb's cobra Use/Short/Long strings.
// It is separate from Spec because help text must exist when the command tree is built,
// while resolved paths and hooks cannot exist yet.
type VerbTexts struct {
	Run    VerbText
	Step   VerbText
	Status VerbText
	Pause  VerbText
	Goto   VerbText
}

// VerbText is one verb's cobra Use/Short/Long triple and the audience annotation its mount gives it.
type VerbText struct {
	Use   string
	Short string
	Long  string
	// Audience is the clihelp audience the verb's command carries under this mount.
	Audience string
	// SharesTrace makes the step invocations of one run that succeed share a trace file a day.
	// Only the step verb reads it.
	SharesTrace bool
}

// Spec carries every resolution-dependent value the four generic verb bodies read, told rather
// than derived: it is filled in place by the arming module's own PersistentPreRunE, after cobra has
// already built the whole command tree from a VerbTexts value.
type Spec struct {
	// StatusPath is the durable status file this spec's shed reads and writes.
	StatusPath string
	// LockPath is the run lock held around run and step.
	LockPath string
	// StatusLockPath is the advisory lock held around every status-file read and write.
	StatusLockPath string
	// RunID is the resolved run-id the arming module addressed, reported as run_id on the status and
	// every step envelope. The empty string means the arming module supplied none.
	RunID string
	// MissingStatusWayForward is the told trailing "way forward:" clause for a missing status file,
	// used by goto and by the loop's status-missing stop.
	// The empty string falls back to the generic clause.
	MissingStatusWayForward string
	// PauseWayForward is the told command goto's refusals name to stop the run at a boundary.
	// The empty string falls back to the `lym shed pause` default.
	PauseWayForward string
	// Routing is the told projection of the recipe's producer graph that the envelopes' progress key
	// is derived from. The zero value (no producers) means no progress is known, and progress is
	// then reported as null.
	Routing shedengine.Routing
	// ScratchDir is the run's ephemeral shed scratch directory (shedrun.ScratchDir of the addressed
	// run), reported on every step envelope as scratch_dir.
	// It is never filled from shedrun.RunDir, the run's durable tracked directory, because driver
	// records written under it must never land in tracked content.
	// The empty string means the arming module supplied none.
	ScratchDir string
	// StepsDir is the ephemeral directory of step's per-invocation records (shedrun.StepsDir of the addressed run):
	// an in-flight record before the producer call and the printed envelope after it.
	// The newest one is status's last_step.
	// The empty string means no records are kept.
	StepsDir string
	// FrictionDir is the recipe's own agent friction-note directory, reported as friction_dir.
	// The empty string means the recipe has none or friction is off.
	FrictionDir string
	// BuildShed constructs the shed that run and step use.
	// It is a function rather than an already-built value so that construction follows the pre-flight:
	// a shed built before the pre-flight has set the landing would fail deep in the run, at the landing rows.
	// A nil BuildShed is legal for status and pause, which never call it, and an error for run and step.
	BuildShed func() (*shedengine.Shed, error)
	// Hooks carries the module-specific extension points.
	Hooks Hooks
	// StatusLabel is the --watch line's literal prefix, such as "loom".
	StatusLabel string
	// DecodeErrPrefix is the told prefix of the error for a status file that cannot be read or decoded,
	// such as "loom:" or "lifecyclecli:".
	// It also prefixes the error for a status lock directory that cannot be created.
	DecodeErrPrefix string
	// RunBusyMessage is the told text run reports for an error wrapping shedengine.ErrShedBusy.
	// The empty string means run reports the error's own text verbatim.
	RunBusyMessage string
	// StepBusyMessage is the told text step reports for an error wrapping shedengine.ErrShedBusy.
	// The empty string means step reports the error's own text verbatim.
	StepBusyMessage string
	// StepBusyKind is the refusal kind step maps shedengine.ErrShedBusy and shedengine.ErrLockedCheckRefused onto.
	// It is reported on the envelope's "kind" field.
	StepBusyKind string
	// AbsentStatus tells status what to report when its status file does not exist.
	AbsentStatus AbsentDisposition
	// PauseAbsentMessage is the error text pause reports when its status file does not exist --
	// there is nothing running to pause.
	PauseAbsentMessage string
	// EnsureStatusLockDir tells pause and goto whether to MkdirAll the status lock's ephemeral
	// parent directory before writing through it.
	// status never creates it: a read whose lock directory is absent reads without the lock.
	EnsureStatusLockDir bool
	// Loop is the told arming of step's --until-stop mode; its zero value means the recipe arms no loop.
	Loop LoopSpec
	// Caller is the caller label of the process the verbs run in,
	// recorded on the goto entry and on the entry a resume appends.
	// It is for reports only;
	// the empty string records none.
	Caller string
	// GotoGuard is the recipe's told check of the target of every goto the verbs run.
	// Nil admits every target.
	GotoGuard shedengine.GotoGuard
	// GotoAdmitRunning is the recipe's told admission of a running run that a goto the verbs run may move.
	// A non-nil release it returns is called once the goto is done.
	// Nil admits no running run.
	GotoAdmitRunning func() (admit bool, release func(), err error)
	// GotoAdmitted is the recipe's told hook called with the target once a goto the verbs run is written.
	// Nil calls nothing.
	GotoAdmitted func(target string) error
	// RecordGoto records a written move of the goto verb, with its target and the call's reason.
	// The reason is empty when the caller gave none.
	// A driver's in-process move does not call it.
	// Nil records nothing.
	RecordGoto func(target, why string)
	// HandBack is the recipe's told check of a stop that goes to the orch whatever driver reads it,
	// answering for a producer and the error its blocked stop persists.
	// The loop's stop envelope and status report it as hand_back for a blocked status;
	// nil marks nothing.
	HandBack func(producer, reason string) bool
	// RestepHold is the recipe's told check of a blocked stop that a driver's own build re-launch must leave alone,
	// answering for a producer and the error its blocked stop persists.
	// The loop's stop envelope and status report it as restep_hold for a blocked status;
	// nil marks nothing.
	RestepHold func(producer, reason string) bool
}

// handsBack reports whether st is a blocked stop the told HandBack check answers true for,
// by the status's current producer and error.
func (s *Spec) handsBack(st shedengine.Status) bool {
	return s.HandBack != nil && st.State == shedengine.StateBlocked && s.HandBack(st.CurrentProducer, st.Error)
}

// restepHolds reports whether st is a blocked stop the told RestepHold check answers true for,
// by the status's current producer and error.
func (s *Spec) restepHolds(st shedengine.Status) bool {
	return s.RestepHold != nil && st.State == shedengine.StateBlocked && s.RestepHold(st.CurrentProducer, st.Error)
}
