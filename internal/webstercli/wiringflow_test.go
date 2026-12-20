// wiringflow_test.go drives the webster command through its pre-run:
// standalone and hub wiring, plan resolution at a subpath anchor, and the records commit of a verb.

package webstercli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/standalonegeom"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// runCommand runs the webster command, pre-run included, from cwd and returns its exit code and decoded envelope.
func runCommand(t *testing.T, cwd string, args ...string) (int, map[string]any) {
	t.Helper()
	var out strings.Builder
	code := clihelp.ExecuteIn(Command(), cwd, &out, args)
	var envelope map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(out.String())), &envelope); err != nil {
		t.Fatalf("webster %v from %s: output %q is not one JSON envelope: %v", args, cwd, out.String(), err)
	}
	return code, envelope
}

// wantEmptyDirs fails unless every one of dirs holds no entry.
func wantEmptyDirs(t *testing.T, dirs ...string) {
	t.Helper()
	for _, dir := range dirs {
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Errorf("ReadDir(%s) = %v, %v; want it empty", dir, entries, err)
		}
	}
}

// Its standalone and wrongly-entered-hub steps set process-wide state:
// XDG_STATE_HOME, LOCALAPPDATA, LYM_TRACE and the logger's durable sink dir.
// Neither it nor those steps run in parallel.
func TestWiringFlow(t *testing.T) {
	tiergate.Require(t, 1)

	// Not parallel: it sets XDG_STATE_HOME, LOCALAPPDATA, LYM_TRACE and the durable sink dir.
	t.Run("a standalone run writes nothing into its target", func(t *testing.T) {
		target := t.TempDir()
		t.Setenv("XDG_STATE_HOME", t.TempDir())
		t.Setenv("LOCALAPPDATA", t.TempDir())
		// LYM_TRACE lifts the durable sink's suppression under test, without which the trace file below is never written.
		t.Setenv("LYM_TRACE", "1")
		t.Cleanup(func() { logger.SetDurableSinkDir("") })
		stateDir, _, err := standalonestate.Derive(target)
		if err != nil {
			t.Fatalf("standalonestate.Derive(%q) = %v", target, err)
		}
		// Standalone wiring refuses every verb until the default plan directory holds a plan.
		seedStandalonePlanDir(t, planparser.PlanDir(stateDir))

		code, envelope := runCommand(t, target, "status")

		if code != 0 {
			t.Errorf("status = %d, %v; want 0", code, envelope)
		}
		requireKeys(t, envelope, true, "initialized")
		wantEmptyDirs(t, target)

		// status logs nothing that arms the sink, so this line shows where the wiring pointed it.
		logger.Info("webster wiring flow: arm the sink")
		logsDir := standalonegeom.LogsDir(stateDir)
		matches, err := filepath.Glob(filepath.Join(logsDir, "trace-*.log"))
		if err != nil || len(matches) == 0 {
			t.Fatalf("Glob(%s) = %v, %v; want a trace file under the derived state directory", logsDir, matches, err)
		}
		content, err := os.ReadFile(matches[0])
		if err != nil {
			t.Fatal(err)
		}
		if first, _, _ := strings.Cut(string(content), "\n"); !strings.Contains(first, "worktree_root="+target) {
			t.Errorf("trace file's first line = %q; want it to carry worktree_root=%s", first, target)
		}
	})

	// Not parallel: it sets XDG_STATE_HOME and LOCALAPPDATA.
	t.Run("a hub entered from a subdirectory refuses", func(t *testing.T) {
		r := newCLIRig(t)
		sub := filepath.Join(r.hub.PrimeWorktree(), "sub")
		if err := os.Mkdir(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		stateHome, localAppData := t.TempDir(), t.TempDir()
		t.Setenv("XDG_STATE_HOME", stateHome)
		t.Setenv("LOCALAPPDATA", localAppData)

		code, envelope := runCommand(t, sub, "status")

		if code == 0 {
			t.Errorf("status from %s = 0, %v; want a refusal", sub, envelope)
		}
		requireKeys(t, envelope, false, "error")
		wantEmptyDirs(t, stateHome, localAppData)
	})

	t.Run("a stale stamp reconciles the hub base", func(t *testing.T) {
		t.Parallel()
		// A rig wires its CLI as it is built, which would reconcile before the old key is committed.
		hub := hubforge.CopyRegistered(t, cliRigTemplate)
		gitkit.CommitFile(t, hub.BoardDir(), configengine.ConfigFileRel("loom"), "code_max_bounces: 2\n", "fixture: old loom key")

		code, envelope := runCommand(t, hub.PrimeWorktree(), "status")

		if code != 0 {
			t.Errorf("status = %d, %v; want 0", code, envelope)
		}
		requireKeys(t, envelope, true, "initialized")
		base, err := os.ReadFile(configengine.ConfigFile(hub.BoardDir(), "loom"))
		if err != nil {
			t.Fatalf("read the hub base loom.yaml: %v", err)
		}
		if got := string(base); !strings.Contains(got, "max_bounces: 2") || strings.Contains(got, "code_max_bounces") {
			t.Errorf("hub base loom.yaml = %q; want the old key nested", got)
		}
	})

	t.Run("a subpath-anchored hub validates the plan under its anchor", func(t *testing.T) {
		t.Parallel()
		r := newCLIRigAtSubpath(t)
		r.commit(t, "backend/README.md", "# backend\n", "add the anchor's README")
		// The plan's root: names the anchor's own directory,
		// so a card path looked up under the anchor doubles the prefix and reads as missing.
		plankit.Write(t, planparser.PlanDir(r.loc.AnchorPath()), plankit.Plan{
			Approved: true,
			Root:     "backend",
			Framing:  "Framing.",
			Cards: []plankit.Card{{
				Number: 1, Slug: "only", Summary: "edits the anchor's README", Intent: "placeholder card.", ImpactSummary: "none.",
				Groups: []plankit.Group{{Label: "Edit", Targets: []string{"README.md"}}},
			}},
		})

		code, envelope := runCommand(t, r.loc.AnchorPath(), "validate")

		if code != 0 {
			t.Errorf("validate = %d, %v; want 0", code, envelope)
		}
		requireKeys(t, envelope, true, "valid")
		if envelope["valid"] != true {
			t.Errorf("valid = %v; want true", envelope["valid"])
		}
		findings, err := json.Marshal(envelope["findings"])
		if err != nil {
			t.Fatal(err)
		}
		for _, code := range []string{"path-missing", "glyph-not-found"} {
			if strings.Contains(string(findings), code) {
				t.Errorf("findings = %s; want no %s finding", findings, code)
			}
		}
	})

	t.Run("a verb commits the run's records at each anchor depth", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name   string
			newRig func(t *testing.T) *cliRig
		}{
			{"anchor at the worktree root", newCLIRig},
			{"anchor at a subpath", newCLIRigAtSubpath},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				r := tt.newRig(t)
				r.seedRun(t, oneCardPlan())
				records := fabricengine.RecordsWorktree(r.loc)
				// Machine-local files beside the records, which no commit may pick up.
				for _, rel := range []string{"webster/pause", "webster/prompts/1.md", "loom/run.lock"} {
					path := filepath.Join(records, r.loc.AnchorRel, lymdirs.DotLymDirName, filepath.FromSlash(rel))
					if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path, []byte("local"), 0o644); err != nil {
						t.Fatal(err)
					}
				}

				code, envelope := runCommand(t, r.loc.AnchorPath(), "accept-audit")

				if code != 0 {
					t.Errorf("accept-audit = %d, %v; want 0", code, envelope)
				}
				requireKeys(t, envelope, true, "accepted")
				if got := r.recordsSubject(t); got != "webster: accept-audit" {
					t.Fatalf("records HEAD subject = %q; want the accept-audit commit", got)
				}
				files := gitkit.Git(t, records, "show", "--name-only", "--format=", "HEAD")
				statePath := filepath.ToSlash(filepath.Join(r.loc.AnchorRel, lymdirs.LymDirName, "webster", "state.json"))
				if !containsString(strings.Fields(files), statePath) {
					t.Errorf("records commit = %q; want it to hold %s", files, statePath)
				}
				if strings.Contains(files, lymdirs.DotLymDirName+"/") {
					t.Errorf("records commit = %q; want no file under %s", files, lymdirs.DotLymDirName)
				}
			})
		}
	})

	t.Run("a failed correspondence record still reports the records commit", func(t *testing.T) {
		t.Parallel()
		r := newCLIRig(t)
		r.seedRun(t, oneCardPlan())
		r.failCorrespondenceRecord(t)

		committed, err := fabricSync(r.cli.openFabric, r.cli.anchorRel, r.cli.syncOptions, "corr-fail probe")

		if err == nil || !committed {
			t.Errorf("fabricSync() = %v, %v; want committed beside the record's error", committed, err)
		}
		if got := r.recordsSubject(t); got != "webster: corr-fail probe" {
			t.Errorf("records HEAD subject = %q; want the probe's commit", got)
		}
	})
}
