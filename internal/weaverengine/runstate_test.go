// runstate_test.go covers the run state seam over temp anchors with planted state files.

package weaverengine_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/gatefixer"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/weaverengine"
)

func TestRunState(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	versionAt := func(commit, lastEnd string) weaverengine.StateVersion {
		data, err := json.Marshal(weaverengine.State{LastEnd: lastEnd})
		if err != nil {
			t.Fatal(err)
		}
		return weaverengine.StateVersion{Commit: commit, Data: data}
	}
	strand := func(role string) string {
		name, err := agentname.Format("sn", "slug", role)
		if err != nil {
			t.Fatal(err)
		}
		return name
	}
	history := func(versions ...weaverengine.StateVersion) func() ([]weaverengine.StateVersion, error) {
		return func() ([]weaverengine.StateVersion, error) { return versions, nil }
	}
	head := func(sha string) func() (string, error) { return func() (string, error) { return sha, nil } }
	live := func(names ...string) func() ([]string, error) { return func() ([]string, error) { return names, nil } }

	t.Run("a missing file reads as no state and a begun run's batches are read", func(t *testing.T) {
		t.Parallel()
		anchor := t.TempDir()
		if st, err := weaverengine.RunState(weaverengine.StateDeps{AnchorRoot: anchor}); st != nil || err != nil {
			t.Fatalf("RunState() with no state file = %+v, %v; want neither state nor error", st, err)
		}
		begun := &weaverengine.State{State: runplan.State{Batches: map[int]*runplan.BatchState{1: {Slug: "one"}}}}
		if err := weaverengine.SaveState(weaverengine.Dir(anchor), weaverengine.ScratchDir(anchor), begun); err != nil {
			t.Fatal(err)
		}
		st, err := weaverengine.RunState(weaverengine.StateDeps{AnchorRoot: anchor})
		if err != nil || st == nil || st.Batches[1] == nil || st.Batches[1].Slug != "one" {
			t.Errorf("RunState() = %+v, %v; want the begun batch", st, err)
		}
	})

	corrupt := []struct {
		name        string
		deps        weaverengine.StateDeps
		wantInText  []string
		wantNotText []string
	}{
		{
			name: "restores the newest parsing version",
			deps: weaverengine.StateDeps{
				StateHistory: history(versionAt("c-new", "h1"), versionAt("c-old", "h0")), TaskHead: head("h1"), LiveStrands: live(strand("reviewer")),
			},
			wantInText: []string{"_lym/weaver/state.json", "c-new", "restore"}, wantNotText: []string{"c-old"},
		},
		{
			name:       "HEAD moved",
			deps:       weaverengine.StateDeps{StateHistory: history(versionAt("c-new", "h1")), TaskHead: head("h2"), LiveStrands: live()},
			wantInText: []string{"lym weaver reset"}, wantNotText: []string{"c-new"},
		},
		{
			name:       "a live batch strand",
			deps:       weaverengine.StateDeps{StateHistory: history(versionAt("c-new", "h1")), TaskHead: head("h1"), LiveStrands: live(strand("weaver-2"))},
			wantInText: []string{"lym weaver reset"}, wantNotText: []string{"c-new"},
		},
		{
			name:       "a live verify fixer",
			deps:       weaverengine.StateDeps{StateHistory: history(versionAt("c-new", "h1")), TaskHead: head("h1"), LiveStrands: live(strand(gatefixer.RoleVerifyFixer))},
			wantInText: []string{"lym weaver reset"}, wantNotText: []string{"c-new"},
		},
		{
			name: "no parsing version",
			deps: weaverengine.StateDeps{
				StateHistory: history(weaverengine.StateVersion{Commit: "c-bad", Data: []byte("{")}), TaskHead: head("h1"), LiveStrands: live(),
			},
			wantInText: []string{"lym weaver reset"}, wantNotText: []string{"c-bad"},
		},
		{
			name: "a failing history read",
			deps: weaverengine.StateDeps{
				StateHistory: func() ([]weaverengine.StateVersion, error) { return nil, errors.New("no history") }, TaskHead: head("h1"), LiveStrands: live(),
			},
			wantInText: []string{"lym weaver reset"},
		},
	}
	for _, tt := range corrupt {
		t.Run("a corrupt file is refused with its repair: "+tt.name, func(t *testing.T) {
			t.Parallel()

			anchor := t.TempDir()
			runDir := weaverengine.Dir(anchor)
			if err := os.MkdirAll(runDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(runDir, "state.json"), []byte("{not json"), 0o644); err != nil {
				t.Fatal(err)
			}
			deps := tt.deps
			deps.AnchorRoot = anchor

			_, err := weaverengine.RunState(deps)
			if !errors.Is(err, weaverengine.ErrStateRefused) {
				t.Fatalf("RunState() error = %v; want one wrapping ErrStateRefused", err)
			}
			for _, text := range tt.wantInText {
				if !strings.Contains(err.Error(), text) {
					t.Errorf("RunState() error = %q; want it to contain %q", err, text)
				}
			}
			for _, text := range tt.wantNotText {
				if strings.Contains(err.Error(), text) {
					t.Errorf("RunState() error = %q; want it free of %q", err, text)
				}
			}
		})
	}
}
