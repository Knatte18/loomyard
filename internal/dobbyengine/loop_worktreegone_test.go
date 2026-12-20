// loop_worktreegone_test.go pins how a beam dobby exits once a teardown has removed its worktree.
// It checks what the loop writes to the prime's log and which tidy agent it stops.

package dobbyengine

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRun_WorktreeGoneExits(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const exitLine = "stop: the worktree of beam beam-a is gone"
	tidy := &TidyState{StrandGUID: "s1"}

	t.Run("a tidy in flight is stopped and both lines land in the prime's log, with no re-exec check", func(t *testing.T) {
		t.Parallel()
		r := newGoneRig(t, "beam-a", tidy)
		r.h.perTick = func(n int) error {
			if n == 1 {
				r.removeWorktree(t)
				r.events <- struct{}{}
			}
			return nil
		}
		if err := r.h.run(t); err != nil {
			t.Fatalf("Run() = %v; want nil", err)
		}
		text := r.primeLogText(t)
		if len(r.h.ticks) != 1 || len(r.shuttle.stopped) != 1 || r.shuttle.stopped[0] != "s1" {
			t.Errorf("ticks, stopped = %d, %v; want 1, [s1]", len(r.h.ticks), r.shuttle.stopped)
		}
		if !strings.Contains(text, exitLine) || !strings.Contains(text, "stopped the board-tidy agent s1 of beam beam-a") {
			t.Errorf("prime log = %q; want the exit line and the stop line", text)
		}
		if _, err := os.Stat(r.root); !os.IsNotExist(err) {
			t.Errorf("Stat(worktree) = %v; want it absent", err)
		}
		if r.checks != 0 {
			t.Errorf("CheckBinary calls = %d; want 0", r.checks)
		}
	})

	t.Run("a describer in flight is stopped beside the tidy and both lines land in the prime's log", func(t *testing.T) {
		t.Parallel()
		r := newGoneRig(t, "beam-a", tidy)
		r.setDescribe(t, &DescribeState{StrandGUID: "d1"})
		r.h.perTick = func(n int) error {
			if n == 1 {
				r.removeWorktree(t)
			}
			return nil
		}
		if err := r.h.run(t); err != nil {
			t.Fatalf("Run() = %v; want nil", err)
		}
		if !slices.Equal(r.shuttle.stopped, []string{"s1", "d1"}) {
			t.Errorf("stopped = %v; want [s1 d1]", r.shuttle.stopped)
		}
		if text := r.primeLogText(t); !strings.Contains(text, "stopped the describer agent d1 of beam beam-a") {
			t.Errorf("prime log = %q; want the describer's stop line", text)
		}
	})

	t.Run("a failed stop names lym reed remove in the prime's log", func(t *testing.T) {
		t.Parallel()
		r := newGoneRig(t, "beam-a", tidy)
		r.shuttle.stopErr = errors.New("reed unreachable")
		r.h.perTick = func(n int) error {
			if n == 1 {
				r.removeWorktree(t)
			}
			return nil
		}
		if err := r.h.run(t); err != nil {
			t.Fatalf("Run() = %v; want nil", err)
		}
		if text := r.primeLogText(t); !strings.Contains(text, "the board-tidy agent s1 of beam beam-a did not stop: reed unreachable; way forward: lym reed remove s1") {
			t.Errorf("prime log = %q; want the failed stop line", text)
		}
	})

	t.Run("no tidy in flight leaves the exit line alone", func(t *testing.T) {
		t.Parallel()
		r := newGoneRig(t, "beam-a", nil)
		r.h.perTick = func(n int) error {
			if n == 1 {
				r.removeWorktree(t)
			}
			return nil
		}
		if err := r.h.run(t); err != nil {
			t.Fatalf("Run() = %v; want nil", err)
		}
		if text := r.primeLogText(t); !strings.Contains(text, exitLine) || strings.Contains(text, "board-tidy") {
			t.Errorf("prime log = %q; want the exit line alone", text)
		}
		if len(r.shuttle.stopped) != 0 {
			t.Errorf("stopped = %v; want none", r.shuttle.stopped)
		}
	})

	t.Run("the tidy the last tick with the worktree present read is the one stopped", func(t *testing.T) {
		t.Parallel()
		for _, tt := range []struct {
			name      string
			startTidy *TidyState
			tick1Tidy *TidyState
			want      []string
		}{
			{"GainedDuringTickOne", nil, &TidyState{StrandGUID: "s2"}, []string{"s2"}},
			{"ClearedDuringTickOne", tidy, nil, nil},
		} {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				r := newGoneRig(t, "beam-a", tt.startTidy)
				r.h.perTick = func(n int) error {
					switch n {
					case 1:
						r.setTidy(t, tt.tick1Tidy)
					case 2:
						r.removeWorktree(t)
					}
					return nil
				}
				if err := r.h.run(t); err != nil {
					t.Fatalf("Run() = %v; want nil", err)
				}
				if len(r.h.ticks) != 2 || !slices.Equal(r.shuttle.stopped, tt.want) {
					t.Errorf("ticks, stopped = %d, %v; want 2, %v", len(r.h.ticks), r.shuttle.stopped, tt.want)
				}
			})
		}
	})

	t.Run("a worktree removed after a tick ends exits at the top of the next iteration without a second tick", func(t *testing.T) {
		t.Parallel()
		r := newGoneRig(t, "beam-a", tidy)
		r.removeOnFirstSleep(t)
		if err := r.h.run(t); err != nil {
			t.Fatalf("Run() = %v; want nil", err)
		}
		if len(r.h.ticks) != 1 || r.checks != 1 {
			t.Errorf("ticks, CheckBinary calls = %d, %d; want 1, 1", len(r.h.ticks), r.checks)
		}
		if len(r.shuttle.stopped) != 1 || r.shuttle.stopped[0] != "s1" {
			t.Errorf("stopped = %v; want [s1]", r.shuttle.stopped)
		}
		if _, err := os.Stat(r.root); !os.IsNotExist(err) {
			t.Errorf("Stat(worktree) = %v; want it absent, nothing recreated at its path", err)
		}
	})

	t.Run("an unreadable state record keeps the earlier tidy and the loop goes on", func(t *testing.T) {
		t.Parallel()
		r := newGoneRig(t, "beam-a", tidy)
		r.h.perTick = func(n int) error {
			if n == 1 {
				if err := os.Remove(r.h.geom.StatePath); err != nil {
					return err
				}
				return os.Mkdir(r.h.geom.StatePath, 0o755)
			}
			return nil
		}
		r.removeOnFirstSleep(t)
		if err := r.h.run(t); err != nil {
			t.Fatalf("Run() = %v; want nil", err)
		}
		if len(r.h.ticks) != 1 || r.checks != 1 || len(r.shuttle.stopped) != 1 || r.shuttle.stopped[0] != "s1" {
			t.Errorf("ticks, CheckBinary calls, stopped = %d, %d, %v; want 1, 1, [s1]", len(r.h.ticks), r.checks, r.shuttle.stopped)
		}
	})

	t.Run("an undecodable state record reads as no tidy", func(t *testing.T) {
		t.Parallel()
		r := newGoneRig(t, "beam-a", tidy)
		r.h.perTick = func(n int) error {
			if n == 1 {
				return os.WriteFile(r.h.geom.StatePath, []byte("{not json"), 0o644)
			}
			return nil
		}
		r.removeOnFirstSleep(t)
		if err := r.h.run(t); err != nil {
			t.Fatalf("Run() = %v; want nil", err)
		}
		if len(r.h.ticks) != 1 || r.checks != 1 || len(r.shuttle.stopped) != 0 {
			t.Errorf("ticks, CheckBinary calls, stopped = %d, %d, %v; want 1, 1, none", len(r.h.ticks), r.checks, r.shuttle.stopped)
		}
	})

	t.Run("a prime dobby whose git link is missing goes on ticking", func(t *testing.T) {
		t.Parallel()
		r := newGoneRig(t, "", tidy)
		if err := os.Remove(filepath.Join(r.root, ".git")); err != nil {
			t.Fatalf("Remove() = %v; want nil", err)
		}
		if err := r.h.run(t); err != nil {
			t.Fatalf("Run() = %v; want nil", err)
		}
		if len(r.h.ticks) != 3 || len(r.shuttle.stopped) != 0 {
			t.Errorf("ticks, stopped = %d, %v; want 3, none", len(r.h.ticks), r.shuttle.stopped)
		}
	})
}
