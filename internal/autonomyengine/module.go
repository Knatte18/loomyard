// module.go declares the autonomy module, its seams and its tick.

package autonomyengine

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// Deps is what a module needs of its dobby's environment.
type Deps struct {
	// Sender is the module's scoped program name, which its mail is signed as and its hub events name as their actor.
	Sender string
	// Mail mails receiver one line signed as Sender.
	Mail func(receiver, line string) error
	// Orch resolves the dobby's orch strand and reports whether one is recorded.
	Orch func() (strand string, recorded bool)
	// Level reads the autonomy reading of the dobby's own worktree, which decides whether the module runs.
	Level func() stopclass.Reading
	// Verb runs `lym` with args as a child under the module's unscoped program name.
	// It decodes the last envelope the child prints into envelope.
	// A refusal is an envelope too; a child that prints none is an error.
	Verb func(ctx context.Context, envelope any, args ...string) error
	// StencilsDir is the directory the module reads its stencils from.
	StencilsDir string
	// Paths holds the module's files.
	Paths Paths
	// Record appends a hub event.
	// Nil records none.
	Record func(hubevents.Draft)
}

// Module is the autonomy module of one dobby.
// Tick is safe for concurrent use: it runs under one lock.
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

// Tick runs one tick of the module at now, and does nothing while the dobby's worktree reads a level it does not run at.
// It offers the orch the releasable draft tasks, and removes the forward files past their retention.
// Each step's failure is logged once per episode and the later steps still run.
// Tick returns the failures joined.
func (m *Module) Tick(ctx context.Context, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !stopclass.RunsModule(m.deps.Level()) {
		return nil
	}
	return errors.Join(
		m.noteStep("offer the draft tasks", m.offerDrafts(ctx, now)),
		m.noteStep("prune the forwards", pruneForwards(m.deps.Paths.ForwardsDir, now)),
	)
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
