// worktreeseam_integration_test.go checks that a failing worktree seam is a warning of the clone and pull verbs.
// Such a failure never fails either verb, over heddle's own seam.
// The seam fails through heddle's state: a directory where it renders a file is one it cannot read.

package fabriccli_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabriccli"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/heddleengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubreconcile"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/fabrickit"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestWorktreeSeam_CloneAndPullVerbs covers the seam's failure in the verbs that clone and pull.
// It also covers that the clone fires the seam before its hub walk.
// It runs without t.Parallel because it installs the process-wide seam and captures the logger.
func TestWorktreeSeam_CloneAndPullVerbs(t *testing.T) {
	tiergate.Require(t, 1)
	logs := logcapture.Capture(t)

	const heal = "lym heddle render"
	const walkRanCheck = "walk ran"

	// Every hub is copied before the seam is installed.
	healthy := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	// A clone of failing's code origin holds a directory where the Claude instructions file is rendered.
	failing := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	gitkit.CommitOnBare(t, failing.CodeBare, gitkit.CurrentBranch(t, failing.PrimeWorktree()),
		heddleengine.ClaudeLocalInstructionsFile+"/keep", "tracked", "occupy the rendered file's path")
	pulled := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	pulledBranch := gitkit.CurrentBranch(t, pulled.PrimeWorktree())
	gitkit.Git(t, pulled.PrimeRecords(), "push", "--set-upstream", "origin", gitkit.CurrentBranch(t, pulled.PrimeRecords()))

	seam := &fabrickit.WorktreeSeamRecorder{
		Inner: heddleengine.Seam{},
		Checks: map[string]func(string, fabriclayout.WorktreeEvent) bool{
			// The hub's build stamp is what the clone's final walk writes.
			walkRanCheck: func(_ string, event fabriclayout.WorktreeEvent) bool {
				_, err := os.Stat(hubreconcile.Geometry{BoardDir: event.BoltDir}.StampPath())
				return err == nil
			},
		},
	}
	t.Cleanup(fabricengine.InstallWorktreeSeam(seam))

	cloneOf := func(h *hubforge.Hub) fabriclayout.CloneOptions {
		return fabriclayout.CloneOptions{
			WeftURL:   filepath.ToSlash(h.RecordsBare),
			WarpURL:   filepath.ToSlash(h.CodeBare),
			Shortname: hubforge.TestShortname,
		}
	}

	t.Run("A failing seam never fails a clone, and its warning names the prime and reaches the result", func(t *testing.T) {
		res, err := fabriccli.CloneAndWire(t.TempDir(), cloneOf(failing))
		if err != nil {
			t.Fatalf("CloneAndWire() with a failing seam error = %v; want the clone to succeed", err)
		}
		hubforge.RegisterTeardown(t, res.HubPath)
		fabrickit.RequireWorktreeSeamWarning(t, "CloneResult.SeamWarning", res.SeamWarning, res.PrimeCwd, heal)
	})

	t.Run("A clone whose hub walk fails after a failed render carries the seam warning in its error", func(t *testing.T) {
		container := t.TempDir()
		// A directory at the build stamp's path makes the walk's last write fail once the made event has fired.
		seam.OnMadeDo(func(event fabriclayout.WorktreeEvent) {
			stampPath := hubreconcile.Geometry{BoardDir: event.BoltDir}.StampPath()
			if err := os.MkdirAll(stampPath, 0o755); err != nil {
				t.Errorf("block the build stamp at %s: %v", stampPath, err)
			}
		})
		t.Cleanup(func() { seam.OnMadeDo(nil) })

		_, err := fabriccli.CloneAndWire(container, cloneOf(failing))
		made := fabrickit.RequireCloneMadeWorktreeEvent(t, seam, container)
		hubforge.RegisterTeardown(t, filepath.Dir(made.Event.Root))
		if err == nil {
			t.Fatal("CloneAndWire() with a blocked build stamp error = nil; want the walk to fail the clone")
		}
		fabrickit.RequireWorktreeSeamWarning(t, "CloneAndWire() error", err.Error(), made.Event.Root, heal)
		if _, statErr := os.Stat(made.Event.Root); statErr != nil {
			t.Errorf("prime %s is missing: %v; want the clone left intact", made.Event.Root, statErr)
		}
	})

	t.Run("The clone verb prints seam_warning naming the render verb for a failing seam and empty for a healthy one", func(t *testing.T) {
		tests := []struct {
			name    string
			origin  *hubforge.Hub
			failing bool
		}{
			{"FailingSeam", failing, true},
			{"HealthySeam", healthy, false},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				container := t.TempDir()
				var out bytes.Buffer
				args := []string{"clone", "--shortname", hubforge.TestShortname, filepath.ToSlash(tt.origin.RecordsBare), filepath.ToSlash(tt.origin.CodeBare)}
				if code := clihelp.ExecuteIn(fabriccli.Command(), container, &out, args); code != 0 {
					t.Fatalf("fabric clone exit code = %d; output: %s", code, out.String())
				}
				var envelope struct {
					Hub         string  `json:"hub"`
					SeamWarning *string `json:"seam_warning"`
				}
				if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
					t.Fatalf("fabric clone output = %s; want a JSON envelope: %v", out.String(), err)
				}
				hubforge.RegisterTeardown(t, envelope.Hub)
				if envelope.SeamWarning == nil {
					t.Fatalf("fabric clone output = %s; want a seam_warning field", out.String())
				}
				made := fabrickit.RequireCloneMadeWorktreeEvent(t, seam, container)
				if tt.failing {
					fabrickit.RequireWorktreeSeamWarning(t, "seam_warning", *envelope.SeamWarning, made.Event.Root, heal)
					return
				}
				if *envelope.SeamWarning != "" {
					t.Errorf("seam_warning = %q; want empty for a healthy clone", *envelope.SeamWarning)
				}
				if made.Checks[walkRanCheck] {
					t.Errorf("clone made event = %+v; want it fired before the hub walk", made)
				}
			})
		}
	})

	t.Run("A failing seam never fails a pull, and its warning reaches the result, the log, the verb's output and the hub pull's line", func(t *testing.T) {
		prime, err := lymcwd.ResolveWorktree(pulled.PrimeWorktree())
		if err != nil {
			t.Fatalf("ResolveWorktree(%s) error = %v", pulled.PrimeWorktree(), err)
		}
		rendered := filepath.Join(prime.AnchorPath(), heddleengine.ClaudeLocalInstructionsFile)
		if err := os.RemoveAll(rendered); err != nil {
			t.Fatalf("remove %s: %v", rendered, err)
		}
		if err := os.Mkdir(rendered, 0o755); err != nil {
			t.Fatalf("occupy %s: %v", rendered, err)
		}
		// Only a change to a path the file is rendered from makes the seam render on a take-in.
		moveCode := func(content string) string {
			return gitkit.CommitOnBare(t, pulled.CodeBare, pulledBranch, "AGENTS.md", content, "move AGENTS.md")
		}

		head := moveCode("one")
		logs.Reset()
		result, err := hubforge.OpenFabric(t, pulled).Pull(fabricengine.SyncOptions{})
		if err != nil {
			t.Fatalf("Pull() error = %v", err)
		}
		if !result.WarpAdvanced || result.NewWarpHEAD != head {
			t.Errorf("Pull() WarpAdvanced = %v, NewWarpHEAD = %q; want warp advanced to %q", result.WarpAdvanced, result.NewWarpHEAD, head)
		}
		fabrickit.RequireWorktreeSeamWarning(t, "SeamWarning", result.SeamWarning, pulled.PrimeWorktree(), heal)
		fabrickit.RequireWorktreeSeamWarning(t, "log", logs.String(), pulled.PrimeWorktree(), heal)

		moveCode("two")
		var out bytes.Buffer
		if code := clihelp.ExecuteIn(fabriccli.Command(), pulled.PrimeWorktree(), &out, []string{"pull"}); code != 0 {
			t.Fatalf("fabric pull exit code = %d; output: %s", code, out.String())
		}
		if !strings.Contains(out.String(), `"seam_warning"`) || !strings.Contains(out.String(), heal) {
			t.Errorf("fabric pull output = %s; want a seam_warning field naming %q", out.String(), heal)
		}

		moveCode("three")
		hubResult, err := fabricengine.PullHub(prime, fabricengine.SyncOptions{}, func(*lymcwd.Location) (func(), error) { return func() {}, nil })
		if err != nil {
			t.Fatalf("PullHub() error = %v", err)
		}
		var primeSide *fabriclayout.HubPullSide
		for i := range hubResult.Sides {
			if hubResult.Sides[i].Kind == fabriclayout.HubPullPrime {
				primeSide = &hubResult.Sides[i]
			}
		}
		if primeSide == nil {
			t.Fatalf("PullHub() sides = %+v; want a prime side", hubResult.Sides)
		}
		fabrickit.RequireWorktreeSeamWarning(t, "prime side detail", primeSide.Detail, pulled.PrimeWorktree(), heal)
	})
}
