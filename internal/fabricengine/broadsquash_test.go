// broadsquash_test.go drives the board squash end to end on a two-repository hub and a one-repository hub.
// A second clone of each hub stands for another machine that writes to the same origin.

package fabricengine_test

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestLoadConfig_ReadsTheBoltSquashSwitch pins the one guard on the board squash's force push:
// the switch reads false from the shipped template and true once the hub's fabric config sets it.
func TestLoadConfig_ReadsTheBoltSquashSwitch(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	h := newBroadHub(t)

	cfg, err := fabricengine.LoadConfig(fabricengine.ConfigDirs(h.Location))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.BoltSquash {
		t.Error("BoltSquash = true from the shipped template; want false")
	}

	path := configengine.ConfigFile(fabriclayout.BoltDir(h.Path), "fabric")
	if err := os.WriteFile(path, []byte("bolt_squash: true\n"), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	cfg, err = fabricengine.LoadConfig(fabricengine.ConfigDirs(h.Location))
	if err != nil {
		t.Fatalf("LoadConfig after the write: %v", err)
	}
	if !cfg.BoltSquash {
		t.Error("BoltSquash = false after the hub's fabric config sets bolt_squash: true; want true")
	}
}

// TestBoltSquash_FoldsOriginAndRealignsBothClones squashes a board whose history spans many days.
// It reaches the abort of a diverged board, of a rebuild that fails its check, and of a lease origin rejects.
// It then squashes the baseline and the folded days, and checks origin's chain, both clones' boards and their reflogs.
func TestBoltSquash_FoldsOriginAndRealignsBothClones(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	t.Run("TwoRepositories", func(t *testing.T) {
		squashBoardFlow(t, newBroadHub(t))
	})
	t.Run("OneRepository", func(t *testing.T) {
		squashBoardFlow(t, hubforge.NewOneRepoHub(t, hubforge.OneRepoOptions{}))
	})
}

// squashBoardFlow runs the squash scenario on h's board, with a second clone of h as the other machine.
func squashBoardFlow(t *testing.T, h *hubforge.Hub) {
	t.Helper()

	second := hubforge.CloneSecond(t, h)
	board, secondBoard := h.BoardDir(), second.BoardDir()
	branch := headBranch(t, board)
	switchKey := configengine.KeyName("fabric", fabricengine.BoltSquashKey)

	// Noon UTC keeps every commit on its own day however late in the day the test runs.
	today := time.Now().UTC()
	base := time.Date(today.Year(), today.Month(), today.Day(), 12, 0, 0, 0, time.UTC)
	dayOf := func(offset int) time.Time { return base.AddDate(0, 0, offset) }
	dayName := func(offset int) string { return dayOf(offset).Format(time.DateOnly) }
	dayStart := func(offset int) int64 {
		day := dayOf(offset)
		return time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.UTC).Unix()
	}

	// A push that origin rejects replays the commits and stamps them with the replay's time, so the board starts level.
	if _, _, err := fabricengine.NewBolt(board).Pull(fabricengine.SyncOptions{}, fabricengine.NewMutations("")); err != nil {
		t.Fatalf("Pull() error = %v", err)
	}
	for day := 1; day <= 13; day++ {
		commitFileAt(t, board, fmt.Sprintf("day%02d.txt", day), "day\n", dayOf(day))
		if day == 4 {
			commitFileAt(t, board, "day04-second.txt", "day\n", dayOf(day).Add(time.Hour))
		}
	}
	if _, err := fabricengine.NewBolt(board).Push(fabricengine.SyncOptions{}); err != nil {
		t.Fatalf("Push() error = %v", err)
	}
	reconcileSecond := func() {
		t.Helper()
		if _, err := fabricengine.ReconcileOrigin(second.Location, fabriclayout.ReconcileScope{}, fabricengine.OriginSeams{}, fabricengine.ReconcileOptions{}); err != nil {
			t.Fatalf("ReconcileOrigin() error = %v", err)
		}
	}
	reconcileSecond()

	originTip := func() string {
		t.Helper()
		ref, _, err := fabricengine.OriginRefNamesAt(board, branch, "unused")
		if err != nil {
			t.Fatalf("OriginRefNamesAt() error = %v", err)
		}
		sha, _, _ := strings.Cut(syncGit(t, board, "ls-remote", "origin", ref), "\t")
		return sha
	}
	bolt := fabricengine.NewBolt(board)
	squash := func(offset int) (fabricengine.BoltSquashResult, error) {
		t.Helper()
		return bolt.Squash(dayOf(offset), fabricengine.SyncOptions{})
	}
	requireOutcome := func(step string, result fabricengine.BoltSquashResult, err error, want fabricengine.BoltSquashOutcome, wantErr bool) {
		t.Helper()
		if result.Outcome != want || (err != nil) != wantErr {
			t.Fatalf("%s: Squash() = %q, error = %v; want %q, error present = %v", step, result.Outcome, err, want, wantErr)
		}
	}

	// Diverged: a board commit made after the pull leaves the board off origin's tip.
	pushed := originTip()
	fabricengine.SetSquashHooks(bolt, func() { commitFile(t, board, "diverged.txt", "diverged\n") }, nil, nil)
	result, err := squash(10)
	requireOutcome("diverged", result, err, fabricengine.BoltSquashFailed, true)
	if got := originTip(); got != pushed {
		t.Errorf("origin's board after the diverged attempt = %s; want %s unchanged", got, pushed)
	}

	// Check: a rebuild that differs from the chain read pushes nothing.
	fabricengine.SetSquashHooks(bolt, nil, func(chain []fabriccore.ChainCommit) []fabriccore.ChainCommit {
		tampered := slices.Clone(chain)
		tampered[len(tampered)-1].Message += "tampered\n"
		return tampered
	}, nil)
	result, err = squash(10)
	requireOutcome("check", result, err, fabricengine.BoltSquashFailed, true)
	if !strings.Contains(err.Error(), switchKey) {
		t.Errorf("Squash() error = %v; want it to name %s", err, switchKey)
	}
	requireSyncTip(t, board, "HEAD", originTip())

	// Lease: another machine pushes between the verb's read and its push.
	fabricengine.SetSquashHooks(bolt, nil, nil, func() {
		commitFile(t, secondBoard, "second.txt", "second\n")
		if _, err := fabricengine.NewBolt(secondBoard).Push(fabricengine.SyncOptions{}); err != nil {
			t.Fatalf("second clone Push() error = %v", err)
		}
	})
	result, err = squash(10)
	requireOutcome("lease", result, err, fabricengine.BoltSquashLeaseRefused, true)
	if !errors.Is(err, gitrepo.ErrLeaseRejected) {
		t.Errorf("Squash() error = %v; want one matching gitrepo.ErrLeaseRejected", err)
	}
	requireSyncTip(t, secondBoard, "HEAD", originTip())
	fabricengine.SetSquashHooks(bolt, nil, nil, nil)
	if _, _, err := bolt.Pull(fabricengine.SyncOptions{}, fabricengine.NewMutations("")); err != nil {
		t.Fatalf("Pull() error = %v", err)
	}
	reference := boardChain(t, board, "HEAD")

	// Baseline: the first squash folds every commit before the cutoff day into one commit.
	result, err = squash(10)
	requireOutcome("baseline", result, err, fabricengine.BoltSquashed, false)
	leading := 0
	for leading < len(reference) && reference[leading].committed < dayStart(3) {
		leading++
	}
	wantFolds := []fabricengine.BoltSquashFold{{Value: fabriccore.SquashBaseline, Commits: leading}}
	if !slices.Equal(result.Folds, wantFolds) {
		t.Errorf("Squash() folds = %v; want %v", result.Folds, wantFolds)
	}
	requireMutations(t, "Squash", result.Mutations, fabriclayout.Mutation{Kind: fabriclayout.KindRemoteBranchUpdated})
	if !slices.ContainsFunc(result.Mutations.Entries(), func(entry fabriclayout.Mutation) bool {
		return entry.Kind == fabriclayout.KindRemoteBranchUpdated && entry.Detail == result.NewTip
	}) {
		t.Errorf("Squash() mutations = %v; want a remote branch update naming the new tip %s", result.Mutations.Entries(), result.NewTip)
	}
	afterFirst := boardChain(t, board, result.NewTip)

	// Days: the second squash keeps the baseline and folds each following day.
	result, err = squash(13)
	requireOutcome("days", result, err, fabricengine.BoltSquashed, false)
	wantFolds = []fabricengine.BoltSquashFold{{Value: dayName(3), Commits: 1}, {Value: dayName(4), Commits: 2}, {Value: dayName(5), Commits: 1}}
	if !slices.Equal(result.Folds, wantFolds) {
		t.Errorf("Squash() folds = %v; want %v", result.Folds, wantFolds)
	}
	squashed := boardChain(t, board, result.NewTip)
	if squashed[0].sha != afterFirst[0].sha {
		t.Errorf("baseline commit = %s; want the first squash's %s kept", squashed[0].sha, afterFirst[0].sha)
	}
	for i, offset := range []int{3, 4, 5} {
		if value, folded := fabriccore.SquashTrailer(squashed[1+i].message); !folded || value != dayName(offset) {
			t.Errorf("commit %d of the squashed chain has squash trailer %q, %v; want %q", 1+i, value, folded, dayName(offset))
		}
	}
	firstKept := slices.IndexFunc(reference, func(commit boardCommit) bool { return commit.committed >= dayStart(6) })
	wantRest := reference[firstKept:]
	gotRest := squashed[len(squashed)-len(wantRest):]
	if len(squashed) != 4+len(wantRest) {
		t.Errorf("squashed chain holds %d commits; want the baseline, 3 days and %d kept commits", len(squashed), len(wantRest))
	}
	for i := range wantRest {
		if gotRest[i].content != wantRest[i].content {
			t.Errorf("kept commit %d = %q; want %q", i, gotRest[i].content, wantRest[i].content)
		}
	}
	requireSyncTip(t, board, "HEAD", result.NewTip)
	requireSyncTip(t, board, "refs/remotes/origin/"+branch, result.NewTip)
	requireSyncTip(t, board, "HEAD", originTip())

	// Replay: the other machine's unpushed commit lands on the squashed history.
	commitFile(t, secondBoard, "replay.txt", "replay\n")
	reconcileSecond()
	requireSyncTip(t, secondBoard, "HEAD~1", result.NewTip)
	if changed := strings.Fields(syncGit(t, secondBoard, "show", "--name-only", "--format=", "HEAD")); !slices.Equal(changed, []string{"replay.txt"}) {
		t.Errorf("replayed commit changed %v; want only replay.txt", changed)
	}

	// Expiry: neither clone's reflogs keep a commit of the history the squashes replaced.
	// A ref that still reaches a replaced commit, such as the weft branch cut from the board at clone time, keeps it.
	var replaced []string
	for _, commit := range reference {
		replaced = append(replaced, commit.sha)
	}
	for _, commit := range afterFirst[1:] {
		replaced = append(replaced, commit.sha)
	}
	for _, dir := range []string{board, secondBoard} {
		reachable := syncGit(t, dir, "rev-list", "--all", "--reflog")
		heldByRefs := syncGit(t, dir, "rev-list", "--all")
		for _, sha := range replaced {
			if strings.Contains(reachable, sha) && !strings.Contains(heldByRefs, sha) {
				t.Errorf("rev-list --all --reflog in %s lists the replaced commit %s; want it expired", dir, sha)
			}
		}
	}
}

// boardCommit is one commit of a first-parent chain as git logs it.
type boardCommit struct {
	sha string
	// content holds the tree, author, committer, both dates and the message: everything but the SHA.
	content   string
	committed int64
	message   string
}

// boardChain returns the first-parent chain that ends at rev in the repository at dir, the root first.
func boardChain(t *testing.T, dir, rev string) []boardCommit {
	t.Helper()
	format := "--format=%H%x1f%T%x1f%an%x1f%ae%x1f%at%x1f%cn%x1f%ce%x1f%ct%x1f%B%x1e"
	var chain []boardCommit
	for _, record := range strings.Split(syncGit(t, dir, "log", "--first-parent", "--reverse", format, rev), "\x1e") {
		record = strings.TrimPrefix(record, "\n")
		if record == "" {
			continue
		}
		fields := strings.SplitN(record, "\x1f", 9)
		committed, err := strconv.ParseInt(fields[7], 10, 64)
		if err != nil {
			t.Fatalf("parse the committer date %q: %v", fields[7], err)
		}
		chain = append(chain, boardCommit{sha: fields[0], content: strings.Join(fields[1:], "\x1f"), committed: committed, message: fields[8]})
	}
	return chain
}

// commitFileAt commits content at the slash-separated path rel of the checkout at dir, with at as both dates.
// It returns the new HEAD.
func commitFileAt(t *testing.T, dir, rel, content string, at time.Time) string {
	t.Helper()
	writeUntracked(t, dir, rel, content)
	date := strconv.FormatInt(at.Unix(), 10) + " +0000"
	for _, args := range [][]string{{"add", "--", rel}, {"commit", "--quiet", "-m", "commit " + rel, "--", rel}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), gitkit.FixtureGitEnv+"=1", "GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s in %s: %v; %s", strings.Join(args, " "), dir, err, output)
		}
	}
	return syncGit(t, dir, "rev-parse", "HEAD")
}
