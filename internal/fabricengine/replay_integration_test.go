// replay_integration_test.go proves the records replay on hubforge hubs.
// The other machine is a second clone of the hub's records bare repository.
//
// Package fabricengine_test; shares the single TestMain in testmain_test.go.

package fabricengine_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// recordsFixture is a hub whose records bare repository a second clone moves.
type recordsFixture struct {
	t   *testing.T
	hub *hubforge.Hub
}

func newRecordsFixture(t *testing.T) *recordsFixture {
	t.Helper()
	return &recordsFixture{t: t, hub: hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})}
}

// primeWeft publishes the prime weft branch with an upstream, as a machine that pushed it earlier holds it.
// It returns the worktree and its branch.
func (f *recordsFixture) primeWeft() (worktree, branch string) {
	f.t.Helper()

	worktree = f.hub.PrimeRecords()
	branch = gitkit.CurrentBranch(f.t, worktree)
	gitkit.Git(f.t, worktree, "push", "--set-upstream", "origin", branch)
	return worktree, branch
}

// originCommit commits rel on branch from a second clone of the records bare repository and pushes it.
// It returns the new origin tip.
func (f *recordsFixture) originCommit(branch, rel, content, message string) string {
	f.t.Helper()

	return gitkit.CommitOnBare(f.t, f.hub.RecordsBare, branch, rel, content, message)
}

// requireClean fails the test when dir has an uncommitted change.
func requireClean(t *testing.T, dir string) {
	t.Helper()
	if status := gitkit.GitStatusPorcelain(t, dir); strings.TrimSpace(status) != "" {
		t.Errorf("%s status = %q, want a clean tree", dir, status)
	}
}

// tagsOf lists the local tags of dir matching pattern.
func tagsOf(t *testing.T, dir, pattern string) []string {
	t.Helper()
	return strings.Fields(gitkit.Git(t, dir, "tag", "--list", pattern))
}

// boardEntry builds a board entry with the type label bug, the options applied after the defaults.
func boardEntry(slug string, options ...func(*boardengine.Task)) boardengine.Task {
	task := boardengine.Task{Slug: slug, Title: slug, Kind: boardengine.KindTask, Labels: []string{"bug"}, Issues: []int{}, DependsOn: []string{}}
	for _, option := range options {
		option(&task)
	}
	return task
}

func withBoardTitle(title string) func(*boardengine.Task) {
	return func(task *boardengine.Task) { task.Title = title }
}

func withBoardStatus(status string) func(*boardengine.Task) {
	return func(task *boardengine.Task) { task.Status = &status }
}

// boardFileOf encodes entries as a board.json, numbering them by position.
func boardFileOf(tb testing.TB, entries ...boardengine.Task) string {
	tb.Helper()
	for i := range entries {
		entries[i].ID = i
	}
	data, err := json.Marshal(struct {
		Version int                `json:"version"`
		Entries []boardengine.Task `json:"entries"`
	}{1, entries})
	if err != nil {
		tb.Fatalf("marshal board.json: %v", err)
	}
	return string(data)
}

// boardTitles reads the board.json in dir as a slug to title map.
func boardTitles(t *testing.T, dir string) map[string]string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "board.json"))
	if err != nil {
		t.Fatalf("read board.json: %v", err)
	}
	var file struct {
		Entries []boardengine.Task `json:"entries"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatalf("decode board.json: %v", err)
	}
	titles := map[string]string{}
	for _, entry := range file.Entries {
		titles[entry.Slug] = entry.Title
	}
	return titles
}

func TestRecordsReplay(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	t.Run("Weft", func(t *testing.T) {
		t.Parallel()

		t.Run("A local commit under newer unrelated origin commits replays and an empty commit is dropped", func(t *testing.T) {
			t.Parallel()
			f := newRecordsFixture(t)
			weft, branch := f.primeWeft()
			local := gitkit.CommitFile(t, weft, "notes/local.md", "local\n", "local work")
			gitkit.Git(t, weft, "commit", "--allow-empty", "-m", "empty")
			empty := gitkit.RevParse(t, weft, "HEAD")
			upstream := f.originCommit(branch, "notes/up.md", "up\n", "upstream work")
			gitkit.Git(t, weft, "fetch")

			outcome, err := fabricengine.ReplayWeftForTest(f.hub.Location, weft, nil)
			if err != nil {
				t.Fatalf("ReplayWeftForTest: %v", err)
			}
			if !slices.Equal(outcome.Replayed, []string{local}) || !slices.Equal(outcome.Dropped, []string{empty}) || len(outcome.SetAside) != 0 {
				t.Errorf("outcome = %+v, want only %s replayed and %s dropped", outcome, local, empty)
			}
			if !gitkit.IsAncestor(t, weft, upstream, "HEAD") {
				t.Errorf("upstream %s is not under HEAD", upstream)
			}
			if got := gitkit.RevListCount(t, weft, upstream+"..HEAD"); got != 1 {
				t.Errorf("HEAD is %d commits past upstream, want only the replayed commit", got)
			}
			if _, err := os.Stat(filepath.Join(weft, "notes", "local.md")); err != nil {
				t.Errorf("the replayed file is missing: %v", err)
			}
			requireClean(t, weft)
		})

		t.Run("A set-aside tag already at another commit stops the replay with the branch still on its starting tip", func(t *testing.T) {
			t.Parallel()
			f := newRecordsFixture(t)
			weft, branch := f.primeWeft()
			rel := fabricengine.RunDirForTest(f.hub.Location, "neve") + "/notes.md"
			status := gitkit.CommitFile(t, weft, rel, "neve\n", "neve notes")
			tip := gitkit.CommitFile(t, weft, "notes/keep.md", "keep\n", "keep")
			f.originCommit(branch, "notes/up.md", "up\n", "upstream work")
			gitkit.Git(t, weft, "fetch")
			tag := "set-aside/neve/" + status[:12]
			gitkit.Git(t, weft, "tag", tag, tip)
			reflogBefore := gitkit.Git(t, weft, "reflog", "show", "HEAD")

			_, err := fabricengine.ReplayWeftForTest(f.hub.Location, weft, map[string]string{"neve": "done"})
			if err == nil || !strings.Contains(err.Error(), tag) {
				t.Fatalf("ReplayWeftForTest error = %v, want the conflicting tag %s named", err, tag)
			}
			// A branch that moved and was put back would show in the reflog; here it never moved.
			if got := gitkit.Git(t, weft, "reflog", "show", "HEAD"); got != reflogBefore {
				t.Errorf("HEAD reflog changed to %q from %q, want the branch never moved", got, reflogBefore)
			}
			if got := gitkit.RevParse(t, weft, "HEAD"); got != tip {
				t.Errorf("HEAD = %s, want the starting tip %s", got, tip)
			}
		})

		t.Run("A reset that is no dirty refusal stops without ErrReplayDirty and names the git failure", func(t *testing.T) {
			t.Parallel()
			f := newRecordsFixture(t)
			weft, branch := f.primeWeft()
			tip := gitkit.CommitFile(t, weft, "notes/local.md", "local\n", "local work")
			f.originCommit(branch, "notes/up.md", "up\n", "upstream work")
			gitkit.Git(t, weft, "fetch")
			lock := strings.TrimSpace(gitkit.Git(t, weft, "rev-parse", "--path-format=absolute", "--git-path", "index.lock"))
			if err := os.WriteFile(lock, nil, 0o644); err != nil {
				t.Fatalf("hold %s: %v", lock, err)
			}

			_, err := fabricengine.ReplayWeftForTest(f.hub.Location, weft, nil)
			if err == nil || errors.Is(err, fabricengine.ErrReplayDirty) || !strings.Contains(err.Error(), "index.lock") {
				t.Fatalf("ReplayWeftForTest error = %v, want a git failure naming index.lock and not ErrReplayDirty", err)
			}
			if got := gitkit.RevParse(t, weft, "HEAD"); got != tip {
				t.Errorf("HEAD = %s, want the starting tip %s", got, tip)
			}
		})

		t.Run("A run's commits are set aside under tags when the entry is done on origin and the rest replays", func(t *testing.T) {
			t.Parallel()
			f := newRecordsFixture(t)
			weft, branch := f.primeWeft()
			runDir := fabricengine.RunDirForTest(f.hub.Location, "neve")
			status := gitkit.CommitFile(t, weft, runDir+"/notes.md", "neve\n", "neve notes")
			keep := gitkit.CommitFile(t, weft, "notes/keep.md", "keep\n", "keep")
			f.originCommit(branch, "notes/up.md", "up\n", "upstream work")
			gitkit.Git(t, weft, "fetch")
			upstream := gitkit.RevParse(t, weft, "@{u}")

			snapshot, outcome, err := fabricengine.ReplaySnapshotForTest(f.hub.Location, weft, upstream, fabricengine.EndedSet{"neve": "done"}, fabriccore.StoreRecords)
			if err != nil {
				t.Fatalf("ReplaySnapshotForTest: %v", err)
			}
			if want := []fabriccore.Phase{fabriccore.PhaseUnderLock}; !slices.Equal(snapshot.Phases, want) {
				t.Errorf("phases read = %v, want %v", snapshot.Phases, want)
			}
			var paths []string
			for _, commit := range snapshot.Replay.Commits {
				paths = append(paths, commit.Paths...)
			}
			if !slices.Equal(snapshot.Replay.Ahead, []string{status, keep}) || !slices.Equal(paths, []string{runDir + "/notes.md", "notes/keep.md"}) {
				t.Errorf("commits ahead %v with paths %v, want %s then %s with their files", snapshot.Replay.Ahead, paths, status, keep)
			}
			var ran []string
			for _, o := range snapshot.Outcomes {
				ran = append(ran, string(o.Action.Kind)+" "+o.Action.SHA)
			}
			if want := []string{"set_aside_tag " + status, "replay_pick " + upstream}; !slices.Equal(ran, want) {
				t.Errorf("actions run = %v, want %v", ran, want)
			}

			wantTag := "set-aside/neve/" + status[:12]
			if len(outcome.SetAside) != 1 || outcome.SetAside[0].Commit != status || outcome.SetAside[0].Tag != wantTag || !slices.Equal(outcome.Replayed, []string{keep}) {
				t.Errorf("outcome = %+v, want %s set aside as %s and %s replayed", outcome, status, wantTag, keep)
			}
			if got := tagsOf(t, weft, "set-aside/*"); !slices.Equal(got, []string{wantTag}) {
				t.Errorf("set-aside tags = %v, want [%s]", got, wantTag)
			}
			if got := gitkit.RevParse(t, weft, wantTag+"^{commit}"); got != status {
				t.Errorf("tag %s names %s, want %s", wantTag, got, status)
			}
			if got := tagsOf(t, weft, fabriclayout.ArchiveTagPrefix+"*"); len(got) != 0 {
				t.Errorf("archive tags = %v, want none, so no run listing reads the set-aside commit", got)
			}
			if got := gitkit.LsFiles(t, weft, runDir); len(got) != 0 {
				t.Errorf("replayed tip still tracks the run directory: %v", got)
			}
			requireClean(t, weft)
		})
	})
}
