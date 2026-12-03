// boltreplay_integration_test.go drives a Bolt pull of a board both machines moved.
// The pull replays the local commits by entry through the board's replayer.
// A commit that also changes heddle.json goes through heddle's replayer too.
// It also drives a Bolt push over an event record both machines appended to, which the record's replayer merges.
// Its hubs are hubforge hubs, and the other machine writes on the hub's records origin.

package boardengine_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/heddleengine"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// registerHeddleReplay registers heddle's Bolt replayer once per process.
// The registration is never restored, so parallel tests share it, and it claims only the heddle store file.
var registerHeddleReplay = sync.OnceFunc(func() { fabricengine.RegisterBoltReplayer(heddleengine.Replayer{}) })

// pulledEntry builds a board entry with the type label bug, the options applied after the defaults.
func pulledEntry(slug string, options ...func(*boardengine.Task)) boardengine.Task {
	task := boardengine.Task{Slug: slug, Title: slug, Kind: boardengine.KindTask, Labels: []string{"bug"}, Issues: []int{}, DependsOn: []string{}}
	for _, option := range options {
		option(&task)
	}
	return task
}

func titled(title string) func(*boardengine.Task) {
	return func(task *boardengine.Task) { task.Title = title }
}

func inStatus(status string) func(*boardengine.Task) {
	return func(task *boardengine.Task) { task.Status = &status }
}

// pulledBoard encodes entries as a board file, numbering them by position.
func pulledBoard(t *testing.T, entries ...boardengine.Task) string {
	t.Helper()
	for i := range entries {
		entries[i].ID = i
	}
	data, err := json.Marshal(struct {
		Version int                `json:"version"`
		Entries []boardengine.Task `json:"entries"`
	}{1, entries})
	if err != nil {
		t.Fatalf("marshal the board file: %v", err)
	}
	return string(data)
}

// decodePulled returns the entries of the board file data.
func decodePulled(t *testing.T, data []byte) []boardengine.Task {
	t.Helper()
	var file struct {
		Entries []boardengine.Task `json:"entries"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatalf("decode the board file: %v", err)
	}
	return file.Entries
}

// replayedHub is a hub whose board branch the test moves on both sides.
type replayedHub struct {
	t      *testing.T
	hub    *hubforge.Hub
	board  string
	branch string
}

func newReplayedHub(t *testing.T) *replayedHub {
	t.Helper()
	boardkit.InstallReplay(t)
	registerHeddleReplay()
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	return &replayedHub{t: t, hub: h, board: h.BoardDir(), branch: gitkit.CurrentBranch(t, h.BoardDir())}
}

// commit writes each file of files in the board checkout and commits them together, returning the commit.
func (f *replayedHub) commit(message string, files map[string]string) string {
	f.t.Helper()
	for rel, content := range files {
		if err := os.WriteFile(filepath.Join(f.board, rel), []byte(content), 0o644); err != nil {
			f.t.Fatalf("write %s: %v", rel, err)
		}
	}
	gitkit.Git(f.t, f.board, "add", "--all")
	gitkit.Git(f.t, f.board, "commit", "--message", message)
	return gitkit.RevParse(f.t, f.board, "HEAD")
}

func (f *replayedHub) commitBoard(message string, entries ...boardengine.Task) string {
	f.t.Helper()
	return f.commit(message, map[string]string{boardengine.BoardFileRel(): pulledBoard(f.t, entries...)})
}

// share commits files and pushes them, so both sides hold them as the merge base.
func (f *replayedHub) share(files map[string]string) {
	f.t.Helper()
	f.commit("base files", files)
	gitkit.Git(f.t, f.board, "push", "origin", f.branch)
}

func (f *replayedHub) shareBoard(entries ...boardengine.Task) {
	f.t.Helper()
	f.share(map[string]string{boardengine.BoardFileRel(): pulledBoard(f.t, entries...)})
}

// onOrigin commits rel on origin's board branch as another machine does, returning the new tip.
func (f *replayedHub) onOrigin(rel, content, message string) string {
	f.t.Helper()
	return gitkit.CommitOnBare(f.t, f.hub.RecordsBare, f.branch, rel, content, message)
}

func (f *replayedHub) boardOnOrigin(message string, entries ...boardengine.Task) string {
	f.t.Helper()
	return f.onOrigin(boardengine.BoardFileRel(), pulledBoard(f.t, entries...), message)
}

// pull pulls the board, requiring that it was brought up to date, and returns what the pull recorded.
func (f *replayedHub) pull() []fabriclayout.Mutation {
	f.t.Helper()
	rec := fabricengine.NewMutations(f.hub.Path)
	skip, detail, err := fabricengine.NewBolt(f.board).Pull(fabricengine.SyncOptions{}, rec)
	if err != nil || skip != "" {
		f.t.Fatalf("Pull() = %q, %q, %v; want the board brought up to date", skip, detail, err)
	}
	return rec.Snapshot().Entries()
}

func (f *replayedHub) titles() map[string]string {
	f.t.Helper()
	data, err := os.ReadFile(filepath.Join(f.board, boardengine.BoardFileRel()))
	if err != nil {
		f.t.Fatalf("read the board file: %v", err)
	}
	titles := map[string]string{}
	for _, entry := range decodePulled(f.t, data) {
		titles[entry.Slug] = entry.Title
	}
	return titles
}

func (f *replayedHub) setAsideTags() []string {
	f.t.Helper()
	return strings.Fields(gitkit.Git(f.t, f.board, "tag", "--list", "set-aside/*"))
}

// logLines returns the captured log lines that name this board, since parallel rows share one sink.
func (f *replayedHub) logLines(logs *logcapture.Buffer) string {
	var lines []string
	for _, line := range strings.Split(logs.String(), "\n") {
		if strings.Contains(line, f.board) {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

func (f *replayedHub) requireClean() {
	f.t.Helper()
	if status := gitkit.GitStatusPorcelain(f.t, f.board); strings.TrimSpace(status) != "" {
		f.t.Errorf("board status = %q; want a clean tree", status)
	}
}

func heddleStore(t *testing.T, board string) map[string]string {
	t.Helper()
	store, err := heddleengine.Load(board)
	if err != nil {
		t.Fatalf("load heddle.json: %v", err)
	}
	texts := map[string]string{}
	for _, entry := range store.Entries {
		texts[entry.Slug] = entry.Text
	}
	return texts
}

// heddleBytes is the content heddle's own writer gives a store holding one entry x of text.
func heddleBytes(t *testing.T, text string) string {
	t.Helper()
	dir := t.TempDir()
	entry := heddleengine.Entry{Slug: "x", Text: text, Targets: []string{"claude-file"}}
	if err := heddleengine.Save(dir, heddleengine.Store{Entries: []heddleengine.Entry{entry}}); err != nil {
		t.Fatalf("save heddle.json: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, heddleengine.FileName))
	if err != nil {
		t.Fatalf("read heddle.json: %v", err)
	}
	return string(data)
}

// scribbleThenFailReplay is the real board replay for every board but one.
// For that one it writes an uncommitted board file and then fails, as an apply that dies halfway leaves it.
type scribbleThenFailReplay struct {
	boardengine.FabricReplay
	boardDir string
}

func (r scribbleThenFailReplay) Apply(req fabriclayout.ReplayRequest) (fabriclayout.ReplayResult, error) {
	if req.Dir != r.boardDir {
		return r.FabricReplay.Apply(req)
	}
	if err := os.WriteFile(filepath.Join(req.Dir, boardengine.BoardFileRel()), []byte("{}\n"), 0o644); err != nil {
		return fabriclayout.ReplayResult{}, err
	}
	return fabriclayout.ReplayResult{}, errors.New("apply died after writing the board file")
}

// emptyEntryLedger is the real board replay for every board but one.
// For that one it reports one loss that names no entry.
type emptyEntryLedger struct {
	boardengine.FabricReplay
	boardDir string
}

func (r emptyEntryLedger) Apply(req fabriclayout.ReplayRequest) (fabriclayout.ReplayResult, error) {
	if req.Dir != r.boardDir {
		return r.FabricReplay.Apply(req)
	}
	return fabriclayout.ReplayResult{Empty: true, Lost: []fabriclayout.ReplayFinding{{Reason: "origin changed it too"}}}, nil
}

// TestBoltReplayByEntry drives the pulls and pushes of a fabricengine.Bolt over files both machines moved.
// Each row names what a registered replayer or the run ledger makes fabric do.
func TestBoltReplayByEntry(t *testing.T) {
	tiergate.Require(t, 1)
	// Not parallel: it points the process-wide logger at a buffer.
	logs := logcapture.Capture(t)

	// The two rows that replace the board's replayer under its own name run one at a time, before the parallel rows.
	t.Run("ARefusedRestoreAfterAFailedApplyTagsTheStartingTipAndNamesTheWayBack", func(t *testing.T) {
		f := newReplayedHub(t)
		f.shareBoard(pulledEntry("neve"), pulledEntry("other"))
		tip := f.commitBoard("retitle other", pulledEntry("neve"), pulledEntry("other", titled("O2")))
		upstream := f.onOrigin("notes/up.md", "up\n", "upstream work")
		t.Cleanup(fabricengine.RegisterBoltReplayer(scribbleThenFailReplay{boardDir: f.board}))

		_, _, err := fabricengine.NewBolt(f.board).Pull(fabricengine.SyncOptions{}, fabricengine.NewMutations(f.hub.Path))

		wantTag := "set-aside/restore-failed/" + tip[:12]
		if err == nil || !strings.Contains(err.Error(), "tagged "+wantTag) || !strings.Contains(err.Error(), "git reset --keep "+wantTag) {
			t.Fatalf("Pull() error = %v; want the refused restore naming tag %s and its reset --keep", err, wantTag)
		}
		if got := gitkit.RevParse(t, f.board, wantTag+"^{commit}"); got != tip {
			t.Errorf("tag %s names %s; want the starting tip %s", wantTag, got, tip)
		}
		if got := gitkit.RevParse(t, f.board, "HEAD"); got != upstream {
			t.Errorf("HEAD = %s; want upstream %s the refused restore left it on", got, upstream)
		}
	})

	t.Run("ALedgerLossThatNamesNoEntryTagsTheOriginalUnderTheLedgersName", func(t *testing.T) {
		f := newReplayedHub(t)
		local := f.commitBoard("local board", pulledEntry("a"))
		f.onOrigin("notes/up.md", "up\n", "upstream work")
		t.Cleanup(fabricengine.RegisterBoltReplayer(emptyEntryLedger{boardDir: f.board}))

		f.pull()

		wantTag := "set-aside/replayer/board/" + local[:12]
		if got := f.setAsideTags(); !slices.Equal(got, []string{wantTag}) {
			t.Errorf("set-aside tags = %v; want [%s]", got, wantTag)
		}
	})

	t.Run("StatusCommitsOfDifferentEntriesReplayAndReadmeIsRendered", func(t *testing.T) {
		t.Parallel()
		f := newReplayedHub(t)
		f.shareBoard(pulledEntry("a", titled("A")), pulledEntry("b", titled("B")))
		f.commitBoard("retitle b", pulledEntry("a", titled("A")), pulledEntry("b", titled("B2")))
		upstream := f.boardOnOrigin("retitle a", pulledEntry("a", titled("A2")), pulledEntry("b", titled("B")))

		f.pull()

		if got := f.titles(); got["a"] != "A2" || got["b"] != "B2" {
			t.Errorf("board titles = %v; want a=A2 and b=B2", got)
		}
		readme, err := os.ReadFile(filepath.Join(f.board, "README.md"))
		if err != nil || !strings.Contains(string(readme), "B2") {
			t.Errorf("README.md = %q, %v; want it rendered with B2", readme, err)
		}
		if got := gitkit.RevListCount(t, f.board, upstream+"..HEAD"); got != 1 {
			t.Errorf("HEAD is %d commits past upstream; want the one replayed commit", got)
		}
		if got := f.setAsideTags(); len(got) != 0 {
			t.Errorf("set-aside tags = %v; want none", got)
		}
		f.requireClean()
	})

	t.Run("EventRecordAppendsOfBothMachinesMergeByLine", func(t *testing.T) {
		t.Parallel()
		f := newReplayedHub(t)
		appendEvent := func(boltDir, what string, skipGit bool) {
			recorder := hubevents.Recorder{BoltDir: boltDir, SkipGit: skipGit, Machine: what, RetentionDays: 14}
			recorder.Append(hubevents.Draft{Actor: hubevents.ActorOperator, Kind: hubevents.KindBoardWrite, What: what})
		}
		other := t.TempDir()
		appendEvent(other, "theirs", true)
		theirs, err := os.ReadFile(hubevents.FilePath(other))
		if err != nil {
			t.Fatalf("read the other machine's record: %v", err)
		}
		f.onOrigin(hubevents.FileRel, string(theirs), "their append")
		appendEvent(f.board, "ours", false)

		if _, err := fabricengine.NewBolt(f.board).Push(fabricengine.SyncOptions{}); err != nil {
			t.Fatalf("Bolt.Push() = %v; want the replayed append pushed", err)
		}

		if got, want := gitkit.RevParse(t, f.hub.RecordsBare, "refs/heads/"+f.branch), gitkit.RevParse(t, f.board, "HEAD"); got != want {
			t.Errorf("origin tip = %s; want the replayed local HEAD %s", got, want)
		}
		span, err := hubevents.ReadSpan(f.board, time.Time{})
		if err != nil {
			t.Fatalf("ReadSpan() = %v; want nil", err)
		}
		var whats []string
		for _, event := range span.Events {
			whats = append(whats, event.What)
		}
		if want := []string{"theirs", "ours"}; !slices.Equal(whats, want) {
			t.Errorf("merged events = %q; want %q", whats, want)
		}
	})

	t.Run("AProjectFileBesideTheBoardAndReadmeReplaysByEntry", func(t *testing.T) {
		t.Parallel()
		f := newReplayedHub(t)
		f.shareBoard(pulledEntry("a", titled("A")), pulledEntry("b", titled("B")))
		f.commit("retitle b with overviews", map[string]string{
			boardengine.BoardFileRel(): pulledBoard(t, pulledEntry("a", titled("A")), pulledEntry("b", titled("B2"))),
			"README.md":                "# Board\n",
			"project-x.md":             "# P1 X\n",
		})
		f.boardOnOrigin("retitle a", pulledEntry("a", titled("A2")), pulledEntry("b", titled("B")))

		f.pull()

		if got := f.titles(); got["a"] != "A2" || got["b"] != "B2" {
			t.Errorf("board titles = %v; want a=A2 and b=B2", got)
		}
		if got := f.setAsideTags(); len(got) != 0 {
			t.Errorf("set-aside tags = %v; want none", got)
		}
		f.requireClean()
	})

	t.Run("AFieldChangedOnBothSidesKeepsOriginsValueAndTagsTheLocalCommit", func(t *testing.T) {
		t.Parallel()
		f := newReplayedHub(t)
		f.shareBoard(pulledEntry("a", titled("A")))
		local := f.commitBoard("retitle a locally", pulledEntry("a", titled("local")))
		upstream := f.boardOnOrigin("retitle a on origin", pulledEntry("a", titled("origin")))

		mutations := f.pull()

		wantTag := "set-aside/a/" + local[:12]
		boardRel, err := filepath.Rel(f.hub.Path, f.board)
		if err != nil {
			t.Fatalf("place the board under the hub: %v", err)
		}
		recordsRel, err := filepath.Rel(f.hub.Path, f.hub.PrimeRecords())
		if err != nil {
			t.Fatalf("place the records worktree under the hub: %v", err)
		}
		want := []fabriclayout.Mutation{
			{Kind: fabriclayout.KindRepoAdvanced, Target: filepath.ToSlash(boardRel), Detail: upstream},
			{Kind: fabriclayout.KindTagCreated, Target: filepath.ToSlash(recordsRel), Detail: wantTag},
		}
		if !slices.Equal(mutations, want) {
			t.Errorf("Pull() recorded %+v; want %+v", mutations, want)
		}
		if got := f.titles(); got["a"] != "origin" {
			t.Errorf("board titles = %v; want origin's title", got)
		}
		if got := gitkit.RevParse(t, f.board, "HEAD"); got != upstream {
			t.Errorf("HEAD = %s; want upstream %s, since nothing of the commit survived", got, upstream)
		}
		for _, want := range []string{"entry=a", "field=title", `\"local\"`, wantTag} {
			if lines := f.logLines(logs); !strings.Contains(lines, want) {
				t.Errorf("the pull logged %q; want it to name %q", lines, want)
			}
		}
	})

	t.Run("ABodyEditOfAnEntryUnderARunIsSetAsideWithTheRunLocksRefusal", func(t *testing.T) {
		t.Parallel()
		f := newReplayedHub(t)
		f.shareBoard(pulledEntry("a"), pulledEntry("b", titled("B")))
		body := func(task *boardengine.Task) { task.Body = "local body" }
		local := f.commitBoard("edit body of a", pulledEntry("a", body), pulledEntry("b", titled("B")))
		f.boardOnOrigin("a runs", pulledEntry("a", inStatus(boardengine.RunStatus("running", "Implementer"))), pulledEntry("b", titled("B")))

		f.pull()

		wantTag := "set-aside/a/" + local[:12]
		if got := f.setAsideTags(); !slices.Equal(got, []string{wantTag}) {
			t.Errorf("set-aside tags = %v; want [%s]", got, wantTag)
		}
		if lines := f.logLines(logs); !strings.Contains(lines, "held by a run") {
			t.Errorf("the pull logged %q; want the run lock's refusal", lines)
		}
	})

	t.Run("ACommitTouchingBoardAndHeddleIsAppliedByBothReplayersIntoOneCommit", func(t *testing.T) {
		t.Parallel()
		f := newReplayedHub(t)
		f.share(map[string]string{
			heddleengine.FileName:      heddleBytes(t, "X"),
			boardengine.BoardFileRel(): pulledBoard(t, pulledEntry("a", titled("A")), pulledEntry("b", titled("B"))),
		})
		f.commit("edit both", map[string]string{
			heddleengine.FileName:      heddleBytes(t, "X local"),
			boardengine.BoardFileRel(): pulledBoard(t, pulledEntry("a", titled("A")), pulledEntry("b", titled("B2"))),
		})
		upstream := f.boardOnOrigin("retitle a", pulledEntry("a", titled("A2")), pulledEntry("b", titled("B")))

		f.pull()

		if got := f.titles(); got["a"] != "A2" || got["b"] != "B2" {
			t.Errorf("board titles = %v; want a=A2 and b=B2", got)
		}
		if got := heddleStore(t, f.board); got["x"] != "X local" {
			t.Errorf("heddle texts = %v; want the local text", got)
		}
		if got := gitkit.RevListCount(t, f.board, upstream+"..HEAD"); got != 1 {
			t.Errorf("HEAD is %d commits past upstream; want one replayed commit carrying both changes", got)
		}
		f.requireClean()
	})

	t.Run("ABoardChangeOfAnEndedEntryIsSkippedWhileItsHeddleChangeIsKept", func(t *testing.T) {
		t.Parallel()
		f := newReplayedHub(t)
		f.share(map[string]string{heddleengine.FileName: heddleBytes(t, "X"), boardengine.BoardFileRel(): pulledBoard(t, pulledEntry("neve"))})
		local := f.commit("neve runs and edit x", map[string]string{
			heddleengine.FileName:      heddleBytes(t, "X local"),
			boardengine.BoardFileRel(): pulledBoard(t, pulledEntry("neve", inStatus(boardengine.RunStatus("running", "Implementer")))),
		})
		f.boardOnOrigin("neve done", pulledEntry("neve", inStatus("done")))

		f.pull()

		wantTag := "set-aside/neve/" + local[:12]
		if got := f.setAsideTags(); !slices.Equal(got, []string{wantTag}) {
			t.Errorf("set-aside tags = %v; want [%s]", got, wantTag)
		}
		if got := gitkit.RevParse(t, f.board, wantTag+"^{commit}"); got != local {
			t.Errorf("tag %s names %s; want %s", wantTag, got, local)
		}
		if got := heddleStore(t, f.board); got["x"] != "X local" {
			t.Errorf("heddle texts = %v; want the heddle.json change on the tip", got)
		}
		f.requireClean()
	})

	t.Run("AnEndedEntrysLocalCommitIsSetAsideAndTheRestReplays", func(t *testing.T) {
		t.Parallel()
		f := newReplayedHub(t)
		running := inStatus(boardengine.RunStatus("running", "Implementer"))
		f.shareBoard(pulledEntry("neve"), pulledEntry("other", titled("O")))
		neve := f.commitBoard("neve runs", pulledEntry("neve", running), pulledEntry("other", titled("O")))
		f.commitBoard("retitle other", pulledEntry("neve", running), pulledEntry("other", titled("O2")))
		f.boardOnOrigin("neve done", pulledEntry("neve", inStatus("done")), pulledEntry("other", titled("O")))

		f.pull()

		if got, want := f.setAsideTags(), []string{"set-aside/neve/" + neve[:12]}; !slices.Equal(got, want) {
			t.Errorf("set-aside tags = %v; want %v", got, want)
		}
		if got := f.titles(); got["other"] != "O2" {
			t.Errorf("board titles = %v; want other retitled", got)
		}
		if got := gitkit.Git(t, f.board, "tag", "--list", fabriclayout.ArchiveTagPrefix+"*"); got != "" {
			t.Errorf("archive tags = %q; want none", got)
		}
	})

	t.Run("AFailedApplyRestoresTheStartingTipAndKeepsTheSetAsideTag", func(t *testing.T) {
		t.Parallel()
		f := newReplayedHub(t)
		// The merge base's entry has a mistyped title, which the entry replay cannot parse.
		// Every tip the pull reads the run ledger at holds a well-typed one.
		boardOf := func(neveTitle, otherTitle, neveStatus string) string {
			return `{"version":1,"entries":[{"slug":"neve","title":"` + neveTitle + `"` + neveStatus + `},{"slug":"other","title":` + otherTitle + `}]}`
		}
		rel := boardengine.BoardFileRel()
		f.share(map[string]string{rel: boardOf("n", "5", "")})
		neve := f.commit("retitle neve", map[string]string{rel: boardOf("n2", "5", "")})
		tip := f.commit("retitle other", map[string]string{rel: boardOf("n2", `"6"`, "")})
		f.onOrigin(rel, boardOf("n", `"5"`, `,"status":"done"`), "neve done")

		_, _, err := fabricengine.NewBolt(f.board).Pull(fabricengine.SyncOptions{}, fabricengine.NewMutations(f.hub.Path))

		if err == nil || !strings.Contains(err.Error(), "by entry") {
			t.Fatalf("Pull() error = %v; want the by-entry apply error", err)
		}
		if got := gitkit.RevParse(t, f.board, "HEAD"); got != tip {
			t.Errorf("HEAD = %s; want the starting tip %s", got, tip)
		}
		if got := gitkit.RevParse(t, f.board, "set-aside/neve/"+neve[:12]+"^{commit}"); got != neve {
			t.Errorf("set-aside tag names %s; want %s", got, neve)
		}
	})

	t.Run("ABoardCommitOfAnUnrelatedEntryReplaysAndTheWriteRuns", func(t *testing.T) {
		t.Parallel()
		f := newReplayedHub(t)
		f.shareBoard(pulledEntry("a", titled("A")), pulledEntry("b", titled("B")))
		f.commitBoard("retitle a", pulledEntry("a", titled("A2")), pulledEntry("b", titled("B")))
		f.boardOnOrigin("retitle b", pulledEntry("a", titled("A")), pulledEntry("b", titled("B2")))
		runs := 0
		write := fabricengine.BoltWrite{Message: "write notes", Write: func() ([]string, error) {
			runs++
			return []string{"notes.md"}, os.WriteFile(filepath.Join(f.board, "notes.md"), []byte("a\n"), 0o644)
		}}

		res, err := fabricengine.NewBolt(f.board).PullThenCommitWritten([]fabricengine.BoltWrite{write}, fabricengine.NewMutations(f.hub.Path))

		if err != nil || res.Skipped != "" || runs != 1 {
			t.Fatalf("PullThenCommitWritten() = (%+v, %v) after %d write runs; want one write and no skip", res, err, runs)
		}
		if got := f.titles(); got["a"] != "A2" || got["b"] != "B2" {
			t.Errorf("board titles = %v; want a=A2 and b=B2", got)
		}
	})

	t.Run("ARejectedBoardPushReplaysOntoOriginInAOneRepositoryHub", func(t *testing.T) {
		t.Parallel()
		boardkit.InstallReplay(t)
		first := hubforge.NewOneRepoHub(t, hubforge.OneRepoOptions{})
		second := hubforge.CloneSecond(t, first)
		for slug, hub := range map[string]*hubforge.Hub{"first-entry": first, "second-entry": second} {
			board := filepath.Join(hub.BoardDir(), boardengine.BoardFileRel())
			if err := os.WriteFile(board, []byte(pulledBoard(t, pulledEntry(slug))), 0o644); err != nil {
				t.Fatalf("write the board of %s: %v", slug, err)
			}
			if _, _, err := fabricengine.NewBolt(hub.BoardDir()).Commit("board entry "+slug, fabricengine.SyncOptions{}); err != nil {
				t.Fatalf("commit the board of %s: %v", slug, err)
			}
		}

		if _, err := fabricengine.NewBolt(first.BoardDir()).Push(fabricengine.SyncOptions{}); err != nil {
			t.Fatalf("first board push: %v", err)
		}
		if _, err := fabricengine.NewBolt(second.BoardDir()).Push(fabricengine.SyncOptions{}); err != nil {
			t.Fatalf("second board push, which origin rejects and the replay lands: %v", err)
		}

		ref := fabriclayout.RecordsNamespaceRoot + fabriclayout.RecordsNamespaceHeads + fabriclayout.OneRepositoryBoardBranch
		var slugs []string
		for _, entry := range decodePulled(t, []byte(gitkit.Git(t, first.CodeBare, "show", ref+":"+boardengine.BoardFileRel()))) {
			slugs = append(slugs, entry.Slug)
		}
		slices.Sort(slugs)
		if want := []string{"first-entry", "second-entry"}; !slices.Equal(slugs, want) {
			t.Errorf("origin's board entries = %v; want both machines' %v", slugs, want)
		}
	})
}
