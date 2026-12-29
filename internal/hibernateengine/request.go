// request.go declares the hibernate request file's types and the dependencies the engine is given.
// It also holds the locked read and write of the file.

package hibernateengine

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/tenderengine"
)

// Trigger is what a request waits for before the hub is paused.
type Trigger string

const (
	// TriggerNow fires at once.
	TriggerNow Trigger = "now"
	// TriggerAfter fires once one batten run has finished its Land row.
	TriggerAfter Trigger = "after"
	// TriggerAfterAll fires once no batten run is in flight.
	TriggerAfterAll Trigger = "after-all"
)

// Phase is how far a request has come.
type Phase string

const (
	PhaseWaiting     Phase = "waiting"
	PhasePausing     Phase = "pausing"
	PhaseConfirming  Phase = "confirming"
	PhaseHibernating Phase = "hibernating"
	PhaseResuming    Phase = "resuming"
	PhaseDone        Phase = "done"
	PhaseFailed      Phase = "failed"
	PhaseCancelled   Phase = "cancelled"
)

// PauseCaller is the caller label of the hub pause entry a request adds.
const PauseCaller = "hibernate"

// requesterExternal is the requester recorded for a caller with no strand.
const requesterExternal = "EXTERNAL"

// Request is the hub's one hibernate request, as stored in the request file.
type Request struct {
	Trigger Trigger `json:"trigger"`
	// Slug is the run an after trigger waits for.
	Slug string `json:"slug"`
	// Requester is the caller's strand name, or EXTERNAL.
	Requester   string    `json:"requester"`
	RequestedAt time.Time `json:"requested_at"`
	// DaemonPID and DaemonStart identify the daemon that carries the request, the prime's dobby; zero until one takes it up.
	DaemonPID   int    `json:"daemon_pid"`
	DaemonStart string `json:"daemon_start"`
	// Owned names the pause entry the request's sequence added or took over, nil until it owns one.
	Owned *tenderengine.EntryRef `json:"owned,omitempty"`
	// ResumeOnWake reports whether the wake lifts the owned entry; false keeps it live once the request has ended.
	ResumeOnWake bool  `json:"resume_on_wake"`
	Phase        Phase `json:"phase"`
	// Reason is the last reason, empty when none.
	Reason string `json:"reason"`
}

// terminalPhases are the phases of a request that has ended.
var terminalPhases = []Phase{PhaseDone, PhaseFailed, PhaseCancelled}

// TerminalPhases returns the phases of a request that has ended: done, failed and cancelled.
func TerminalPhases() []Phase {
	return slices.Clone(terminalPhases)
}

// Terminal reports whether the request has ended: done, failed or cancelled.
func (r Request) Terminal() bool {
	return slices.Contains(terminalPhases, r.Phase)
}

// RunStatus is one batten run's status as the engine reads it.
type RunStatus struct {
	State shedengine.State
	// Producer is the name of the run's current row.
	Producer string
}

// Deps is everything the engine is given: its paths, its identity and every probe and action.
type Deps struct {
	// RequestPath is the request file; its lock is RequestPath + ".lock".
	RequestPath string
	// Caller is the running process's strand name, empty for an external caller.
	Caller string
	GOOS   string
	// LookPath finds an executable on PATH.
	LookPath func(file string) (string, error)
	// DobbyLive reports whether the prime's dobby, which carries the request, runs.
	DobbyLive func() (bool, error)
	// SelfPID and SelfStart are the running process's identity, recorded as the carrier of a request it takes up.
	SelfPID   int
	SelfStart string
	// Alive reports whether the process with pid and start time is running.
	Alive func(pid int, startTime string) bool
	// RunStatus reads the batten status of slug; RunSlugs lists the slugs that have one.
	RunStatus func(slug string) (RunStatus, bool, error)
	RunSlugs  func() ([]string, error)
	// LandLockHeld reports whether one landing or one run of an action's script holds the land lock.
	// action is the slug of the action whose script run holds it, empty when no such run is known to.
	LandLockHeld func() (held bool, action string, err error)
	// Pause, TenderStatus and Lift are tender's engine.
	Pause        func(tenderengine.PauseRequest) (tenderengine.PauseReport, error)
	TenderStatus func() (tenderengine.StatusReport, error)
	Lift         func(tenderengine.EntryRef) (tenderengine.ResumeReport, error)
	// Reconcile runs the hub's origin reconcile at the wake and returns the engine's view of its report.
	Reconcile func() (WakeReconcile, error)
	// ExemptNetwork lets the pause entry ref pass the network gate for this process until the returned function is called.
	ExemptNetwork func(ref tenderengine.EntryRef) (restore func())
	// Hibernate hibernates the machine and returns once the job is queued.
	Hibernate func() error
	// Notify queues one line for the orch.
	Notify func(line string) error
	// NoticePath is the file a notice too long for one line is written to whole.
	NoticePath string
	Now        func() time.Time
	Sleep      func(time.Duration)
	// Awake is the awake clock: it does not run while the machine sleeps.
	Awake func() time.Duration
	// phased is called with each phase the sequence writes; nil skips the call.
	phased func(Phase)
}

// tellPhase passes the phase the sequence wrote to phased, when phased is set.
func (deps Deps) tellPhase(phase Phase) {
	if deps.phased != nil {
		deps.phased(phase)
	}
}

// errUnchanged is what a mutate returns to leave the request file as it is.
var errUnchanged = errors.New("hibernateengine: the request is unchanged")

// readRequest reads the request file with no lock; a missing file reads as not found.
func readRequest(path string) (Request, bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Request{}, false, nil
	}
	if err != nil {
		return Request{}, false, fmt.Errorf("hibernate: read the request: %w", err)
	}
	var request Request
	if err := json.Unmarshal(data, &request); err != nil {
		return Request{}, false, fmt.Errorf("hibernate: decode the request: %w", err)
	}
	return request, true, nil
}

// updateRequest is the one writer of the request file.
// mutate runs with the request lock held across the read and the write.
// A mutate returning errUnchanged writes nothing and updateRequest returns nil.
func updateRequest(path string, mutate func(cur Request, found bool) (Request, error)) error {
	err := state.UpdateJSON(path, path+".lock", mutate)
	if errors.Is(err, errUnchanged) {
		return nil
	}
	return err
}

// daemonLive reports whether the daemon that carries the request is running, a recycled pid not taken for it.
func daemonLive(deps Deps, r Request) bool {
	return r.DaemonPID != 0 && deps.Alive(r.DaemonPID, r.DaemonStart)
}
