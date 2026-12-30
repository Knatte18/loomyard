// seams.go builds the drift engine's seams and requests over one worktree.
// No seam may open the fabric or read a file before it is called.

package driftcli

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// The bounds a capture start, a capture's lock and a compare's marker take, in production.
const (
	// captureRecordWait bounds how long a capture start waits for its child's running record.
	captureRecordWait = 30 * time.Second
	// captureRecordPoll is the interval at which a capture start reads that record.
	captureRecordPoll = 50 * time.Millisecond
	// captureLockRetry bounds how long a main capture retries a capture lock a reader's probe holds.
	captureLockRetry = 2 * time.Second
	// compareLockRetry bounds how long a compare retries a compare marker a reader's probe holds.
	compareLockRetry = 2 * time.Second
)

// RecordsDeps returns the seams that read and commit the drift records of location's worktree, and no other.
func RecordsDeps(location *lymcwd.Location) driftengine.Deps {
	return driftengine.Deps{
		Paths: driftengine.NewPaths(location.AnchorPath()),
		CommitWithTrailers: func(relPaths []string, trailers []fabriclayout.Trailer) error {
			message := fmt.Sprintf("loom: drift records for %s", location.WorktreeName)
			_, _, err := fabricengine.CommitAnchoredPathsWithTrailers(fabricengine.NewMutations(""), location, relPaths, message, trailers, fabricengine.EnvSyncOptions())
			return err
		},
		TrailerCommit: func(key string, newest bool) (fabriclayout.TrailerCommit, bool, error) {
			return fabricengine.FindTrailerCommit(location, key, newest)
		},
		FileAt: func(rev, relPath string) ([]byte, bool, error) {
			return fabricengine.AnchoredFileAt(location, rev, relPath)
		},
	}
}

// WorktreeDeps returns the seams that location alone decides:
// the records seams, the config, the code HEAD, the judge snapshot's directory, the current capture and the compare.
// The caller sets every other seam its use needs, the run status, branch point and dirty paths among them.
// The current capture runs in the gate slot the process's own gate holds, when it runs inside one.
func WorktreeDeps(location *lymcwd.Location) driftengine.Deps {
	deps := RecordsDeps(location)
	deps.WorktreeRoot = location.WorktreePath()
	deps.Config = func() (driftengine.Config, error) {
		return driftengine.LoadConfig(fabricengine.ConfigDirs(location))
	}
	deps.Head = func() (string, error) {
		fabric, err := fabricengine.Open(location)
		if err != nil {
			return "", err
		}
		return fabric.HeadSHA()
	}
	deps.JudgeSnapshotDir = driftengine.JudgeSnapshotDir(fabriclayout.HubScratchDir(location.HubPath), location.WorktreeName)
	deps.CaptureCurrent = func(ctx context.Context) (driftengine.CurrentCapture, error) {
		step, err := loadStep(location, "capture")
		if err != nil {
			return driftengine.CurrentCapture{}, err
		}
		request, err := captureRequest(location, step)
		if err != nil {
			return driftengine.CurrentCapture{}, err
		}
		request.InheritedSlot = os.Getenv(gateslot.InheritEnv)
		return driftengine.CaptureCurrent(ctx, request)
	}
	deps.Compare = func(ctx context.Context) (driftengine.CompareResult, error) {
		step, err := loadStep(location, "compare")
		if err != nil {
			return driftengine.CompareResult{}, err
		}
		request, err := compareRequest(location, step)
		if err != nil {
			return driftengine.CompareResult{}, err
		}
		return driftengine.RunCompare(ctx, request)
	}
	return deps
}

// MainCaptureRequest returns the main capture of location's worktree, with the capture step the hub's config declares.
// deps must set the run status, HEAD, branch point and dirty paths, which its precondition reads.
// It names no inherited gate slot, so the capture takes a slot of its own unless the caller names one.
func MainCaptureRequest(location *lymcwd.Location, deps driftengine.Deps) (driftengine.CaptureRequest, error) {
	step, err := loadStep(location, "capture")
	if err != nil {
		return driftengine.CaptureRequest{}, err
	}
	request, err := captureRequest(location, step)
	if err != nil {
		return driftengine.CaptureRequest{}, err
	}
	request.Check = func() (string, error) { return admittedHead(driftengine.CheckStartedCaptureFacts(deps)) }
	request.LockRetry = captureLockRetry
	return request, nil
}

// SpawnRequest describes the start of the detached capture child of executable over location's worktree.
// The child starts in the anchored directory, the one cwd its verb accepts.
func SpawnRequest(location *lymcwd.Location, executable string) driftengine.SpawnRequest {
	return driftengine.SpawnRequest{
		Executable: executable,
		AnchorDir:  location.AnchorPath(),
		Paths:      driftengine.NewPaths(location.AnchorPath()),
		RunProcDir: fabriclayout.RunProcDir(location.HubPath),
		Owner:      location.WorktreeName,
		WaitDir:    gateslot.WaitDir(location.AnchorPath()),
		RecordWait: captureRecordWait,
		Poll:       captureRecordPoll,
	}
}

// admittedHead returns head, the HEAD a main capture was judged at.
// A failed read or else the capture's refusal comes back as the error instead.
func admittedHead(head string, refusal, err error) (string, error) {
	if err != nil {
		return "", err
	}
	if refusal != nil {
		return "", refusal
	}
	return head, nil
}

// loadStep returns the command step the hub's drift config declares under name, with the hub's environment.
func loadStep(location *lymcwd.Location, name string) (driftengine.CommandStep, error) {
	dirs := fabricengine.ConfigDirs(location)
	cfg, err := driftengine.LoadConfig(dirs)
	if err != nil {
		return driftengine.CommandStep{}, err
	}
	return cfg.StepWithHubEnv(name, dirs)
}

// captureRequest describes a capture of step over location's worktree, in the worktree's gate tent when it has one.
// It sets no precondition, lock bound or inherited slot.
// A relative step dir is joined onto the worktree root, and a step with no dir runs in the anchored directory.
func captureRequest(location *lymcwd.Location, step driftengine.CommandStep) (driftengine.CaptureRequest, error) {
	tent, err := hubgeom.GateTent(location)
	return driftengine.CaptureRequest{
		Tent:        tent,
		Paths:       driftengine.NewPaths(location.AnchorPath()),
		WorktreeDir: location.WorktreePath(),
		AnchorDir:   location.AnchorPath(),
		Step:        step,
		Pool:        hubgeom.GateSlots(location),
		WaitDir:     gateslot.WaitDir(location.AnchorPath()),
		Timeout:     stepTimeout(step),
		Now:         time.Now,
	}, err
}

// compareRequest describes a compare of step over location's worktree, in the worktree's gate tent when it has one.
// A relative step dir is joined onto the worktree root, and a step with no dir runs in the anchored directory.
func compareRequest(location *lymcwd.Location, step driftengine.CommandStep) (driftengine.CompareRequest, error) {
	tent, err := hubgeom.GateTent(location)
	return driftengine.CompareRequest{
		Tent:        tent,
		Paths:       driftengine.NewPaths(location.AnchorPath()),
		WorktreeDir: location.WorktreePath(),
		AnchorDir:   location.AnchorPath(),
		Step:        step,
		Pool:        hubgeom.GateSlots(location),
		WaitDir:     gateslot.WaitDir(location.AnchorPath()),
		Timeout:     stepTimeout(step),
		Now:         time.Now,
		LockRetry:   compareLockRetry,
	}, err
}

// stepTimeout returns how long a declared step may run.
func stepTimeout(step driftengine.CommandStep) time.Duration {
	return time.Duration(step.TimeoutMin) * time.Minute
}
