// step_test.go covers step's wiring: the bootstrap-stage classification, and the busy and owner refusals.
// step's success envelope cannot be reached in an untagged test without a real fabric and a real reed session,
// so the classification is tested directly instead.

package loomcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedbuild"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shedverbs"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestStepKindForBootstrapStage tables the mapping from bootstrapStage to step's refusal-kind vocabulary.
// bootstrapStageSeed maps to stepKindUnseeded, and bootstrapStageOwnership maps to stepKindOwnership.
// Every other stage maps to stepKindBootstrap: bootstrapStageOrigin, bootstrapStageCommit and bootstrapStageNone.
func TestStepKindForBootstrapStage(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		stage bootstrapStage
		want  string
	}{
		{"Seed", bootstrapStageSeed, shedverbs.KindUnseeded},
		{"Ownership", bootstrapStageOwnership, shedverbs.KindOwnership},
		{"Origin", bootstrapStageOrigin, shedverbs.KindBootstrap},
		{"Commit", bootstrapStageCommit, shedverbs.KindBootstrap},
		{"None", bootstrapStageNone, shedverbs.KindBootstrap},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := stepKindForBootstrapStage(tt.stage); got != tt.want {
				t.Errorf("stepKindForBootstrapStage(%v) = %q; want %q", tt.stage, got, tt.want)
			}
		})
	}
}

func TestStepCmd_RefusesARunOwnedElsewhereUnlessADriverDrivesIt(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	elsewhere := ownerVerdict{Owner: "there", AdoptSubject: "beam", Elsewhere: true}
	tests := []struct {
		name       string
		verdict    ownerVerdict
		verdictErr error
		// driverLock makes the test hold the run's driver lock, as the driver whose child steps does.
		driverLock bool
		wantCalls  int
		// wantKind is the refusal's kind, empty for a step that must go past the owner check.
		wantKind    string
		wantMessage []string
	}{
		{name: "OwnedElsewhere", verdict: elsewhere, wantCalls: 2, wantKind: shedverbs.KindBusy, wantMessage: []string{`"there"`, "way forward:", "lym adopt beam"}},
		{name: "OwnerNotJudged", verdictErr: errors.New("origin reconcile exploded"), wantCalls: 1, wantKind: shedverbs.KindBootstrap, wantMessage: []string{"origin reconcile exploded", "way forward:", `"lym loom step"`}},
		{name: "StepOfALiveDriver", verdict: elsewhere, driverLock: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c, _ := newDriverReceiver(t)
			calls := 0
			c.ownerOf = func(*lymcwd.Location, string) (ownerVerdict, error) {
				calls++
				return tt.verdict, tt.verdictErr
			}
			if tt.driverLock {
				holdTestLock(t, shedrun.DriverLock(c.location, c.runID))
			}
			writeStatusFixture(t, c.shedPaths.StatusPath, c.shedPaths.StatusLockPath, shedengine.Status{State: shedengine.StatePaused})

			var out bytes.Buffer
			clihelp.Execute(loomVerbCommand(c, "step"), &out, nil)

			var envelope struct {
				Error string `json:"error"`
				Kind  string `json:"kind"`
			}
			if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
				t.Fatalf("decode envelope %q: %v", out.String(), err)
			}
			// An arbiter attempt is judged by the same check before its verdict is applied.
			if tt.wantKind == shedverbs.KindBusy {
				err := c.loomConsumeAttempt(context.Background(), "1")
				if !errors.Is(err, shedengine.ErrShedBusy) || err.Error() != envelope.Error {
					t.Errorf("loomConsumeAttempt() = %v; want the step's message %q, wrapping shedengine.ErrShedBusy", err, envelope.Error)
				}
			}
			if calls != tt.wantCalls {
				t.Errorf("step called ownerOf %d times; want %d", calls, tt.wantCalls)
			}
			if tt.wantKind == "" {
				if strings.Contains(envelope.Error, "lym adopt") {
					t.Errorf("step error = %q; want it to go past the owner check", envelope.Error)
				}
				return
			}
			if envelope.Kind != tt.wantKind {
				t.Errorf("step refusal kind = %q; want %q; envelope %s", envelope.Kind, tt.wantKind, out.String())
			}
			for _, want := range tt.wantMessage {
				if !strings.Contains(envelope.Error, want) {
					t.Errorf("step refusal error = %q; want it to carry %q", envelope.Error, want)
				}
			}
			if _, found, err := shedrun.ReadSeed(c.location, shedrun.SelfRunID); err != nil || found {
				t.Errorf("shedrun.ReadSeed after the refusal = found %v, %v; want no seed", found, err)
			}
		})
	}
}

func TestStepCmd_BusyRefusal_BeforeBootstrap(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir := t.TempDir()
	lockPath := filepath.Join(dir, "run.lock")

	held, err := lock.AcquireWriteLock(lockPath)
	if err != nil {
		t.Fatalf("lock.AcquireWriteLock(%q) = %v; want nil", lockPath, err)
	}
	t.Cleanup(func() { _ = held.Release() })

	c := &loomCLI{
		location:    &lymcwd.Location{HubPath: dir, WorktreeName: "pair", AnchorRel: "."},
		frictionDir: filepath.Join(dir, "friction"),
		probeGrace:  time.Millisecond,
		shedPaths: shedbuild.ShedPaths{
			LockPath:       lockPath,
			StatusPath:     filepath.Join(dir, "status.json"),
			StatusLockPath: filepath.Join(dir, "status.json.lock"),
		},
	}
	// The status file is seeded to match the handoff voucher,
	// so an observation taken before the probe would consume that voucher and write a crash-resume note.
	handoffPath := loomengine.LoomHandoffVoucher(c.location)
	if err := os.MkdirAll(filepath.Dir(handoffPath), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(handoffPath), err)
	}
	recordHandoffVoucher(handoffPath, loomengine.LoomHandoffVoucherLock(c.location), 1, shedengine.StateRunning)
	writeStatusFixture(t, c.shedPaths.StatusPath, c.shedPaths.StatusLockPath, shedengine.Status{
		CurrentProducer: loomshed.NameWeave,
		State:           shedengine.StateRunning,
		History:         make([]shedengine.HistoryEntry, 1),
	})

	var out bytes.Buffer
	exitCode := clihelp.Execute(loomVerbCommand(c, "step"), &out, nil)

	if exitCode != 1 {
		t.Errorf("stepCmd() exit code = %d; want 1", exitCode)
	}
	if !strings.Contains(out.String(), `"ok":false`) {
		t.Errorf("stepCmd() output missing ok:false envelope; got: %q", out.String())
	}
	if !strings.Contains(out.String(), `"kind":"busy"`) {
		t.Errorf("stepCmd() output missing kind:busy; got: %q", out.String())
	}
	if !strings.Contains(out.String(), `"transient":""`) {
		t.Errorf("stepCmd() output missing transient:\"\"; got: %q", out.String())
	}
	if !strings.Contains(out.String(), "lym loom pause --after "+loomshed.NameWeave) {
		t.Errorf("stepCmd() output missing the lym loom pause --after remedy; got: %q", out.String())
	}

	// seedAndCommitBootstrap would have written the loom seed.
	// Its absence afterwards proves the early probe fired first.
	if _, found, err := shedrun.ReadSeed(c.location, shedrun.SelfRunID); err != nil || found {
		t.Errorf("shedrun.ReadSeed after a busy refusal = found %v, %v; want no seed (the bootstrap must not have run)", found, err)
	}
	if _, err := os.Stat(handoffPath); err != nil {
		t.Errorf("handoff voucher %q = %v after a busy refusal; want it left in place", handoffPath, err)
	}
	notePath := filepath.Join(c.frictionDir, "loom-crash-resume.md")
	if _, err := os.Stat(notePath); !os.IsNotExist(err) {
		t.Errorf("crash-resume note %q = %v after a busy refusal; want none written", notePath, err)
	}
}
