package discussionparser

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// testRuling returns an arbiter's ruling of id on finding D1 with call, which leaves no follow-up.
func testRuling(id, call string) Ruling {
	return Ruling{ID: id, By: "arbiter", Date: time.Date(2026, 12, 6, 15, 0, 0, 0, time.UTC), Finding: "D1", Where: "round 2 at Code-Bouncer", Call: call}
}

// TestWriteRuling pins the `## Rulings` section a sequence of rulings leaves, and the lines RulingLines reads back.
func TestWriteRuling(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const base = "## Goal\n\nbody text.\n\n## Acceptance criteria\n\n- D1 holds.\n"
	keep := testRuling("arbiter-1", "keep the guard")
	keepBlock := "<!-- lym:ruling arbiter-1 -->\n" +
		"- Ruled by arbiter on 2026-12-06, on finding D1, at round 2 at Code-Bouncer: keep the guard\n" +
		"<!-- /lym:ruling arbiter-1 -->"
	parent := Ruling{ID: "parent-1", By: "parent", Date: keep.Date, Call: "the retry stays out", FollowUp: "`task-follow-up-0a1b2c`, Add the retry"}
	parentBlock := "<!-- lym:ruling parent-1 -->\n" +
		"- Ruled by parent on 2026-12-06: the retry stays out\n" +
		"  Follow-up work outside the run, filed as the board note \\`task-follow-up-0a1b2c\\`, Add the retry.\n" +
		"<!-- /lym:ruling parent-1 -->"
	rewritten := testRuling("arbiter-1", "revert the guard")
	rewrittenBlock := strings.Replace(keepBlock, "keep the guard", "revert the guard", 1)

	tests := []struct {
		name      string
		rulings   []Ruling
		want      string
		wantLines []string
	}{
		{
			name:      "FirstRulingAddsTheSectionLast",
			rulings:   []Ruling{keep},
			want:      base + "\n## Rulings\n\n" + keepBlock + "\n",
			wantLines: []string{"- Ruled by arbiter on 2026-12-06, on finding D1, at round 2 at Code-Bouncer: keep the guard"},
		},
		{
			name:    "SecondRulingAppendsItsBlock",
			rulings: []Ruling{keep, parent},
			want:    base + "\n## Rulings\n\n" + keepBlock + "\n\n" + parentBlock + "\n",
			wantLines: []string{
				"- Ruled by arbiter on 2026-12-06, on finding D1, at round 2 at Code-Bouncer: keep the guard",
				"- Ruled by parent on 2026-12-06: the retry stays out",
				"  Follow-up work outside the run, filed as the board note \\`task-follow-up-0a1b2c\\`, Add the retry.",
			},
		},
		{
			name:      "RulingOfAKnownIDRewritesItsBlock",
			rulings:   []Ruling{keep, parent, rewritten},
			want:      base + "\n## Rulings\n\n" + rewrittenBlock + "\n\n" + parentBlock + "\n",
			wantLines: []string{"- Ruled by arbiter on 2026-12-06, on finding D1, at round 2 at Code-Bouncer: revert the guard", "- Ruled by parent on 2026-12-06: the retry stays out", "  Follow-up work outside the run, filed as the board note \\`task-follow-up-0a1b2c\\`, Add the retry."},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := writeRecord(t, base)
			for _, ruling := range tt.rulings {
				if err := WriteRuling(path, ruling); err != nil {
					t.Fatalf("WriteRuling(%q) error = %v; want nil", ruling.ID, err)
				}
			}
			got := readFile(t, path)
			if got != tt.want {
				t.Errorf("record after WriteRuling() =\n%s\nwant\n%s", got, tt.want)
			}
			lines, err := RulingLines([]byte(got))
			if err != nil || !slices.Equal(lines, tt.wantLines) {
				t.Errorf("RulingLines() = %q, %v; want %q, nil", lines, err, tt.wantLines)
			}
		})
	}
}

// TestWriteRuling_RefusesWithoutWriting pins each ruling and record the write refuses, leaving the record as it was.
func TestWriteRuling_RefusesWithoutWriting(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const base = "## Goal\n\nbody text.\n"
	tests := []struct {
		name    string
		record  string
		ruling  Ruling
		wantErr string
	}{
		{name: "EmptyID", record: base, ruling: testRuling("", "keep the guard"), wantErr: "ruling id is empty"},
		{name: "IDWithASpace", record: base, ruling: testRuling("arbiter 1", "keep the guard"), wantErr: "other than a letter, digit or hyphen"},
		{name: "EmptyCall", record: base, ruling: testRuling("arbiter-1", "  "), wantErr: "needs both who ruled and the call"},
		{
			name:    "UnclosedBlock",
			record:  base + "\n## Rulings\n\n<!-- lym:ruling parent-1 -->\n- Ruled by parent on 2026-12-06: the retry stays out\n",
			ruling:  testRuling("arbiter-1", "keep the guard"),
			wantErr: `ruling "parent-1" opened at line 7 has no closing line`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := writeRecord(t, tt.record)
			err := WriteRuling(path, tt.ruling)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("WriteRuling() error = %v; want one containing %q", err, tt.wantErr)
			}
			if got := readFile(t, path); got != tt.record {
				t.Errorf("record after a refused WriteRuling() = %q; want it unchanged", got)
			}
		})
	}

	t.Run("MissingRecord", func(t *testing.T) {
		t.Parallel()
		err := WriteRuling(t.TempDir()+"/absent.md", testRuling("arbiter-1", "keep the guard"))
		if !errors.Is(err, os.ErrNotExist) {
			t.Errorf("WriteRuling() error = %v; want one wrapping os.ErrNotExist", err)
		}
	})
}
