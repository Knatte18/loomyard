// landed_test.go tests the landed listing over a fake records repository, and the extract over a fake tree reader.

package reportengine

import (
	"errors"
	"maps"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// keptFiles returns the kept copies an archived run holds, keyed by their slash-separated paths.
func keptFiles() map[string]string {
	kept := filepath.ToSlash(shedrun.KeptDirRel())
	return map[string]string{
		path.Join(kept, "asks", "asks.json"):                                   "{}",
		path.Join(kept, "landing-fixer", "report.md"):                          "fixed",
		path.Join(kept, "gatefix", "Darn-Write-1-0", "verify", "records.json"): "[]",
		filepath.ToSlash(shedrun.IndexRowRel()):                                `{"slug":"kept"}`,
	}
}

// wantListed is what a row expects of one listed run.
type wantListed struct {
	tag          string
	hasRow       bool
	derived      bool
	notLanded    bool
	reasonPrefix string
	commit       string
	kept         []string
}

func TestListLanded(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	indexRow := map[string]string{shedrun.IndexRowRel(): `{"slug":"indexed","landing_commit":"abc"}`}
	tests := []struct {
		name  string
		setup func(w *world)
		// slug is the slug the listing is limited to, empty for every slug.
		slug string
		// since is the time the listing opens at, zero for every tag.
		since time.Time
		// unread names the tag commits the listing must not read, and unreadBoard the board commits.
		unread      []string
		unreadBoard []string
		want        []wantListed
	}{
		{
			name: "a run with an index row and a derived landed run are both listed, the row first, and no landing is blamed",
			setup: func(w *world) {
				w.parentCommit("L1", 10, "land")
				w.parentCommit("U1", 11, "landed by hand")
				w.code.preImages["U1"] = map[string][]int{"a.go": {1}}
				w.boardCommit("bd", 1, boardTask("derived", "", "feature"))
				w.exactRun("derived", "td", 120, "L1", finalizeDone)
				w.tagWith("indexed", "ti", at(100), seedText("tapestry"), statusText(w.t, "Finalize"), mergeFiles(indexRow, keptFiles()))
			},
			want: []wantListed{
				{tag: tagName("indexed", "ti"), hasRow: true, kept: []string{"_lym/kept/asks/asks.json", "_lym/kept/gatefix/Darn-Write-1-0/verify/records.json", "_lym/kept/index-row.json", "_lym/kept/landing-fixer/report.md"}},
				{tag: tagName("derived", "td"), derived: true, commit: "L1"},
			},
		},
		{
			name: "a cancelled run whose Finalize is Stuck is listed not landed with its reason",
			setup: func(w *world) {
				w.exactRun("cancelled", "tc", 120, "", finalizeStuck)
			},
			want: []wantListed{{tag: tagName("cancelled", "tc"), notLanded: true, reasonPrefix: noFinalizeDoneReason}},
		},
		{
			name: "two tags of one slug list the one with an index row first, though it is older",
			setup: func(w *world) {
				w.tagWith("twice", "newer", at(100), seedText("tapestry"), statusText(w.t, "Plan-Write"), nil)
				w.tagWith("twice", "older", at(90), seedText("tapestry"), statusText(w.t, "Finalize"), indexRow)
			},
			want: []wantListed{
				{tag: tagName("twice", "older"), hasRow: true, kept: []string{"_lym/kept/index-row.json"}},
				{tag: tagName("twice", "newer"), notLanded: true, reasonPrefix: noFinalizeReason()},
			},
		},
		{
			name: "a partial run keeps the reason it has as a partial run",
			setup: func(w *world) {
				w.tag("partial", "tp", at(100), "", statusText(w.t, "Finalize"))
			},
			want: []wantListed{{tag: tagName("partial", "tp"), notLanded: true, reasonPrefix: "the tag holds no seed"}},
		},
		{
			name: "a tag whose index row does not decode is listed with that reason and the other tags are still listed",
			setup: func(w *world) {
				w.tagWith("bad", "tb", at(100), seedText("tapestry"), statusText(w.t, "Finalize"), map[string]string{shedrun.IndexRowRel(): "{"})
				w.tagWith("good", "tg", at(90), seedText("tapestry"), statusText(w.t, "Finalize"), indexRow)
			},
			want: []wantListed{
				{tag: tagName("good", "tg"), hasRow: true, kept: []string{"_lym/kept/index-row.json"}},
				{tag: tagName("bad", "tb"), reasonPrefix: "shedrun: index row does not decode", kept: []string{"_lym/kept/index-row.json"}},
			},
		},
		{
			name: "a listing of one slug lists and reads only that slug's tags",
			setup: func(w *world) {
				w.tagWith("indexed", "ti", at(100), seedText("tapestry"), statusText(w.t, "Finalize"), indexRow)
				w.exactRun("other", "to", 120, "", finalizeDone)
			},
			slug:   "indexed",
			unread: []string{"to"},
			want:   []wantListed{{tag: tagName("indexed", "ti"), hasRow: true, kept: []string{"_lym/kept/index-row.json"}}},
		},
		{
			name: "a derived run of the listed slug joins its landing with no unbounded walk of the parent branch or the board",
			setup: func(w *world) {
				w.parentCommit("L0", 5, "an older landing")
				w.boardCommit("bd", 1, boardTask("derived", "", "feature"))
				w.pairOpening("open", 100, "derived")
				w.parentCommit("L1", 110, "land")
				w.exactRun("derived", "td", 120, "L1", finalizeDone)
			},
			slug: "derived",
			want: []wantListed{{tag: tagName("derived", "td"), derived: true, commit: "L1"}},
		},
		{
			name: "a time-joined run of the listed slug reads the board only until its entry reads done, past another slug's window that cannot claim its landing",
			setup: func(w *world) {
				w.boardCommit("bd1", 1, boardTask("derived", "", "feature"), boardTask("other", "", "feature"))
				w.pairOpening("open-o", 5, "other")
				w.checkpoint("cp-o", 10, "other")
				w.parentCommit("O1", 15, "other's landing")
				w.pairOpening("open-d", 20, "derived")
				w.checkpoint("cp-d", 40, "derived")
				w.parentCommit("L1", 50, "derived's landing")
				w.boardCommit("bd2", 60, boardTask("derived", "done", "feature"), boardTask("other", "", "feature"))
				w.boardCommit("late", 180, boardTask("derived", "done", "feature"), boardTask("other", "done", "feature"))
				status := statusJSON(w.t, shedengine.Status{State: shedengine.StateDone, History: finalizeDone})
				w.tagOver("derived", "td", "cp-d", at(100), seedText("darn"), status, nil)
				w.tagOver("other", "to", "cp-o", at(190), seedText("darn"), status, nil)
			},
			slug:        "derived",
			unreadBoard: []string{"late"},
			want:        []wantListed{{tag: tagName("derived", "td"), derived: true, commit: "L1"}},
		},
		{
			name: "a time-joined run of the listed slug stays unmapped when another slug's window also claims its landing",
			setup: func(w *world) {
				w.boardCommit("bd1", 1, boardTask("derived", "", "feature"), boardTask("other", "", "feature"))
				w.pairOpening("open-d", 20, "derived")
				w.pairOpening("open-o", 30, "other")
				w.checkpoint("cp-d", 40, "derived")
				w.checkpoint("cp-o", 45, "other")
				w.parentCommit("L1", 50, "one landing both windows reach")
				w.boardCommit("bd2", 60, boardTask("derived", "done", "feature"), boardTask("other", "done", "feature"))
				status := statusJSON(w.t, shedengine.Status{State: shedengine.StateDone, History: finalizeDone})
				w.tagOver("derived", "td", "cp-d", at(100), seedText("darn"), status, nil)
				w.tagOver("other", "to", "cp-o", at(190), seedText("darn"), status, nil)
			},
			slug: "derived",
			want: []wantListed{{tag: tagName("derived", "td"), derived: true, reasonPrefix: "no landing commit joins the tag"}},
		},
		{
			name: "a listing from a date on leaves out and never reads an older tag, and joins a landing from before that date",
			setup: func(w *world) {
				w.exactRun("old", "to", 20, "", finalizeDone)
				w.pairOpening("open", 100, "derived")
				w.parentCommit("L1", 110, "land")
				w.exactRun("derived", "td", 120, "L1", finalizeDone)
			},
			since:  at(115),
			unread: []string{"to"},
			want:   []wantListed{{tag: tagName("derived", "td"), derived: true, commit: "L1"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			tt.setup(w)

			dir := filepath.Join(t.TempDir(), "reads")
			list := func() ([]LandedRun, error) {
				src := w.sources()
				src.Records = newArchiveReads(w.repo, dir, ".", src.Tags)
				return ListLanded(src, LandedOptions{Slug: tt.slug, Since: tt.since})
			}

			runs, err := list()

			if err != nil {
				t.Fatalf("ListLanded error = %v", err)
			}
			firstReads := maps.Clone(w.repo.fileReads)
			if again, err := list(); err != nil || !reflect.DeepEqual(again, runs) {
				t.Errorf("a second ListLanded = %+v, %v; want the first one's %+v", again, err, runs)
			}
			for _, tag := range w.tags {
				if reads := w.repo.fileReads[tag.Commit]; reads != firstReads[tag.Commit] {
					t.Errorf("a second ListLanded read %d more files of the tag commit %s; want none", reads-firstReads[tag.Commit], tag.Commit)
				}
			}
			newArchiveReads(w.repo, dir, ".", nil)
			if left, err := os.ReadDir(dir); err != nil || len(left) != 0 {
				t.Errorf("kept reads once no tag names their commits = %v, %v; want none", left, err)
			}
			if len(w.code.blameCalls) != 0 {
				t.Errorf("ListLanded blamed %+v; want no blame, since the listing judges no landing's freshness", w.code.blameCalls)
			}
			for _, commit := range tt.unread {
				if reads := w.repo.fileReads[commit]; reads != 0 {
					t.Errorf("ListLanded(%q) read %d files of the tag commit %s; want none", tt.slug, reads, commit)
				}
			}
			for _, commit := range tt.unreadBoard {
				if reads := w.board.fileReads[commit]; reads != 0 {
					t.Errorf("ListLanded(%q) read the board commit %s %d times; want none", tt.slug, commit, reads)
				}
			}
			if tt.slug != "" || !tt.since.IsZero() {
				for name, repo := range map[string]*fakeRepo{"parent branch": w.code, "board": w.board} {
					for _, query := range repo.logQueries {
						if query.Since.IsZero() && query.Limit == 0 {
							t.Errorf("ListLanded(%q, since %v) walked the whole %s history with %+v; want every walk bounded", tt.slug, tt.since, name, query)
						}
					}
				}
			}
			if len(runs) != len(tt.want) {
				t.Fatalf("ListLanded() = %+v; want %d runs", runs, len(tt.want))
			}
			var got, want []wantListed
			for i, run := range runs {
				if !strings.HasPrefix(run.Reason, tt.want[i].reasonPrefix) || (tt.want[i].reasonPrefix == "" && run.Reason != "") {
					t.Errorf("run %s reason = %q; want prefix %q", run.Tag, run.Reason, tt.want[i].reasonPrefix)
				}
				got = append(got, wantListed{tag: run.Tag, hasRow: run.Row != nil, derived: run.Derived, notLanded: run.NotLanded, commit: run.Commit, kept: run.KeptRecords})
				expected := tt.want[i]
				expected.reasonPrefix = ""
				want = append(want, expected)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("ListLanded() =\n%+v\nwant\n%+v", got, want)
			}
		})
	}
}

// fakeTree is a TreeReader over literal entries keyed by directory and contents keyed by anchor-relative path.
// A read of a path in failing returns an error.
type fakeTree struct {
	entries  map[string][]gitrepo.TreeEntry
	contents map[string]string
	failing  map[string]bool
}

func (f fakeTree) TreeEntriesUnderDirAtRevision(rev, dir string) ([]gitrepo.TreeEntry, error) {
	return f.entries[dir], nil
}

func (f fakeTree) FileAtRevision(rev, relPath string) ([]byte, error) {
	if f.failing[relPath] {
		return nil, errors.New("unreadable blob")
	}
	content, ok := f.contents[relPath]
	if !ok {
		return nil, gitrepo.ErrPathNotAtRevision
	}
	return []byte(content), nil
}

func TestExtractLanded(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tree := fakeTree{
		entries: map[string][]gitrepo.TreeEntry{
			"_lym/discussion": {{Path: "a.md", Kind: gitrepo.TreeEntryFile}, {Path: "b.md", Kind: gitrepo.TreeEntryFile}},
			"_lym/kept": {
				{Path: "index-row.json", Kind: gitrepo.TreeEntryFile},
				{Path: "link", Kind: gitrepo.TreeEntrySymlink},
				{Path: "run.sh", Kind: gitrepo.TreeEntryExecutable},
				{Path: "sub", Kind: gitrepo.TreeEntrySubmodule},
			},
		},
		contents: map[string]string{"_lym/discussion/a.md": "a", "_lym/discussion/b.md": "b", "_lym/kept/index-row.json": "{}", "_lym/kept/run.sh": "#!/bin/sh\n", "_lym/plan-approval.yaml": "digest: a\n"},
	}
	failingSecond := tree
	failingSecond.failing = map[string]bool{"_lym/discussion/b.md": true}

	tests := []struct {
		name         string
		tree         fakeTree
		existingDir  bool
		wantErr      bool
		wantWritten  []string
		wantSkipped  []string
		wantDirState string
	}{
		{
			name:         "a run with a symlink and a submodule skips them and writes the rest",
			tree:         tree,
			wantWritten:  []string{"_lym/discussion/a.md", "_lym/discussion/b.md", "_lym/kept/index-row.json", "_lym/kept/run.sh", "_lym/plan-approval.yaml"},
			wantSkipped:  []string{"_lym/kept/link", "_lym/kept/sub"},
			wantDirState: "extracted",
		},
		{name: "a read failing on the second file leaves no sibling and no directory", tree: failingSecond, wantErr: true, wantDirState: "absent"},
		{name: "a read failing on the second file leaves an existing empty directory as it was", tree: failingSecond, existingDir: true, wantErr: true, wantDirState: "empty"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := filepath.Join(t.TempDir(), "out")
			if tt.existingDir {
				if err := os.Mkdir(dir, 0o755); err != nil {
					t.Fatalf("Mkdir: %v", err)
				}
			}

			result, err := ExtractLanded(tt.tree, LandedRun{Tag: "archive/x/abc", TagCommit: "abc"}, dir, t.TempDir())

			if (err != nil) != tt.wantErr {
				t.Fatalf("ExtractLanded error = %v; want error %v", err, tt.wantErr)
			}
			if _, statErr := os.Lstat(dir + extractSiblingSuffix); !errors.Is(statErr, os.ErrNotExist) {
				t.Errorf("the sibling %s%s still exists after the call: %v", dir, extractSiblingSuffix, statErr)
			}
			switch tt.wantDirState {
			case "absent":
				if _, statErr := os.Lstat(dir); !errors.Is(statErr, os.ErrNotExist) {
					t.Errorf("dir exists after a failed extract: %v", statErr)
				}
			case "empty":
				if entries, readErr := os.ReadDir(dir); readErr != nil || len(entries) != 0 {
					t.Errorf("dir = %v, %v; want an existing empty directory", entries, readErr)
				}
			case "extracted":
				if !reflect.DeepEqual(result.Written, tt.wantWritten) || !reflect.DeepEqual(result.Skipped, tt.wantSkipped) {
					t.Errorf("ExtractLanded() written %v skipped %v; want written %v skipped %v", result.Written, result.Skipped, tt.wantWritten, tt.wantSkipped)
				}
				script, statErr := os.Stat(filepath.Join(dir, "_lym", "kept", "run.sh"))
				if statErr != nil || script.Mode().Perm()&0o100 == 0 {
					t.Errorf("run.sh = %v, %v; want an executable file", script, statErr)
				}
				if _, statErr := os.Lstat(filepath.Join(dir, "_lym", "kept", "link")); !errors.Is(statErr, os.ErrNotExist) {
					t.Errorf("the skipped symlink was created: %v", statErr)
				}
			}
		})
	}
}
