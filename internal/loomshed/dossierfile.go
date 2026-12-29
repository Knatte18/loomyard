// dossierfile.go implements the Dossier-File producer:
// a Go row that makes the run's board entry a dossier holding the writer's report, with no agent.

package loomshed

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// dossierRewriteWayForward ends a halt over a report that only a new writer session can supply.
const dossierRewriteWayForward = "way forward: run \"lym loom goto --to " + NameDarnWrite + "\", then \"lym loom resume\", which has the writer write the report"

// DossierFileDeps are the injected seams and the absolute path of the Dossier-File producer.
type DossierFileDeps struct {
	// ReportPath is the absolute path of the writer's report.
	ReportPath string
	// ChangedPaths returns the repository paths the task branch changes against its branch point.
	ChangedPaths func() ([]string, error)
	// MakeDossier makes the run's board entry a dossier with report as its body.
	// A board refusal matches boardengine.ErrDossierRefused, and a repeat with the same report writes nothing.
	MakeDossier func(report string) error
}

// dossierFile is the Dossier-File producer.
type dossierFile struct {
	name string
	deps DossierFileDeps
}

var _ shedengine.ShedProducer = (*dossierFile)(nil)

// NewDossierFile returns the producer of the Dossier-File row, identified as name.
func NewDossierFile(name string, deps DossierFileDeps) shedengine.ShedProducer {
	return &dossierFile{name: name, deps: deps}
}

// Call implements shedengine.ShedProducer.
// Done means the run's entry is a dossier holding the whole report, and the pointer names the report's file.
// A missing or blank report, a branch that changes a repository path, and a board refusal each halt the run Stuck.
// The report's file is left as it is, so a call after a halt or a crash files the same report.
func (p *dossierFile) Call(ctx context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	if err := entryErr(ctx, p.name); err != nil {
		return "", shedengine.OutputPointer{}, err
	}

	report, err := os.ReadFile(p.deps.ReportPath)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", shedengine.OutputPointer{}, p.fail(ctx, "read the report", err)
	}
	if strings.TrimSpace(string(report)) == "" {
		return p.halt(ctx, fmt.Sprintf("the run's report %s is missing or empty; %s", p.deps.ReportPath, dossierRewriteWayForward))
	}

	changed, err := p.deps.ChangedPaths()
	if err != nil {
		return "", shedengine.OutputPointer{}, p.fail(ctx, "read the task branch's changes", err)
	}
	if len(changed) > 0 {
		return p.halt(ctx, fmt.Sprintf("the task branch changes %s, and a run that ends as a dossier lands nothing; "+
			"way forward: commit the removal of those changes on the task branch, then run \"lym loom resume\"", strings.Join(changed, ", ")))
	}

	err = p.deps.MakeDossier(string(report))
	if errors.Is(err, boardengine.ErrDossierRefused) {
		return p.halt(ctx, fmt.Sprintf("%v; the report is kept at %s; "+
			"way forward: fix what the refusal names, then run \"lym loom resume\"; "+
			"only the orch or the operator restores an absent or done entry of the run as an open task, with \"lym board upsert\" or \"lym board set-status\", "+
			"so a run's agent names the entry to the orch", err, p.deps.ReportPath))
	}
	if err != nil {
		return "", shedengine.OutputPointer{}, p.fail(ctx, "make the board entry a dossier", err)
	}

	return shedengine.Done, shedengine.OutputPointer{Path: p.deps.ReportPath}, nil
}

// halt returns the Stuck verdict that halts the run with reason, or the cancellation error when ctx was cancelled.
func (p *dossierFile) halt(ctx context.Context, reason string) (shedengine.Outcome, shedengine.OutputPointer, error) {
	if err := cancelErr(ctx, p.name); err != nil {
		return "", shedengine.OutputPointer{}, err
	}
	return shedengine.Stuck, shedengine.OutputPointer{Reason: reason, Halt: true}, nil
}

// fail returns the error of a failed step, or the cancellation error when ctx was cancelled.
func (p *dossierFile) fail(ctx context.Context, step string, err error) error {
	if cancelled := cancelErr(ctx, p.name); cancelled != nil {
		return cancelled
	}
	return fmt.Errorf("loomshed: %s: %s: %w; way forward: the fault is transient, re-step the %s row", p.name, step, err, p.name)
}
