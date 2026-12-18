// reinterpret_test.go covers the walk's application of a reinterpretation to a hub base file and its board marker.

package hubreconcile

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/configsync"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// reminderRewrite is a reinterpretation of slack.yaml's remind_after_min.
// It rewrites 10 to 600, flags 0 and writes 600 into an absent file.
// It fails on a file holding "broken" and leaves any other value as it is.
func reminderRewrite(existing []byte, _ []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	switch {
	case existing == nil:
		return []byte("remind_after_min: 600\n"), []string{"remind_after_min set to 600"}, nil, nil
	case bytes.Equal(existing, []byte("remind_after_min: 10\n")):
		return []byte("remind_after_min: 600\n"), []string{"remind_after_min 10 rewritten to 600"}, nil, nil
	case bytes.Equal(existing, []byte("remind_after_min: 0\n")):
		return existing, nil, []string{"remind_after_min 0 needs a decision"}, nil
	case bytes.Equal(existing, []byte("broken")):
		return nil, nil, nil, errors.New("does not parse")
	}
	return existing, nil, nil, nil
}

func TestApplyReinterpretations_AppliesEachChangeOnceBehindItsMarker(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const id = "test-reminder-seconds"
	slackRel := configengine.ConfigFileRel("slack")
	markerRel := configengine.ReinterpretedMarkerRel(id)
	tests := []struct {
		name            string
		file            string
		absent          bool
		marked          bool
		runsWithoutFile bool
		// entryLines, when set, are what the change's judgement of the board's entries returns.
		entryLines []string
		// withEntryCarry sets the change's carry of the board entries' run_settings.
		withEntryCarry   bool
		wantEntryCarries int
		wantFile         string
		wantWritten      []string
		wantLines        []string
		wantErr          bool
	}{
		{name: "RewritesAValue", file: "remind_after_min: 10\n", wantFile: "remind_after_min: 600\n",
			wantWritten: []string{slackRel, markerRel}, wantLines: []string{"slack.yaml remind_after_min 10 rewritten to 600"}},
		{name: "FlagsAValueItLeaves", file: "remind_after_min: 0\n", wantFile: "remind_after_min: 0\n",
			wantWritten: []string{markerRel}, wantLines: []string{"slack.yaml remind_after_min 0 needs a decision"}},
		{name: "LeavesAnotherValueAlone", file: "remind_after_min: 5\n", wantFile: "remind_after_min: 5\n", wantWritten: []string{markerRel}},
		{name: "AlreadyMarked", file: "remind_after_min: 10\n", marked: true, entryLines: []string{"entry a flagged"}, wantFile: "remind_after_min: 10\n"},
		{name: "AnAppliedChangeReturnsItsEntryCarry", file: "remind_after_min: 5\n", withEntryCarry: true, wantEntryCarries: 1,
			wantFile: "remind_after_min: 5\n", wantWritten: []string{markerRel}},
		{name: "AMarkedChangeReturnsNoEntryCarry", file: "remind_after_min: 5\n", marked: true, withEntryCarry: true,
			wantFile: "remind_after_min: 5\n"},
		{name: "AnAbsentFileTakesOnlyTheMarker", absent: true, wantWritten: []string{markerRel}},
		{name: "TheBoardsEntriesAreFlaggedBesideAnAbsentFile", absent: true, entryLines: []string{"entry a flagged"},
			wantWritten: []string{markerRel}, wantLines: []string{"entry a flagged"}},
		{name: "AnAbsentFileRunsAChangeThatReadsBeyondIt", absent: true, runsWithoutFile: true, wantFile: "remind_after_min: 600\n",
			wantWritten: []string{slackRel, markerRel}, wantLines: []string{"slack.yaml remind_after_min set to 600"}},
		{name: "AFailedRewriteWritesNoMarker", file: "broken", wantFile: "broken", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			board := t.TempDir()
			path := configengine.ConfigFile(board, "slack")
			marker := configengine.ReinterpretedMarker(board, id)
			for _, dir := range []string{filepath.Dir(path), filepath.Dir(marker)} {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatalf("MkdirAll(%q) = %v; want nil", dir, err)
				}
			}
			if !tt.absent {
				writeConfigFile(t, path, tt.file)
			}
			if tt.marked {
				writeConfigFile(t, marker, "")
			}
			change := configreg.Reinterpretation{ID: id, Rewrite: reminderRewrite, RunsWithoutFile: tt.runsWithoutFile}
			if tt.entryLines != nil {
				change.FlagEntries = func(string) []string { return tt.entryLines }
			}
			if tt.withEntryCarry {
				change.CarryEntrySettings = func(settings map[string]any) (map[string]any, []string) { return settings, nil }
			}
			modules := []configreg.Module{{Name: "slack", Reinterpretations: []configreg.Reinterpretation{change}}}

			written, lines, entryCarries, err := applyReinterpretations(modules, board, nil)

			var fileErr *configsync.FileError
			if tt.wantErr != (err != nil) || tt.wantErr && (!errors.As(err, &fileErr) || fileErr.Module != "slack" || fileErr.Path != path) {
				t.Fatalf("applyReinterpretations() error = %v; want a *configsync.FileError naming slack and %s: %v", err, path, tt.wantErr)
			}
			if !slices.Equal(written, tt.wantWritten) || !slices.Equal(lines, tt.wantLines) {
				t.Errorf("applyReinterpretations() = (%q, %q); want (%q, %q)", written, lines, tt.wantWritten, tt.wantLines)
			}
			if len(entryCarries) != tt.wantEntryCarries {
				t.Errorf("applyReinterpretations() returned %d entry carries; want %d", len(entryCarries), tt.wantEntryCarries)
			}
			wantFile := []byte(tt.wantFile)
			if tt.absent && tt.wantFile == "" {
				wantFile = nil
			}
			assertConfigFile(t, path, wantFile, "after the reinterpretation,")
			wantMarker := []byte{}
			if tt.wantErr {
				wantMarker = nil
			}
			assertConfigFile(t, marker, wantMarker, "after the reinterpretation,")
		})
	}
}
