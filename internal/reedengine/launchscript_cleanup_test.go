// launchscript_cleanup_test.go tests that every path that forgets a strand deletes its launch script.
// It also tests that no path deletes the script of a strand that survives.
// The unexported test functions run as subtests.

package reedengine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
)

// seedLaunchScripts writes a placeholder launch script for each guid and returns the paths in order.
func seedLaunchScripts(t *testing.T, e *Engine, guids ...string) []string {
	t.Helper()
	paths := make([]string, 0, len(guids))
	for _, guid := range guids {
		path := launchScriptPath(shell.ForGOOS(), launchScriptDirOf(t, e), guid)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		if err := os.WriteFile(path, []byte("true\n"), 0o644); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		paths = append(paths, path)
	}
	return paths
}

// assertScriptPresence fails unless the file at path exists iff want.
func assertScriptPresence(t *testing.T, path string, want bool) {
	t.Helper()
	_, err := os.Stat(path)
	if want && err != nil {
		t.Fatalf("launch script %s should exist: %v", path, err)
	}
	if !want && err == nil {
		t.Fatalf("launch script %s should be deleted", path)
	}
}

// newCleanupEngine returns a test engine whose tmux fake reports a live session and no pane output.
// It saves st as the engine's state.
func newCleanupEngine(t *testing.T, st *ReedState) *Engine {
	t.Helper()
	e := newTestEngine(t)
	installFakeTmux(t, e).answer("display-message", "$0|4321|1787000000", nil)
	if err := SaveState(e.stateDir(), st); err != nil {
		t.Fatalf("SaveState: %v", err)
	}
	return e
}

// hiddenStrand returns a hidden strand with guid as its GUID and name, and parent as its parent.
func hiddenStrand(guid, parent string) Strand {
	return Strand{GUID: guid, Name: guid, Parent: parent, Display: render.Display{Anchor: render.AnchorHidden}}
}

func testLaunchScriptCleanup(t *testing.T) {
	tests := []struct {
		name        string
		strands     []Strand
		seeded      []string
		forget      func(e *Engine) error
		wantDeleted []string
		wantKept    []string
	}{
		{
			name:    "RemoveDeletesLeafScriptKeepsSibling",
			strands: []Strand{hiddenStrand("a", ""), hiddenStrand("b", "")},
			seeded:  []string{"a", "b"},
			forget: func(e *Engine) error {
				_, err := e.RemoveStrand("a", false, "")
				return err
			},
			wantDeleted: []string{"a"},
			wantKept:    []string{"b"},
		},
		{
			name: "RecursiveRemoveDeletesSubtreeScripts",
			strands: []Strand{
				hiddenStrand("parent", ""), hiddenStrand("child", "parent"), hiddenStrand("grandchild", "child"), hiddenStrand("other", ""),
			},
			seeded: []string{"parent", "child", "grandchild", "other"},
			forget: func(e *Engine) error {
				_, err := e.RemoveStrand("parent", true, "")
				return err
			},
			wantDeleted: []string{"parent", "child", "grandchild"},
			wantKept:    []string{"other"},
		},
		{
			name:    "ReplaceDeletesReplacedScriptKeepsSurvivor",
			strands: []Strand{hiddenStrand("old", ""), hiddenStrand("keep", "")},
			seeded:  []string{"old", "keep"},
			forget: func(e *Engine) error {
				_, err := e.ReplaceStrand("old", AddSpec{Role: "worker", NameOverride: "new", Display: render.Display{Anchor: render.AnchorHidden}})
				return err
			},
			wantDeleted: []string{"old"},
			wantKept:    []string{"keep"},
		},
		{
			name:    "RemoveWithoutAScriptSucceedsSilently",
			strands: []Strand{hiddenStrand("a", "")},
			forget: func(e *Engine) error {
				_, err := e.RemoveStrand("a", false, "")
				return err
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newCleanupEngine(t, &ReedState{Strands: tt.strands})
			paths := map[string]string{}
			for i, path := range seedLaunchScripts(t, e, tt.seeded...) {
				paths[tt.seeded[i]] = path
			}
			buf := logcapture.CaptureVerbose(t)

			if err := tt.forget(e); err != nil {
				t.Fatalf("forgetting the strand: %v", err)
			}
			for _, guid := range tt.wantDeleted {
				assertScriptPresence(t, paths[guid], false)
			}
			for _, guid := range tt.wantKept {
				assertScriptPresence(t, paths[guid], true)
			}
			if strings.Contains(buf.String(), "launch script") {
				t.Fatalf("expected no launch-script warning, got %q", buf.String())
			}
		})
	}

	t.Run("TraversingGUIDDeletesNothingOutsideTheLaunchDirectory", func(t *testing.T) {
		e := newTestEngine(t)
		outside := seedLaunchScripts(t, e, "../escape")[0]

		e.removeLaunchScripts([]string{"../escape"})

		assertScriptPresence(t, outside, true)
	})
}

func testDownRemovesStateAndLaunchDir(t *testing.T) {
	// Strand "b" has no identity record, as when the record's write failed.
	e := newCleanupEngine(t, &ReedState{Strands: []Strand{hiddenStrand("a", ""), hiddenStrand("b", "")}})
	// A sibling session keeps Down off the server teardown path.
	installFakeTmux(t, e).answer("list-sessions", "sibling-session\n", nil)
	seedLaunchScripts(t, e, "a")
	writeIdentity(t, e, StrandIdentity{GUID: "a", Name: "a", Worktree: e.geom.AnchorPath, Socket: ServerSocketPath(e.Socket())})

	if _, err := e.Down(); err != nil {
		t.Fatalf("Down: %v", err)
	}
	if _, err := os.Stat(filepath.Join(e.stateDir(), reedStateFileName)); err == nil {
		t.Fatalf("reed.json should be deleted")
	}
	if _, err := os.Stat(launchScriptDirOf(t, e)); err == nil {
		t.Fatalf("launch directory should be deleted")
	}
	if _, err := e.Down(); err != nil {
		t.Fatalf("second Down: %v", err)
	}
	if _, found := readIdentity(t, e, "a"); found {
		t.Error("identity record after Down is still there; want none")
	}
	for _, guid := range []string{"a", "b"} {
		if cause := e.StrandLossCause(guid); !strings.Contains(cause, "session was brought down") {
			t.Errorf("StrandLossCause(%q) after two Downs = %q; want the first Down named", guid, cause)
		}
	}
}
