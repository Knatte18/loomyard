// archive_test.go covers the shared run-file archive of state.json, outcome.yaml and summary.md.
// It checks the absent no-op, rename/preserve, and collision suffixing.

package websterengine

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/summaryparser"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// archiveFixedClock returns a func() time.Time that always returns t.
func archiveFixedClock(t time.Time) func() time.Time {
	return func() time.Time { return t }
}

// TestArchiveRunFile pins the archive every run-scoped file shares:
// an absent file is a no-op; a present one is renamed to <name>-<UTC stamp><ext> with its content preserved;
// a stamp already taken, with or without suffixes, takes the first free numeric suffix instead of clobbering.
func TestArchiveRunFile(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	stamp := time.Date(2026, 7, 11, 13, 45, 0, 0, time.UTC)
	artifacts := []struct {
		name    string
		file    string
		archive func(dir string, now func() time.Time) (string, error)
		// archived is the archive name for suffix, under the fixed stamp.
		archived func(suffix string) string
	}{
		{"state.json", "state.json", archiveStateFile, func(suffix string) string { return "state-20260711T134500Z" + suffix + ".json" }},
		{"outcome.yaml", "outcome.yaml", archiveStaleOutcome, func(suffix string) string { return "outcome-20260711T134500Z" + suffix + ".yaml" }},
		{"summary.md", summaryparser.FileName, ArchiveStaleSummary, func(suffix string) string { return "summary-20260711T134500Z" + suffix + ".md" }},
	}
	cases := []struct {
		name string
		// absent leaves the file out.
		absent bool
		// taken lists the archive suffixes already occupied under the stamp.
		taken      []string
		wantSuffix string
	}{
		{name: "absent file is a no-op", absent: true},
		{name: "renames and preserves content"},
		{name: "a taken stamp takes the first free suffix", taken: []string{"", "-1"}, wantSuffix: "-2"},
	}
	for _, a := range artifacts {
		for _, tc := range cases {
			t.Run(a.name+": "+tc.name, func(t *testing.T) {
				t.Parallel()

				dir := t.TempDir()
				original := filepath.Join(dir, a.file)
				const content = "the run's own content\n"
				if !tc.absent {
					if err := os.WriteFile(original, []byte(content), 0o644); err != nil {
						t.Fatal(err)
					}
				}
				for _, suffix := range tc.taken {
					if err := os.WriteFile(filepath.Join(dir, a.archived(suffix)), []byte("taken"), 0o644); err != nil {
						t.Fatal(err)
					}
				}

				got, err := a.archive(dir, archiveFixedClock(stamp))
				if err != nil {
					t.Fatalf("archive error = %v; want nil", err)
				}
				if tc.absent {
					if got != "" {
						t.Errorf("archive = %q; want \"\" for an absent file", got)
					}
					return
				}
				if want := filepath.Join(dir, a.archived(tc.wantSuffix)); got != want {
					t.Errorf("archive = %q; want %q", got, want)
				}
				if _, err := os.Stat(original); !os.IsNotExist(err) {
					t.Errorf("original %s still exists after archiving; want it renamed away", a.file)
				}
				archived, err := os.ReadFile(got)
				if err != nil {
					t.Fatalf("ReadFile(%q): %v", got, err)
				}
				if string(archived) != content {
					t.Errorf("archived content = %q; want %q", archived, content)
				}
			})
		}
	}
}
