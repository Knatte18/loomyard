// verify_parity_integration_test.go asserts the Gate Self-Check Parity Invariant for the verify gates:
// `lym webster verify`, loomshed.NewVerifyGate and websterengine.NewVerifyGate.
// They must reach the same three-way verdict over one fixture.
// It is integration-tagged because every side spawns git and a shell.
// The test puts the built `lym` first on `PATH` once, so it is serial, and its cases run in parallel under that.
// Every side runs the `final` gate call over a rig hub whose gate.yaml is set the same way.
// The shape follows loomcli's TestGateParity_*.

package webstercli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// verifyParityVerdict is the three-valued outcome each side maps onto before comparison.
type verifyParityVerdict string

const (
	verifyVerdictDone  verifyParityVerdict = "done"
	verifyVerdictStuck verifyParityVerdict = "stuck"
	verifyVerdictError verifyParityVerdict = "error"
)

// gateVerdict maps a gate closure's raw result onto a verdict.
// An error is error, a failed result is stuck, and a passed one is done.
func gateVerdict(result shuttleengine.GateResult, err error) verifyParityVerdict {
	if err != nil {
		return verifyVerdictError
	}
	if !result.Passed {
		return verifyVerdictStuck
	}
	return verifyVerdictDone
}

// verbVerdict maps a decoded verb envelope onto a verdict.
// An ok envelope is done, a not-ok one with a findings key is stuck, and a not-ok one without it is error.
func verbVerdict(env envelope.Envelope) verifyParityVerdict {
	if env.OK {
		return verifyVerdictDone
	}
	if _, hasFindings := env.Raw["findings"]; hasFindings {
		return verifyVerdictStuck
	}
	return verifyVerdictError
}

// Serial: it puts `lym` first on PATH once, and its cases run in parallel under that.
func TestGateParity_VerifyGate(t *testing.T) {
	tiergate.Require(t, 1)
	lymbin.PutFirstOnPath(t)
	// A `lym` run in a hub otherwise leaves a detached pusher writing into the test's directory while cleanup removes it.
	t.Setenv("FABRIC_SKIP_PUSH", "1")
	cases := []struct {
		name    string
		command string
		dirty   bool
		want    verifyParityVerdict
	}{
		{name: "passing command", command: "exit 0", want: verifyVerdictDone},
		{name: "failing command", command: "exit 1", want: verifyVerdictStuck},
		{name: "dirty tree", command: "exit 0", dirty: true, want: verifyVerdictStuck},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Each side gets its own rig hub, so one side's record cannot skip another side's run.
			prepare := func() *cliRig {
				r := newVerifyRig(t, tc.command)
				if tc.dirty {
					if err := os.WriteFile(filepath.Join(r.root, "stray.txt"), []byte("x"), 0o644); err != nil {
						t.Fatalf("write stray file: %v", err)
					}
				}
				return r
			}

			_, env := verifyOnRig(t, prepare())
			verb := verbVerdict(env)

			geom := prepare().cli.geom
			// The told command is the `webster` key's call over the same config, so it is the call the Webster side runs.
			finalCall := func() (string, error) {
				cfg, err := geom.GateConfig()
				if err != nil {
					return "", err
				}
				return cfg.GateCall("webster")
			}
			if got, err := finalCall(); err != nil || got != "lym gate test --wait --gate webster" {
				t.Fatalf("webster verify call = (%q, %v); want (%q, nil)", got, err, "lym gate test --wait --gate webster")
			}
			burler := gateVerdict(loomshed.NewVerifyGate(geom.WorktreeRoot, geom.PaneCwd, geom.VerifyDir, "Webster-Burler gate", finalCall, nil, nil, nil, nil, loomshed.VerifyBudget{}, nil, false)())

			wgeom := prepare().cli.geom
			if err := os.MkdirAll(wgeom.WebsterDir, 0o755); err != nil {
				t.Fatalf("mkdir webster dir: %v", err)
			}
			if err := os.WriteFile(websterengine.OutcomePath(wgeom.WebsterDir), []byte("outcome: done\nstuck_reason: null\nbatches_done: 1\n"), 0o644); err != nil {
				t.Fatalf("write outcome.yaml: %v", err)
			}
			gate, _ := websterengine.NewVerifyGate(wgeom, 3, nil, nil, nil, "", "/prompts/verify-fix.md")
			webster := gateVerdict(gate())

			if verb != tc.want || burler != tc.want || webster != tc.want {
				t.Errorf("verdicts: verb %q, Webster-Burler gate %q, webster gate %q; want all %q", verb, burler, webster, tc.want)
			}
		})
	}
}
