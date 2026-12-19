// spawn_clean_integration_test.go holds the .vscode/ config checks of Spawn for task pairs and the prime:
// a clean tree through info/exclude, the overwrite of an untracked tasks.json and the tracked-tasks.json skip.
// Each check is a step of a scenario in `spawn_scenario_integration_test.go`, which names why they run serially.

package ideengine

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/vscode"
)

// sharedExcludePath resolves the shared info/exclude of the task worktree's repo.
func sharedExcludePath(t *testing.T, worktreeDir string) string {
	t.Helper()
	p := gitkit.Git(t, worktreeDir, "rev-parse", "--git-path", "info/exclude")
	if !filepath.IsAbs(p) {
		p = filepath.Join(worktreeDir, p)
	}
	return p
}

// readTasks decodes the tasks.json under anchorDir.
func readTasks(t *testing.T, anchorDir string) []map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(anchorDir, ".vscode", "tasks.json"))
	if err != nil {
		t.Fatalf("read tasks.json: %v", err)
	}
	var tasks struct {
		Tasks []map[string]any `json:"tasks"`
	}
	if err := json.Unmarshal(data, &tasks); err != nil {
		t.Fatalf("tasks.json is not valid JSON: %v\n%s", err, data)
	}
	return tasks.Tasks
}

// commitFile writes content to rel under dir and commits it, force-adding because the path may be ignored.
func commitFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	full := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", rel, err)
	}
	gitkit.Git(t, dir, "add", "-f", "--", rel)
	gitkit.Git(t, dir, "commit", "-m", "add "+rel)
}

// assertWorktreeTasks fails the test unless anchorDir's tasks.json holds exactly two tasks.
// They are the on-demand reed attach and board open tasks.
// Each task must have an absolute command and no folder-open trigger.
// The board open task shows its terminal without taking focus.
func assertWorktreeTasks(t *testing.T, anchorDir string) {
	t.Helper()
	tasks := readTasks(t, anchorDir)
	if len(tasks) != 2 || tasks[0]["label"] != "reed attach" || tasks[1]["label"] != "board open" {
		t.Fatalf("tasks = %v; want the reed attach and board open tasks", tasks)
	}
	for _, task := range tasks {
		if command, _ := task["command"].(string); !filepath.IsAbs(command) {
			t.Errorf("%v command = %q; want an absolute path", task["label"], command)
		}
		if runOptions, ok := task["runOptions"]; ok {
			t.Errorf("%v carries runOptions %v; want none, so opening the folder runs nothing", task["label"], runOptions)
		}
	}
	presentation, _ := tasks[1]["presentation"].(map[string]any)
	if presentation["reveal"] != "always" || presentation["focus"] != false {
		t.Errorf("board open presentation = %v; want reveal always and focus false", presentation)
	}
}

// checkTaskPairStaysClean commits gitignore as the pair's .gitignore.
// It asserts the pair stays clean after Spawn.
// The .vscode/ directory is ignored through info/exclude or already ignored by the repo.
func checkTaskPairStaysClean(t *testing.T, h *hubforge.Hub, slug, gitignore string, wantExclude bool) {
	l := h.Location
	launched := recordLauncher(t)
	worktreeDir := fabricengine.WorktreePath(l, slug)
	commitFile(t, worktreeDir, ".gitignore", gitignore)
	excludePath := sharedExcludePath(t, worktreeDir)
	excludeBefore, _ := os.ReadFile(excludePath)

	if _, err := Spawn(l, slug); err != nil {
		t.Fatalf("Spawn: %v", err)
	}

	anchorDir := filepath.Join(worktreeDir, l.AnchorRel)
	if len(*launched) != 1 || (*launched)[0] != anchorDir {
		t.Fatalf("CodeLauncher calls = %v, want [%s]", *launched, anchorDir)
	}
	if status := gitkit.Git(t, worktreeDir, "status", "--porcelain"); status != "" {
		t.Errorf("git status --porcelain not empty:\n%s", status)
	}
	if out := gitkit.Git(t, worktreeDir, "check-ignore", ".vscode/"); out == "" {
		t.Errorf("check-ignore reported .vscode/ not ignored")
	}
	excludeAfter, _ := os.ReadFile(excludePath)
	if got := strings.Contains(string(excludeAfter), "/.vscode/"); got != wantExclude {
		t.Errorf("info/exclude carries the .vscode line = %v, want %v:\n%s", got, wantExclude, excludeAfter)
	}
	if !wantExclude && !bytes.Equal(excludeBefore, excludeAfter) {
		t.Errorf("info/exclude changed:\n%s", excludeAfter)
	}
	assertWorktreeTasks(t, anchorDir)
}

// checkOverwritesTasksKeepsSettings asserts an untracked tasks.json holding an old chain is replaced.
// An existing settings.json keeps its keys and gains the title and colours.
func checkOverwritesTasksKeepsSettings(t *testing.T, h *hubforge.Hub, slug string) {
	l := h.Location
	recordLauncher(t)
	vscodeDir := filepath.Join(fabricengine.WorktreePath(l, slug), l.AnchorRel, ".vscode")
	if err := os.MkdirAll(vscodeDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	oldChain := `{"version":"2.0.0","tasks":[{"label":"old chain"}]}`
	settings := "{\n  // keep me\n  \"editor.tabSize\": 2\n}"
	if err := os.WriteFile(filepath.Join(vscodeDir, "tasks.json"), []byte(oldChain), 0o644); err != nil {
		t.Fatalf("write tasks: %v", err)
	}
	if err := os.WriteFile(filepath.Join(vscodeDir, "settings.json"), []byte(settings), 0o644); err != nil {
		t.Fatalf("write settings: %v", err)
	}

	if _, err := Spawn(l, slug); err != nil {
		t.Fatalf("Spawn: %v", err)
	}

	assertWorktreeTasks(t, filepath.Dir(vscodeDir))
	got := readPrimeLook(t, filepath.Join(vscodeDir, "settings.json"))
	if got.TabSize != 2 || got.Title != "[tst] "+slug || got.Colors["titleBar.activeBackground"] != vscode.PrimeColor || got.Colors["activityBar.background"] == "" || got.Colors["activityBar.background"] == vscode.PrimeColor {
		t.Errorf("settings.json = %+v; want tabSize 2 kept, title %q, green title bar and a non-green activity bar", got, "[tst] "+slug)
	}
}

// checkSkipsTrackedVSCode asserts a committed tasks.json is left alone.
// No settings.json or exclude line is written, and the launch still happens, on a pair and on the prime.
// Off the prime the pair is a marked beam whose origin record an earlier step removed.
// Spawn therefore reads it as a task and launches its bare anchor folder.
// There the check first removes the pair's .vscode directory and commits a .gitignore that leaves .vscode/ unignored.
// The skip, and no ignore rule, then keeps the settings.json and the exclude line out.
// The check commits to the worktree it runs on, so no later step may rely on a clean one.
func checkSkipsTrackedVSCode(t *testing.T, h *hubforge.Hub, slug string, onPrime bool) {
	l := h.Location
	launched := recordLauncher(t)
	prime := primeOf(t, h)
	if onPrime {
		resetPrimeEditorState(t, h)
		slug = prime
	}
	installWorkspaceBuilder(t)
	worktreeDir := fabricengine.WorktreePath(l, slug)
	anchorDir := filepath.Join(worktreeDir, l.AnchorRel)
	if !onPrime {
		if err := os.RemoveAll(filepath.Join(anchorDir, ".vscode")); err != nil {
			t.Fatalf("remove the pair's .vscode: %v", err)
		}
		commitFile(t, worktreeDir, ".gitignore", "build/\n")
	}
	committed := `{"version":"2.0.0","tasks":[]}`
	commitFile(t, worktreeDir, filepath.ToSlash(filepath.Join(l.AnchorRel, ".vscode", "tasks.json")), committed)
	excludePath := sharedExcludePath(t, worktreeDir)
	excludeBefore, _ := os.ReadFile(excludePath)
	logBuf := logcapture.Capture(t)

	if _, err := Spawn(l, slug); err != nil {
		t.Fatalf("Spawn: %v", err)
	}

	got, _ := os.ReadFile(filepath.Join(anchorDir, ".vscode", "tasks.json"))
	if string(got) != committed {
		t.Errorf("tracked tasks.json changed:\n%s", got)
	}
	if _, err := os.Stat(filepath.Join(anchorDir, ".vscode", "settings.json")); !os.IsNotExist(err) {
		t.Errorf("settings.json written despite the tracked tasks.json (stat err = %v)", err)
	}
	excludeAfter, _ := os.ReadFile(excludePath)
	if !bytes.Equal(excludeBefore, excludeAfter) {
		t.Errorf("info/exclude changed:\n%s", excludeAfter)
	}
	if !strings.Contains(logBuf.String(), "tracked .vscode/tasks.json") {
		t.Errorf("no tracked-skip warning logged:\n%s", logBuf.String())
	}
	want := anchorDir
	if onPrime {
		want = fabricengine.HubWorkspacePath(l)
		if _, err := os.Stat(want); err != nil {
			t.Errorf("hub workspace file not written: %v", err)
		}
	}
	if len(*launched) != 1 || (*launched)[0] != want {
		t.Errorf("CodeLauncher calls = %v, want [%s]", *launched, want)
	}
}

// checkPrimeNameFailureOpensBareFolder covers a Location whose worktree is not a git checkout.
// It asserts that Spawn logs the resolve-prime-name warning and launches the pair's bare folder.
func checkPrimeNameFailureOpensBareFolder(t *testing.T, h *hubforge.Hub, slug string) {
	launched, opened := recordLaunches(t)
	setIDEConfig(t, h, "open_files:\n  task: [\"{beam}.md\"]\n")
	// The entry {beam}.md names ".md" when {beam} resolves to nothing.
	// Writing that file makes a launch which opens it fail the check.
	writeFileUnder(t, filepath.Join(fabricengine.WorktreePath(h.Location, slug), h.Location.AnchorRel), ".md")
	notGit := "not-a-checkout"
	notGitDir := filepath.Join(h.Path, notGit)
	if err := os.MkdirAll(notGitDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(notGitDir) })
	l := &lymcwd.Location{RepoName: h.Location.RepoName, HubPath: h.Path, WorktreeName: notGit, AnchorRel: h.Location.AnchorRel}
	logBuf := logcapture.Capture(t)

	if _, err := Spawn(l, slug); err != nil {
		t.Fatalf("Spawn: %v", err)
	}

	if !strings.Contains(logBuf.String(), "resolve prime name") {
		t.Errorf("no resolve prime name warning logged:\n%s", logBuf.String())
	}
	if !strings.Contains(logBuf.String(), "resolve the prime for a task's beam") {
		t.Errorf("no warning logged for the prime a task's beam could not resolve:\n%s", logBuf.String())
	}
	want := filepath.Join(fabricengine.WorktreePath(h.Location, slug), h.Location.AnchorRel)
	if len(*launched) != 1 || (*launched)[0] != want {
		t.Errorf("CodeLauncher calls = %v, want [%s]", *launched, want)
	}
	if len(*opened) != 1 || len((*opened)[0]) != 0 {
		t.Errorf("CodeLauncher files = %v; want none, since no beam resolves the {beam} entry", *opened)
	}
}
