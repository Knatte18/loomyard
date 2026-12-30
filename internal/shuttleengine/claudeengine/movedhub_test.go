// movedhub_test.go tests which session folders follow a moved hub, which settings files are named,
// and that the settings a launch wrote name the hub's present place.

package claudeengine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/movedpath"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestHubMover_TakesOnlyTheHubsOwnSessionsAlong(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	home := t.TempDir()
	engine := New()
	// A told board directory keeps the process's own config directory out of the search.
	engine.home, engine.stateDir, engine.dirs = home, t.TempDir(), configengine.Dirs{Anchor: t.TempDir(), Board: t.TempDir()}
	move := movedpath.New([]string{"/old/shop"}, "/new/place/shop")
	projects := filepath.Join(home, ".claude", "projects")
	atLimit := strings.Repeat("a", 190)
	sessions := []struct {
		folder   string
		workdirs []string
	}{
		{"-old-shop-task", []string{"/old/shop/task"}},
		{"-old-shop-task--claude-worktrees-agent", []string{"/old/shop/task/.claude/worktrees/agent"}},
		{"-old-shop-2-task", []string{"/old/shop-2/task"}},
		{"-old-shop-both", []string{"/old/shop/both", "/old/shop-both"}},
		{"-old-shop-untold", nil},
		{"-old-shop-task--claude-worktrees-other", nil},
		{"-old-shop-taken", []string{"/old/shop/taken"}},
		{"-new-place-shop-taken", []string{"/new/place/shop/taken"}},
		{"-old-shop-" + atLimit, []string{"/old/shop/" + atLimit}},
	}
	for _, session := range sessions {
		filekit.Write(t, filepath.Join(projects, session.folder, "memory", "note.md"), "kept\n")
		for i, workdir := range session.workdirs {
			writeParentTranscript(t, filepath.Join(projects, session.folder), string(rune('a'+i)), []string{
				`{"type":"agent-color","sessionId":"s"}`,
				`{"type":"user","cwd":"` + workdir + `","sessionId":"s"}`,
			})
		}
	}
	account := numberedConfigDir(home, 1)
	writeParentTranscript(t, filepath.Join(account, "projects", "-old-shop-task"), "a", []string{`{"type":"user","cwd":"/old/shop/task"}`})
	shared := filepath.Join(home, ".claude", "settings.json")
	filekit.Write(t, shared, `{"permissions":{"allow":["Read(/old/shop/**)"]}}`)
	if err := os.Symlink(shared, filepath.Join(account, "settings.json")); err != nil {
		t.Fatalf("link the shared settings: %v", err)
	}
	filekit.Write(t, filepath.Join(account, ".claude.json"), `{"projects":{"/old/shop-2/task":{}}}`)

	moved, err := engine.MoveSessions(move, []string{"/new/place/shop/task", "/new/place/shop/untold"})

	if err != nil || moved.Folders != 3 {
		t.Errorf("MoveSessions() renamed %d folders, %v; want 3", moved.Folders, err)
	}
	if !slices.Equal(moved.Settings, []string{canonicalConfigDir(shared)}) {
		t.Errorf("settings = %v; want the shared file once", moved.Settings)
	}
	var left []string
	for _, folder := range moved.Left {
		left = append(left, filepath.Base(folder.Folder))
	}
	slices.Sort(left)
	kept := []string{"-old-shop-" + atLimit, "-old-shop-both", "-old-shop-taken", "-old-shop-task--claude-worktrees-other", "-old-shop-untold"}
	if !slices.Equal(left, kept) {
		t.Errorf("left = %v; want %v", left, kept)
	}
	want := append([]string{"-new-place-shop-taken", "-new-place-shop-task", "-new-place-shop-task--claude-worktrees-agent", "-old-shop-2-task"}, kept...)
	if got := folderNames(t, projects); !slices.Equal(got, slices.Sorted(slices.Values(want))) {
		t.Errorf("session folders = %v; want %v", got, want)
	}
	if got := folderNames(t, filepath.Join(account, "projects")); !slices.Equal(got, []string{"-new-place-shop-task"}) {
		t.Errorf("session folders of the account = %v; want the renamed one", got)
	}
	requireLaunchFilesMended(t, engine)
}

// folderNames returns the names of the entries in dir, sorted.
func folderNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

// requireLaunchFilesMended fails the test unless engine rewrites the settings of a launch in a moved hub, once.
func requireLaunchFilesMended(t *testing.T, engine *Claude) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "session")
	settings, _, err := writeOpenFiles(dir, "/old/shop/creel/flags", openGuards{}, sessionScope{}, "'/old/shop/bin/lym' status", oneHourPromptCacheTTL)
	if err != nil {
		t.Fatalf("writeOpenFiles: %v", err)
	}
	move := movedpath.New([]string{"/old/shop"}, "/new/shop")

	changed, err := engine.MendLaunchFiles(dir, move)

	if err != nil || !changed {
		t.Fatalf("MendLaunchFiles() = %v, %v; want the settings changed", changed, err)
	}
	mended, err := os.ReadFile(settings)
	if err != nil {
		t.Fatalf("read the settings: %v", err)
	}
	if text := string(mended); strings.Contains(text, "/old/shop") || !strings.Contains(text, "/new/shop/creel/flags") || !strings.Contains(text, "'/new/shop/bin/lym' status") {
		t.Errorf("settings = %s; want every path under /new/shop", text)
	}
	if again, err := engine.MendLaunchFiles(dir, move); err != nil || again {
		t.Errorf("MendLaunchFiles() again = %v, %v; want no change", again, err)
	}
}
