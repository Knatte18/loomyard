// findingtext_test.go tables the reason a finding's path cannot be checked.

package websterengine

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestUncheckableReason(t *testing.T) {
	tiergate.Require(t, 0)
	geom := evidenceGeom(t)
	outside := filepath.Join(t.TempDir(), "elsewhere", "f.txt")
	tests := []struct {
		name        string
		st          *State
		path        string
		wantReason  string
		wantUncheck bool
	}{
		{name: "no path", st: &State{}, path: "", wantReason: "the finding names no path", wantUncheck: true},
		{
			name:        "pathless entry longer than NAME_MAX",
			st:          &State{},
			path:        pathlessEntry(ClassFabricReference, "ran a fabric-referencing command ("+strings.Repeat("x", 300)+")"),
			wantReason:  "the finding names no path",
			wantUncheck: true,
		},
		{name: "plan file with no recorded plan", st: &State{}, path: filepath.Join(geom.PlanDir, "01-a.md"), wantReason: "no plan copy recorded", wantUncheck: true},
		{name: "plan file with a recorded plan", st: &State{State: runplan.State{PlanFileHashes: map[string]string{"01-a.md": "x"}}}, path: filepath.Join(geom.PlanDir, "01-a.md")},
		{name: "outside the worktree", st: &State{}, path: outside, wantReason: "outside the task worktree", wantUncheck: true},
		{
			name:        "under the lym directory",
			st:          &State{},
			path:        filepath.Join(geom.WorktreeRoot, lymdirs.LymDirName, "board", "x.json"),
			wantReason:  fmt.Sprintf("under `%s`, outside the task worktree's tracked tree", lymdirs.LymDirName),
			wantUncheck: true,
		},
		{name: "under webster's scratch directory", st: &State{}, path: filepath.Join(geom.ScratchDir, "pause"), wantReason: "under webster's scratch directory", wantUncheck: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reason, uncheckable, err := uncheckableReason(geom, tt.st, tt.path)
			if err != nil {
				t.Fatalf("uncheckableReason: %v", err)
			}
			if reason != tt.wantReason || uncheckable != tt.wantUncheck {
				t.Errorf("uncheckableReason = (%q, %v), want (%q, %v)", reason, uncheckable, tt.wantReason, tt.wantUncheck)
			}
		})
	}
}
