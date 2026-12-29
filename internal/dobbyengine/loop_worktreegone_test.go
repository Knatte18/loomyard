// loop_worktreegone_test.go pins how a beam dobby exits once its worktree is gone.
// It checks what the loop writes to the prime's log and that it ends the worktree's session once.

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

	t.Run("a worktree gone during a tick ends its session, with no re-exec check", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name  string
			ended bool
			err   error
			// want is the prime log's line after the exit line, empty for none.
			want string
		}{
			{"SessionStillUp", true, nil, "ended the session of beam beam-a"},
			{"SessionAlreadyEnded", false, nil, ""},
			{"SessionThatDoesNotEnd", false, errors.New("tmux unreachable"),
				"the session of beam beam-a did not end: tmux unreachable; way forward: lym fabric remove beam-a"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				r := newGoneRig(t, "beam-a")
				r.sessionEnded, r.sessionErr = tt.ended, tt.err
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
				if len(r.h.ticks) != 1 || r.checks != 0 || r.sessionEnds != 1 {
					t.Errorf("ticks, CheckBinary calls, session ends = %d, %d, %d; want 1, 0, 1", len(r.h.ticks), r.checks, r.sessionEnds)
				}
				text := r.primeLogText(t)
				if !strings.Contains(text, exitLine) || !strings.Contains(text, tt.want) || (tt.want == "" && strings.Contains(text, "session")) {
					t.Errorf("prime log = %q; want the exit line, then %q", text, tt.want)
				}
				if _, err := os.Stat(r.root); !os.IsNotExist(err) {
					t.Errorf("Stat(worktree) = %v; want it absent", err)
				}
			})
		}
	})

	t.Run("a gone worktree stops the describer of a driven beam that an earlier process recorded", func(t *testing.T) {
		t.Parallel()
		r := newGoneRig(t, "beam-a")
		shuttle := &tidyShuttleFake{}
		r.h.deps.DrivenDescribe = func(string) (DrivenDescribeDeps, error) {
			return DrivenDescribeDeps{Describe: BeamDescribeDeps{Shuttle: shuttle}}, nil
		}
		err := UpdateState(r.h.geom.StatePath, func(s *State) error {
			s.DrivenDescribes = map[string]DrivenDescribeState{"r": {Describe: &DescribeState{StrandGUID: "strand-9"}}}
			return nil
		})
		if err != nil {
			t.Fatalf("UpdateState() = %v; want nil", err)
		}
		r.h.perTick = func(int) error {
			r.removeWorktree(t)
			r.events <- struct{}{}
			return nil
		}
		if err := r.h.run(t); err != nil {
			t.Fatalf("Run() = %v; want nil", err)
		}
		if !slices.Equal(shuttle.stopped, []string{"strand-9"}) {
			t.Errorf("strands stopped = %v; want [strand-9]", shuttle.stopped)
		}
	})

	t.Run("a worktree removed after a tick ends exits at the top of the next iteration without a second tick", func(t *testing.T) {
		t.Parallel()
		r := newGoneRig(t, "beam-a")
		r.removeOnFirstSleep(t)
		if err := r.h.run(t); err != nil {
			t.Fatalf("Run() = %v; want nil", err)
		}
		if len(r.h.ticks) != 1 || r.checks != 1 || r.sessionEnds != 1 {
			t.Errorf("ticks, CheckBinary calls, session ends = %d, %d, %d; want 1, 1, 1", len(r.h.ticks), r.checks, r.sessionEnds)
		}
		if _, err := os.Stat(r.root); !os.IsNotExist(err) {
			t.Errorf("Stat(worktree) = %v; want it absent, nothing recreated at its path", err)
		}
	})

	t.Run("a prime dobby whose git link is missing goes on ticking", func(t *testing.T) {
		t.Parallel()
		r := newGoneRig(t, "")
		if err := os.Remove(filepath.Join(r.root, ".git")); err != nil {
			t.Fatalf("Remove() = %v; want nil", err)
		}
		if err := r.h.run(t); err != nil {
			t.Fatalf("Run() = %v; want nil", err)
		}
		if len(r.h.ticks) != 3 || r.sessionEnds != 0 {
			t.Errorf("ticks, session ends = %d, %d; want 3, 0", len(r.h.ticks), r.sessionEnds)
		}
	})
}
