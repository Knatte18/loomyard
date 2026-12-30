// archive_test.go tests the archiving of stale output files and of a whole run directory.

package shedadapters

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// fixedClock returns a clock that always reads instant.
func fixedClock(instant time.Time) func() time.Time {
	return func() time.Time { return instant }
}

var archiveTestInstant = time.Date(2026, 8, 16, 15, 13, 26, 0, time.UTC)

//testtiming:keep pins the stamped archive name, the numeric collision suffix, that a dangling link takes a name and that an absent entry in the list is skipped, none of which the callers' tests assert
func TestArchiveStaleOutputs(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// A listed name that was never created is an absent entry.
	type step struct {
		create []string
		// dangling are links made to a file that does not exist.
		dangling []string
		archive  []string
	}
	tests := []struct {
		name       string
		steps      []step
		wantExists []string
		wantGone   []string
	}{
		{
			name:       "renames an existing file",
			steps:      []step{{create: []string{"review.md"}, archive: []string{"review.md"}}},
			wantExists: []string{"review-20260816T151326Z.md"},
			wantGone:   []string{"review.md"},
		},
		{
			name: "a collision takes a numeric suffix",
			steps: []step{
				{create: []string{"review.md"}, archive: []string{"review.md"}},
				{create: []string{"review.md"}, archive: []string{"review.md"}},
			},
			wantExists: []string{"review-20260816T151326Z.md", "review-20260816T151326Z-1.md"},
			wantGone:   []string{"review.md"},
		},
		{
			name:       "a dangling link takes its name",
			steps:      []step{{create: []string{"review.md"}, dangling: []string{"review-20260816T151326Z.md"}, archive: []string{"review.md"}}},
			wantExists: []string{"review-20260816T151326Z-1.md"},
			wantGone:   []string{"review.md"},
		},
		{
			name:       "a mixed list archives only the existing entry",
			steps:      []step{{create: []string{"present.md"}, archive: []string{"present.md", "absent.md"}}},
			wantExists: []string{"present-20260816T151326Z.md"},
			wantGone:   []string{"present.md", "absent.md"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			for _, s := range tt.steps {
				for _, name := range s.create {
					if err := os.WriteFile(filepath.Join(dir, name), []byte("content"), 0o644); err != nil {
						t.Fatalf("WriteFile: %v", err)
					}
				}
				for _, name := range s.dangling {
					if err := os.Symlink(filepath.Join(dir, "gone.md"), filepath.Join(dir, name)); err != nil {
						t.Fatalf("Symlink: %v", err)
					}
				}
				paths := make([]string, len(s.archive))
				for i, name := range s.archive {
					paths[i] = filepath.Join(dir, name)
				}
				if err := archiveStaleOutputs(paths, fixedClock(archiveTestInstant)); err != nil {
					t.Fatalf("archiveStaleOutputs(%v) = %v; want nil", s.archive, err)
				}
			}

			for _, name := range tt.wantExists {
				if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
					t.Errorf("expected file %s to exist: %v", name, err)
				}
			}
			for _, name := range tt.wantGone {
				if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
					t.Errorf("path %s exists after archive; want it gone", name)
				}
			}
		})
	}
}

//testtiming:keep pins that the run dir moves whole to a stamped sibling and is recreated empty, the numeric collision suffix, and that an absent run dir is an error
func TestArchiveRunDir(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	if segment, ok := ArchivedRunDirSegment("run"); segment != "" || ok {
		t.Errorf("ArchivedRunDirSegment(run) = %q, %v; want empty, false", segment, ok)
	}
	tests := []struct {
		name string
		// files are created in the run dir before the first archive.
		files []string
		// records are the Bouncer's record files created in the run dir before the first archive, by name and content.
		records      map[string]string
		runDirAbsent bool
		archives     int
		wantErr      bool
		// wantSiblings maps each archived sibling dir to the count of files anywhere under it.
		wantSiblings map[string]int
	}{
		{
			name:         "moves every entry and recreates the run dir empty",
			files:        []string{"round-1-review.md", "round-1-bouncer-verdict.md"},
			archives:     1,
			wantSiblings: map[string]int{"run-20260816T151326Z": 2},
		},
		{
			name:         "a collision takes a numeric suffix",
			archives:     2,
			wantSiblings: map[string]int{"run-20260816T151326Z": 0, "run-20260816T151326Z-1": 0},
		},
		{
			name:  "the three record files are carried into the recreated run dir",
			files: []string{"round-1-review.md"},
			records: map[string]string{
				settleRecordFile:     "settle",
				settlePatchFile:      "patch",
				generationRecordFile: "generation",
			},
			archives:     1,
			wantSiblings: map[string]int{"run-20260816T151326Z": 4},
		},
		{
			name:         "an absent run dir is an error",
			runDirAbsent: true,
			archives:     1,
			wantErr:      true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			parent := t.TempDir()
			runDir := filepath.Join(parent, "run")
			if !tt.runDirAbsent {
				if err := os.MkdirAll(runDir, 0o755); err != nil {
					t.Fatalf("MkdirAll: %v", err)
				}
			}
			for _, name := range tt.files {
				writeRoundFileWith(t, roundFile(runDir, name), "content")
			}
			for name, content := range tt.records {
				if err := os.WriteFile(filepath.Join(runDir, name), []byte(content), 0o644); err != nil {
					t.Fatalf("WriteFile: %v", err)
				}
			}

			for i := 0; i < tt.archives; i++ {
				err := archiveRunDir(runDir, fixedClock(archiveTestInstant))
				if tt.wantErr {
					if err == nil {
						t.Fatalf("archiveRunDir(absent run dir) = nil; want error")
					}
					return
				}
				if err != nil {
					t.Fatalf("archiveRunDir (call %d) = %v; want nil", i+1, err)
				}
			}

			for sibling, wantFiles := range tt.wantSiblings {
				if segment, ok := ArchivedRunDirSegment(sibling); segment != "run" || !ok {
					t.Errorf("ArchivedRunDirSegment(%q) = %q, %v; want run, true", sibling, segment, ok)
				}
				files := 0
				err := filepath.WalkDir(filepath.Join(parent, sibling), func(_ string, entry fs.DirEntry, err error) error {
					if err == nil && !entry.IsDir() {
						files++
					}
					return err
				})
				if err != nil {
					t.Fatalf("expected archived sibling %s to exist: %v", sibling, err)
				}
				if files != wantFiles {
					t.Errorf("archived sibling %s has %d files; want %d", sibling, files, wantFiles)
				}
			}
			freshEntries, err := os.ReadDir(runDir)
			if err != nil {
				t.Fatalf("expected recreated run dir %s to exist: %v", runDir, err)
			}
			var freshNames []string
			for _, entry := range freshEntries {
				if filepath.Ext(entry.Name()) != ".lock" {
					freshNames = append(freshNames, entry.Name())
				}
			}
			if len(freshNames) != len(tt.records) {
				t.Errorf("recreated run dir %s holds %v; want only the %d carried records", runDir, freshNames, len(tt.records))
			}
			for name, content := range tt.records {
				got, err := os.ReadFile(filepath.Join(runDir, name))
				if err != nil || string(got) != content {
					t.Errorf("carried record %s = %q, %v; want %q", name, got, err, content)
				}
			}
		})
	}
}
