// preflight_integration_test.go tests only the Preflight outcome mapping and the hub reconcile ahead of the check.
// It is in-package because nothing in `go list -deps ./internal/hubforge` reaches this package.
// Do not duplicate the tests of preflight.Check's checks here: that would couple this package to another's check set.

package preflightshed

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubreconcile"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/preflight"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// setupPreflightWrapperFixture builds a configured real hub with fabric and junction setup.
// It seeds no loom status.json.
func setupPreflightWrapperFixture(t *testing.T) *hubforge.Hub {
	t.Helper()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	slug := filepath.Base(h.Location.WorktreePath())

	// The repo-wide override below is this fixture's change to the already reconciled fabric.yaml.
	hubforge.SeedFabricConfig(t, h, "branch_prefix: \"\"\npathspec: _extra\n")

	if err := fabricengine.WireJunctionsWith(nil, h.Location, slug, []string{"_lym", lymdirs.DotLymDirName, "_extra"}); err != nil {
		t.Fatalf("WireJunctionsWith: %v", err)
	}

	// The wired junctions materialize through the _lym junction into the paired-sibling worktree's own git repo.
	// fabricengine.WireJunctionsWith leaves them untracked, and the cleanliness check would otherwise report them.
	// Committing them leaves a freshly-built fixture clean on both sides.
	// The commit is --allow-empty: the records prime arrives clean.
	// .lym is excluded through the records repo's .git/info/exclude.
	// The _extra junction target materializes as an empty directory that git does not track.
	// The pair is then a no-op, and it must be kept.
	// Deleting it would silently drop a guarantee:
	// the fixture stays clean if a future change reintroduces untracked records content.
	gitkit.MustRun(t, h.PrimeRecords(), "git", "add", "-A")
	gitkit.MustRun(t, h.PrimeRecords(), "git", "commit", "--allow-empty", "-m", "seed junctions")

	return h
}

// hubStampPath returns the hub's build stamp file.
func hubStampPath(h *hubforge.Hub) string {
	return hubreconcile.Geometry{BoardDir: h.BoardDir()}.StampPath()
}

// requireNoStamp fails t when the hub's build stamp exists.
func requireNoStamp(t *testing.T, h *hubforge.Hub, why string) {
	t.Helper()
	if _, err := os.Stat(hubStampPath(h)); err == nil {
		t.Errorf("stamp written %s", why)
	}
}

// TestPreflight_Scenario shares one hub across its steps, so the test is parallel as a whole and no step is.
// The reconcile-failure steps come first because they assert no stamp is written, and a fresh hub has none;
// each undoes the fault it made, and the stale-stamp step then writes the stamp.
func TestPreflight_Scenario(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := setupPreflightWrapperFixture(t)
	hubforge.AddPair(t, h, "pair-a")
	hubforge.AddPair(t, h, "pair-b")
	prime := NewPreflight("Preflight", h.PrimeWorktree())
	task := NewPreflight("Preflight", h.PairCodeWorktree("pair-a"))

	steps := []struct {
		name string
		run  func(t *testing.T)
	}{
		{"held hub lock warns and goes on to the check", func(t *testing.T) {
			geometry := hubreconcile.Geometry{BoardDir: h.BoardDir()}
			if err := os.MkdirAll(filepath.Dir(geometry.LockPath()), 0o755); err != nil {
				t.Fatalf("mkdir lock dir: %v", err)
			}
			held, err := lock.AcquireWriteLock(geometry.LockPath())
			if err != nil {
				t.Fatalf("hold lock: %v", err)
			}
			defer func() { _ = held.Release() }()
			p := newPreflightWith("Preflight", h.PrimeWorktree(), hubreconcile.Options{LockWait: 50 * time.Millisecond})

			shedfake.RequireOutcome(t, p, shedengine.Done)
			requireNoStamp(t, h, "without the lock")
		}},
		{"unparseable config in another pair warns and goes on to the check", func(t *testing.T) {
			records := h.PairRecordsSibling("pair-b")
			gitkit.CommitFile(t, records, configengine.ConfigFileRel("loom"), "a: [unclosed\n", "fixture: broken loom.yaml")

			shedfake.RequireOutcome(t, task, shedengine.Done)
			requireNoStamp(t, h, "after a failed reconcile")

			gitkit.MustRun(t, records, "git", "revert", "--no-edit", "HEAD")
		}},
		{"stale stamp reconciles before the clean check", func(t *testing.T) {
			gitkit.Git(t, h.BoardDir(), "rm", "-q", "--", filepath.ToSlash(configengine.ConfigFileRel("lenses")))
			gitkit.Git(t, h.BoardDir(), "commit", "-q", "-m", "fixture: delete lenses default")

			shedfake.RequireOutcome(t, task, shedengine.Done)

			if _, err := os.Stat(configengine.ConfigFile(h.BoardDir(), "lenses")); err != nil {
				t.Errorf("board lenses.yaml after the row: %v; want the reconcile to have reseeded it", err)
			}
			if _, err := os.Stat(hubStampPath(h)); err != nil {
				t.Errorf("stamp after a Done row: %v; want it written", err)
			}
		}},
		{"detached code worktree maps to Stuck and the named checkout clears it", func(t *testing.T) {
			worktree := h.PairCodeWorktree("pair-a")
			branch := gitkit.CurrentBranch(t, worktree)
			gitkit.MustRun(t, worktree, "git", "checkout", "-q", "--detach")

			ptr := shedfake.RequireOutcome(t, task, shedengine.Stuck)
			for _, want := range []string{"detached HEAD", "`lym fabric checkout " + branch + "`"} {
				if !strings.Contains(ptr.Reason, want) {
					t.Errorf("Call() Reason = %q; want it to contain %q", ptr.Reason, want)
				}
			}

			_, location, err := preflight.Check(worktree)
			if err != nil {
				t.Fatalf("preflight.Check error = %v; want nil", err)
			}
			cfg, err := fabricengine.LoadConfig(fabricengine.ConfigDirs(location))
			if err != nil {
				t.Fatalf("load the fabric config: %v", err)
			}
			if _, err := fabricengine.NewTopology(cfg).Checkout(location, branch); err != nil {
				t.Fatalf("Checkout(%s) = %v; want nil from a detached HEAD", branch, err)
			}
			shedfake.RequireOutcome(t, task, shedengine.Done)
		}},
		// This step relies on being last: it dirties the prime worktree the earlier steps need clean.
		{"broken precondition maps to Stuck and the way forward clears it", func(t *testing.T) {
			untracked := filepath.Join(h.PrimeWorktree(), "untracked.txt")
			if err := os.WriteFile(untracked, []byte("new"), 0o644); err != nil {
				t.Fatalf("write untracked file: %v", err)
			}

			ptr := shedfake.RequireOutcome(t, prime, shedengine.Stuck)
			report, _, cerr := preflight.Check(h.PrimeWorktree())
			if cerr != nil {
				t.Fatalf("preflight.Check error = %v; want nil", cerr)
			}
			if want := "preconditions not met: " + formatFailures(report) + wayForward(report); ptr.Reason != want {
				t.Errorf("Call() Reason = %q; want %q", ptr.Reason, want)
			}
			if !strings.Contains(ptr.Reason, "way forward: commit or stash the code changes with git") {
				t.Errorf("Call() Reason = %q; want the worktree-clean way forward", ptr.Reason)
			}

			if err := os.Remove(untracked); err != nil {
				t.Fatalf("remove untracked file: %v", err)
			}
			outcome, _, err := prime.Call(context.Background())
			if err != nil || outcome != shedengine.Done {
				t.Errorf("re-step Call() = (%q, %v); want Done once the worktree is clean", outcome, err)
			}
		}},
	}
	for _, step := range steps {
		if !t.Run(step.name, step.run) {
			return
		}
	}
}
