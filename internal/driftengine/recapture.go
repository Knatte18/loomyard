// recapture.go takes the baseline capture again for a row that merged the parent into the task before any code change.
// The capture moves the old baseline to a backup, so Drift-Await then counts the capture taken on the merged tree.

package driftengine

import (
	"context"
	"errors"
	"fmt"
)

// Recapture takes the main capture again on tip, the parent tip the row named name merged into the task.
// It returns the row's Stuck reason, or empty when the row goes on.
// It takes none with drift switched off, with no scope recorded, or with a scope of off or a deferred one.
// It waits while a capture holds the capture lock, and takes none when a passed capture on tip exists then.
// Otherwise it starts the capture as Drift-Baseline does and waits until the capture lock reads free.
// Only then does it read the capture record.
// A refused, failed or unrecorded capture gives a reason that opens with CaptureHaltPrefix and DeferHaltPrefix.
// That reason names its ways forward.
// `lym drift capture` and `lym drift defer` are each admitted at the halt it leaves.
// A drift config that fails to load is a reason naming lym loom resume.
// The durable drift directory is committed on every way out past the scope read.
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

// recapture runs Recapture's capture step over a recorded scope, with no commit.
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
