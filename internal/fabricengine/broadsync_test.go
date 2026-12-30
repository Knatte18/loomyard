// broadsync_test.go drives the engine's sync verbs end to end on real hubs:
// Pull over an origin that moved ahead or was rewritten, PushPairAnchored over a landing and each rejection class,
// and Commit with its scoped records commit.

package fabricengine_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/secretform"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// syncPair is a hub holding one pushed pair, with the pair's paths and branch names.
type syncPair struct {
	hub           *hubforge.Hub
	location      *lymcwd.Location
	slug          string
	code          string
	records       string
	codeBranch    string
	recordsBranch string
}

// newSyncPair returns a copy of a hub holding the template pair, both of its branches pushed and tracking origin.
func newSyncPair(t *testing.T) syncPair {
	t.Helper()
	const slug = hubforge.TemplatePairSlug
	h := copyBroadRegistered(t, syncPairHub)
	l, branch := pairLocationAndBranch(t, h, slug)
	return syncPair{
		hub:           h,
		location:      l,
		slug:          slug,
		code:          h.PairCodeWorktree(slug),
		records:       h.PairRecordsSibling(slug),
		codeBranch:    branch,
		recordsBranch: fabriclayout.RecordsBranchName(branch),
	}
}

// syncGit runs git in dir and returns its trimmed output, failing the test when git fails.
func syncGit(t testing.TB, dir string, args ...string) string {
	t.Helper()
	out, err := gitexec.Run(gitArgsFor(dir, args), dir)
	if err != nil {
		t.Fatalf("git %s in %s: %v", strings.Join(args, " "), dir, err)
	}
	return strings.TrimSpace(out)
}

// syncStatusLines returns the porcelain status lines of the checkout at dir.
func syncStatusLines(t *testing.T, dir string) []string {
	t.Helper()
	out, err := gitexec.Run([]string{"status", "--porcelain"}, dir)
	if err != nil {
		t.Fatalf("git status in %s: %v", dir, err)
	}
	return strings.Split(strings.TrimRight(out, "\n"), "\n")
}

// syncWrite writes content at path, making its directory first.
func syncWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("make the directory of %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// syncIsAncestor reports whether ancestor is reachable from descendant in the repository at dir.
func syncIsAncestor(dir, ancestor, descendant string) bool {
	reachable, err := repoAt(dir).IsAncestor(ancestor, descendant)
	return err == nil && reachable
}

// syncForceOrigin force-pushes branch of the bare repository bare back to resetTo, from a clone of its own.
// A non-empty rel then commits content at rel on top first, so the new history diverges from the old one.
// It returns the branch's new tip.
func syncForceOrigin(t *testing.T, bare, branch, resetTo, rel, content string) string {
	t.Helper()
	clone := filepath.Join(t.TempDir(), "clone")
	syncGit(t, filepath.Dir(clone), "clone", "--quiet", "--branch", branch, bare, clone)
	syncGit(t, clone, "reset", "--quiet", "--hard", resetTo)
	if rel != "" {
		syncWrite(t, filepath.Join(clone, rel), content)
		syncGit(t, clone, "add", rel)
		syncGit(t, clone, "-c", "user.name=Other", "-c", "user.email=other@example.com", "commit", "--quiet", "-m", "rewritten history")
	}
	syncGit(t, clone, "push", "--quiet", "--force", "origin", branch)
	return refAt(t, clone, "HEAD")
}

// commitFromOtherMachine commits content at rel on branch of the bare repository bare, as another machine does.
// It returns the branch's new tip.
func commitFromOtherMachine(t *testing.T, bare, branch, rel, content string) string {
	t.Helper()
	return gitkit.CommitOnBare(t, bare, branch, rel, content, "other machine")
}

// requireSyncTip fails the test unless ref names want in the repository at repo.
func requireSyncTip(t *testing.T, repo, ref, want string) {
	t.Helper()
	if got := refAt(t, repo, ref); got != want {
		t.Errorf("%s in %s = %s; want %s", ref, repo, got, want)
	}
}

// requireSyncMessageTrailer fails the test unless the message of the commit at rev in dir holds the line want.
func requireSyncMessageTrailer(t *testing.T, dir, rev, want string) {
	t.Helper()
	message := syncGit(t, dir, "log", "-1", "--format=%B", rev)
	if !slices.Contains(strings.Split(message, "\n"), want) {
		t.Errorf("message of %s in %s = %q; want a line %q", rev, dir, message, want)
	}
}

// syncPushOptions returns push options that wait out no backoff and mail no failure.
func syncPushOptions() fabricengine.SyncOptions {
	return fabricengine.SyncOptions{
		BackoffSleep: func(time.Duration) {},
		Notifier:     func(string, fabriclayout.PushNotice) (bool, error) { return false, nil },
	}
}

// syncPush pushes the pair p through PushPairAnchored.
func syncPush(t *testing.T, p syncPair) (fabriclayout.PushResult, error) {
	t.Helper()
	return syncPushWith(t, p, fabriclayout.PairPush{LockWait: fabriclayout.LockWaitUnbounded})
}

// syncPushWith pushes the pair p through PushPairAnchored with the given push settings.
func syncPushWith(t *testing.T, p syncPair, push fabriclayout.PairPush) (fabriclayout.PushResult, error) {
	t.Helper()
	return traced(t, "PushPairAnchored", func() (fabriclayout.PushResult, error) {
		return fabricengine.PushPairAnchored(p.location, syncPushOptions(), push)
	})
}

// requireSyncPushFailure fails the test unless err is a *PushFailedError of repo and class.
// The hub must hold that failure as its only record, and requireSyncPushFailure returns the error.
func requireSyncPushFailure(t *testing.T, p syncPair, err error, repo string, class fabriclayout.PushFailureClass) *fabricengine.PushFailedError {
	t.Helper()
	var failed *fabricengine.PushFailedError
	if !errors.As(err, &failed) {
		t.Fatalf("push error = %v; want a *PushFailedError of class %s", err, class)
	}
	if failed.Record.Repo != repo || failed.Record.Class != class {
		t.Errorf("push failure = %s of class %s; want %s of class %s", failed.Record.Repo, failed.Record.Class, repo, class)
	}
	records, listErr := fabricengine.ListFailedPushes(p.hub.Location.HubPath)
	if listErr != nil || len(records) != 1 || records[0].Repo != repo || records[0].Class != class {
		t.Errorf("ListFailedPushes() = %+v, %v; want the one %s record of class %s", records, listErr, repo, class)
	}
	return failed
}

func TestPull_FastForwardsBothSidesAndHandlesARewrittenOrigin(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	t.Run("PairFastForwardsBothSidesThenRefusesARewoundBranch", func(t *testing.T) {
		t.Parallel()
		p := newSyncPair(t)
		f, err := fabricengine.Open(p.location)
		if err != nil {
			t.Fatalf("Open() error = %v", err)
		}
		codeOrigin := gitkit.CommitOnBare(t, p.hub.CodeBare, p.codeBranch, "from-origin.txt", "origin\n", "origin code")
		recordsOrigin := gitkit.CommitOnBare(t, p.hub.RecordsBare, p.recordsBranch, "from-origin.md", "origin\n",
			"origin records\n\n"+fabriclayout.WarpSHATrailerKey+": "+codeOrigin)

		res, err := traced(t, "Pull", func() (fabriclayout.PullResult, error) { return f.Pull(fabricengine.SyncOptions{}) })
		if err != nil {
			t.Fatalf("Pull() error = %v", err)
		}

		requireSyncTip(t, p.code, "HEAD", codeOrigin)
		requireSyncTip(t, p.records, "HEAD", recordsOrigin)
		requireStands(t, filepath.Join(p.code, "from-origin.txt"), true)
		requireStands(t, filepath.Join(p.records, "from-origin.md"), true)
		if !res.WeftPulled || !res.WarpFetched || !res.WarpAdvanced || res.NewWarpHEAD != codeOrigin || res.RewriteDetected {
			t.Errorf("Pull() = %+v; want both sides advanced to origin with no rewrite detected, warp at %s", res, codeOrigin)
		}
		requireMutations(t, "Pull", res.Mutations,
			fabriclayout.Mutation{Kind: fabriclayout.KindRepoAdvanced, Target: p.slug},
			fabriclayout.Mutation{Kind: fabriclayout.KindRepoAdvanced, Target: p.slug + "-weft"},
		)
		requireNoRecordsChange(t, f, codeOrigin)

		first := commitFile(t, p.code, "one.txt", "one\n")
		second := commitFile(t, p.code, "two.txt", "two\n")
		syncGit(t, p.code, "push", "origin", p.codeBranch)
		syncForceOrigin(t, p.hub.CodeBare, p.codeBranch, codeOrigin, "", "")
		recordsBefore := refAt(t, p.records, "HEAD")

		_, err = traced(t, "Pull", func() (fabriclayout.PullResult, error) { return f.Pull(fabricengine.SyncOptions{}) })
		if !errors.Is(err, fabricengine.ErrWarpRewound) {
			t.Fatalf("Pull() over a rewound branch error = %v; want one wrapping ErrWarpRewound", err)
		}
		for _, dropped := range []string{first, second} {
			if !strings.Contains(err.Error(), dropped) {
				t.Errorf("Pull() error = %q; want it to name the dropped commit %s", err, dropped)
			}
		}
		requireSyncTip(t, p.code, "HEAD", second)
		requireSyncTip(t, p.records, "HEAD", recordsBefore)
		requireSyncTip(t, p.hub.CodeBare, "refs/heads/"+p.codeBranch, codeOrigin)

		syncGit(t, p.code, "push", "origin", p.codeBranch)
		commitFromOtherMachine(t, p.hub.CodeBare, p.codeBranch, "ahead.txt", "ahead\n")
		var meanwhile string
		fabricengine.BeforeCodeMoveForTest(t, p.code, func() { meanwhile = commitFile(t, p.code, "meanwhile.txt", "meanwhile\n") })
		err = tracedErr(t, "Pull", func() error { _, err := f.Pull(fabricengine.SyncOptions{}); return err })
		if err == nil || meanwhile == "" {
			t.Errorf("Pull() over a commit %q made before its move error = %v; want a refusal", meanwhile, err)
		}
		requireSyncTip(t, p.code, "HEAD", meanwhile)
	})

	t.Run("PrimeReanchorsOnARewrittenOriginAndRefusesOverUnpushedWork", func(t *testing.T) {
		t.Parallel()
		h := newBroadHub(t)
		l := h.Location
		prime, records := h.PrimeWorktree(), h.PrimeRecords()
		branch := headBranch(t, prime)
		f, err := fabricengine.Open(l)
		if err != nil {
			t.Fatalf("Open() error = %v", err)
		}
		commitBoth := func(name string) fabriclayout.CommitResult {
			syncWrite(t, filepath.Join(prime, name+".txt"), name+"\n")
			syncWrite(t, filepath.Join(records, "_lym", name+".md"), name+"\n")
			res, err := traced(t, "Commit", func() (fabriclayout.CommitResult, error) {
				return f.Commit([]string{name + ".txt", "_lym/" + name + ".md"}, "commit "+name, nil, fabricengine.SyncOptions{})
			})
			if err != nil || !res.WarpCommitted || !res.WeftCommitted {
				t.Fatalf("Commit(%s) = %+v, %v; want both sides committed", name, res, err)
			}
			return res
		}
		kept := commitBoth("kept")
		commitBoth("dropped")
		syncGit(t, prime, "push", "origin", branch)

		newTip := syncForceOrigin(t, h.CodeBare, branch, kept.WarpSHA, "rewritten.txt", "rewritten\n")

		// A half-made records move refuses the pull before the code side moves.
		// A second pull over an already reset code side would re-anchor nothing.
		codeBefore := refAt(t, prime, "HEAD")
		mark := "set-aside/half-move/" + headBranch(t, records) + "/" + refAt(t, records, "HEAD")[:fabriclayout.ArchiveTagSHALen]
		syncGit(t, records, "tag", mark, "HEAD~1")
		syncWrite(t, filepath.Join(records, "_lym", "dropped.md"), "half\n")
		if _, err := f.Pull(fabricengine.SyncOptions{}); err == nil || !strings.Contains(err.Error(), mark) {
			t.Errorf("Pull() over a half-moved records file error = %v; want one naming the tag %s", err, mark)
		}
		requireSyncTip(t, prime, "HEAD", codeBefore)
		syncGit(t, records, "restore", "--", "_lym/dropped.md")

		var meanwhile string
		fabricengine.BeforeCodeMoveForTest(t, prime, func() { meanwhile = commitFile(t, prime, "meanwhile.txt", "meanwhile\n") })
		if _, err := f.Pull(fabricengine.SyncOptions{}); err == nil || meanwhile == "" {
			t.Errorf("Pull() over a rewritten origin and a commit %q made before its reset error = %v; want a refusal", meanwhile, err)
		}
		requireSyncTip(t, prime, "HEAD", meanwhile)
		syncGit(t, prime, "reset", "--quiet", "--hard", codeBefore)
		// The record names no start time, so the pull takes its owner for another live process and not for its own.
		release := holdParentLock(t, h, branch, "another-run", os.Getpid())
		if _, err := f.Pull(fabricengine.SyncOptions{}); err == nil || !strings.Contains(err.Error(), "another-run") {
			t.Errorf("Pull() over a rewritten origin under another run's parent lock error = %v; want one naming the holder", err)
		}
		requireSyncTip(t, prime, "HEAD", codeBefore)
		release()

		res, err := traced(t, "Pull", func() (fabriclayout.PullResult, error) { return f.Pull(fabricengine.SyncOptions{}) })
		if err != nil {
			t.Fatalf("Pull() over a rewritten origin error = %v", err)
		}

		if !res.RewriteDetected || !res.Reconciled || !res.WarpAdvanced || res.NewWarpHEAD != newTip {
			t.Errorf("Pull() = %+v; want a detected rewrite, reconciled and advanced to %s", res, newTip)
		}
		requireSyncTip(t, prime, "HEAD", newTip)
		requireSyncTip(t, records, "HEAD", res.ReanchorWeftSHA)
		requireSyncMessageTrailer(t, records, "HEAD", fabriclayout.WarpSHATrailerKey+": "+newTip)
		requireStands(t, filepath.Join(prime, "kept.txt"), true)
		requireStands(t, filepath.Join(prime, "rewritten.txt"), true)
		requireStands(t, filepath.Join(prime, "dropped.txt"), false)
		requireMutations(t, "Pull", res.Mutations, fabriclayout.Mutation{Kind: fabriclayout.KindRepoAdvanced})

		unpushed := commitFile(t, prime, "unpushed.txt", "unpushed\n")
		rewrittenAgain := syncForceOrigin(t, h.CodeBare, branch, kept.WarpSHA, "rewritten-again.txt", "again\n")
		recordsBefore := refAt(t, records, "HEAD")

		_, err = traced(t, "Pull", func() (fabriclayout.PullResult, error) { return f.Pull(fabricengine.SyncOptions{}) })
		if !errors.Is(err, fabricengine.ErrWarpDivergedUnpushed) {
			t.Fatalf("Pull() over a rewrite and an unpushed commit error = %v; want one wrapping ErrWarpDivergedUnpushed", err)
		}
		requireSyncTip(t, prime, "HEAD", unpushed)
		requireSyncTip(t, records, "HEAD", recordsBefore)
		requireSyncTip(t, h.CodeBare, "refs/heads/"+branch, rewrittenAgain)
	})
}

// endedLedgerFile is the Bolt file endedLedger reads its runs from.
const endedLedgerFile = "ended-runs.txt"

// endedLedger is a run ledger whose file names one ended run a line, as a slug or as slug@<RFC 3339 created stamp>.
type endedLedger struct{}

// Name returns the replayer's registry name.
func (endedLedger) Name() string { return "broad-ended-ledger" }

// Claims reports whether path is the ledger file.
func (endedLedger) Claims(path string) bool { return path == endedLedgerFile }

// Apply writes nothing and returns the zero result.
func (endedLedger) Apply(fabriclayout.ReplayRequest) (fabriclayout.ReplayResult, error) {
	return fabriclayout.ReplayResult{}, nil
}

// File returns the ledger file's name.
func (endedLedger) File() string { return endedLedgerFile }

// Runs returns the runs data names, each of them ended, with Created set for one named with a stamp.
func (endedLedger) Runs(data []byte) ([]fabriclayout.LedgerRun, error) {
	var runs []fabriclayout.LedgerRun
	for _, field := range strings.Fields(string(data)) {
		slug, stamp, stamped := strings.Cut(field, "@")
		run := fabriclayout.LedgerRun{Slug: slug, Ended: true}
		if stamped {
			created, err := time.Parse(time.RFC3339, stamp)
			if err != nil {
				return nil, fmt.Errorf("parse the created stamp of %s: %w", slug, err)
			}
			run.Created = created
		}
		runs = append(runs, run)
	}
	return runs, nil
}

// CommitRuns returns the slugs whose line one version of the file holds and the other lacks.
func (endedLedger) CommitRuns(before, after []byte, _ []string) ([]string, error) {
	old, updated := strings.Fields(string(before)), strings.Fields(string(after))
	var changed []string
	for _, field := range slices.Concat(old, updated) {
		if slices.Contains(old, field) != slices.Contains(updated, field) {
			slug, _, _ := strings.Cut(field, "@")
			changed = append(changed, slug)
		}
	}
	return changed, nil
}

// pushPairVerb names the child verb that pushes the pair of a code worktree.
const pushPairVerb = "push-pair"

// init registers the child verb that pushes the pair of a code worktree.
func init() {
	hubforge.RegisterKilledVerb(pushPairVerb, func(worktree string) error {
		fabricengine.RegisterBoltReplayer(endedLedger{})
		location, err := lymcwd.ResolveWorktree(worktree)
		if err != nil {
			return err
		}
		_, err = fabricengine.PushPairAnchored(location, syncPushOptions(), fabriclayout.PairPush{LockWait: fabriclayout.LockWaitUnbounded})
		return err
	})
}

func TestPushPairAnchored_LandsBothSidesAndClassifiesEachRejection(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	rows := []struct {
		name string
		run  func(t *testing.T, p syncPair)
	}{
		{"ReplaySetsAsideTheCommitOfARunOriginEnded", func(t *testing.T, p syncPair) {
			board := fabriclayout.BoltDir(p.hub.Location.HubPath)
			commitFile(t, board, endedLedgerFile, "ended-run\n")
			// The engine reads the ledger's history 64 commits a page, so the run's line lies on the third page.
			for i := range 130 {
				commitFile(t, board, endedLedgerFile, fmt.Sprintf("later-run-%d\n", i))
			}
			mustGit(board, "push", "--quiet", "origin", "HEAD")
			const endedRecord = "_lym/shed/ended-run/notes.md"
			aside := commitFile(t, p.records, endedRecord, "notes\n")
			commitFile(t, p.records, "local.md", "local\n")
			pushCommitToOrigin(t, p.hub.RecordsBare, p.recordsBranch)

			if _, err := syncPush(t, p); err != nil {
				t.Fatalf("PushPairAnchored() error = %v", err)
			}

			requireSyncTip(t, p.records, "refs/tags/set-aside/ended-run/"+aside[:12], aside)
			requireStands(t, filepath.Join(p.records, filepath.FromSlash(endedRecord)), false)
			requireStands(t, filepath.Join(p.records, "local.md"), true)
			requireSyncTip(t, p.hub.RecordsBare, "refs/heads/"+p.recordsBranch, refAt(t, p.records, "HEAD"))
		}},
		{"ReplayReadsNoLedgerHistoryBehindTheLocalBoardCommits", func(t *testing.T, p syncPair) {
			board := fabriclayout.BoltDir(p.hub.Location.HubPath)
			const staleRun = "stale@2026-01-02T03:04:05Z\n"
			commitFile(t, board, endedLedgerFile, staleRun)
			commitFile(t, board, endedLedgerFile, "other\n")
			mustGit(board, "push", "--quiet", "origin", "HEAD")
			// The unpushed commit stamps the run, so the walk has a floor at origin's tip.
			commitFile(t, board, endedLedgerFile, "other\n"+staleRun)
			const staleRecord = "_lym/shed/stale/notes.md"
			commitFile(t, p.records, staleRecord, "notes\n")
			pushCommitToOrigin(t, p.hub.RecordsBare, p.recordsBranch)

			if _, err := syncPush(t, p); err != nil {
				t.Fatalf("PushPairAnchored() error = %v", err)
			}

			requireNotSetAside := func(step, checkout string) {
				t.Helper()
				if tags := syncGit(t, checkout, "tag", "--list", "set-aside/stale/*"); tags != "" {
					t.Errorf("set-aside tags of stale after %s = %q; want none", step, tags)
				}
			}
			requireNotSetAside("the pair's push", p.records)
			requireStands(t, filepath.Join(p.records, filepath.FromSlash(staleRecord)), true)
			requireSyncTip(t, p.hub.RecordsBare, "refs/heads/"+p.recordsBranch, refAt(t, p.records, "HEAD"))

			// Pull on the pair and Push on the board each read their own floor, so both are driven too.
			f, err := fabricengine.Open(p.location)
			if err != nil {
				t.Fatalf("Open() error = %v", err)
			}
			const laterRecord = "_lym/shed/stale/later.md"
			commitFile(t, p.records, laterRecord, "later\n")
			syncForceOrigin(t, p.hub.RecordsBare, p.recordsBranch, "HEAD", "from-origin.md", "origin\n")
			if _, err := f.Pull(fabricengine.SyncOptions{}); err != nil {
				t.Fatalf("Pull() error = %v", err)
			}
			requireNotSetAside("the pair's pull", p.records)
			requireStands(t, filepath.Join(p.records, filepath.FromSlash(laterRecord)), true)

			boardBare, boardBranch := syncGit(t, board, "remote", "get-url", "origin"), headBranch(t, board)
			syncForceOrigin(t, boardBare, boardBranch, "HEAD", "from-origin.txt", "origin\n")
			syncGit(t, board, "fetch", "--quiet")

			// The test ledger's replay writes nothing, so the push needs a local commit of the run of its own.
			syncGit(t, board, "reset", "--quiet", "--hard", "@{upstream}")
			bolt := fabricengine.NewBolt(board)
			commitFile(t, board, endedLedgerFile, "other\n"+staleRun)
			syncForceOrigin(t, boardBare, boardBranch, "HEAD", "from-origin-again.txt", "origin\n")
			if _, err := bolt.Push(syncPushOptions()); err != nil {
				t.Fatalf("Bolt Push() error = %v", err)
			}
			requireNotSetAside("the board's push", board)
		}},
		{"ReplayStopsWhileOriginsBoardTipIsUnreadable", func(t *testing.T, p syncPair) {
			board := fabriclayout.BoltDir(p.hub.Location.HubPath)
			local := commitFile(t, p.records, "_lym/shed/ended-run/notes.md", "notes\n")
			pushCommitToOrigin(t, p.hub.RecordsBare, p.recordsBranch)
			originBefore := refAt(t, p.hub.RecordsBare, "refs/heads/"+p.recordsBranch)
			// The push's own fetch of the board still succeeds, and the upstream the branch names has no tracking ref.
			mustGit(board, "config", "branch."+syncGit(t, board, "rev-parse", "--abbrev-ref", "HEAD")+".merge", "refs/heads/absent")

			if _, err := syncPush(t, p); err == nil || !strings.Contains(err.Error(), "read origin's board tip") {
				t.Fatalf("PushPairAnchored() with origin's board tip unreadable error = %v; want the failed read of that tip", err)
			}

			requireSyncTip(t, p.records, "HEAD", local)
			requireSyncTip(t, p.hub.RecordsBare, "refs/heads/"+p.recordsBranch, originBefore)
		}},
		{"LandsBothSidesAndReplaysADivergedRecordsSide", func(t *testing.T, p syncPair) {
			codeTip := commitFile(t, p.code, "code.txt", "code\n")
			recordsTip := commitFile(t, p.records, "records.txt", "records\n")

			res, err := syncPush(t, p)
			if err != nil {
				t.Fatalf("PushPairAnchored() error = %v", err)
			}

			requireSyncTip(t, p.hub.CodeBare, "refs/heads/"+p.codeBranch, codeTip)
			requireSyncTip(t, p.hub.RecordsBare, "refs/heads/"+p.recordsBranch, recordsTip)
			requireMutations(t, "PushPairAnchored", res.Mutations,
				fabriclayout.Mutation{Kind: fabriclayout.KindBranchPushed, Target: p.recordsBranch},
				fabriclayout.Mutation{Kind: fabriclayout.KindBranchPushed, Target: p.codeBranch},
			)
			if listed, listErr := fabricengine.ListFailedPushes(p.hub.Location.HubPath); listErr != nil || len(listed) != 0 || res.CodePushSkipped != "" {
				t.Errorf("after a landing: failed pushes = %+v, %v and CodePushSkipped = %q; want none", listed, listErr, res.CodePushSkipped)
			}

			otherTip := commitFromOtherMachine(t, p.hub.RecordsBare, p.recordsBranch, "other.md", "other\n")
			commitFile(t, p.records, "local.md", "local\n")
			codeTip = commitFile(t, p.code, "code2.txt", "code two\n")
			if _, err := syncPush(t, p); err != nil {
				t.Fatalf("PushPairAnchored() over a diverged records side error = %v", err)
			}

			replayed := refAt(t, p.records, "HEAD")
			requireSyncTip(t, p.hub.RecordsBare, "refs/heads/"+p.recordsBranch, replayed)
			requireSyncTip(t, p.hub.CodeBare, "refs/heads/"+p.codeBranch, codeTip)
			if !syncIsAncestor(p.records, otherTip, replayed) {
				t.Errorf("records tip %s does not hold the other machine's commit %s", replayed, otherTip)
			}
			requireStands(t, filepath.Join(p.records, "other.md"), true)
			requireStands(t, filepath.Join(p.records, "local.md"), true)
		}},
		{"AProcessKilledInAReplayLeavesEveryLocalCommitOnARef", func(t *testing.T, p syncPair) {
			commitFromOtherMachine(t, p.hub.RecordsBare, p.recordsBranch, "other.md", "other\n")
			local := []string{"first.md", "second.md", "third.md"}
			for _, name := range local {
				commitFile(t, p.records, name, name+"\n")
			}

			hubforge.RunVerbKilledAtMove(t, execkit.Command(os.Args[0], "-test.run=^$"), pushPairVerb, p.code, p.recordsBranch)

			for _, name := range local {
				if got := syncGit(t, p.records, "log", "--all", "--format=%s", "--", name); got != "commit "+name {
					t.Errorf("commits of %s on a ref after the kill = %q; want the local commit", name, got)
				}
			}
			if _, err := syncPush(t, p); err != nil {
				t.Fatalf("PushPairAnchored() after the kill error = %v", err)
			}
			requireSyncTip(t, p.hub.RecordsBare, "refs/heads/"+p.recordsBranch, refAt(t, p.records, "HEAD"))
			for _, name := range append(local, "other.md") {
				requireStands(t, filepath.Join(p.records, name), true)
			}
		}},
		{"ReplayConflictIsNotFastForwardAndWithholdsTheCodeSide", func(t *testing.T, p syncPair) {
			codeBefore := refAt(t, p.hub.CodeBare, "refs/heads/"+p.codeBranch)
			otherTip := commitFromOtherMachine(t, p.hub.RecordsBare, p.recordsBranch, "shared.txt", "from origin\n")
			localTip := commitFile(t, p.records, "shared.txt", "from local\n")
			codeTip := commitFile(t, p.code, "code.txt", "code\n")

			_, err := syncPush(t, p)

			if !errors.Is(err, gitrepo.ErrPushRejected) || fabricengine.IsPushOwed(err) {
				t.Errorf("PushPairAnchored() error = %v; want a rejected push that is not owed", err)
			}
			failed := requireSyncPushFailure(t, p, err, fabriclayout.RepoRecords, fabriclayout.PushFailureNotFastForward)
			if !slices.Contains(failed.Record.Paths, "shared.txt") {
				t.Errorf("failure paths = %v; want the conflicting shared.txt", failed.Record.Paths)
			}
			requireSyncTip(t, p.hub.RecordsBare, "refs/heads/"+p.recordsBranch, otherTip)
			requireSyncTip(t, p.hub.CodeBare, "refs/heads/"+p.codeBranch, codeBefore)
			requireSyncTip(t, p.records, "HEAD", localTip)
			requireSyncTip(t, p.code, "HEAD", codeTip)
		}},
		{"CodeBranchOriginMovedIsNotFastForwardWhileTheRecordsSideLands", func(t *testing.T, p syncPair) {
			otherTip := commitFromOtherMachine(t, p.hub.CodeBare, p.codeBranch, "other.txt", "other\n")
			codeTip := commitFile(t, p.code, "code.txt", "code\n")
			recordsTip := commitFile(t, p.records, "records.txt", "records\n")

			_, err := syncPush(t, p)

			if !errors.Is(err, gitrepo.ErrPushRejected) || fabricengine.IsPushOwed(err) {
				t.Errorf("PushPairAnchored() error = %v; want a rejected push that is not owed", err)
			}
			requireSyncPushFailure(t, p, err, fabriclayout.RepoCode, fabriclayout.PushFailureNotFastForward)
			requireSyncTip(t, p.hub.CodeBare, "refs/heads/"+p.codeBranch, otherTip)
			requireSyncTip(t, p.hub.RecordsBare, "refs/heads/"+p.recordsBranch, recordsTip)
			requireSyncTip(t, p.code, "HEAD", codeTip)
		}},
		{"OriginDecliningThePushIsClassOtherAndKeepsTheLocalCommit", func(t *testing.T, p syncPair) {
			codeBefore := refAt(t, p.hub.CodeBare, "refs/heads/"+p.codeBranch)
			hook := filepath.Join(p.hub.CodeBare, "hooks", "pre-receive")
			syncWrite(t, hook, "#!/bin/sh\necho declined >&2\nexit 1\n")
			if err := os.Chmod(hook, 0o755); err != nil {
				t.Fatalf("make the pre-receive hook executable: %v", err)
			}
			codeTip := commitFile(t, p.code, "code.txt", "code\n")
			recordsTip := commitFile(t, p.records, "records.txt", "records\n")

			_, err := syncPush(t, p)

			if !errors.Is(err, gitrepo.ErrPushRejected) || fabricengine.IsPushOwed(err) {
				t.Errorf("PushPairAnchored() error = %v; want a rejected push that is not owed", err)
			}
			requireSyncPushFailure(t, p, err, fabriclayout.RepoCode, fabriclayout.PushFailureOther)
			requireSyncTip(t, p.hub.CodeBare, "refs/heads/"+p.codeBranch, codeBefore)
			requireSyncTip(t, p.hub.RecordsBare, "refs/heads/"+p.recordsBranch, recordsTip)
			requireSyncTip(t, p.code, "HEAD", codeTip)
		}},
		{"AuthRefusalOnOriginIsClassAuthAndKeepsTheLocalCommit", func(t *testing.T, p syncPair) {
			codeBefore := refAt(t, p.hub.CodeBare, "refs/heads/"+p.codeBranch)
			hook := filepath.Join(p.hub.CodeBare, "hooks", "pre-receive")
			syncWrite(t, hook, "#!/bin/sh\necho 'remote: Permission to acme/code.git denied to someone.' >&2\nexit 1\n")
			if err := os.Chmod(hook, 0o755); err != nil {
				t.Fatalf("make the pre-receive hook executable: %v", err)
			}
			codeTip := commitFile(t, p.code, "code.txt", "code\n")
			recordsTip := commitFile(t, p.records, "records.txt", "records\n")

			_, err := syncPush(t, p)

			if !errors.Is(err, gitrepo.ErrPushAuthRefused) {
				t.Errorf("PushPairAnchored() error = %v; want one wrapping ErrPushAuthRefused", err)
			}
			requireSyncPushFailure(t, p, err, fabriclayout.RepoCode, fabriclayout.PushFailureAuth)
			requireSyncTip(t, p.hub.CodeBare, "refs/heads/"+p.codeBranch, codeBefore)
			requireSyncTip(t, p.hub.RecordsBare, "refs/heads/"+p.recordsBranch, recordsTip)
			requireSyncTip(t, p.code, "HEAD", codeTip)
		}},
		{"UnreachableOriginIsTransportOwedAndKeepsBothSides", func(t *testing.T, p syncPair) {
			codeBefore := refAt(t, p.hub.CodeBare, "refs/heads/"+p.codeBranch)
			recordsBefore := refAt(t, p.hub.RecordsBare, "refs/heads/"+p.recordsBranch)
			codeTip := commitFile(t, p.code, "code.txt", "code\n")
			recordsTip := commitFile(t, p.records, "records.txt", "records\n")
			syncGit(t, p.records, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "no-such-remote.git"))

			_, err := syncPush(t, p)

			if !fabricengine.IsPushOwed(err) {
				t.Errorf("PushPairAnchored() error = %v; want an owed push", err)
			}
			requireSyncPushFailure(t, p, err, fabriclayout.RepoRecords, fabriclayout.PushFailureTransport)
			requireSyncTip(t, p.hub.CodeBare, "refs/heads/"+p.codeBranch, codeBefore)
			requireSyncTip(t, p.hub.RecordsBare, "refs/heads/"+p.recordsBranch, recordsBefore)
			requireSyncTip(t, p.code, "HEAD", codeTip)
			requireSyncTip(t, p.records, "HEAD", recordsTip)

			// A failure being recorded holds the record's lock, and would write a record cleared meanwhile back.
			recordLocks, err := filepath.Glob(filepath.Join(fabriclayout.HubScratchDir(p.hub.Path), lymdirs.FailedPushDirName, "*.lock"))
			if err != nil || len(recordLocks) != 1 {
				t.Fatalf("locks of the failed-push records = %v, %v; want one", recordLocks, err)
			}
			held, err := lock.AcquireWriteLock(recordLocks[0])
			if err != nil {
				t.Fatalf("take the record's lock: %v", err)
			}
			cleared := parkOnHeldLock(t, recordLocks[0], held.Release, func() error {
				return fabricengine.ClearPushFailure(p.hub.Path, fabriclayout.RepoRecords, p.recordsBranch)
			})
			if err := cleared(); err != nil {
				t.Errorf("ClearPushFailure() error = %v", err)
			}
			if left, err := fabricengine.ListFailedPushes(p.hub.Path); err != nil || len(left) != 0 {
				t.Errorf("ListFailedPushes() after the clear = %+v, %v; want none", left, err)
			}
		}},
		{"CodeBranchOriginRewoundIsHeldBack", func(t *testing.T, p syncPair) {
			originHead := refAt(t, p.hub.CodeBare, "refs/heads/"+p.codeBranch)
			dropped := commitFile(t, p.code, "pushed.txt", "pushed\n")
			syncGit(t, p.code, "push", "origin", p.codeBranch)
			syncGit(t, p.hub.CodeBare, "update-ref", "refs/heads/"+p.codeBranch, originHead)
			codeTip := commitFile(t, p.code, "after.txt", "after\n")

			_, err := syncPush(t, p)

			if fabricengine.IsPushOwed(err) {
				t.Errorf("PushPairAnchored() error = %v; want a push that is not owed", err)
			}
			failed := requireSyncPushFailure(t, p, err, fabriclayout.RepoCode, fabriclayout.PushFailureRewound)
			if failed.Record.OriginHead != originHead || !slices.Contains(failed.Record.Commits, dropped) {
				t.Errorf("failure record = %+v; want origin's head %s and the dropped commit %s", failed.Record, originHead, dropped)
			}
			requireSyncTip(t, p.hub.CodeBare, "refs/heads/"+p.codeBranch, originHead)
			requireSyncTip(t, p.code, "HEAD", codeTip)
		}},
		{"UnpushedSecretFileALaterCommitDeletesIsRefused", func(t *testing.T, p syncPair) {
			codeBefore := refAt(t, p.hub.CodeBare, "refs/heads/"+p.codeBranch)
			secret := commitFile(t, p.code, "config/.env", "TOKEN=x\n")
			syncGit(t, p.code, "rm", "--quiet", "config/.env")
			syncGit(t, p.code, "commit", "--quiet", "-m", "delete the secret")
			codeTip := refAt(t, p.code, "HEAD")

			_, err := syncPush(t, p)

			if fabricengine.IsPushOwed(err) || !errors.Is(err, fabricengine.ErrSecretFile) {
				t.Errorf("PushPairAnchored() error = %v; want ErrSecretFile and no owed push", err)
			}
			failed := requireSyncPushFailure(t, p, err, fabriclayout.RepoCode, fabriclayout.PushFailureSecretFile)
			if !slices.Equal(failed.Record.Commits, []string{secret}) || !strings.Contains(failed.Record.Error, "config/.env") {
				t.Errorf("failure record = %+v; want the commit %s and the file config/.env", failed.Record, secret)
			}
			if rescue, err := fabricengine.PushRescue(t.Context(), p.location, p.slug, fabriclayout.RepoCode, "", time.Now()); !errors.Is(err, fabricengine.ErrSecretFile) {
				t.Errorf("PushRescue() = %+v, %v; want ErrSecretFile", rescue, err)
			}
			requireSyncTip(t, p.hub.CodeBare, "refs/heads/"+p.codeBranch, codeBefore)
			requireSyncTip(t, p.code, "HEAD", codeTip)

			// Outside a hub a directory's name says nothing of what the checkout holds.
			outside := filepath.Join(t.TempDir(), "notes-weft")
			mustGit(p.hub.Path, "clone", "--quiet", p.hub.CodeBare, outside)
			commitFile(t, outside, "config/.env", "outside a hub\n")
			if _, err := fabricengine.HandPush(outside, []string{"origin", "HEAD:refs/heads/outside"}); !errors.Is(err, fabricengine.ErrSecretFile) {
				t.Errorf("HandPush() from %s error = %v; want ErrSecretFile", outside, err)
			}

			// A discard origin refuses must not tell the reader to push the withheld tag by hand.
			hook := filepath.Join(p.hub.CodeBare, "hooks", "pre-receive")
			syncWrite(t, hook, "#!/bin/sh\nexit 1\n")
			if err := os.Chmod(hook, 0o755); err != nil {
				t.Fatalf("make the pre-receive hook executable: %v", err)
			}
			job, err := json.Marshal(fabriccore.TeardownJob{
				Kind: fabriccore.TeardownKindDiscard, Slug: p.slug, Worktree: p.code, WarpBranch: p.codeBranch, TaskTip: codeTip,
			})
			if err != nil {
				t.Fatalf("marshal the job: %v", err)
			}
			if err := fabricengine.RunTeardownChild(p.hub.Location.HubPath, p.slug, true, 0, bytes.NewReader(job), io.Discard); err != nil {
				t.Fatalf("RunTeardownChild() error = %v", err)
			}
			pending, err := fabricengine.PendingTeardowns(p.hub.Location.HubPath)
			if err != nil || len(pending) != 1 || pending[0].WayForward == "" || strings.Contains(pending[0].WayForward, fabriclayout.HandPushVerb) {
				t.Errorf("PendingTeardowns() = %+v, %v; want one whose way forward names no hand push", pending, err)
			}
			if err := os.Remove(hook); err != nil {
				t.Fatalf("remove the pre-receive hook: %v", err)
			}

			// The first discard archives the branch's tip, and the second pushes the archive tags left on this machine.
			syncGit(t, p.code, "checkout", "--quiet", "--detach")
			cfg, err := fabricengine.LoadConfig(fabricengine.ConfigDirs(p.location))
			if err != nil {
				t.Fatalf("LoadConfig() error = %v", err)
			}
			for _, step := range []string{"the discard", "the second discard"} {
				if _, err := fabricengine.NewTopology(cfg).DiscardTaskBranch(p.location, p.slug, ""); err != nil {
					t.Fatalf("DiscardTaskBranch() in %s error = %v", step, err)
				}
				if strings.Contains(syncGit(t, p.hub.CodeBare, "log", "--all", "--format=%H"), secret) {
					t.Errorf("origin holds the commit %s with the secret file after %s", secret, step)
				}
			}
		}},
		{"SecretTextIsRefusedUntilTheHubListsItsFingerprint", func(t *testing.T, p syncPair) {
			// Put together at run time, so that this file holds no text of a secret's form.
			token := "ghp_" + "aB3dE5fG7hJ9kL1mN2pQ4rS6tU8vW0xY1zA2"
			recordsRef := "refs/heads/" + p.recordsBranch
			recordsBefore := refAt(t, p.hub.RecordsBare, recordsRef)
			secret := commitFile(t, p.records, "notes/log.txt", "first\n"+token+"\n")

			_, pushErr := syncPush(t, p)
			failed := requireSyncPushFailure(t, p, pushErr, fabriclayout.RepoRecords, fabriclayout.PushFailureSecretFile)
			if !slices.Equal(failed.Record.Commits, []string{secret}) {
				t.Errorf("failure record's commits = %v; want %s", failed.Record.Commits, secret)
			}
			_, rescueErr := fabricengine.PushRescue(t.Context(), p.location, p.slug, fabriclayout.RepoRecords, "", time.Now())
			_, handErr := fabricengine.HandPush(p.records, []string{"origin", p.recordsBranch})
			for name, err := range map[string]error{"PushPairAnchored": pushErr, "PushRescue": rescueErr, "HandPush": handErr} {
				if !errors.Is(err, fabricengine.ErrSecretFile) {
					t.Errorf("%s() error = %v; want ErrSecretFile", name, err)
					continue
				}
				if text := err.Error(); !strings.Contains(text, secret) || !strings.Contains(text, "GitHub token at notes/log.txt:2") || strings.Contains(text, token) {
					t.Errorf("%s() error = %q; want the commit, form, file and line, and never the secret", name, text)
				}
			}
			requireSyncTip(t, p.hub.RecordsBare, recordsRef, recordsBefore)

			config := configengine.ConfigFile(fabriclayout.BoltDir(p.hub.Location.HubPath), "fabric")
			syncWrite(t, config, "secret_fixtures: "+secretform.Find(token)[0].Fingerprint+"\n")
			pushed, err := fabricengine.HandPush(p.records, []string{"origin", p.recordsBranch})
			if want := []string{recordsRef + ":" + recordsRef}; err != nil || !slices.Equal(pushed, want) {
				t.Errorf("HandPush() of a listed fixture = %v, %v; want %v", pushed, err, want)
			}
			requireSyncTip(t, p.hub.RecordsBare, recordsRef, secret)
			codeTip := commitFile(t, p.code, "fixture.txt", token+"\n")
			if _, err := syncPush(t, p); err != nil {
				t.Errorf("PushPairAnchored() of a listed fixture error = %v; want nil", err)
			}
			requireSyncTip(t, p.hub.CodeBare, "refs/heads/"+p.codeBranch, codeTip)

			// A key put between an unchanged header and footer is found, though the commit adds its body alone.
			header, footer := "-----BEGIN "+"PRIVATE KEY-----\n", "\n-----END "+"PRIVATE KEY-----\n"
			commitFile(t, p.code, "notes/key.txt", header+strings.Repeat("x", 64)+footer)
			commitFile(t, p.code, "notes/key.txt", header+"MIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcwggSjAgEAAoIBAQC7VJTUt9Us8cKj"+footer)
			_, keyErr := syncPush(t, p)
			if !errors.Is(keyErr, fabricengine.ErrSecretFile) || !strings.Contains(keyErr.Error(), "private key at notes/key.txt:1") {
				t.Errorf("PushPairAnchored() of a key under an old header error = %v; want ErrSecretFile naming it", keyErr)
			}
			requireSyncTip(t, p.hub.CodeBare, "refs/heads/"+p.codeBranch, codeTip)
		}},
		{"ARetryChecksTheTipItSends", func(t *testing.T, p syncPair) {
			codeBefore := refAt(t, p.hub.CodeBare, "refs/heads/"+p.codeBranch)
			// The hook commits a secret file between the first push, which it declines, and the retry.
			hook := filepath.Join(p.hub.CodeBare, "hooks", "pre-receive")
			syncWrite(t, hook, "#!/bin/sh\nunset $(git rev-parse --local-env-vars) GIT_QUARANTINE_PATH\n"+
				"cd '"+p.code+"'\ntest -f .env && exit 0\n"+
				"echo TOKEN=x > .env\ngit add -f .env\ngit commit --quiet -m secret\nexit 1\n")
			if err := os.Chmod(hook, 0o755); err != nil {
				t.Fatalf("make the pre-receive hook executable: %v", err)
			}
			commitFile(t, p.code, "code.txt", "code\n")

			_, err := syncPush(t, p)

			if !errors.Is(err, fabricengine.ErrSecretFile) {
				t.Errorf("PushPairAnchored() error = %v; want one wrapping ErrSecretFile", err)
			}
			requireSyncPushFailure(t, p, err, fabriclayout.RepoCode, fabriclayout.PushFailureSecretFile)
			requireSyncTip(t, p.hub.CodeBare, "refs/heads/"+p.codeBranch, codeBefore)
		}},
		{"ARecordsRetryChecksTheTipItSends", func(t *testing.T, p syncPair) {
			recordsBefore := refAt(t, p.hub.RecordsBare, "refs/heads/"+p.recordsBranch)
			// Put together at run time, so that this file holds no text of a secret's form.
			token := "ghp_" + "aB3dE5fG7hJ9kL1mN2pQ4rS6tU8vW0xY1zA2"
			// The hook commits a secret text between the first push, which it declines, and the retry.
			hook := filepath.Join(p.hub.RecordsBare, "hooks", "pre-receive")
			syncWrite(t, hook, "#!/bin/sh\nunset $(git rev-parse --local-env-vars) GIT_QUARANTINE_PATH\n"+
				"cd '"+p.records+"'\ntest -f log.txt && exit 0\n"+
				"echo "+token+" > log.txt\ngit add log.txt\ngit commit --quiet -m secret\nexit 1\n")
			if err := os.Chmod(hook, 0o755); err != nil {
				t.Fatalf("make the pre-receive hook executable: %v", err)
			}
			commitFile(t, p.records, "records.txt", "records\n")

			_, err := syncPush(t, p)

			if !errors.Is(err, fabricengine.ErrSecretFile) {
				t.Errorf("PushPairAnchored() error = %v; want one wrapping ErrSecretFile", err)
			}
			requireSyncPushFailure(t, p, err, fabriclayout.RepoRecords, fabriclayout.PushFailureSecretFile)
			requireSyncTip(t, p.hub.RecordsBare, "refs/heads/"+p.recordsBranch, recordsBefore)
		}},
		{"ACommitMadeBetweenTheCheckAndThePushStaysLocal", func(t *testing.T, p syncPair) {
			checked := commitFile(t, p.code, "code.txt", "code\n")
			// The first push cannot reach origin, so the same checked commit is sent again after the wait.
			syncGit(t, p.code, "remote", "set-url", "--push", "origin", filepath.Join(t.TempDir(), "no-such-remote.git"))
			var unchecked string
			opts := syncPushOptions()
			opts.BackoffSleep = func(time.Duration) {
				if unchecked == "" {
					unchecked = commitFile(t, p.code, "config/.env", "TOKEN=x\n")
					syncGit(t, p.code, "remote", "set-url", "--push", "origin", p.hub.CodeBare)
				}
			}

			_, err := fabricengine.PushPairAnchored(p.location, opts, fabriclayout.PairPush{LockWait: fabriclayout.LockWaitUnbounded})

			if err != nil || unchecked == "" {
				t.Errorf("PushPairAnchored() error = %v with the commit %q made meanwhile; want nil and a commit", err, unchecked)
			}
			requireSyncTip(t, p.hub.CodeBare, "refs/heads/"+p.codeBranch, checked)
			requireSyncTip(t, p.code, "HEAD", unchecked)
		}},
		{"ADetachedCodeCheckoutSendsNothing", func(t *testing.T, p syncPair) {
			codeBefore := refAt(t, p.hub.CodeBare, "refs/heads/"+p.codeBranch)
			syncGit(t, p.code, "checkout", "--quiet", "--detach")
			commitFile(t, p.code, "code.txt", "code\n")

			_, err := syncPush(t, p)

			if err == nil || !strings.Contains(err.Error(), "HEAD is detached") {
				t.Errorf("PushPairAnchored() error = %v; want one naming the detached HEAD", err)
			}
			requireSyncTip(t, p.hub.CodeBare, "refs/heads/"+p.codeBranch, codeBefore)
		}},
		{"RecordsSideOverAnUncommittedChangeIsDeferredAndOwed", func(t *testing.T, p syncPair) {
			codeBefore := refAt(t, p.hub.CodeBare, "refs/heads/"+p.codeBranch)
			commitFile(t, p.code, "code.txt", "code\n")
			localTip := commitFile(t, p.records, "records.txt", "committed\n")
			otherTip := commitFromOtherMachine(t, p.hub.RecordsBare, p.recordsBranch, "other.md", "other\n")
			syncWrite(t, filepath.Join(p.records, "records.txt"), "uncommitted\n")

			_, err := syncPush(t, p)

			if !fabricengine.IsPushOwed(err) {
				t.Errorf("PushPairAnchored() error = %v; want an owed push", err)
			}
			failed := requireSyncPushFailure(t, p, err, fabriclayout.RepoRecords, fabriclayout.PushFailureDeferred)
			if !strings.Contains(failed.Record.Error, "uncommitted changes") {
				t.Errorf("deferred record error = %q; want it to name the uncommitted changes", failed.Record.Error)
			}
			requireSyncTip(t, p.hub.RecordsBare, "refs/heads/"+p.recordsBranch, otherTip)
			requireSyncTip(t, p.hub.CodeBare, "refs/heads/"+p.codeBranch, codeBefore)
			requireSyncTip(t, p.records, "HEAD", localTip)
			if got, err := os.ReadFile(filepath.Join(p.records, "records.txt")); err != nil || string(got) != "uncommitted\n" {
				t.Errorf("records.txt = %q, %v; want the uncommitted change kept", got, err)
			}
		}},
		{"HeldTeardownLockIsTeardownLockAndOwed", func(t *testing.T, p syncPair) {
			codeBefore := refAt(t, p.hub.CodeBare, "refs/heads/"+p.codeBranch)
			recordsBefore := refAt(t, p.hub.RecordsBare, "refs/heads/"+p.recordsBranch)
			codeTip := commitFile(t, p.code, "code.txt", "code\n")
			recordsTip := commitFile(t, p.records, "records.txt", "records\n")
			lockPath := fabriclayout.TeardownLockPath(p.hub.Location.HubPath, p.slug)
			if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
				t.Fatalf("make the directory of %s: %v", lockPath, err)
			}
			fileLock, err := lock.AcquireWriteLock(lockPath)
			if err != nil {
				t.Fatalf("hold %s: %v", lockPath, err)
			}

			_, err = syncPushWith(t, p, fabriclayout.PairPush{LockWait: fabriclayout.LockWaitUnbounded, TeardownWait: 20 * time.Millisecond})

			if releaseErr := fileLock.Release(); releaseErr != nil {
				t.Fatalf("release %s: %v", lockPath, releaseErr)
			}
			if !fabricengine.IsPushOwed(err) || !errors.Is(err, fabricengine.ErrPairPushRunning) {
				t.Errorf("PushPairAnchored() error = %v; want an owed push wrapping ErrPairPushRunning", err)
			}
			requireSyncPushFailure(t, p, err, fabriclayout.RepoRecords, fabriclayout.PushFailureTeardownLock)
			requireSyncTip(t, p.hub.CodeBare, "refs/heads/"+p.codeBranch, codeBefore)
			requireSyncTip(t, p.hub.RecordsBare, "refs/heads/"+p.recordsBranch, recordsBefore)
			requireSyncTip(t, p.code, "HEAD", codeTip)
			requireSyncTip(t, p.records, "HEAD", recordsTip)
		}},
		{"RecordsBranchWithAnotherAnchorOnOriginIsAnchorChange", func(t *testing.T, p syncPair) {
			codeBefore := refAt(t, p.hub.CodeBare, "refs/heads/"+p.codeBranch)
			otherTip := gitkit.CommitOnBare(t, p.hub.RecordsBare, p.recordsBranch, lymcwd.AnchorFileName, "elsewhere\n", "other anchor")
			codeTip := commitFile(t, p.code, "code.txt", "code\n")
			recordsTip := commitFile(t, p.records, "records.txt", "records\n")

			_, err := syncPush(t, p)

			if fabricengine.IsPushOwed(err) {
				t.Errorf("PushPairAnchored() error = %v; want a push that is not owed", err)
			}
			requireSyncPushFailure(t, p, err, fabriclayout.RepoRecords, fabriclayout.PushFailureAnchorChange)
			requireSyncTip(t, p.hub.RecordsBare, "refs/heads/"+p.recordsBranch, otherTip)
			requireSyncTip(t, p.hub.CodeBare, "refs/heads/"+p.codeBranch, codeBefore)
			requireSyncTip(t, p.code, "HEAD", codeTip)
			requireSyncTip(t, p.records, "HEAD", recordsTip)
		}},
	}
	// Each row's hub is copied before the replayer is registered, which every verb in the process then reads.
	pairs := make([]syncPair, len(rows))
	for i := range rows {
		pairs[i] = newSyncPair(t)
	}
	t.Cleanup(fabricengine.RegisterBoltReplayer(endedLedger{}))
	for i, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			row.run(t, pairs[i])
		})
	}
}

func TestCommit_CommitsOnlyTheNamedPathsAndRecordsEachCommit(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	p := newSyncPair(t)
	slug := p.slug
	f, err := fabricengine.Open(p.location)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	commit := func(files ...string) (fabriclayout.CommitResult, error) {
		return traced(t, "Commit", func() (fabriclayout.CommitResult, error) {
			return f.Commit(files, "commit "+strings.Join(files, " "), nil, fabricengine.SyncOptions{})
		})
	}
	changedBy := func(dir string) []string {
		return strings.Fields(syncGit(t, dir, "show", "--name-only", "--format=", "HEAD"))
	}
	requireDirty := func(dir string, want ...string) {
		t.Helper()
		lines := syncStatusLines(t, dir)
		for _, line := range want {
			if !slices.Contains(lines, line) {
				t.Errorf("status of %s = %q; want a line %q", dir, lines, line)
			}
		}
	}
	recordsLym := filepath.Join(p.records, "_lym")
	commitFile(t, p.code, "tracked.txt", "v1\n")
	commitFile(t, p.records, "_lym/tracked.md", "v1\n")
	syncWrite(t, filepath.Join(p.code, "tracked.txt"), "v2\n")
	syncWrite(t, filepath.Join(p.code, "wanted.txt"), "wanted\n")
	syncWrite(t, filepath.Join(p.code, "stray.txt"), "stray\n")
	syncWrite(t, filepath.Join(recordsLym, "tracked.md"), "v2\n")
	syncWrite(t, filepath.Join(recordsLym, "wanted.md"), "wanted\n")
	syncWrite(t, filepath.Join(recordsLym, "stray.md"), "stray\n")
	originBefore := [2]string{refAt(t, p.hub.CodeBare, "refs/heads/"+p.codeBranch), refAt(t, p.hub.RecordsBare, "refs/heads/"+p.recordsBranch)}

	res, err := commit("wanted.txt", "_lym/wanted.md")
	if err != nil {
		t.Fatalf("Commit(wanted) error = %v", err)
	}
	if !res.WarpCommitted || !res.WeftCommitted || res.WarpSHA != refAt(t, p.code, "HEAD") || res.WeftSHA != refAt(t, p.records, "HEAD") {
		t.Errorf("Commit(wanted) = %+v; want both sides committed at the heads", res)
	}
	if got := changedBy(p.code); !slices.Equal(got, []string{"wanted.txt"}) {
		t.Errorf("code commit changed %v; want only wanted.txt", got)
	}
	if got := changedBy(p.records); !slices.Equal(got, []string{"_lym/wanted.md"}) {
		t.Errorf("records commit changed %v; want only _lym/wanted.md", got)
	}
	requireDirty(p.code, " M tracked.txt", "?? stray.txt")
	requireDirty(p.records, " M _lym/tracked.md", "?? _lym/stray.md")
	requireSyncMessageTrailer(t, p.records, "HEAD", fabriclayout.WarpSHATrailerKey+": "+res.WarpSHA)
	requireNoRecordsChange(t, f, res.WarpSHA)
	requireMutations(t, "Commit", res.Mutations,
		fabriclayout.Mutation{Kind: fabriclayout.KindCommitCreated, Target: slug},
		fabriclayout.Mutation{Kind: fabriclayout.KindCommitCreated, Target: slug + "-weft"},
	)

	warpHead := refAt(t, p.code, "HEAD")
	res, err = commit("_lym/tracked.md")
	if err != nil || res.WarpCommitted || res.WarpSHA != "" || !res.WeftCommitted {
		t.Fatalf("Commit(records only) = %+v, %v; want the records side alone", res, err)
	}
	requireSyncTip(t, p.code, "HEAD", warpHead)
	if got := changedBy(p.records); !slices.Equal(got, []string{"_lym/tracked.md"}) {
		t.Errorf("records commit changed %v; want only _lym/tracked.md", got)
	}
	requireSyncMessageTrailer(t, p.records, "HEAD", fabriclayout.WarpSHATrailerKey+": "+warpHead)
	requireMutations(t, "Commit", res.Mutations, fabriclayout.Mutation{Kind: fabriclayout.KindCommitCreated, Target: slug + "-weft"})

	recordsHead := refAt(t, p.records, "HEAD")
	res, err = commit("tracked.txt")
	if err != nil || !res.WarpCommitted || res.WeftCommitted || res.WeftSHA != "" {
		t.Fatalf("Commit(code only) = %+v, %v; want the code side alone", res, err)
	}
	requireSyncTip(t, p.records, "HEAD", recordsHead)
	if got := changedBy(p.code); !slices.Equal(got, []string{"tracked.txt"}) {
		t.Errorf("code commit changed %v; want only tracked.txt", got)
	}
	requireDirty(p.code, "?? stray.txt")

	warpHead, recordsHead = refAt(t, p.code, "HEAD"), refAt(t, p.records, "HEAD")
	for _, files := range [][]string{{"wanted.txt", "_lym/wanted.md"}, nil} {
		res, err = commit(files...)
		if err != nil || res.Committed() || res.Mutations.Len() != 0 {
			t.Errorf("Commit(%v) with nothing to commit = %+v, %v; want nothing committed and nothing recorded", files, res, err)
		}
		requireSyncTip(t, p.code, "HEAD", warpHead)
		requireSyncTip(t, p.records, "HEAD", recordsHead)
	}

	syncWrite(t, filepath.Join(p.code, "id_rsa"), "TOKEN=secret\n")
	res, err = commit("id_rsa")
	if err == nil || !strings.Contains(err.Error(), "id_rsa") || res.Committed() {
		t.Errorf("Commit(id_rsa) = %+v, %v; want a refusal naming id_rsa that commits nothing", res, err)
	}
	requireSyncTip(t, p.code, "HEAD", warpHead)
	if staged := syncGit(t, p.code, "diff", "--cached", "--name-only"); staged != "" {
		t.Errorf("code index holds %q after the refusal; want nothing staged", staged)
	}

	rec := fabricengine.NewMutations(p.location.HubPath)
	// anchored is the pair of results one CommitAnchoredPaths call returns.
	type anchored struct {
		sha       string
		committed bool
	}
	commitAnchored := func(rec *fabricengine.Mutations, relPaths ...string) (anchored, error) {
		return traced(t, "CommitAnchoredPaths", func() (anchored, error) {
			sha, committed, err := fabricengine.CommitAnchoredPaths(rec, p.location, relPaths, "commit records paths", fabricengine.SyncOptions{})
			return anchored{sha, committed}, err
		})
	}
	got, err := commitAnchored(rec, "_lym/stray.md")
	if err != nil || !got.committed || got.sha != refAt(t, p.records, "HEAD") {
		t.Fatalf("CommitAnchoredPaths(stray) = %+v, %v; want a commit at the records head", got, err)
	}
	if changed := changedBy(p.records); !slices.Equal(changed, []string{"_lym/stray.md"}) {
		t.Errorf("anchored commit changed %v; want only _lym/stray.md", changed)
	}
	if status := syncGit(t, p.records, "status", "--porcelain"); status != "" {
		t.Errorf("records status after the anchored commit = %q; want clean", status)
	}
	requireMutations(t, "CommitAnchoredPaths", rec.Snapshot(), fabriclayout.Mutation{Kind: fabriclayout.KindCommitCreated, Target: slug + "-weft"})

	recordsHead = refAt(t, p.records, "HEAD")
	idle := fabricengine.NewMutations(p.location.HubPath)
	for _, relPaths := range [][]string{{"_lym/stray.md"}, nil} {
		got, err = commitAnchored(idle, relPaths...)
		if err != nil || got.committed {
			t.Errorf("CommitAnchoredPaths(%v) with nothing to commit = %+v, %v; want nothing committed", relPaths, got, err)
		}
	}
	requireSyncTip(t, p.records, "HEAD", recordsHead)
	if idle.Snapshot().Len() != 0 {
		t.Errorf("mutations of the idle anchored commits = %v; want none", idle.Snapshot().Entries())
	}

	later := commitFile(t, p.code, "later.txt", "later\n")
	syncWrite(t, filepath.Join(recordsLym, "status.md"), "status\n")
	got, err = traced(t, "CommitAnchoredPathsWithTrailers", func() (anchored, error) {
		sha, committed, err := fabricengine.CommitAnchoredPathsWithTrailers(rec, p.location, []string{"_lym/status.md"}, "commit the status", nil, fabricengine.SyncOptions{})
		return anchored{sha, committed}, err
	})
	if err != nil || !got.committed {
		t.Fatalf("CommitAnchoredPathsWithTrailers(status) = %+v, %v; want a commit", got, err)
	}
	requireNoRecordsChange(t, f, later)

	syncWrite(t, filepath.Join(recordsLym, "staged.md"), "staged\n")
	syncGit(t, p.records, "add", "--", "_lym/staged.md")
	syncWrite(t, filepath.Join(recordsLym, "tracked.md"), "v3\n")
	for _, want := range [][]string{{"_lym/tracked.md"}, nil} {
		rec := fabricengine.NewMutations(p.location.HubPath)
		got, err := traced(t, "CommitEmptyWithTrailers", func() (anchored, error) {
			sha, committed, err := fabricengine.CommitEmptyWithTrailers(rec, p.location, "_lym/tracked.md", "record the round", nil, fabricengine.SyncOptions{})
			return anchored{sha, committed}, err
		})
		if err != nil || !got.committed || got.sha != refAt(t, p.records, "HEAD") {
			t.Fatalf("CommitEmptyWithTrailers(tracked) = %+v, %v; want a commit at the records head", got, err)
		}
		if changed := changedBy(p.records); !slices.Equal(changed, want) {
			t.Errorf("trailer commit changed %v; want %v", changed, want)
		}
		wantEntries := []fabriclayout.Mutation{{Kind: fabriclayout.KindCommitCreated, Target: slug + "-weft", Detail: got.sha}}
		if entries := rec.Entries(); !slices.Equal(entries, wantEntries) {
			t.Errorf("trailer commit mutations = %v; want %v", entries, wantEntries)
		}
		requireDirty(p.records, "A  _lym/staged.md")
	}
	requireSyncTip(t, p.hub.CodeBare, "refs/heads/"+p.codeBranch, originBefore[0])
	requireSyncTip(t, p.hub.RecordsBare, "refs/heads/"+p.recordsBranch, originBefore[1])

	requireBoardCommits(t, p)
}

// requireBoardCommits fails the test unless each narrow board commit takes its own paths alone and records what it did.
func requireBoardCommits(t *testing.T, p syncPair) {
	t.Helper()
	for file, write := range map[string]func(dir string) error{
		fabriclayout.ShortnameFileName:   func(dir string) error { return fabricengine.WriteShortname(dir, "nv") },
		fabriclayout.WarpBindingFileName: func(dir string) error { return fabricengine.WriteHubRepoURL(dir, "url") },
	} {
		// A write in place would show through the second name, and a reader could meet the file half written.
		dir := t.TempDir()
		path, former := filepath.Join(dir, file), filepath.Join(dir, "former")
		syncWrite(t, path, "former\n")
		if err := errors.Join(os.Link(path, former), write(dir)); err != nil {
			t.Fatalf("write %s over a linked one: %v", file, err)
		}
		if got := readTrimmedFile(t, former); got != "former" {
			t.Errorf("the former %s = %q; want it replaced whole, never written in place", file, got)
		}
	}

	board, name := p.hub.BoardDir(), filepath.Base(p.hub.BoardDir())
	if err := os.Remove(filepath.Join(board, fabriclayout.ShortnameFileName)); err != nil {
		t.Fatalf("remove the shortname record: %v", err)
	}
	syncWrite(t, filepath.Join(board, "staged.txt"), "staged\n")
	syncGit(t, board, "add", "--", "staged.txt")
	written := func(rel string, opts fabricengine.SyncOptions) func(*fabricengine.Mutations) (string, bool, error) {
		return func(*fabricengine.Mutations) (string, bool, error) {
			return fabricengine.NewBolt(board).CommitWritten("write "+rel, func() ([]string, error) {
				syncWrite(t, filepath.Join(board, rel), rel+"\n")
				return []string{rel, "never-written.txt"}, nil
			}, opts)
		}
	}
	shortname := func(value string) func(*fabricengine.Mutations) (string, bool, error) {
		return func(rec *fabricengine.Mutations) (string, bool, error) {
			return fabricengine.CommitShortname(p.hub.Path, value, "record the shortname", rec)
		}
	}
	stencils := func(rel string) func(*fabricengine.Mutations) (string, bool, error) {
		return func(rec *fabricengine.Mutations) (string, bool, error) {
			res, err := fabricengine.CommitSeededStencils(p.hub.Path, "_lym/seeded", filepath.Join(board, "_lym", "seeded"), []string{rel}, "seed stencils", rec)
			return res.SHA, res.Committed, err
		}
	}
	syncWrite(t, filepath.Join(board, "_lym", "seeded", "a.md"), "a\n")

	tests := []struct {
		name string
		call func(rec *fabricengine.Mutations) (string, bool, error)
		// commits is the one path the call commits, empty when it commits nothing.
		commits string
		// files are the board paths the call records as written, in order.
		files   []string
		wantErr string
	}{
		{name: "Written", call: written("board.txt", fabricengine.SyncOptions{}), commits: "board.txt"},
		{name: "WrittenWithoutGit", call: written("skipped.txt", fabricengine.SyncOptions{SkipGit: true})},
		{name: "Shortname", call: shortname("nv"), commits: ".lym-shortname", files: []string{".lym-shortname"}},
		{name: "ShortnameUnchanged", call: shortname("nv")},
		{name: "AnotherShortname", call: shortname("other"), wantErr: `"nv"`},
		{name: "Stencils", call: stencils("a.md"), commits: "_lym/seeded/a.md", files: []string{"_lym/seeded/a.md"}},
		{name: "StencilNeverWritten", call: stencils("absent.md"), wantErr: "commit seeded stencils"},
	}
	for _, tt := range tests {
		before := refAt(t, board, "HEAD")
		rec := fabricengine.NewMutations(p.hub.Path)
		sha, committed, err := tt.call(rec)
		if (err != nil) != (tt.wantErr != "") || (err != nil && !strings.Contains(err.Error(), tt.wantErr)) {
			t.Errorf("%s error = %v; want one holding %q", tt.name, err, tt.wantErr)
		}
		var want []fabriclayout.Mutation
		for _, file := range tt.files {
			want = append(want, fabriclayout.Mutation{Kind: fabriclayout.KindFileWritten, Target: name + "/" + file})
		}
		head := refAt(t, board, "HEAD")
		if tt.commits == "" {
			if committed || sha != "" || head != before {
				t.Errorf("%s = %q, %t with the head moved from %s to %s; want nothing committed", tt.name, sha, committed, before, head)
			}
		} else {
			if !committed || sha != head || head == before {
				t.Errorf("%s = %q, %t; want a commit at the new head %s", tt.name, sha, committed, head)
			}
			if changed := syncGit(t, board, "show", "--name-only", "--format=", "HEAD"); changed != tt.commits {
				t.Errorf("%s committed %q; want only %s", tt.name, changed, tt.commits)
			}
			if tt.files != nil {
				want = append(want, fabriclayout.Mutation{Kind: fabriclayout.KindCommitCreated, Target: name, Detail: head})
			}
		}
		if entries := rec.Entries(); !slices.Equal(entries, want) {
			t.Errorf("%s mutations = %v; want %v", tt.name, entries, want)
		}
	}
	requireStands(t, filepath.Join(board, "skipped.txt"), true)
	if lines := syncStatusLines(t, board); !slices.Contains(lines, "A  staged.txt") {
		t.Errorf("board status = %q; want staged.txt still staged", lines)
	}
}
