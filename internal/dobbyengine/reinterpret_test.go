// reinterpret_test.go pins the rewrite of renamed beam values in run profiles, run settings and worktrees' files.
// It also pins the flags for the values left in those files.

package dobbyengine

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestReinterpretProfileRenamedValues(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name     string
		existing string
		want     string
		// wantRewrote holds the opening of each rewrote line, in order.
		wantRewrote []string
	}{
		{
			name:        "a halts and a full of two blocks become off and on, and comments and other keys stay",
			existing:    "# profiles\nfast:\n  darn:\n    beam:\n      autonomy: halts  # the operator decides\n      land_notice: \"on\"\n  tapestry:\n    beam:\n      autonomy: full\n",
			want:        "# profiles\nfast:\n  darn:\n    beam:\n      autonomy: \"off\" # the operator decides\n      land_notice: \"on\"\n  tapestry:\n    beam:\n      autonomy: \"on\"\n",
			wantRewrote: []string{"fast.darn beam.autonomy: halts is retired; it now reads off", "fast.tapestry beam.autonomy: full is retired; it now reads on"},
		},
		{
			name:     "a file with only current levels comes back unchanged",
			existing: "fast:\n  darn:\n    beam: {autonomy: on, pull_request: review}\ndefaults:\n  darn: fast\n",
			want:     "fast:\n  darn:\n    beam: {autonomy: on, pull_request: review}\ndefaults:\n  darn: fast\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, rewrote, flagged, err := ReinterpretProfileAutonomyOffOn([]byte(tt.existing), nil)
			if err != nil || len(flagged) != 0 {
				t.Fatalf("ReinterpretProfileAutonomyOffOn() flagged = %q, %v; want neither", flagged, err)
			}
			if string(got) != tt.want {
				t.Errorf("ReinterpretProfileAutonomyOffOn() = %q; want %q", got, tt.want)
			}
			if !slices.EqualFunc(rewrote, tt.wantRewrote, strings.HasPrefix) {
				t.Errorf("rewrote = %q; want lines opening %q", rewrote, tt.wantRewrote)
			}
		})
	}
}

// carryHub lays out a hub under a temp dir: a prime and one worktree for each name, each anchored one level down.
// It returns the hub's worktrees, the prime first.
func carryHub(t *testing.T, names ...string) (worktrees []configengine.HubWorktree) {
	t.Helper()
	hub := t.TempDir()
	for _, name := range append([]string{"prime"}, names...) {
		anchor := filepath.Join(hub, name, "code")
		if err := os.MkdirAll(filepath.Join(anchor, "_lym"), 0o755); err != nil {
			t.Fatalf("MkdirAll(%q) = %v; want nil", anchor, err)
		}
		worktrees = append(worktrees, configengine.HubWorktree{Name: name, Anchor: anchor, Main: name == "prime"})
	}
	return worktrees
}

// anchorOf returns the anchor of the worktree called name among worktrees.
func anchorOf(t *testing.T, worktrees []configengine.HubWorktree, name string) string {
	t.Helper()
	for _, worktree := range worktrees {
		if worktree.Name == name {
			return worktree.Anchor
		}
	}
	t.Fatalf("no worktree called %q among %v", name, worktrees)
	return ""
}

func TestCarryAutonomyLevels(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	worktrees := carryHub(t, "file-holder", "boolean-holder", "halts-holder", "broken-holder")
	prime := anchorOf(t, worktrees, "prime")
	fileHolder := anchorOf(t, worktrees, "file-holder")
	booleanHolder := anchorOf(t, worktrees, "boolean-holder")
	haltsHolder := anchorOf(t, worktrees, "halts-holder")
	writeBeamLocalLayer(t, prime, "autonomy: true\n")
	writeBeamLayer(t, fileHolder, "autonomy: false\n")
	writeBeamLocalLayer(t, booleanHolder, "autonomy: true\n")
	writeBeamLocalLayer(t, haltsHolder, "autonomy: halts\n")
	writeBeamLocalLayer(t, anchorOf(t, worktrees, "broken-holder"), "no_such_key: 1\n")

	carried, flagged := CarryAutonomyLevels(worktrees)

	wantCarried := []string{
		configengine.LocalFile(haltsHolder, "beam") + " beam.autonomy: halts is retired; it now reads off, which keeps what it meant",
		configengine.LocalFile(booleanHolder, "beam") + " beam.autonomy: true is retired; it now reads off, which keeps what it meant",
	}
	if !slices.Equal(carried, wantCarried) {
		t.Errorf("CarryAutonomyLevels() carried = %q; want %q", carried, wantCarried)
	}
	wantFlagged := []string{
		configengine.LocalFile(prime, "beam") + " sets beam.autonomy: true, which is retired, so beam.yaml stops loading there; " +
			"way forward: run `lym config beam --layer local --set autonomy=off` in the prime, which keeps what it meant",
		configengine.ConfigFile(fileHolder, "beam") + " sets beam.autonomy: false, which is retired; " +
			"the reconcile walk of the worktree file-holder rewrites it to off and commits the file",
		"the beam.yaml files of the worktree broken-holder could not be read: ",
	}
	if !slices.EqualFunc(flagged, wantFlagged, strings.HasPrefix) {
		t.Errorf("CarryAutonomyLevels() flagged = %q; want lines opening %q", flagged, wantFlagged)
	}

	// The prime's local file is rewritten for a level name, where its boolean above is left to the operator.
	writeBeamLocalLayer(t, prime, "autonomy: full\n")

	carried, _ = CarryAutonomyLevels(worktrees)

	wantCarried = []string{configengine.LocalFile(prime, "beam") + " beam.autonomy: full is retired; it now reads on, which keeps what it meant"}
	if !slices.Equal(carried, wantCarried) {
		t.Errorf("second CarryAutonomyLevels() carried = %q; want %q", carried, wantCarried)
	}
	for _, want := range []struct {
		anchor string
		value  any
	}{{prime, "on"}, {fileHolder, false}, {booleanHolder, "off"}, {haltsHolder, "off"}} {
		value, _, _, err := ownTaskSetting(configengine.Dirs{Anchor: want.anchor}, AutonomyKey)
		if err != nil || value != want.value {
			t.Errorf("own autonomy of %s = %v, %v; want %v", want.anchor, value, err, want.value)
		}
	}
}

func TestRenameWorktreeValues(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// worktree is the worktree file's document; empty writes no file.
		worktree string
		// currentCells marks the worktree file as naming its autonomy cells by the current level names.
		currentCells bool
		// boardNotCarried leaves the hub's beam.yaml without the marker of the current level names.
		boardNotCarried bool
		// want is the worktree file's values after the rename.
		want map[string]any
		// wantRenamed are the key, old value, new value and opening of the meaning clause of each line, in order.
		wantRenamed [][4]string
		// wantFolded are the lines of the autonomy_cells entries the fold moves or drops, after the renamed lines.
		// Each is what follows beam.autonomy_cells. in its line.
		wantFolded []string
	}{
		{
			name:     "each renamed value is rewritten and every other key kept",
			worktree: "autonomy: unattended\npull_request: \"on\"\nmax_runs: 3\n",
			want:     map[string]any{AutonomyKey: "on", PullRequestKey: PullRequestReview, MaxRunsKey: 3},
			wantRenamed: [][4]string{
				{PullRequestKey, "on", PullRequestReview, "which keeps what on meant"},
				{AutonomyKey, "unattended", "on", "which keeps what it meant"},
			},
		},
		{
			name:        "a renamed merge becomes trail",
			worktree:    "pull_request: merge\n",
			want:        map[string]any{PullRequestKey: PullRequestTrail},
			wantRenamed: [][4]string{{PullRequestKey, "merge", PullRequestTrail, "which keeps what it meant"}},
		},
		{
			name:        "a boolean true becomes off",
			worktree:    "autonomy: true\n",
			want:        map[string]any{AutonomyKey: "off"},
			wantRenamed: [][4]string{{AutonomyKey, "true", "off", "which keeps what it meant"}},
		},
		{
			name:        "a boolean false becomes off with the widening meaning",
			worktree:    "autonomy: false\nmax_runs: 3\nautonomy_cells:\n  queue-move@off: orch\n",
			want:        map[string]any{AutonomyKey: "off", MaxRunsKey: 3},
			wantRenamed: [][4]string{{AutonomyKey, "false", "off", "which hands the orch the start queue's moves"}},
			wantFolded:  []string{"queue-move@off: orch goes"},
		},
		{
			name:            "an earlier level off cell goes with the level's rename before the hub file is carried",
			worktree:        "autonomy: halts\nautonomy_cells:\n  queue-move@off: orch\n",
			boardNotCarried: true,
			want:            map[string]any{AutonomyKey: "off"},
			wantRenamed:     [][4]string{{AutonomyKey, "halts", "off", "which keeps what it meant"}},
			wantFolded:      []string{"queue-move@off: orch goes"},
		},
		{
			name:        "a halts becomes off",
			worktree:    "autonomy: halts\n",
			want:        map[string]any{AutonomyKey: "off"},
			wantRenamed: [][4]string{{AutonomyKey, "halts", "off", "which keeps what it meant"}},
		},
		{
			name:     "cells not carried yet move to the current names, and one of the earlier level off goes",
			worktree: "autonomy_cells:\n  cancel@halts: operator\n  cancel@off: orch\n  task-from-note@full: operator\n",
			want:     map[string]any{"autonomy_cells": map[string]any{"cancel@off": "operator", "note-to-task@on": "operator"}},
			wantFolded: []string{
				"cancel@halts: operator moves to cancel@off",
				"cancel@off: orch goes",
				"task-from-note@full: operator moves to note-to-task@on",
			},
		},
		{
			name:         "a carried file keeps its off cell and drops an entry whose current name is set",
			worktree:     "autonomy_cells:\n  cancel@full: operator\n  cancel@on: orch\n  queue-move@off: operator\n",
			currentCells: true,
			want:         map[string]any{"autonomy_cells": map[string]any{"cancel@on": "orch", "queue-move@off": "operator"}},
			wantFolded:   []string{"cancel@full: operator goes, since cancel@on is set"},
		},
		{
			name:     "a file with no renamed value is left as it is",
			worktree: "autonomy: on\npull_request: maybe\n",
			want:     map[string]any{AutonomyKey: "on", PullRequestKey: "maybe"},
		},
		{
			name: "an absent file stays absent",
			want: map[string]any{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			board, anchor := t.TempDir(), t.TempDir()
			writeBeamLayer(t, board, "max_runs: 5\n")
			if !tt.boardNotCarried {
				markCellsCurrent(t, board)
			}
			if tt.worktree != "" {
				writeBeamLayer(t, anchor, tt.worktree)
			}
			if tt.currentCells {
				markCellsCurrent(t, anchor)
			}

			lines, err := RenameWorktreeValues(board, anchor)
			if err != nil {
				t.Fatalf("RenameWorktreeValues() error = %v; want nil", err)
			}

			path := configengine.ConfigFile(anchor, "beam")
			var want []string
			for _, renamed := range tt.wantRenamed {
				want = append(want, path+" beam."+renamed[0]+": "+renamed[1]+" is retired; it now reads "+renamed[2]+", "+renamed[3])
			}
			for _, folded := range tt.wantFolded {
				want = append(want, path+" beam.autonomy_cells."+folded)
			}
			if len(lines) != len(want) {
				t.Fatalf("RenameWorktreeValues() = %q; want %d lines opening %q", lines, len(want), want)
			}
			for i := range want {
				if !strings.HasPrefix(lines[i], want[i]) {
					t.Errorf("RenameWorktreeValues() line %d = %q; want it to open %q", i, lines[i], want[i])
				}
			}
			if got := readBeamValues(t, anchor); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("worktree beam.yaml = %v; want %v", got, tt.want)
			}
			if got := readBeamValues(t, board); !reflect.DeepEqual(got, map[string]any{MaxRunsKey: 5}) {
				t.Errorf("hub default beam.yaml = %v; want it unchanged", got)
			}

			// A process that ends before it marks the rewritten file leaves it to be rewritten again.
			again, err := RenameWorktreeValues(board, anchor)
			if err != nil || len(again) != 0 {
				t.Errorf("second RenameWorktreeValues() = %q, %v; want no line and no error", again, err)
			}
			if got := readBeamValues(t, anchor); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("worktree beam.yaml after the second rename = %v; want %v", got, tt.want)
			}
		})
	}
}

func TestRenameRunSettingsValues(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// autonomy is the beam.autonomy value the run settings hold, and want the value they hold after the rename.
		autonomy, want any
		// wantLine opens the one line the rename reports, empty for none.
		wantLine string
	}{
		{
			name: "a full becomes on", autonomy: "full", want: "on",
			wantLine: "beam.autonomy: full is retired; it now reads on, which keeps what it meant",
		},
		{
			name: "a boolean true becomes off", autonomy: true, want: "off",
			wantLine: "beam.autonomy: true is retired; it now reads off, which keeps what it meant",
		},
		{name: "a current level comes back as it was with no line", autonomy: "off", want: "off"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			settings := map[string]any{"beam": map[string]any{AutonomyKey: tt.autonomy, PullRequestKey: PullRequestReview}}

			got, lines := RenameRunSettingsValues(settings)

			beam, _ := got["beam"].(map[string]any)
			if beam[AutonomyKey] != tt.want || beam[PullRequestKey] != PullRequestReview {
				t.Errorf("RenameRunSettingsValues() beam settings = %v; want autonomy %v and pull_request review kept", beam, tt.want)
			}
			wantLines := []string{}
			if tt.wantLine != "" {
				wantLines = []string{tt.wantLine}
			}
			if len(lines) != len(wantLines) || (len(lines) == 1 && !strings.HasPrefix(lines[0], wantLines[0])) {
				t.Errorf("RenameRunSettingsValues() lines = %q; want %d opening %q", lines, len(wantLines), wantLines)
			}
		})
	}
}
