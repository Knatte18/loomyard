// startprompt_test.go covers the read of whether a run's deferred prompt line has started a turn.

package shuttleengine

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestRunner_PromptTaken pins when a run the caller does not wait on reads as having taken its deferred prompt line.
func TestRunner_PromptTaken(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const promptLine = "Read the task prompt and carry it out."
	const loadTurns = "START\nSTOP:loaded\n"
	tests := []struct {
		name         string
		promptLine   string
		events       string
		promptOffset int64
		wantTaken    bool
		wantErr      bool
	}{
		{name: "a record with no prompt line reads taken", events: loadTurns, promptOffset: int64(len(loadTurns)), wantTaken: true},
		{
			name: "a turn start of the prompt line past the offset reads taken", promptLine: promptLine,
			events: loadTurns + "START:" + promptLine + "\n", promptOffset: int64(len(loadTurns)), wantTaken: true,
		},
		{
			name: "a turn start of another instruction alone reads untaken", promptLine: promptLine,
			events: loadTurns + "START:fortsett?\n", promptOffset: int64(len(loadTurns)),
		},
		{
			name: "a turn start of the prompt line before the offset reads untaken", promptLine: promptLine,
			events: "START:" + promptLine + "\n" + loadTurns, promptOffset: int64(len("START:"+promptLine+"\n") + len(loadTurns)),
		},
		{
			name: "an offset past the end of the events fails", promptLine: promptLine,
			events: loadTurns, promptOffset: int64(len(loadTurns)) + 1, wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fx := newFixture(t, &fakeReed{}, &sessionFakeEngine{}, withConfig(gateConfig), withStrand("strand-1"))
			record := RunState{
				RunID: "run-1", StrandGUID: "strand-1", EventsPath: fx.EventsPath,
				PromptLine: tt.promptLine, PromptOffset: tt.promptOffset,
			}
			if err := saveRunState(filepath.Dir(fx.EventsPath), record); err != nil {
				t.Fatalf("saveRunState: %v", err)
			}
			if err := os.WriteFile(fx.EventsPath, []byte(tt.events), 0o644); err != nil {
				t.Fatalf("seed the events file: %v", err)
			}

			taken, err := fx.Runner.PromptTaken("strand-1")

			if taken != tt.wantTaken || (err != nil) != tt.wantErr {
				t.Errorf("PromptTaken() = %v, error %v; want %v, error %t", taken, err, tt.wantTaken, tt.wantErr)
			}
		})
	}
}
