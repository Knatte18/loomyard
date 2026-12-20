// verify_integration_test.go drives the `verify` verb over a rig hub against real shell processes,
// so it carries the integration tag.
// The verb runs the rendered `final` gate call through the `lym` built from the tree.
// TestVerifyVerb puts that `lym` first on `PATH` once, so it is serial, and its subtests run in parallel under that.

package webstercli

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

// newVerifyRig returns a rig holding a one-card plan, whose gate's tier0 runs command as a shell stand-in.
// The caller puts the `lym` built from the tree first on `PATH`, since the verb runs its gate call through it.
func newVerifyRig(t *testing.T, command string) *cliRig {
	t.Helper()
	r := newCLIRig(t)
	plankit.Write(t, r.cli.geom.PlanDir, onlyCreatePlan("", "internal/only/new.go"))
	r.setConfig(t, "gate", "tiers.tier0", fmt.Sprintf("{command: %q, timeout_min: 1, counter: go-json}", command))
	return r
}

// verifyOnRig drives the verb over r and returns its exit code and decoded envelope.
func verifyOnRig(t *testing.T, r *cliRig) (int, envelope.Envelope) {
	t.Helper()
	var out bytes.Buffer
	code := clihelp.Execute(r.cli.verifyCmd(), &out, nil)
	return code, envelope.Decode(t, out.String())
}

// TestVerifyVerb drives the verb over one rig hub per subtest, since gate.yaml is hub-wide.
// Serial: it puts `lym` first on PATH once, and its subtests run in parallel under that.
func TestVerifyVerb(t *testing.T) {
	tiergate.Require(t, 1)
	lymbin.PutFirstOnPath(t)
	// A `lym` run in a hub otherwise leaves a detached pusher writing into the test's directory while cleanup removes it.
	t.Setenv("FABRIC_SKIP_PUSH", "1")

	t.Run("PassRecordsTheTree", func(t *testing.T) {
		t.Parallel()
		r := newVerifyRig(t, "exit 0")

		code, env := verifyOnRig(t, r)

		if code != 0 || !env.OK {
			t.Fatalf("verify on a passing plan = %d, envelope %+v; want 0 and ok", code, env)
		}
		if _, err := os.Stat(verifytree.NewPaths(r.root, r.cli.geom.VerifyDir).Record); err != nil {
			t.Errorf("a passing verify wrote no record: %v", err)
		}
	})

	t.Run("SecondCallOnTheSameTreeSkips", func(t *testing.T) {
		t.Parallel()
		r := newVerifyRig(t, "exit 0")
		if code, _ := verifyOnRig(t, r); code != 0 {
			t.Fatalf("first verify = %d; want 0", code)
		}
		logPattern := filepath.Join(r.cli.geom.VerifyDir, "verify-*.log")
		logsBefore, err := filepath.Glob(logPattern)
		if err != nil {
			t.Fatal(err)
		}

		code, env := verifyOnRig(t, r)

		if code != 0 || env.Raw["status"] != string(verifytree.StatusSkipped) {
			t.Errorf("second verify = %d, envelope %+v; want 0 and status %q", code, env, verifytree.StatusSkipped)
		}
		if logs, err := filepath.Glob(logPattern); err != nil || len(logs) != len(logsBefore) {
			t.Errorf("verify logs after the second verify = %q, %v; want %q, the command not to have run", logs, err, logsBefore)
		}
	})

	t.Run("FailureExitsOneWithFindings", func(t *testing.T) {
		t.Parallel()
		r := newVerifyRig(t, "exit 3")

		code, env := verifyOnRig(t, r)

		if code != 1 || env.OK {
			t.Fatalf("verify on a failing plan = %d, envelope %+v; want 1 and not ok", code, env)
		}
		findings, ok := env.Raw["findings"].(map[string]any)
		if !ok {
			t.Fatalf("failure envelope has no findings object: %+v", env.Raw)
		}
		if findings["exit_code"] != float64(3) {
			t.Errorf("findings exit_code = %v; want 3", findings["exit_code"])
		}
		if want := filepath.Join(r.cli.geom.VerifyDir, "verify-1.log"); findings["log"] != want {
			t.Errorf("findings log = %v; want the run's own log %s", findings["log"], want)
		}
	})

	// RunnerCrashIsNoFailureToFix pins that a verify refuses a log holding the runner crash line.
	// The refusal names the crashed run and has no failing identities to fix.
	// The tier prints the line itself and exits 1, which is no crash signal, so the gate does not wait out its rerun delay.
	t.Run("RunnerCrashIsNoFailureToFix", func(t *testing.T) {
		t.Parallel()
		crashLine := filepath.Join(t.TempDir(), "crash.txt")
		if err := os.WriteFile(crashLine, []byte(gateslot.RunnerCrashLine("tier0 (exit 134, SIGABRT)")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		r := newVerifyRig(t, "cat '"+crashLine+"'; exit 1")

		code, env := verifyOnRig(t, r)

		if code != 1 || env.OK {
			t.Fatalf("verify on a crashing runner = %d, envelope %+v; want 1 and not ok", code, env)
		}
		findings, ok := env.Raw["findings"].(map[string]any)
		if !ok {
			t.Fatalf("crash envelope has no findings object: %+v", env.Raw)
		}
		if detail, _ := findings["detail"].(string); !strings.Contains(detail, "SIGABRT") {
			t.Errorf("findings detail = %q; want it to name SIGABRT", detail)
		}
		if _, hasFailures := findings["failures"]; hasFailures {
			t.Errorf("findings = %+v; want no failures list for a crash", findings)
		}
	})

	t.Run("DirtyTreeExitsOneNamingPaths", func(t *testing.T) {
		t.Parallel()
		r := newVerifyRig(t, "exit 0")
		if err := os.WriteFile(filepath.Join(r.root, "stray.txt"), []byte("x"), 0o644); err != nil {
			t.Fatalf("write stray file: %v", err)
		}

		code, env := verifyOnRig(t, r)

		if code != 1 || env.OK {
			t.Fatalf("verify on a dirty tree = %d, envelope %+v; want 1 and not ok", code, env)
		}
		findings, _ := env.Raw["findings"].(map[string]any)
		if got := findings["dirty"]; !strings.Contains(strings.Join(anyStrings(got), ","), "stray.txt") {
			t.Errorf("findings dirty = %v; want it to name stray.txt", got)
		}
	})

	// GateConfigRefusalIsTheError pins that a gate.yaml the verb cannot load is the verb's error.
	// A `final` list naming an undeclared tier is refused the same way.
	// The refusal names `lym config gate`, never a pass.
	t.Run("GateConfigRefusalIsTheError", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			// breakConfig turns the rig's gate config into the refused shape.
			breakConfig func(t *testing.T, r *cliRig)
		}{
			{"an absent gate.yaml", func(t *testing.T, r *cliRig) {
				// A missing file inside a hub is refused toward a reconcile, so the load is one outside every hub.
				outside := t.TempDir()
				r.cli.geom.GateConfig = func() (gateslot.Config, error) {
					return gateslot.LoadConfig(configengine.Dirs{Anchor: outside})
				}
			}},
			{"a final list naming an undeclared tier", func(t *testing.T, r *cliRig) {
				r.setConfig(t, "gate", "gates.webster.tiers", "[7]")
			}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				r := newVerifyRig(t, "exit 0")
				tt.breakConfig(t, r)

				code, env := verifyOnRig(t, r)

				if code != 1 || env.OK || !strings.Contains(env.Error, "lym config gate") {
					t.Errorf("verify over %s = %d, envelope %+v; want 1 and an error naming lym config gate", tt.name, code, env)
				}
			})
		}
	})
}

// anyStrings returns v's elements as strings when v is a decoded JSON array of strings.
func anyStrings(v any) []string {
	items, _ := v.([]any)
	var out []string
	for _, item := range items {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
