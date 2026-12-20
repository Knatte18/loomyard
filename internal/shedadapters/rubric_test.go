// rubric_test.go covers ReadRubric: the fill, the strip, the markerless pass-through, and the errors.
// Its fixtures are realistically stamped files, not bare bodies.

package shedadapters

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// writeStampedRubric writes body into dir at name's stencilstore path, stamped with its own BodyHash.
// The stamp matters because several assertions in this file check whether the banner survives the read.
func writeStampedRubric(t *testing.T, dir, name, body string) {
	t.Helper()
	path := stencilstore.Path(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(path), err)
	}
	stamped := stencilstore.ApplyStamp([]byte(body), stencilstore.BodyHash([]byte(body)))
	if err := os.WriteFile(path, stamped, 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", path, err)
	}
}

// rubricTestEngine is the engine TestReadRubric reads each rubric for.
const rubricTestEngine = "e"

// TestReadRubric covers the fill, the strip, the includes and the errors; "{dir}" in want stands for the
// stencils dir the row was read from. An exact want also pins the stamp banner stripped.
//
//testtiming:keep pins the rubric fill and strip: every marker substituted, the stamp banner removed, a markerless rubric unchanged, and the errors for an empty specs dir or an unreadable rubric
func TestReadRubric(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const markers = "specs={{.specs_dir}}\nstencils={{.stencils_dir}}\nunrun={{.unrun_tests}}\ntiers={{.gate_tiers}}\n" +
		"amendment={{.amendment}}\nbase={{.review_base}}\nrecord={{.webster_record}}\n"
	tests := []struct {
		name   string
		rubric string
		body   string
		// includes are the stencils the rubric includes, keyed by stencil name.
		includes map[string]string
		specsDir string
		notes    RubricNotes
		want     string
		wantErr  string
	}{
		{
			name:     "substitutes every marker, a note's own braces kept",
			rubric:   "bouncer-rubric-test",
			body:     markers,
			specsDir: "/abs/specs",
			notes:    RubricNotes{UnrunTests: "TestLate", GateTiers: "- tier1: {{.x}}", Amendment: "Only the change.", ReviewBase: "0123abcd", WebsterRecord: "Begun."},
			want:     "specs=/abs/specs\nstencils={dir}\nunrun=TestLate\ntiers=- tier1: {{.x}}\namendment=Only the change.\nbase=0123abcd\nrecord=Begun.\n",
		},
		{
			name:     "blank notes render none",
			rubric:   "bouncer-rubric-test",
			body:     markers,
			specsDir: "/abs/specs",
			want:     "specs=/abs/specs\nstencils={dir}\nunrun=none\ntiers=none\namendment=none\nbase=none\nrecord=none\n",
		},
		{
			name:   "writes its fragments and engine blocks in place for the engine",
			rubric: "bouncer-rubric-test",
			body:   "# Rubric\n\n{{template \"bouncer-fragment-rule\"}}\n",
			includes: map[string]string{
				"bouncer-fragment-rule":                                "Cite {{.specs_dir}} with {{template \"engine-tool\"}}.",
				stencilstore.EngineBlockName(rubricTestEngine, "tool"): "the read tool\n",
			},
			specsDir: "/abs/specs",
			want:     "# Rubric\n\nCite /abs/specs with the read tool.\n",
		},
		{
			name:     "markerless rubric renders unchanged",
			rubric:   "bouncer-rubric-test",
			body:     "# Rubric\n\nBe thorough. No markers here.\n",
			specsDir: "/abs/specs",
			want:     "# Rubric\n\nBe thorough. No markers here.\n",
		},
		{
			name:     "whitespace-only specs dir is an error",
			rubric:   "bouncer-rubric-test",
			body:     "# Rubric\n\nSee {{.specs_dir}}.\n",
			specsDir: "   ",
			wantErr:  "specs_dir",
		},
		{
			name:     "unreadable rubric is an error naming it",
			rubric:   "bouncer-rubric-missing",
			specsDir: "/abs/specs",
			wantErr:  "bouncer-rubric-missing",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if tt.body != "" {
				writeStampedRubric(t, dir, tt.rubric, tt.body)
			}
			for name, body := range tt.includes {
				writeStampedRubric(t, dir, name, body)
			}

			got, err := ReadRubric(dir, rubricTestEngine, tt.rubric, tt.specsDir, tt.notes)
			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("ReadRubric() = nil error; want one containing %q", tt.wantErr)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("ReadRubric() error = %q; want it to contain %q", err.Error(), tt.wantErr)
				}
				if got != "" {
					t.Errorf("ReadRubric() = %q; want empty result on error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("ReadRubric() = %v; want nil", err)
			}
			if want := strings.ReplaceAll(tt.want, "{dir}", dir); got != want {
				t.Errorf("ReadRubric() = %q; want %q", got, want)
			}
		})
	}
}

//testtiming:keep pins that an empty stencils dir is an error naming stencils_dir, which needs the cwd changed and so cannot join the parallel table
func TestReadRubric_EmptyStencilsDirIsAnError(t *testing.T) {
	tiergate.Require(t, 0)
	// An empty stencilsDir makes the read cwd-relative, so the fixture lives in the cwd;
	// without that the read fails and the test would pass without ever reaching the fill.
	t.Chdir(t.TempDir())
	writeStampedRubric(t, "", "bouncer-rubric-test", "# Rubric\n\nSee {{.stencils_dir}}.\n")

	got, err := ReadRubric("", rubricTestEngine, "bouncer-rubric-test", "/abs/specs", RubricNotes{})
	if err == nil {
		t.Fatal("ReadRubric(stencilsDir=\"\") = nil error; want non-nil")
	}
	if !strings.Contains(err.Error(), "stencils_dir") {
		t.Errorf("ReadRubric() error = %v; want it to name stencils_dir", err)
	}
	if got != "" {
		t.Errorf("ReadRubric() = %q; want empty result on error", got)
	}
}
