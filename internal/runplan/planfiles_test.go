// planfiles_test.go covers which changes of a plan directory move its fingerprint, and what each re-baseline records.
// It reads plan directories under t.TempDir() and runs no git.

package runplan

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/batcher"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// overviewWithIndex returns a minimal valid 00-overview.md whose Card Index holds indexLines.
func overviewWithIndex(indexLines string) string {
	return "---\nformat: 5\napproved: true\n---\n\n# Plan: fixture\n\nFraming.\n\n## Card Index\n\n" + indexLines + "\n\n## verify:\n\ngo test ./...\n"
}

// fingerprintWriteFiles writes every entry of files, keyed by relative path, into dir with any needed subdirectories.
func fingerprintWriteFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()

	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir for %s: %v", name, err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
}

//testtiming:keep pins which plan-directory changes move the fingerprint and which (non-markdown files, subdirectories, the amendment log) do not; the covering run test only observes a refusal on one edit
func TestFingerprint(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("identical directories match", func(t *testing.T) {
		t.Parallel()

		files := map[string]string{
			"00-overview.md": "overview content",
			"01-first.md":    "first content",
		}

		dirA := t.TempDir()
		dirB := t.TempDir()
		fingerprintWriteFiles(t, dirA, files)
		fingerprintWriteFiles(t, dirB, files)

		fpA, err := Fingerprint(dirA)
		if err != nil {
			t.Fatalf("Fingerprint(dirA) error = %v; want nil", err)
		}
		fpB, err := Fingerprint(dirB)
		if err != nil {
			t.Fatalf("Fingerprint(dirB) error = %v; want nil", err)
		}

		if fpA != fpB {
			t.Errorf("Fingerprint(dirA) = %q; Fingerprint(dirB) = %q; want equal for identical content", fpA, fpB)
		}
	})

	t.Run("the overview frame hash follows everything but the Card Index", func(t *testing.T) {
		t.Parallel()

		frameOf := func(overview string) string {
			dir := t.TempDir()
			fingerprintWriteFiles(t, dir, map[string]string{"00-overview.md": overview})
			frame, err := OverviewFrameHash(dir)
			if err != nil {
				t.Fatalf("OverviewFrameHash() error = %v", err)
			}
			return frame
		}
		base := frameOf(overviewWithIndex("1 — a — card a"))
		if got := frameOf(overviewWithIndex("1 — a — reworded\n2 — b — added")); got != base {
			t.Errorf("frame hash moved with the Card Index: %q, want %q", got, base)
		}
		if got := frameOf(strings.Replace(overviewWithIndex("1 — a — card a"), "Framing.", "Reframed.", 1)); got == base {
			t.Error("frame hash did not move with the framing")
		}
		if got, err := OverviewFrameHash(t.TempDir()); err != nil || got != "" {
			t.Errorf("frame hash of an absent overview = %q, %v; want empty and no error", got, err)
		}
	})

	// Each row changes a plan directory holding 00-overview.md and 01-first.md.
	// It states whether the fingerprint must follow.
	tests := []struct {
		name       string
		mutate     func(t *testing.T, dir string)
		wantChange bool
	}{
		{
			name: "changes on a rename",
			mutate: func(t *testing.T, dir string) {
				if err := os.Rename(filepath.Join(dir, "01-first.md"), filepath.Join(dir, "01-renamed.md")); err != nil {
					t.Fatalf("rename: %v", err)
				}
			},
			wantChange: true,
		},
		{
			name: "changes on a one-byte edit",
			mutate: func(t *testing.T, dir string) {
				fingerprintWriteFiles(t, dir, map[string]string{"01-first.md": "first contenu"})
			},
			wantChange: true,
		},
		{
			name: "changes on an added batch file",
			mutate: func(t *testing.T, dir string) {
				fingerprintWriteFiles(t, dir, map[string]string{"02-second.md": "more content"})
			},
			wantChange: true,
		},
		{
			// Only top-level *.md files count.
			name: "ignores a non-markdown file and a subdirectory",
			mutate: func(t *testing.T, dir string) {
				fingerprintWriteFiles(t, dir, map[string]string{
					"notes.txt":           "ignored",
					"reports/report-1.md": "also ignored: this is inside a subdirectory",
				})
			},
		},
		{
			// DetectDrift's exact-tier repair creates planparser.AmendmentsFileName inside the plan directory.
			// Counting it would make the run's own repair invalidate the plan it had just repaired.
			name: "ignores the amendment log",
			mutate: func(t *testing.T, dir string) {
				fingerprintWriteFiles(t, dir, map[string]string{
					planparser.AmendmentsFileName: "# Amendments\n- Timestamp: t, Card: 1-card, OldGlyph: a#B, NewGlyph: a#C, Tier: exact, SHA: deadbeef\n",
				})
			},
		},
		{
			// The twill writer records its lens review beside the plan, a record about the plan rather than plan content.
			name: "ignores the lens review",
			mutate: func(t *testing.T, dir string) {
				fingerprintWriteFiles(t, dir, map[string]string{planparser.LensReviewFileName: "# Lens review\n"})
			},
		},
		{
			// A lens report saved beside the lens review is a record about the plan like the review itself.
			name: "ignores a lens report",
			mutate: func(t *testing.T, dir string) {
				fingerprintWriteFiles(t, dir, map[string]string{"lens-review.lens-pattern-fit.md": "# Lens report\n"})
			},
		},
		{
			// Only a lens report is skipped: a file that merely starts with the lens review's name is plan content.
			name: "changes on a lens-named neighbour that is not a lens report",
			mutate: func(t *testing.T, dir string) {
				fingerprintWriteFiles(t, dir, map[string]string{"lens-review-notes.md": "notes\n"})
			},
			wantChange: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			fingerprintWriteFiles(t, dir, map[string]string{
				"00-overview.md": "overview content",
				"01-first.md":    "first content",
			})
			before, err := Fingerprint(dir)
			if err != nil {
				t.Fatalf("Fingerprint(before) error = %v; want nil", err)
			}
			hashesBefore, err := PlanFileHashes(dir)
			if err != nil {
				t.Fatalf("PlanFileHashes(before) error = %v; want nil", err)
			}

			tt.mutate(t, dir)

			if !tt.wantChange {
				hashesAfter, err := PlanFileHashes(dir)
				if err != nil {
					t.Fatalf("PlanFileHashes(after) error = %v; want nil", err)
				}
				if !reflect.DeepEqual(hashesAfter, hashesBefore) {
					t.Errorf("PlanFileHashes changed = %v -> %v; want unchanged", hashesBefore, hashesAfter)
				}
			}

			after, err := Fingerprint(dir)
			if err != nil {
				t.Fatalf("Fingerprint(after) error = %v; want nil", err)
			}
			if changed := before != after; changed != tt.wantChange {
				t.Errorf("fingerprint changed = %v (before %q, after %q); want %v", changed, before, after, tt.wantChange)
			}
		})
	}
}

// TestRestamp proves both re-baselines record the plan directory's current fingerprint.
// Each stores one baseline copy per recorded hash, so a sanctioned plan rewrite never trips the staleness guard.
// RestampFingerprint also adopts a rewrite of a begun card into its recorded hash, and RestampBaseline never does.
//
//testtiming:keep pins both re-baselines' fingerprint and stored copies and that only RestampFingerprint moves a begun card's hash; the covering regression test observes one begin
func TestRestamp(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	for _, tc := range []struct {
		name      string
		restamp   func(st *State, planDir, runDir string) error
		wantMoved bool
	}{
		{"RestampFingerprint", RestampFingerprint, true},
		{"RestampBaseline", RestampBaseline, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			planDir := t.TempDir()
			fingerprintWriteFiles(t, planDir, map[string]string{"00-overview.md": overviewWithIndex("1 — a — card a"), "01-a.md": "card a\n"})
			st := &State{}
			if err := RestampFingerprint(st, planDir, t.TempDir()); err != nil {
				t.Fatalf("RestampFingerprint() error = %v", err)
			}
			original := st.PlanFingerprint
			begun := batcher.Batch{Cards: []planparser.Card{{Number: 1, Slug: "a"}}}
			hashes, err := BatchCardHashes(begun, planDir)
			if err != nil {
				t.Fatalf("BatchCardHashes() error = %v", err)
			}
			st.Batches = map[int]*BatchState{1: {CardHashes: hashes}}

			// Stand in for BindHandles' own RewriteRefs pass.
			fingerprintWriteFiles(t, planDir, map[string]string{"01-a.md": "card a, rewritten\n"})
			runDir := t.TempDir()
			if err := tc.restamp(st, planDir, runDir); err != nil {
				t.Fatalf("restamp() error = %v", err)
			}

			current, err := Fingerprint(planDir)
			if err != nil {
				t.Fatalf("Fingerprint() error = %v", err)
			}
			if st.PlanFingerprint == original || st.PlanFingerprint != current {
				t.Errorf("State.PlanFingerprint = %s; want the plan directory's current fingerprint %s", st.PlanFingerprint, current)
			}
			frame, err := OverviewFrameHash(planDir)
			if err != nil || frame == "" || st.PlanOverviewFrameHash != frame {
				t.Errorf("State.PlanOverviewFrameHash = %q; want the overview's frame hash %q (err %v)", st.PlanOverviewFrameHash, frame, err)
			}
			stored, err := os.ReadDir(filepath.Join(runDir, PlanBaselineDirName))
			if err != nil {
				t.Fatalf("read plan baseline store: %v", err)
			}
			if len(stored) != len(st.PlanFileHashes) {
				t.Errorf("stored copies = %d; want one per recorded hash (%d)", len(stored), len(st.PlanFileHashes))
			}

			now, err := BatchCardHashes(begun, planDir)
			if err != nil {
				t.Fatalf("BatchCardHashes() error = %v", err)
			}
			moved := st.Batches[1].CardHashes["01-a"] == now["01-a"]
			if moved != tc.wantMoved {
				t.Errorf("recorded hash moved = %v; want %v", moved, tc.wantMoved)
			}
		})
	}
}
