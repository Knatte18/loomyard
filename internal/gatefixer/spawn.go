// spawn.go declares the seams a fixer's spawn and wait go through.
// It also holds SpawnOrAttach, which gives a caller its one fixer strand per failed evaluation.

package gatefixer

import (
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// Starter is the seam a fixer strand is spawned through.
// Start returns once the spawned provider is past its startup gates, and never waits for the run to finish.
type Starter interface {
	Start(shuttleengine.Spec) (*shuttleengine.Run, error)
}

// UsageLimitHolder is an optional capability of a Starter.
// It holds a fixer whose turn the usage limit ended, when no account switch takes the limit.
// The hold lasts until the limit's reset, and the turn is then sent again.
// It reports whether the fixer is held; the turn end is then no end of the fixer's work.
type UsageLimitHolder interface {
	HoldAtUsageLimit(guid string, turnEnd shuttleengine.Event) (bool, error)
}

var _ UsageLimitHolder = (*shuttleengine.Runner)(nil)

// WaitReader is an optional capability of a Starter.
// It tells how much of a window a fixer's run spent waiting at usage limits or on gate calls of its own.
// That time counts toward no timeout.
type WaitReader interface {
	WaitedWithin(run shuttleengine.RunState, from, to time.Time) time.Duration
}

var _ WaitReader = (*shuttleengine.Runner)(nil)

// Stopper is the seam a fixer strand is stopped through by guid.
// StopStrand records the stop on the strand's run, then ends the strand when it is live.
// It is a no-op for a strand that is not live.
type Stopper interface {
	StopStrand(guid string) error
}

// FinishedStopper is an optional capability of a Stopper.
// It stops the strand of a run no one waited on, and records that run done when its output files all exist.
type FinishedStopper interface {
	StopFinishedStrand(guid string) error
}

var _ FinishedStopper = (*shuttleengine.Runner)(nil)

// StopEnded stops the strand guid names of a run nothing waits on any more.
// A stopper with the FinishedStopper capability records that run done when its output files all exist.
func StopEnded(stopper Stopper, guid string) error {
	if finished, ok := stopper.(FinishedStopper); ok {
		return finished.StopFinishedStrand(guid)
	}
	return stopper.StopStrand(guid)
}

// Engines is the engine lookup a fixer's recorded engine name is resolved through.
// An empty name resolves the default engine, and DefaultName names that engine.
// EngineName names the engine a model choice launches on, which is the engine to render the fixer's prompt for.
type Engines interface {
	Lookup(name string) (shuttleengine.Engine, error)
	DefaultName() string
	shuttleengine.EngineNamer
}

// Clock is the time source of the wait, so a test advances it without waiting.
type Clock interface {
	Now() time.Time
	Sleep(time.Duration)
}

// Deps carries the seams a fixer's spawn and wait need.
type Deps struct {
	Starter Starter
	Stopper Stopper
	// Reed answers the liveness read of the wait.
	Reed    shuttleengine.ReedOps
	Engines Engines
	// ShuttleCfg and AnchorRoot locate a spawned strand's shuttle run.
	ShuttleCfg shuttleengine.Config
	AnchorRoot string
	Clock      Clock
	// Register registers a spawned strand with runproc by guid; nil leaves the strand unregistered.
	Register func(guid string) error
}

// Spec is one fixer strand's launch.
type Spec struct {
	// Prompt is the rendered prompt the strand starts with.
	Prompt []byte
	// PromptEngine names the engine Prompt was rendered for, the one ModelChoice launches on.
	PromptEngine string
	// ReportPath is the report the fixer reads, kept on the record.
	ReportPath string
	// ReplyPath is the reply file the fixer writes as its final action, and the strand's only output file.
	ReplyPath string
	// TentFolders are the folders whose files the fixer edits, which a fixer in a tent must be able to write.
	TentFolders []string
	// Role is the strand's reed role, one of Roles.
	Role string
	// RowName is the name of the recipe row the fixer serves, which its session records as its kind; empty for no row.
	RowName     string
	ModelChoice shuttleengine.ModelChoice
	// Skills are the skills the strand loads after the gate-fixer role's agents.yaml list, such as the hub's language skills.
	Skills  []string
	Segment segmentcolor.Segment
	// Timeout bounds the strand's own run.
	Timeout time.Duration
}

// SpawnOrAttach returns the fixer strand a caller waits on, and whether this call spawned it.
// A live record in store is attached to as it stands, and nothing is spawned.
// Otherwise a stale reply file is removed, and a strand is started with the reply file as its only output file.
// The strand's record is in store from before its provider's startup, so a caller that dies meanwhile leaves it live.
// The record is saved again once the provider is up, and the strand is registered through deps.Register when set.
// A start failure is returned wrapped as transient.
// It leaves no live record, unless the strand the start recorded could not be stopped.
// A run that cannot be resolved, a registration that fails or a record that cannot be saved stops the strand.
// The call then returns the joined error, wrapped as transient, so no unrecorded or unregistered strand outlives it.
// It refuses a spec.Role outside Roles, a wiring error.
func SpawnOrAttach(deps Deps, store Store, spec Spec) (*Record, bool, error) {
	if !IsFixerRole(spec.Role) {
		return nil, false, fmt.Errorf("gatefixer: %q is not a fixer role; way forward: spawn under %s or %s", spec.Role, RoleGateFixer, RoleVerifyFixer)
	}
	live, err := store.Live()
	if err != nil {
		return nil, false, fmt.Errorf("gatefixer: read the live %s record: %w", spec.Role, err)
	}
	if live != nil {
		return live, false, nil
	}
	if err := os.Remove(spec.ReplyPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, false, fmt.Errorf("gatefixer: remove the stale %s reply %s: %w", spec.Role, spec.ReplyPath, err)
	}

	starting := &startingFixer{deps: deps, store: store, spec: spec}
	run, err := deps.Starter.Start(shuttleengine.Spec{
		Prompt:       string(spec.Prompt),
		PromptEngine: spec.PromptEngine,
		OutputFiles:  []string{spec.ReplyPath},
		TentFolders:  spec.TentFolders,
		ModelChoice:  spec.ModelChoice,
		ConfigRole:   agentconfig.RoleGateFixer,
		Skills:       spec.Skills,
		Role:         spec.Role,
		RowName:      spec.RowName,
		Segment:      spec.Segment,
		Timeout:      spec.Timeout,
		OnStrand:     starting.record,
	})
	if err != nil {
		cause := fmt.Errorf("gatefixer: start the %s: %w", spec.Role, err)
		if starting.guid != "" {
			return nil, false, starting.abandon(starting.guid, cause)
		}
		return nil, false, markTransient(cause)
	}
	guid := run.StrandGUID()

	runState, runDir, err := shuttleengine.FindRun(deps.ShuttleCfg, deps.AnchorRoot, guid)
	if err != nil {
		return nil, false, starting.abandon(guid, fmt.Errorf("gatefixer: resolve the spawned %s run: %w", spec.Role, err))
	}
	if deps.Register != nil {
		if err := deps.Register(guid); err != nil {
			return nil, false, starting.abandon(guid, fmt.Errorf("gatefixer: register the spawned %s: %w", spec.Role, err))
		}
	}
	rec := newRecord(deps, spec, runState, runDir)
	if err := store.Save(rec); err != nil {
		return nil, false, starting.abandon(guid, fmt.Errorf("gatefixer: save the spawned %s record: %w", spec.Role, err))
	}
	return rec, true, nil
}

// newRecord returns the live record of the fixer of spec whose shuttle run is state in runDir, spawned now.
func newRecord(deps Deps, spec Spec, state shuttleengine.RunState, runDir string) *Record {
	return &Record{
		StrandGUID:    state.StrandGUID,
		SessionID:     state.SessionID,
		Engine:        state.Engine,
		SpawnedAt:     deps.Clock.Now().UTC().Format(time.RFC3339),
		ShuttleRunDir: runDir,
		EventsPath:    state.EventsPath,
		EventsOffset:  state.PromptOffset,
		ReportPath:    spec.ReportPath,
		ReplyPath:     spec.ReplyPath,
	}
}

// startingFixer is a fixer whose provider is not up yet.
// Its store holds a live record of at most one of its strands, the newest.
type startingFixer struct {
	deps  Deps
	store Store
	spec  Spec
	// guid is the strand whose record the store holds, empty for none.
	guid string
}

// record saves the live record of the strand state names, in place of that of an earlier strand of the same start.
// A failed save is only logged.
func (s *startingFixer) record(state shuttleengine.RunState, runDir string) {
	s.discard()
	if err := s.store.Save(newRecord(s.deps, s.spec, state, runDir)); err != nil {
		logger.Warn("gatefixer: could not record the starting fixer", "strandGUID", state.StrandGUID, "error", err)
		return
	}
	s.guid = state.StrandGUID
}

// discard drops the record the store holds of the start, if any.
// A failure is only logged.
func (s *startingFixer) discard() {
	if s.guid == "" {
		return
	}
	if err := s.store.Discard(s.guid); err != nil {
		logger.Warn("gatefixer: could not drop the record of a fixer that did not start", "strandGUID", s.guid, "error", err)
	}
	s.guid = ""
}

// abandon stops the strand guid, which a failed spawn may have left live, and drops its record once it is stopped.
// It returns cause joined with the stop's own error, wrapped as transient.
func (s *startingFixer) abandon(guid string, cause error) error {
	stopErr := s.deps.Stopper.StopStrand(guid)
	if stopErr == nil {
		s.discard()
	}
	return markTransient(errors.Join(cause, stopErr))
}

// markTransient marks err as an agent start failure a single re-run may clear.
// A start that ended on its provider's setup screen stays unmarked: only the operator clears that screen.
func markTransient(err error) error {
	if errors.Is(err, shuttleengine.ErrSetupScreen) {
		return err
	}
	return shedengine.MarkTransient(shedengine.TransientAgentStart, err)
}
