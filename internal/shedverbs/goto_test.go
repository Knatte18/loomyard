// goto_test.go covers the generic goto body: a blocked run moves onto the named row paused,
// and each refusal names its way forward, listing the valid producers where the target is at fault.

package shedverbs

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestGotoCmd_MovesBlockedRunOntoRow asserts a blocked run lands paused on the target and the file is updated.
func TestGotoCmd_MovesBlockedRunOntoRow(t *testing.T) {
	tiergate.Require(t, 0)
	paths := newTestPaths(t)
	seedStatus(t, paths, "B", shedengine.StateBlocked)
	// A goto leaves the run's scratch directory alone, so a gate findings file kept there survives it.
	findings := filepath.Join(filepath.Dir(paths.LockPath), "gate-findings", "B.md")
	if err := os.MkdirAll(filepath.Dir(findings), 0o755); err != nil {
		t.Fatalf("create the findings directory: %v", err)
	}
	if err := os.WriteFile(findings, []byte("kept findings"), 0o644); err != nil {
		t.Fatalf("write the findings file: %v", err)
	}

	spec := gotoSpec(paths)
	spec.Caller = "orch"
	cmd := gotoCmd(gotoTexts(), spec)
	if got := cmd.Annotations[clihelp.AudienceAnnotation]; got != clihelp.AudienceOperator {
		t.Errorf("audience annotation = %q; want the text's %q", got, clihelp.AudienceOperator)
	}

	env, code := execEnvelope(t, cmd, []string{"--to", "A"})
	if code != 0 {
		t.Fatalf("exit code = %d; want 0 (env %v)", code, env)
	}
	if env["current_producer"] != "A" || env["state"] != "paused" {
		t.Errorf("envelope current_producer/state = %v/%v; want A/paused", env["current_producer"], env["state"])
	}
	if env["run_id"] != "run-1" || env["status_file"] != paths.StatusPath {
		t.Errorf("envelope run_id/status_file = %v/%v", env["run_id"], env["status_file"])
	}

	st, found, err := state.ReadJSON[shedengine.Status](paths.StatusPath, paths.StatusLockPath)
	if err != nil || !found {
		t.Fatalf("re-read status: found=%v err=%v", found, err)
	}
	if st.CurrentProducer != "A" || st.State != shedengine.StatePaused {
		t.Errorf("status = %s/%s; want A/paused", st.CurrentProducer, st.State)
	}
	if len(st.History) != 1 || st.History[0].By != "orch" {
		t.Errorf("History = %+v; want one goto entry labelled orch", st.History)
	}
	if kept, err := os.ReadFile(findings); err != nil || string(kept) != "kept findings" {
		t.Errorf("findings file = %q, %v; want it left in place by the goto", kept, err)
	}

	t.Run("ByShedOverridesTheCaller", func(t *testing.T) {
		paths := newTestPaths(t)
		seedStatus(t, paths, "B", shedengine.StateBlocked)
		spec := gotoSpec(paths)
		spec.Caller = "orch"

		if env, code := execEnvelope(t, gotoCmd(gotoTexts(), spec), []string{"--to", "A", "--by", "shed"}); code != 0 {
			t.Fatalf("exit code = %d; want 0 (env %v)", code, env)
		}
		st, _, err := state.ReadJSON[shedengine.Status](paths.StatusPath, paths.StatusLockPath)
		if err != nil || len(st.History) != 1 || st.History[0].By != "shed" {
			t.Errorf("History, err = %+v, %v; want one goto entry labelled shed", st.History, err)
		}
	})
}

// TestGotoCmd_RefusesMissingOrUnknownTarget asserts both refusals end in a way forward listing the valid producer names.
func TestGotoCmd_RefusesMissingOrUnknownTarget(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name     string
		args     []string
		wantText string
	}{
		{name: "NoTo", args: nil, wantText: "way forward: re-run goto with --to naming one of: A, B"},
		{name: "UnknownRow", args: []string{"--to", "Nope"}, wantText: "way forward: re-run goto with --to naming one of: A, B"},
		{name: "ByOtherThanShed", args: []string{"--to", "B", "--by", "orch"}, wantText: "--by takes only shed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			paths := newTestPaths(t)
			seedStatus(t, paths, "B", shedengine.StateBlocked)
			before, err := os.ReadFile(paths.StatusPath)
			if err != nil {
				t.Fatalf("read status: %v", err)
			}

			env, code := execEnvelope(t, gotoCmd(gotoTexts(), gotoSpec(paths)), tt.args)
			if code != 1 {
				t.Fatalf("exit code = %d; want 1", code)
			}
			msg, _ := env["error"].(string)
			if !strings.Contains(msg, tt.wantText) {
				t.Errorf("error %q does not contain %q", msg, tt.wantText)
			}
			if tt.name == "ByOtherThanShed" && !strings.HasSuffix(msg, "way forward: re-run goto without --by") {
				t.Errorf("error %q does not end in the way forward to re-run goto without --by", msg)
			}
			if after, _ := os.ReadFile(paths.StatusPath); !bytes.Equal(before, after) {
				t.Errorf("status file changed on a refusal: %s -> %s", before, after)
			}
		})
	}
}

// TestGotoCmd_RefusesHeldRunLock asserts a held run lock names lym shed pause --after <current_producer>.
func TestGotoCmd_RefusesHeldRunLock(t *testing.T) {
	tiergate.Require(t, 0)
	paths := newTestPaths(t)
	seedStatus(t, paths, "B", shedengine.StateBlocked)
	held, locked, err := lock.TryAcquireWriteLock(paths.LockPath)
	if err != nil || !locked {
		t.Fatalf("acquire run lock: locked=%v err=%v", locked, err)
	}
	defer held.Release()

	env, code := execEnvelope(t, gotoCmd(gotoTexts(), gotoSpec(paths)), []string{"--to", "A"})
	if code != 1 {
		t.Fatalf("exit code = %d; want 1", code)
	}
	if msg, _ := env["error"].(string); !strings.Contains(msg, "lym shed pause run-1 --after <current_producer>") {
		t.Errorf("error %q does not name lym shed pause run-1 --after <current_producer>", msg)
	}
	if kind, _ := env["kind"].(string); kind != shedengine.ShedBusyKind {
		t.Errorf("kind = %q; want %q", kind, shedengine.ShedBusyKind)
	}
}

// TestGotoCmd_PassesToldGuard asserts a told GotoGuard sees the target.
// Its refusal leaves the status file unchanged.
func TestGotoCmd_PassesToldGuard(t *testing.T) {
	tiergate.Require(t, 0)
	paths := newTestPaths(t)
	seedStatus(t, paths, "B", shedengine.StateBlocked)
	before, err := os.ReadFile(paths.StatusPath)
	if err != nil {
		t.Fatalf("read seeded status: %v", err)
	}
	var guardTarget string
	spec := gotoSpec(paths)
	spec.GotoGuard = func(target string) (string, error) {
		guardTarget = target
		return "guard refuses; way forward: told guard clause", nil
	}
	env, code := execEnvelope(t, gotoCmd(gotoTexts(), spec), []string{"--to", "A"})
	if code == 0 {
		t.Fatalf("exit code = 0 under a refusing guard; want a refusal (env %v)", env)
	}
	if guardTarget != "A" {
		t.Errorf("guard target = %q; want A", guardTarget)
	}
	if msg, _ := env["error"].(string); !strings.Contains(msg, "guard refuses; way forward: told guard clause") {
		t.Errorf("message = %q; want the guard's refusal", msg)
	}
	if after, _ := os.ReadFile(paths.StatusPath); !bytes.Equal(before, after) {
		t.Errorf("status file changed on a guard refusal: %s -> %s", before, after)
	}
}

// TestGotoCmd_PreGotoRefusalLeavesStatusUntouched asserts a refusing PreGoto hook puts its message on the envelope and leaves the status file byte-identical.
func TestGotoCmd_PreGotoRefusalLeavesStatusUntouched(t *testing.T) {
	tiergate.Require(t, 0)
	paths := newTestPaths(t)
	seedStatus(t, paths, "B", shedengine.StateBlocked)
	before, err := os.ReadFile(paths.StatusPath)
	if err != nil {
		t.Fatalf("read status: %v", err)
	}

	spec := gotoSpec(paths)
	spec.Hooks.PreGoto = func(_ context.Context, target string) error {
		return errors.New("hook refused " + target)
	}
	env, code := execEnvelope(t, gotoCmd(gotoTexts(), spec), []string{"--to", "A"})
	if code != 1 {
		t.Fatalf("exit code = %d; want 1", code)
	}
	if msg, _ := env["error"].(string); msg != "hook refused A" {
		t.Errorf("error = %q; want the hook's message verbatim", msg)
	}
	after, err := os.ReadFile(paths.StatusPath)
	if err != nil {
		t.Fatalf("re-read status: %v", err)
	}
	if !bytes.Equal(before, after) {
		t.Errorf("status file changed under a refusing hook")
	}
}
