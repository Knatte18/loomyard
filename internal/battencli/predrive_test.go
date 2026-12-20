// predrive_test.go pins what a fresh start commits, how a failed commit of it reads,
// and the machine name the built shed is told.

package battencli

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/shedverbs"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestFreshStartCommitsWorktreeCreateThroughTheSeam pins that seeding an absent status commits the Worktree-Create row.
// Both pre-run hooks seed through the same call: the Worktree-Create commit starts the pusher and pushes nothing,
// and the Seed-Child row that follows commits and starts it like any transition.
func TestFreshStartCommitsWorktreeCreateThroughTheSeam(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	hooks := map[string]func(*battenCLI) error{
		"battenPreRun":  func(c *battenCLI) error { return c.battenPreRun(context.Background()) },
		"battenPreStep": func(c *battenCLI) error { _, err := c.battenPreStep(context.Background()); return err },
	}
	for name, hook := range hooks {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := newPreDriveReceiver(t)
			writeBattenSeed(t, c)
			markerPath := filepath.Join(t.TempDir(), "last-commit")
			var commits, starts, pushes int
			c.commitStatus = newCommitStatusSeam(commitStatusDeps{
				MergeActive: func() (bool, error) { return false, nil },
				Commit:      func(string) (bool, error) { commits++; return true, nil },
				StartPush:   func() bool { starts++; return true },
				Push:        func() error { pushes++; return nil },
			}, markerPath, markerPath+".lock")

			if err := hook(c); err != nil {
				t.Fatalf("%s() = %v; want nil", name, err)
			}
			if commits != 1 || starts != 1 || pushes != 0 {
				t.Fatalf("after the fresh start, commits = %d, pusher starts = %d, pushes = %d; want 1, 1 and 0", commits, starts, pushes)
			}
			if err := c.commitStatus(battenrecipe.NameSeedChild, "running"); err != nil {
				t.Fatalf("commitStatus(Seed-Child, running) = %v; want nil", err)
			}

			if commits != 2 || starts != 2 || pushes != 0 {
				t.Errorf("after Seed-Child, commits = %d, pusher starts = %d, pushes = %d; want 2, 2 and 0", commits, starts, pushes)
			}
		})
	}
}

// TestFreshStartSeedCommitFailure pins that a failed commit of the seeded status is returned with its cause intact.
// The step hook reports it as a bootstrap failure rather than an unseeded run, since the status is already durable;
// the run hook returns an error that still matches the seam's failure.
func TestFreshStartSeedCommitFailure(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	boom := errors.New("push rejected")
	failing := func(c *battenCLI) {
		c.commitStatus = func(string, string) error { return boom }
	}

	t.Run("StepReportsBootstrap", func(t *testing.T) {
		t.Parallel()
		c := newPreDriveReceiver(t)
		writeBattenSeed(t, c)
		failing(c)

		kind, err := c.battenPreStep(context.Background())

		if kind != shedverbs.KindBootstrap || !errors.Is(err, boom) {
			t.Errorf("battenPreStep() = (%q, %v); want (%q, the seam failure)", kind, err, shedverbs.KindBootstrap)
		}
	})

	t.Run("RunReturnsTheSeamFailure", func(t *testing.T) {
		t.Parallel()
		c := newPreDriveReceiver(t)
		writeBattenSeed(t, c)
		failing(c)

		if err := c.battenPreRun(context.Background()); !errors.Is(err, boom) {
			t.Errorf("battenPreRun() = %v; want an error matching the seam failure", err)
		}
	})
}

func TestBuildShed_TellsTheMachine(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name        string
		machineName func() (string, error)
		wantMachine string
		wantErrText []string
	}{
		{"TellsTheName", func() (string, error) { return "neve", nil }, "neve", nil},
		{"RefusesAnUnknownName", func() (string, error) {
			return "", errors.New("name unreadable; way forward: run `lym machine name <name>`")
		}, "", []string{"name unreadable", "lym machine name", "lym batten run"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := newPreDriveReceiver(t)
			writeBattenSeed(t, c)
			c.machineName = tt.machineName

			shed, err := c.specFor("run").BuildShed()

			if tt.wantErrText != nil {
				if shed != nil {
					t.Errorf("BuildShed() shed = %+v; want nil", shed)
				}
				for _, text := range tt.wantErrText {
					if err == nil || !strings.Contains(err.Error(), text) {
						t.Errorf("BuildShed() error = %v; want it to contain %q", err, text)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("BuildShed() = %v", err)
			}
			if shed.Machine != tt.wantMachine {
				t.Errorf("BuildShed() Machine = %q; want %q", shed.Machine, tt.wantMachine)
			}
		})
	}
}
