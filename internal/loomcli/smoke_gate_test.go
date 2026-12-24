// smoke_gate_test.go guards the gate re-prompt on a live substrate: a hub, a reed session and a tmux pane.
// Only a real pane shows the re-prompt text being typed in and read back out, which no fake send can.
// It spawns no provider subprocess, and it sits in this package to share the smoke tests' fixtures.

package loomcli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/planglyph"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/shuttlefake"
)

// gateRepromptReadEngine is a shuttleengine.Engine that launches a shell script in place of a re-prompted agent.
// ComposeSend types text into the pane and submits it, which unblocks the script's `read`.
//
// Every other method is the embedded shuttlefake.Engine's inert answer, as the suite never reaches them.
// It is used through a pointer, since the embedded fake holds a mutex.
type gateRepromptReadEngine struct {
	shuttlefake.Engine
	// quietSeconds is how long the script sleeps before its first, deliberately invalid artifact.
	// The delay keeps the run in flight, not already complete, when the first check on it runs.
	quietSeconds int
}

// Prepare returns a launch of a shell script, written into runDir, that stands in for a provider.
// spec must name two output files: the decision record, then the support log.
// After quietSeconds the script writes an invalid decision record and the support log, ends its turn,
// and blocks on a `read` of its next turn, as a real agent's pane does between turns.
// Once that turn arrives, it writes a valid decision record, ends a second turn and sits idle.
// Never drop the `read`: the pane visibly echoes the re-prompt typed at it, as evidence of delivery,
// and without that the scenario only restates the gate contract.
func (e *gateRepromptReadEngine) Prepare(runDir string, spec shuttleengine.Spec, _ shuttleengine.Config) (shuttleengine.Launch, error) {
	if len(spec.OutputFiles) != 2 {
		return shuttleengine.Launch{}, fmt.Errorf("gateRepromptReadEngine: want exactly 2 output files (decision record, support log), got %d", len(spec.OutputFiles))
	}
	decisionRecordPath, supportLogPath := spec.OutputFiles[0], spec.OutputFiles[1]
	eventsPath := filepath.Join(runDir, "events.jsonl")

	invalidDecisionRecord := "# Decision Record\n\nThis first draft carries none of the required sections.\n"
	validDecisionRecord := "" +
		"# Decision Record\n\n" +
		"## Goal\nSmoke the gate re-prompt loop.\n\n" +
		"## Scope\nOne gated Discussion-Write row.\n\n" +
		"## Decisions\nFix the record once re-prompted.\n\n" +
		"## Constraints\nNone beyond the smoke harness.\n\n" +
		"## Auto-mode assumptions\nNone.\n\n" +
		"## Open risks\nNone.\n\n" +
		"## Acceptance criteria\nThe gate passes on the second attempt.\n"

	var script strings.Builder
	fmt.Fprintf(&script, "#!/bin/sh\n")
	fmt.Fprintf(&script, "sleep %d\n", e.quietSeconds)
	fmt.Fprintf(&script, "cat > '%s' <<'DECISIONRECORD_INVALID'\n%sDECISIONRECORD_INVALID\n", decisionRecordPath, invalidDecisionRecord)
	fmt.Fprintf(&script, "printf 'support log\\n' > '%s'\n", supportLogPath)
	fmt.Fprintf(&script, "printf 'turn-end\\n' >> '%s'\n", eventsPath)
	// A real agent's pane blocks here too, for its next turn.
	// The re-prompt text lands at this read, submitted with an Enter that unblocks it.
	fmt.Fprintf(&script, "read _reprompt_line\n")
	fmt.Fprintf(&script, "cat > '%s' <<'DECISIONRECORD_VALID'\n%sDECISIONRECORD_VALID\n", decisionRecordPath, validDecisionRecord)
	fmt.Fprintf(&script, "printf 'turn-end\\n' >> '%s'\n", eventsPath)
	fmt.Fprintf(&script, "sleep 600\n")

	scriptPath := filepath.Join(runDir, "smoke-gate-launch.sh")
	if err := os.WriteFile(scriptPath, []byte(script.String()), 0o755); err != nil {
		return shuttleengine.Launch{}, fmt.Errorf("write smoke gate launch script: %w", err)
	}
	return shuttleengine.Launch{Cmd: "sh " + scriptPath, SessionID: "smoke-gate-reprompt"}, nil
}

// ParseEvents maps any non-empty events.jsonl content onto a single turn-end event.
func (e *gateRepromptReadEngine) ParseEvents(data []byte) ([]shuttleengine.Event, error) {
	if len(data) == 0 {
		return nil, nil
	}
	return []shuttleengine.Event{{Kind: shuttleengine.EventStop, Raw: data}}, nil
}

// ComposeSend returns the pane input that types text and submits it with an Enter, which unblocks the script's `read`.
func (e *gateRepromptReadEngine) ComposeSend(text string) []shuttleengine.PaneInput {
	return []shuttleengine.PaneInput{{Text: text, Submit: true}}
}

// runGateReprompt fails t unless an agent re-prompted through a real pane fixes its invalid first artifact.
// The gated discussion run must end Done with a passed gate and at least one attempt counted,
// and the artifact on disk must also pass the same gate afterwards.
func runGateReprompt(t *testing.T, _ string, loc *lymcwd.Location, worktree string) {
	registerPairTeardown(t, loc, worktree)

	reedEngine := probeReedEngine(t, loc)
	if _, err := reedEngine.Up(); err != nil {
		t.Fatalf("reed up: %v", err)
	}

	runDir := filepath.Join(loomengine.LoomReviewsDir(loc), "gate-smoke")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%s): %v", runDir, err)
	}
	decisionRecordPath := filepath.Join(runDir, "decision-record.md")
	supportLogPath := filepath.Join(runDir, "support-log.md")

	shuttleCfg, err := shuttleengine.LoadConfig(configengine.Dirs{Anchor: loc.AnchorPath()}, "shuttle")
	if err != nil {
		t.Fatalf("load shuttle config: %v", err)
	}
	reedGeom, err := hubgeom.ReedGeometry(loc)
	if err != nil {
		t.Fatalf("reed geometry: %v", err)
	}
	runner := shuttleengine.NewRunner(reedEngine, shuttlefake.EngineSet(&gateRepromptReadEngine{quietSeconds: 3}), reedGeom.AnchorPath, reedGeom.WorktreeRoot, shuttleCfg)

	spec := shuttleengine.Spec{
		Prompt:      "smoke: stand in for a re-prompted discussion writer",
		OutputFiles: []string{decisionRecordPath, supportLogPath},
		Role:        "discussion",
		Round:       "1",
		Timeout:     3 * time.Minute,
	}

	// This is the same closure a row's "gates" entry named "discussion" gets.
	gate := loomshed.NewDiscussionGate(loomshed.DiscussionCheck{
		RecordPath:     decisionRecordPath,
		SupportLogPath: supportLogPath,
		RelevantPath:   filepath.Join(filepath.Dir(supportLogPath), "relevant.md"),
		WorktreeRoot:   filepath.Dir(supportLogPath),
		Index:          planglyph.NewSlottedIndex(fabricengine.NewReferenceRule(), nil, "", nil),
		History:        func() ([][]byte, error) { return nil, nil },
		Citations:      true,
	})

	// spec.Timeout bounds RunGated, so the test needs no separate deadline.
	result, err := runner.RunGated(spec, shuttleengine.GateSpec{{Gate: gate, Attempts: 3}})
	if err != nil {
		t.Fatalf("RunGated() error = %v; want nil", err)
	}

	if result.Outcome != shuttleengine.OutcomeDone {
		t.Errorf("RunGated() Outcome = %q; want %q -- the writer fixes its artifact once re-prompted, so the row must report Done", result.Outcome, shuttleengine.OutcomeDone)
	}
	if result.Gate == nil {
		t.Fatal("RunGated() Result.Gate = nil; want a populated GateOutcome for a gated run that reached Done")
	}
	if !result.Gate.Passed {
		t.Errorf("RunGated() Result.Gate.Passed = false; want true once the re-prompted turn fixed the artifact")
	}
	if result.Gate.Attempts < 1 {
		t.Errorf("RunGated() Result.Gate.Attempts = %d; want at least 1 -- the first, invalid attempt must have burned one re-prompt", result.Gate.Attempts)
	}

	// A fresh evaluation shows that the fix that unblocked the pane's read also satisfies the mechanical check,
	// and that the result is not an artifact of the run's own bookkeeping.
	verdict, gerr := gate()
	if gerr != nil {
		t.Fatalf("gate() error = %v; want nil", gerr)
	}
	if !verdict.Passed {
		t.Errorf("gate() Passed = false (Findings: %q); want true -- the on-disk artifact must pass the gate after the re-prompt fix", verdict.Findings)
	}

	// No agent pane is left behind: a Done run's own strand is reaped,
	// and no respawn or stray attempt in this test spawned a second one.
	status, err := reedEngine.Status()
	if err != nil {
		t.Fatalf("reed status: %v", err)
	}
	for _, s := range status.Strands {
		if s.Live {
			t.Errorf("live strand %q (%s) survived the gated run; want none -- a leftover pane here is a second agent nothing owns", s.Name, s.GUID)
		}
	}
}
