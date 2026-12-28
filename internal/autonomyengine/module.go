// module.go declares the autonomy module, its seams and its tick.

package autonomyengine

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/forwardfile"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// Deps is what a module needs of its dobby's environment.
type Deps struct {
	// Sender is the module's scoped program name, which its mail is signed as and its hub events name as their actor.
	Sender string
	// Mail mails receiver one line signed as Sender.
	Mail func(receiver, line string) error
	// Orch resolves the orch strand every mail but a triage item goes to, and reports whether one is recorded.
	Orch func() (strand string, recorded bool)
	// LineOrch resolves the dobby's own worktree's live orch, which triage, sweep and triage-conclusion lines are mailed to.
	// It reports false while that orch is not live.
	LineOrch func() (strand string, recorded bool)
	// Level reads the autonomy reading of the dobby's own worktree, which decides whether the module runs.
	Level func() stopclass.Reading
	// Verb runs `lym` with args as a child under the module's unscoped program name.
	// It decodes the last envelope the child prints into envelope.
	// A refusal is an envelope too; a child that prints none is an error.
	Verb func(ctx context.Context, envelope any, args ...string) error
	// IsSketch reports whether an entry of kind carrying labels is a Sketch, as the board reads it.
	IsSketch func(kind string, labels []string) bool
	// IsDossier reports whether an entry of kind carrying labels is a dossier, as the board reads it.
	IsDossier func(kind string, labels []string) bool
	// StencilsDir is the directory the module reads its stencils from.
	StencilsDir string
	// Paths holds the module's files.
	Paths Paths
	// Record appends a hub event.
	// Nil records none.
	Record func(hubevents.Draft)
}

// Module is the autonomy module of one dobby.
// Tick and Hand are safe for concurrent use.
type Module struct {
	deps Deps

	mu sync.Mutex
	// failing holds the steps whose last run failed, so a step logs its failure once per episode.
	failing map[string]bool
	// plannedAt is when the module last read the release offers, zero before its first read.
	plannedAt time.Time
}

// New builds the module over deps and reads nothing.
func New(deps Deps) *Module {
	return &Module{deps: deps, failing: map[string]bool{}}
}

// Runs reports whether the module runs at the dobby's worktree's reading as it reads now.
func (m *Module) Runs() bool {
	return stopclass.RunsModule(m.deps.Level())
}

// TickInput is what one probe tick of the dobby tells the module.
type TickInput struct {
	// Now is the tick's time.
	Now time.Time
	// IntakeInterval is beam.intake_interval_min on a tick of the prime's dobby that schedules, and zero otherwise.
	// Zero runs no intake timer.
	IntakeInterval time.Duration
}

// TickOutcome is what one tick tells the dobby.
type TickOutcome struct {
	// OwesTriageLine reports that the intake timer listed the issues and started no agent, which owes triage its line.
	OwesTriageLine bool
}

// Tick runs the module's timers once, and does nothing while the dobby's worktree reads a level it does not run at.
// It offers the orch the releasable draft tasks and runs the intake timer.
// It also removes the forward files past their retention, and forgets each mailed board-tidy report whose file is gone.
// Each step's failure is logged once per episode and the later steps still run.
// Tick returns the failures joined.
func (m *Module) Tick(ctx context.Context, in TickInput) (TickOutcome, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	reading := m.deps.Level()
	if !stopclass.RunsModule(reading) {
		return TickOutcome{}, nil
	}
	owes, intakeErr := m.runIntake(ctx, in.Now, in.IntakeInterval, reading)
	return TickOutcome{OwesTriageLine: owes}, errors.Join(
		m.noteStep("offer the draft tasks", m.offerDrafts(ctx, in.Now)),
		m.noteStep("run the intake timer", intakeErr),
		m.noteStep("prune the forwards", forwardfile.Prune(m.deps.Paths.ForwardsDir, nil, in.Now)),
		m.noteStep("forget the settled tidy reports", m.forgetSettledTidies()),
	)
}

// updateCache applies change to the module's cache under its lock, keeping every field change leaves alone.
func (m *Module) updateCache(change func(*cache)) error {
	err := state.UpdateJSON(m.deps.Paths.CachePath, m.deps.Paths.CacheLockPath, func(current cache, _ bool) (cache, error) {
		change(&current)
		return current, nil
	})
	if err != nil {
		return fmt.Errorf("write the module's cache: %w", err)
	}
	return nil
}

// readCacheField reads the module's cache under paths and returns what field takes from it.
func readCacheField[T any](paths Paths, field func(cache) T) (T, error) {
	stored, _, err := state.ReadJSON[cache](paths.CachePath, paths.CacheLockPath)
	if err != nil {
		var zero T
		return zero, fmt.Errorf("read the module's cache: %w", err)
	}
	return field(stored), nil
}

// record appends a lym-settle hub event of the module for entry slug, and does nothing without a recorder.
func (m *Module) record(slug, what, why string) {
	if m.deps.Record == nil {
		return
	}
	m.deps.Record(hubevents.Draft{
		Actor: m.deps.Sender,
		Entry: hubevents.Entry{Slug: slug},
		Kind:  hubevents.KindSettle,
		What:  what,
		Why:   why,
		Class: hubevents.ClassLymSettle,
	})
}

// noteStep logs err once when step's run fails after one that succeeded, clears the mark on success, and returns err.
func (m *Module) noteStep(step string, err error) error {
	if err == nil {
		delete(m.failing, step)
		return nil
	}
	if !m.failing[step] {
		m.failing[step] = true
		logger.Warn("autonomyengine: a tick step failed", "step", step, "error", err)
	}
	return err
}
