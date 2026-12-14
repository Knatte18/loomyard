// runprobe.go runs a new lym binary's probe and reads the commit it answers with.

package lymrelease

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
)

// probeOutputDelay bounds how long the probe's output is read after the probe exited.
const probeOutputDelay = 10 * time.Second

// RunProbe runs the probe of the lym binary at path lym and returns the commit it names.
// The probe is killed once bound runs out.
// An error wrapping ErrProbeInterrupted says the probe did not get to judge the binary.
// That is when ctx ended, the binary was still open for writing, or the machine could not start the process.
// It is also when SIGTERM or SIGKILL ended the probe within its bound.
func RunProbe(ctx context.Context, lym string, bound time.Duration) (string, error) {
	probeCtx, cancel := context.WithTimeout(ctx, bound)
	defer cancel()
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(probeCtx, lym, ProbeGroup, ProbeVerb)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = probeOutputDelay
	logger.Info("lymrelease: spawn the probe of a release's lym", "binary", lym)
	err := cmd.Run()
	logger.Info("lymrelease: the probe of a release's lym ended", "binary", lym, "err", err)
	if err != nil {
		boundExpired := errors.Is(probeCtx.Err(), context.DeadlineExceeded)
		if ctx.Err() != nil || proc.IsSpawnBusy(err) || lackedResources(err) || (!boundExpired && endedBySignal(err)) {
			return "", fmt.Errorf("%w: %w", ErrProbeInterrupted, err)
		}
		return "", fmt.Errorf("probe %s: %w: %s", lym, err, strings.TrimSpace(stdout.String()+stderr.String()))
	}
	var answer map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &answer); err != nil {
		return "", fmt.Errorf("decode the answer of the probe of %s: %w", lym, err)
	}
	commit, ok := answer[ProbeCommitKey].(string)
	if !ok {
		return "", fmt.Errorf("the probe of %s names no %s", lym, ProbeCommitKey)
	}
	return commit, nil
}

// lackedResources reports whether err says the machine was out of processes, memory or open files.
func lackedResources(err error) bool {
	return errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.ENOMEM) ||
		errors.Is(err, syscall.EMFILE) || errors.Is(err, syscall.ENFILE)
}

// endedBySignal reports whether SIGTERM or SIGKILL ended the process whose run returned err.
func endedBySignal(err error) bool {
	var exited *exec.ExitError
	if !errors.As(err, &exited) {
		return false
	}
	status, ok := exited.Sys().(syscall.WaitStatus)
	return ok && status.Signaled() && (status.Signal() == syscall.SIGTERM || status.Signal() == syscall.SIGKILL)
}
