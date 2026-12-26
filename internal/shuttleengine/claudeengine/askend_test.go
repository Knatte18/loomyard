// askend_test.go tests that the ask-end hook ends the recorded asks from the recorded ends of their calls.

package claudeengine_test

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine/claudeengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRecordAskEnd_EndsTheCapturedAsks(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	readLines := func(name string) []string {
		data, err := os.ReadFile(filepath.Join("testdata", "corpus", "hook-capture", name))
		if err != nil {
			t.Fatalf("read the captured %s: %v", name, err)
		}
		return strings.SplitAfter(string(data), "\n")
	}
	events, callEnds := readLines("events.jsonl"), readLines("call-ends.jsonl")
	approved := sha256.Sum256([]byte("Write\n" + `{"content":"hello","file_path":"/tmp/hook-capture/worktree/turns-hook-capture-permission.txt"}`))

	tests := []struct {
		name string
		// request counts the captured permission requests, from one, up to the one whose ask is open.
		request int
		// callEndTexts each name one captured call end by text only it holds.
		callEndTexts []string
		wantCall     string
	}{
		{"approved_call_ends_its_own_ask", 1, []string{`"PostToolUse","tool_name":"Write"`}, hex.EncodeToString(approved[:])},
		// The approved call's end comes first, so the batch has only the denied call's ask left to end.
		{"batch_of_a_denied_call_ends_its_ask", 2, []string{`"PostToolUse","tool_name":"Write"`, `"tool_response":"this write is not allowed"`}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var recorded strings.Builder
			requests := 0
			for _, line := range events {
				recorded.WriteString(line)
				if strings.Contains(line, `"hook_event_name":"PermissionRequest"`) {
					requests++
				}
				if requests == tt.request {
					break
				}
			}
			eventsPath := filepath.Join(t.TempDir(), "events.jsonl")
			if err := os.WriteFile(eventsPath, []byte(recorded.String()), 0o644); err != nil {
				t.Fatal(err)
			}
			engine := claudeengine.New()
			for _, line := range callEnds {
				if !slices.ContainsFunc(tt.callEndTexts, func(text string) bool { return strings.Contains(line, text) }) {
					continue
				}
				if err := engine.RecordAskEnd(eventsPath, []byte(line)); err != nil {
					t.Fatalf("RecordAskEnd: %v", err)
				}
			}

			data, err := os.ReadFile(eventsPath)
			if err != nil {
				t.Fatal(err)
			}
			signals, _ := engine.ParseSessionSignals(data)
			if len(signals) == 0 {
				t.Fatal("the events file reads as no signal")
			}
			last := signals[len(signals)-1]
			if last.Kind != shuttleengine.SessionSignalAskEnd || last.Call != tt.wantCall {
				t.Errorf("last signal = %+v; want the end of call %q", last, tt.wantCall)
			}
		})
	}
}
