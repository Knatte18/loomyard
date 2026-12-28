// recapture.go takes the baseline capture again for a row that merged the parent into the task before any code change.
// Afterwards the row counts only the capture taken on the merged tree.

package driftengine

import (
	"context"
	"errors"
	"fmt"
)

// Recapture takes the main capture again on tip, the parent tip the row named name merged into the task.
// It returns the row's Stuck reason, or empty when the row goes on.
// It takes none with drift switched off, with no scope recorded, or with a scope of off or a deferred one.
// It waits for a running or queued capture to end, and takes none when a passed capture on tip exists then.
// It also waits for the capture it starts.
// A capture that is refused, or that leaves no passed record on tip,
// gives a reason that opens with the capture and defer halt prefixes and names its ways forward.
// A drift config that fails to load, or that refuses the capture step, gives a reason without those prefixes,
// which names lym loom resume.
// Once a recorded scope calls for a capture, it commits the durable drift directory on every way out.
func Recapture(ctx context.Context, name string, d Deps, tip string) (string, error) {
	err := requireSeams(name,
		seam{"Config", d.Config != nil},
		seam{"Status", d.Status != nil},
		seam{"Head", d.Head != nil},
		seam{"BranchPoint", d.BranchPoint != nil},
		seam{"DirtyPaths", d.DirtyPaths != nil},
		seam{"Commit", d.Commit != nil},
		seam{"StartCapture", d.StartCapture != nil},
		seam{"RunCapture", d.RunCapture != nil},
		seam{"Sleep", d.Sleep != nil},
	)
	if err != nil {
		return "", err
	}
	cfg, err := d.Config()
	if err != nil {
		return fmt.Sprintf("%v; then lym loom resume", err), nil
	}
	if !cfg.Enabled {
		return "", nil
	}
	records, err := ReadRecords(d)
	if err != nil {
		return "", err
	}
	if !records.ScopeFound || records.Scope.Scope == ScopeOff || records.Scope.Deferred {
		return "", nil
	}

	reason, err := recapture(ctx, name, d, cfg, tip)
	if commitErr := d.Commit([]string{DirRel()}); commitErr != nil {
		return "", errors.Join(err, fmt.Errorf("drift: %s: commit the drift records: %w", name, commitErr))
	}
	return reason, err
}

// recapture runs the capture step on tip over a recorded scope and commits nothing.
// It returns the row's Stuck reason, or empty when the row goes on.
func recapture(ctx context.Context, name string, d Deps, cfg Config, tip string) (string, error) {
	if err := awaitCaptureEnd(ctx, d.Paths, d.Sleep); err != nil {
		return "", err
	}
	capture, found, err := ReadCapture(d.Paths)
	if err != nil {
		return "", err
	}
	if found && capture.State == CapturePassed && capture.Head == tip {
		return "", nil
	}
	if _, err := cfg.Step(stepCapture); err != nil {
		return fmt.Sprintf("%v; then lym loom resume", err), nil
	}

	reason, ran, record, err := startMainCapture(ctx, name, d)
	if err != nil || reason != "" {
		return reason, err
	}
	if !ran {
		if err := awaitCaptureEnd(ctx, d.Paths, d.Sleep); err != nil {
			return "", err
		}
		if record, found, err = ReadCapture(d.Paths); err != nil {
			return "", err
		}
		if !found {
			return fmt.Sprintf("%sthe capture on %s left no capture record; way forward: lym loom resume to capture again, or %s", deferrableCaptureHalt, tip, deferWay), nil
		}
	}
	if record.State == CapturePassed && record.Head == tip {
		return "", nil
	}
	return fmt.Sprintf("%sthe capture on %s ended %s (%s) at %s%s; way forward: %s", deferrableCaptureHalt, tip, record.State, record.Reason, record.Head, logClause(record.Log), awaitWaysForward(true)), nil
}
