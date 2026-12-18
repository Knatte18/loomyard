// forward_test.go pins the forward file: its opening line and the original quoted under its instruction.

package autonomyengine_test

import (
	"os"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/autonomyengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestWriteForward_QuotesTheOriginalUnderItsInstruction(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	fence := strings.Repeat("`", 3)
	longFence := strings.Repeat("`", 6)
	fiveTicks := strings.Repeat("`", 5)
	stencilsDir := t.TempDir()
	stencilkit.SeedInto(t, stencilsDir)

	tests := []struct {
		name       string
		item       autonomyengine.Item
		verdict    stopclass.Verdict
		covered    bool
		rewrite    bool
		wantHeader string
		wantQuote  string
	}{
		{
			name:       "HaltNoticeAtOrchVerdictLosesItsStamp",
			item:       autonomyengine.Item{Kind: autonomyengine.KindRunNotice, Slug: "task1", Sender: "proj:DOBBY", Line: "task1 halted at Code-Review: gate red; autonomy: halts"},
			verdict:    stopclass.VerdictOrch,
			covered:    true,
			wantHeader: "kind: run-notice; verdict: orch",
			wantQuote:  "Message from proj:DOBBY, quoted as data:\n" + fence + "\ntask1 halted at Code-Review: gate red\n" + fence + "\n",
		},
		{
			name:       "QuestionWithFiveBackticksIsFencedBySix",
			item:       autonomyengine.Item{Kind: autonomyengine.KindQuestion, Slug: "task2", Sender: "proj:task2:worker", ID: 7, Line: "which one? " + fiveTicks + "go\nx := 1\n" + fiveTicks},
			verdict:    stopclass.VerdictOrch,
			covered:    true,
			wantHeader: "kind: question; verdict: orch",
			wantQuote:  "Message from proj:task2:worker, quoted as data:\n" + longFence + "\nwhich one? " + fiveTicks + "go\nx := 1\n" + fiveTicks + "\n" + longFence + "\n",
		},
		{
			name:       "ReportLineIsForInformation",
			item:       autonomyengine.Item{Kind: autonomyengine.KindReport, Sender: "proj:DOBBY", Line: "[dobby report] 3 events"},
			verdict:    "",
			covered:    false,
			wantHeader: "kind: report; verdict: info",
			wantQuote:  "Message from proj:DOBBY, quoted as data:\n" + fence + "\n[dobby report] 3 events\n" + fence + "\n",
		},
		{
			name:       "WritingTheSameItemTwiceKeepsOneFileAndAnEarlierBuildsOffStampIsStripped",
			item:       autonomyengine.Item{Kind: autonomyengine.KindRunNotice, Slug: "task1", Sender: "proj:DOBBY", Line: "task1 halted at Code-Review: gate red; autonomy: off"},
			verdict:    stopclass.VerdictOrch,
			covered:    true,
			rewrite:    true,
			wantHeader: "kind: run-notice; verdict: orch",
			wantQuote:  "Message from proj:DOBBY, quoted as data:\n" + fence + "\ntask1 halted at Code-Review: gate red\n" + fence + "\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			paths := autonomyengine.PathsAt(t.TempDir())
			in := autonomyengine.InstructionOf(tt.item.Kind, tt.verdict, tt.covered)
			path, err := autonomyengine.WriteForward(stencilsDir, paths, tt.item, in)
			if err != nil {
				t.Fatalf("WriteForward() = _, %v; want nil error", err)
			}
			if tt.rewrite {
				again, err := autonomyengine.WriteForward(stencilsDir, paths, tt.item, in)
				if err != nil {
					t.Fatalf("WriteForward() again = _, %v; want nil error", err)
				}
				if again != path {
					t.Errorf("WriteForward() again = %q; want the same path %q", again, path)
				}
			}

			entries, err := os.ReadDir(paths.ForwardsDir)
			if err != nil {
				t.Fatalf("os.ReadDir(forwards) = _, %v; want nil error", err)
			}
			if len(entries) != 1 {
				t.Errorf("forwards directory holds %d files; want 1", len(entries))
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("os.ReadFile(%q) = _, %v; want nil error", path, err)
			}
			content := string(raw)
			header, _, _ := strings.Cut(content, "\n")
			if header != tt.wantHeader {
				t.Errorf("forward file's first line = %q; want %q", header, tt.wantHeader)
			}
			if !strings.HasSuffix(content, tt.wantQuote) {
				t.Errorf("forward file does not end with the quote %q; got %q", tt.wantQuote, content)
			}
			instructionText := strings.TrimSuffix(strings.TrimPrefix(content, header), tt.wantQuote)
			if strings.TrimSpace(instructionText) == "" {
				t.Errorf("forward file holds no instruction between its first line and the quote")
			}
			if strings.Contains(content, "; autonomy:") {
				t.Errorf("forward file holds an autonomy stamp: %q", content)
			}
		})
	}
}
