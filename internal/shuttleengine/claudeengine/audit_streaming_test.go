// audit_streaming_test.go pins the lines the transcript walk decodes at its edges:
// a final line with no trailing newline, and a single line larger than bufio.Scanner's default token cap.

package claudeengine

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestForEachTranscriptLine_EdgeCases(t *testing.T) {
	tiergate.Require(t, 0)
	// This line is past bufio.Scanner's 64 KiB default token cap,
	// so a Scanner-based implementation would drop it or fail rather than decode it.
	const oversizedCommandBytes = 256 * 1024

	tests := []struct {
		name        string
		body        string
		wantVisited int
	}{
		{
			// An abnormally ended session, one whose process died mid-write, leaves a final line with no trailing newline.
			name:        "final_line_without_trailing_newline",
			body:        assistantBashLine("first") + "\n" + assistantBashLine("last-no-newline"),
			wantVisited: 2,
		},
		{
			// A large tool result can produce such a line.
			name:        "single_line_far_past_the_scanner_token_cap",
			body:        assistantBashLine(strings.Repeat("y", oversizedCommandBytes)) + "\n",
			wantVisited: 1,
		},
		{
			name:        "oversized_line_last_and_unterminated",
			body:        assistantBashLine("first") + "\n" + assistantBashLine(strings.Repeat("z", oversizedCommandBytes)),
			wantVisited: 2,
		},
		{
			name:        "blank_and_undecodable_lines_are_skipped_not_fatal",
			body:        "\n   \n{ not json\n" + assistantBashLine("only-real-one") + "\n\n",
			wantVisited: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeTranscript(t, tt.body)

			visited := 0
			if err := forEachTranscriptLine(path, func(transcriptLine) { visited++ }); err != nil {
				t.Fatalf("forEachTranscriptLine() error: %v", err)
			}
			if visited != tt.wantVisited {
				t.Errorf("visited %d lines; want %d", visited, tt.wantVisited)
			}
		})
	}
}
