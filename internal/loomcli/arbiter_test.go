// arbiter_test.go covers the deferred-findings note `lym loom arbiter` files for a resume.

package loomcli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/arbiterstop"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedarbiter"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestArbiterVerb_FilesTheDeferredNote pins that a resume over an accepted budget round at a closed scope files its note,
// and that a note that cannot be filed is an error carrying what filing it by hand needs.
func TestArbiterVerb_FilesTheDeferredNote(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name    string
		fileErr error
		// wantRefusal lists what the error holds; none means the verb prints the resume.
		wantRefusal []string
	}{
		{name: "the note is filed and the resume printed"},
		{
			name: "a failed filing is an error holding the note", fileErr: errors.New("board locked"),
			wantRefusal: []string{"board locked", "lym board upsert", "BLOCKING findings deferred at Code-Bouncer round 2", "needs a design change"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			status := shedengine.Status{State: shedengine.StateAwaiting, CurrentProducer: loomshed.NameCodeBouncer}
			attemptDir := func(number int) string { return filepath.Join(root, "arbiter", "attempt-"+strconv.Itoa(number)) }
			// The stop's attempt already left its verdict, so the verb settles it with no spawn.
			attempt := loomengine.ArbiterAttempt{Number: 1, StopKey: sheddriver.StopKeyOf(status)}
			if err := loomengine.WriteArbiterAttempt(attemptDir(1), attempt); err != nil {
				t.Fatalf("WriteArbiterAttempt() = %v; want nil", err)
			}
			verdict := "verdict: resume\nreason: the accept is recorded\nverbs:\n  - lym loom circling accept task-a\n"
			if err := os.WriteFile(loomengine.ArbiterVerdictPath(attemptDir(1)), []byte(verdict), 0o644); err != nil {
				t.Fatalf("WriteFile(verdict) = %v; want nil", err)
			}
			envelopePath := filepath.Join(root, "stop-envelope.json")
			if err := os.WriteFile(envelopePath, []byte("{}"), 0o644); err != nil {
				t.Fatalf("WriteFile(envelope) = %v; want nil", err)
			}
			facts := shedadapters.EscalationFacts{
				Round: 2, Cause: shedadapters.EscalationBudget, Decision: shedadapters.CirclingAccept,
				OpenBlocking: []string{"k1"},
				Deferred:     []shedadapters.DeferredFinding{{ID: "F1", Summary: "the gate skips a row", Reason: "needs a design change"}},
			}
			deps := shedarbiter.Deps{
				ReadStatus: func() (shedengine.Status, bool, error) { return status, true, nil },
				ArbiterDir: filepath.Join(root, "arbiter"),
				AttemptDir: attemptDir,
				MarkerPath: filepath.Join(root, "arbiter.json"),
				Stop: arbiterstop.Readers{
					Autonomy:        func() dobbyengine.AutonomyLevel { return dobbyengine.AutonomyHalts },
					EscalationFacts: func(string) (shedadapters.EscalationFacts, bool, error) { return facts, true, nil },
				},
				PendingCirclingDecision: func(string) (bool, error) { return true, nil },
				ScopeClosed:             func(string) (bool, error) { return true, nil },
				Prompt:                  shedarbiter.PromptInput{Slug: "task-a"},
				Now:                     time.Now,
			}
			var filed []sheddriver.ArbiterNote
			fileNote := func(note sheddriver.ArbiterNote) error {
				filed = append(filed, note)
				return tt.fileErr
			}
			var out bytes.Buffer

			code := arbiterVerb(&out, deps, shedarbiter.Input{RunID: "task-a", EnvelopePath: envelopePath}, fileNote)

			if len(filed) != 1 || !strings.Contains(filed[0].Body, "needs a design change") {
				t.Fatalf("filed notes = %+v; want the one deferred-findings note", filed)
			}
			if len(tt.wantRefusal) == 0 {
				if data := envelope.RequireOK(t, out.String()).Raw; code != 0 || data["verdict"] != loomengine.ArbiterVerdictResume {
					t.Errorf("exit = %d, envelope = %v; want 0 and a resume", code, data)
				}
				return
			}
			if code != 1 {
				t.Fatalf("exit = %d; want 1", code)
			}
			message := envelope.RequireErr(t, out.String(), tt.wantRefusal[0]).Error
			for _, want := range tt.wantRefusal[1:] {
				if !strings.Contains(message, want) {
					t.Errorf("message = %q; want it to contain %q", message, want)
				}
			}
		})
	}
}
