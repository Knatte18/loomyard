// beamdescribe_test.go covers what happens to a beam description that already stands when a new one is written.

package landingshed

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestDraftBeamDescription(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const existing = "# Old text\n\nThe orch's words.\n"
	for _, tt := range []struct {
		name string
		// writtenMeanwhile has the description appear while the draft's commits are read, not before the call.
		writtenMeanwhile bool
	}{
		{name: "description standing before the call"},
		{name: "description written while the draft is made", writtenMeanwhile: true},
	} {
		path := filepath.Join(t.TempDir(), "landing", "summary.md")
		if !tt.writtenMeanwhile {
			writeDescription(t, path, existing)
		}

		err := DraftBeamDescription(BeamDraftDeps{
			Slug:            "my-beam",
			DescriptionPath: path,
			Entry:           func() (string, string, error) { return "Ship the beam", "Groups the work.", nil },
			Commits: func() ([]BeamCommit, error) {
				if tt.writtenMeanwhile {
					writeDescription(t, path, existing)
				}
				return nil, nil
			},
		})

		if err == nil {
			t.Errorf("%s: DraftBeamDescription() = nil; want a refusal to write over the standing description", tt.name)
		}
		if got, readErr := os.ReadFile(path); readErr != nil || string(got) != existing {
			t.Errorf("%s: existing description = %q, %v; want it left as %q", tt.name, got, readErr, existing)
		}
	}
}

func TestReplaceBeamDescription(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		recorded = "# Ship the beam\n\nThe beam adds the hydraulics model.\n\n" +
			"## Merge danger\n\n**Door:** two-way\n**Blast radius:** hydraulics\n"
		rewritten = "# Ship the beam\n\nThe beam adds the hydraulics model and its tool joints.\n\n" +
			"## Merge danger\n\n**Door:** two-way\n**Blast radius:** hydraulics\n"
	)
	commitErr := errors.New("index locked")
	tests := []struct {
		name string
		// existing is the description standing before the call, and draft the draft's content; empty leaves no file.
		existing    string
		draft       string
		commitErr   error
		wantErr     bool
		wantCommits int
		// wantFile is the description after the call; empty wants no file.
		wantFile string
	}{
		{name: "ValidDraftIsCommittedInPlaceOfTheDescription", existing: recorded, draft: rewritten, wantCommits: 1, wantFile: rewritten},
		{name: "DraftWithAFindingLeavesTheDescriptionStanding", existing: recorded, draft: "# Ship the beam\n", wantErr: true, wantFile: recorded},
		{name: "MissingDraftLeavesTheDescriptionStanding", existing: recorded, wantErr: true, wantFile: recorded},
		{name: "FailedCommitPutsTheDescriptionBack", existing: recorded, draft: rewritten, commitErr: commitErr, wantErr: true, wantCommits: 1, wantFile: recorded},
		{name: "FailedCommitWithNoDescriptionBeforeRemovesTheFile", draft: rewritten, commitErr: commitErr, wantErr: true, wantCommits: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			path := filepath.Join(dir, "landing", "summary.md")
			draftPath := filepath.Join(dir, "describe", "draft.md")
			if tt.existing != "" {
				writeDescription(t, path, tt.existing)
			}
			if tt.draft != "" {
				writeDescription(t, draftPath, tt.draft)
			}
			commits := 0
			commit := func() error {
				commits++
				if content, err := os.ReadFile(path); err != nil || string(content) != tt.draft {
					t.Errorf("description at the commit = %q, %v; want the draft %q", content, err, tt.draft)
				}
				return tt.commitErr
			}

			err := ReplaceBeamDescription("my-beam", draftPath, path, nil, commit)

			if (err != nil) != tt.wantErr || !errors.Is(err, tt.commitErr) && tt.commitErr != nil {
				t.Errorf("ReplaceBeamDescription() = %v; want an error %v, wrapping %v", err, tt.wantErr, tt.commitErr)
			}
			if commits != tt.wantCommits {
				t.Errorf("commits = %d; want %d", commits, tt.wantCommits)
			}
			got, readErr := os.ReadFile(path)
			if tt.wantFile == "" {
				if !errors.Is(readErr, fs.ErrNotExist) {
					t.Errorf("description after the call = %q, %v; want no file", got, readErr)
				}
			} else if readErr != nil || string(got) != tt.wantFile {
				t.Errorf("description after the call = %q, %v; want %q", got, readErr, tt.wantFile)
			}
		})
	}
}

// writeDescription writes content at path, creating its directory.
func writeDescription(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", path, err)
	}
}
