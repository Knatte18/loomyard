// ensure_integration_test.go covers Ensure against real hubforge hubs.
// It tests the stale-build walk, the stamp gate, and the skips for mid-merge and incomplete pairs.
// It also tests the lock, concurrent callers, a pair registered mid-walk, the single-pair call and the heddle renders.
// A test that captures the logger or installs the worktree seam runs alone; every other test runs in parallel.

package hubreconcile_test

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/heddleengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubreconcile"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/runprofile"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// geometryOf returns the walk geometry of h, listed from its prime.
func geometryOf(h *hubforge.Hub) hubreconcile.Geometry {
	return hubreconcile.Geometry{BoardDir: h.BoardDir(), WorktreePath: h.PrimeWorktree()}
}

// runningKey returns the build key the test binary would stamp.
func runningKey() string {
	return hubreconcile.BuildKey(buildvcs.Running(), configreg.Fingerprint())
}

// removeConfigWriter removes the config writer file a hub's forging may have left, so a walk's write of it shows.
func removeConfigWriter(t *testing.T, geom hubreconcile.Geometry) {
	t.Helper()

	if err := os.Remove(configengine.ConfigWriterPath(geom.BoardDir)); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("remove config writer file: %v", err)
	}
}

// stampKey returns the build key the hub's stamp holds, and whether a stamp exists.
func stampKey(t *testing.T, geom hubreconcile.Geometry) (string, bool) {
	t.Helper()

	data, err := os.ReadFile(geom.StampPath())
	if errors.Is(err, os.ErrNotExist) {
		return "", false
	}
	if err != nil {
		t.Fatalf("read stamp: %v", err)
	}
	var s struct {
		BuildKey string `json:"build_key"`
	}
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatalf("parse stamp: %v", err)
	}
	return s.BuildKey, true
}

// writeCurrentStamp marks the hub as reconciled by the test binary's build.
func writeCurrentStamp(t *testing.T, geom hubreconcile.Geometry) {
	t.Helper()

	data, err := json.Marshal(map[string]string{"build_key": runningKey()})
	if err != nil {
		t.Fatalf("marshal stamp: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(geom.StampPath()), 0o755); err != nil {
		t.Fatalf("mkdir stamp dir: %v", err)
	}
	if err := os.WriteFile(geom.StampPath(), data, 0o644); err != nil {
		t.Fatalf("write stamp: %v", err)
	}
}

// configFilesOf returns the content of every file in codeRoot's config dir, keyed by file name.
func configFilesOf(t *testing.T, codeRoot string) map[string]string {
	t.Helper()

	dir := configengine.ConfigDir(codeRoot)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]string{}
	}
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	files := map[string]string{}
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatalf("read %s: %v", entry.Name(), err)
		}
		files[entry.Name()] = string(data)
	}
	return files
}

// commitCount returns the number of commits reachable from HEAD in dir.
func commitCount(t *testing.T, dir string) int {
	t.Helper()
	return gitkit.RevListCount(t, dir, "HEAD")
}

// assertClean fails when dir has uncommitted changes.
func assertClean(t *testing.T, dir string) {
	t.Helper()

	if status := gitkit.GitStatusPorcelain(t, dir); status != "" {
		t.Errorf("%s is dirty after Ensure:\n%s", dir, status)
	}
}

// markMergeRecord writes a fabric merge record into the records worktree's gitdir and returns the func that clears it.
func markMergeRecord(t *testing.T, recordsDir string) (clear func()) {
	t.Helper()

	path := gitkit.Git(t, recordsDir, "rev-parse", "--path-format=absolute", "--git-path", "fabric-merge.json")
	if err := os.WriteFile(path, []byte(`{"verb":"merge-in","source":"other"}`), 0o644); err != nil {
		t.Fatalf("write merge record: %v", err)
	}
	return func() {
		if err := os.Remove(path); err != nil {
			t.Fatalf("clear merge record: %v", err)
		}
	}
}

// markForeignMerge leaves a MERGE_HEAD in the code worktree's gitdir and returns the func that clears it.
func markForeignMerge(t *testing.T, codeDir string) (clear func()) {
	t.Helper()

	head := gitkit.RevParse(t, codeDir, "HEAD")
	path := gitkit.Git(t, codeDir, "rev-parse", "--path-format=absolute", "--git-path", "MERGE_HEAD")
	if err := os.WriteFile(path, []byte(head+"\n"), 0o644); err != nil {
		t.Fatalf("write MERGE_HEAD: %v", err)
	}
	return func() {
		if err := os.Remove(path); err != nil {
			t.Fatalf("clear MERGE_HEAD: %v", err)
		}
	}
}

// staleHub is a hub with the pair pair-a and no build stamp.
var staleHub = &hubforge.Registration{
	Key:  "hubreconcile-stale",
	Base: hubforge.Shape{Anchor: ".", Pairs: []string{"pair-a"}},
}

// newStaleHub returns the test's own copy of the staleHub template.
func newStaleHub(t *testing.T) *hubforge.Hub {
	t.Helper()
	return hubforge.CopyRegistered(t, staleHub)
}

// newPrimeOnlyHub returns the test's own copy of a hub with no pair and no build stamp.
func newPrimeOnlyHub(t *testing.T) *hubforge.Hub {
	t.Helper()
	return hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
}

// newerHubWideKey is a fabric key the running template lacks, as a newer binary writes.
const newerHubWideKey = "newer_fixture_key: 1"

// newerWorktreeKey is a logger key the running template lacks.
// The test plants it in the pair's worktree file.
const newerWorktreeKey = "newer_worktree_key: 1"

// loomDefaultRel is the board-relative path of loom's repo default.
var loomDefaultRel = configengine.ConfigFileRel("loom")

// deleteBoardLoomDefault commits on the board the deletion of loom's repo default,
// so the hub-wide reconcile reseeds and commits it.
func deleteBoardLoomDefault(t *testing.T, h *hubforge.Hub) {
	t.Helper()

	gitkit.Git(t, h.BoardDir(), "rm", "-q", "--", filepath.ToSlash(loomDefaultRel))
	gitkit.Git(t, h.BoardDir(), "commit", "-q", "-m", "fixture: delete loom default")
}

// pushBoardFromSecondClone pushes the board's current branch to its origin.
// It then lands a commit on that origin from a second clone and returns the board's branch name.
// The board is left one commit behind its upstream.
func pushBoardFromSecondClone(t *testing.T, board string) string {
	t.Helper()

	branch := gitkit.CurrentBranch(t, board)
	origin := gitkit.Git(t, board, "remote", "get-url", "origin")
	gitkit.Git(t, board, "push", "-u", "origin", branch)
	clone := filepath.Join(t.TempDir(), "second")
	gitkit.Git(t, filepath.Dir(clone), "clone", "--branch", branch, origin, clone)
	gitkit.CommitFile(t, clone, "moved-upstream.txt", "moved\n", "fixture: upstream moves")
	gitkit.Git(t, clone, "push", "origin", branch)
	return branch
}

// TestEnsure_StaleBuildReconcilesTheBoardAndKeepsNewerKeys walks a hub whose stamp names the running build.
// A deleted repo default makes that stamp stale.
// The board is one commit behind its upstream, so the walk pulls it first.
// The board gets one reconcile commit on top of the pulled commit, and no worktree is committed.
// The walk keeps a key the template lacks in the board's fabric.yaml and in the pair's logger.yaml.
// Each deleted repo default is reseeded sparse and committed on the board.
func TestEnsure_StaleBuildReconcilesTheBoardAndKeepsNewerKeys(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := newStaleHub(t)
	geom := geometryOf(h)
	pair := h.PairCodeWorktree("pair-a")
	hubforge.SeedFabricConfig(t, h, newerHubWideKey+"\n")
	pairRecords := h.PairRecordsSibling("pair-a")
	gitkit.CommitFile(t, pairRecords, configengine.ConfigFileRel("logger"), newerWorktreeKey+"\n", "fixture: a key the template lacks")
	lensesDefault := configengine.ConfigFileRel("lenses")
	gitkit.Git(t, h.BoardDir(), "rm", "-q", lensesDefault)
	gitkit.Git(t, h.BoardDir(), "commit", "-q", "-m", "fixture: delete lenses default")
	// A hub with no lenses.yaml anywhere has no prime copy to seed the board's default from.
	for _, records := range []string{h.PrimeRecords(), pairRecords} {
		gitkit.Git(t, records, "rm", "-q", "--ignore-unmatch", "--", lensesDefault)
		gitkit.Git(t, records, "commit", "-q", "--allow-empty", "-m", "fixture: delete lenses file")
	}
	deleteBoardLoomDefault(t, h)
	writeCurrentStamp(t, geom)
	pushBoardFromSecondClone(t, h.BoardDir())
	// The machine file sits under the board dir's never-tracked .lym, which no reconcile reads or writes.
	const machineBytes = "slots: 1\ntier_parallel:\n  tier0: 8\n"
	machineFile := configengine.MachineFile(h.BoardDir(), "gate")
	if err := os.MkdirAll(filepath.Dir(machineFile), 0o755); err != nil {
		t.Fatalf("create the board's .lym config dir: %v", err)
	}
	if err := os.WriteFile(machineFile, []byte(machineBytes), 0o644); err != nil {
		t.Fatalf("seed the machine file: %v", err)
	}
	primeBefore, pairBefore := commitCount(t, h.PrimeRecords()), commitCount(t, pairRecords)
	boardBranch := gitkit.CurrentBranch(t, h.BoardDir())
	originBoardBefore := gitkit.Git(t, gitkit.Git(t, h.BoardDir(), "remote", "get-url", "origin"), "for-each-ref", "refs/heads/"+boardBranch)

	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if got, err := os.ReadFile(machineFile); err != nil || string(got) != machineBytes {
		t.Errorf("machine gate file = %q, %v after Ensure; want it unchanged", got, err)
	}
	if got, err := os.ReadFile(configengine.ConfigFile(h.BoardDir(), "fabric")); err != nil || !strings.Contains(string(got), newerHubWideKey) {
		t.Errorf("board fabric.yaml = %q, %v after Ensure; want the newer binary's %q kept", got, err, newerHubWideKey)
	}
	if got, err := os.ReadFile(configengine.ConfigFile(pairRecords, "logger")); err != nil || !strings.Contains(string(got), newerWorktreeKey) {
		t.Errorf("pair logger.yaml =%q, %v after Ensure; want the newer binary's %q kept", got, err, newerWorktreeKey)
	}

	if got := boardSyncs.count(h.BoardDir()); got != 1 {
		t.Errorf("detached board syncs = %d; want one for the board after the hub-wide commit", got)
	}
	if got := gitkit.Git(t, gitkit.Git(t, h.BoardDir(), "remote", "get-url", "origin"), "for-each-ref", "refs/heads/"+boardBranch); got != originBoardBefore {
		t.Errorf("origin board branch %q -> %q; want no synchronous push", originBoardBefore, got)
	}

	wantSubject := "lym: reconcile hub-wide config for build " + fabricengine.BinaryLabel()
	if got := gitkit.Git(t, h.BoardDir(), "log", "-1", "--format=%s"); got != wantSubject {
		t.Errorf("hub-wide commit subject = %q; want %q", got, wantSubject)
	}
	if _, err := os.Stat(filepath.Join(h.BoardDir(), "moved-upstream.txt")); err != nil {
		t.Errorf("the pulled upstream file moved-upstream.txt is missing: %v", err)
	}
	if got := gitkit.Git(t, h.BoardDir(), "log", "-2", "--format=%s"); !strings.Contains(got, "fixture: upstream moves") {
		t.Errorf("hub-wide commit is not on top of the pulled upstream commit; log:\n%s", got)
	}

	tracked := gitkit.LsFiles(t, h.BoardDir())
	if !slices.Contains(tracked, filepath.ToSlash(loomDefaultRel)) {
		t.Errorf("the board does not track the reseeded %s", loomDefaultRel)
	}
	if !slices.Contains(tracked, lensesDefault) {
		t.Errorf("board tracks %v; want the reseeded %s", tracked, lensesDefault)
	}
	if got, err := os.ReadFile(filepath.Join(h.BoardDir(), lensesDefault)); err != nil || string(got) != configengine.SparseBaseHeader {
		t.Errorf("board lenses.yaml = %q, %v; want the reseeded default to hold only the sparse header", got, err)
	}
	assertClean(t, h.PrimeRecords())
	assertClean(t, pairRecords)
	if primeAfter, pairAfter := commitCount(t, h.PrimeRecords()), commitCount(t, pairRecords); primeAfter != primeBefore || pairAfter != pairBefore {
		t.Errorf("records commits: prime %d -> %d, pair %d -> %d; want none, since tracked worktree files are left as they are", primeBefore, primeAfter, pairBefore, pairAfter)
	}
	if key, found := stampKey(t, geom); !found || key != runningKey() {
		t.Errorf("stamp = (%q, %v); want the running key", key, found)
	}

	// A second walk lands no new commit and leaves every per-worktree file byte-identical.
	boardAfter := commitCount(t, h.BoardDir())
	filesBefore := map[string]map[string]string{"prime": configFilesOf(t, h.PrimeWorktree()), "pair": configFilesOf(t, pair)}
	if err := os.Remove(geom.StampPath()); err != nil {
		t.Fatalf("remove the stamp: %v", err)
	}
	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("second Ensure: %v", err)
	}
	if got := commitCount(t, h.PrimeRecords()); got != primeBefore {
		t.Errorf("second walk landed a prime commit: %d -> %d", primeBefore, got)
	}
	if got := commitCount(t, pairRecords); got != pairBefore {
		t.Errorf("second walk landed a pair commit: %d -> %d", pairBefore, got)
	}
	if got := commitCount(t, h.BoardDir()); got != boardAfter {
		t.Errorf("second walk landed a board commit: %d -> %d", boardAfter, got)
	}
	filesAfter := map[string]map[string]string{"prime": configFilesOf(t, h.PrimeWorktree()), "pair": configFilesOf(t, pair)}
	for name, before := range filesBefore {
		if !maps.Equal(before, filesAfter[name]) {
			t.Errorf("second walk changed the %s config files:\nbefore: %v\nafter: %v", name, before, filesAfter[name])
		}
	}
}

func TestEnsure_CurrentStampLeavesConfigAlone(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := newPrimeOnlyHub(t)
	geom := geometryOf(h)
	writeCurrentStamp(t, geom)
	boardBefore, primeBefore := commitCount(t, h.BoardDir()), commitCount(t, h.PrimeRecords())

	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	if got := boardSyncs.count(h.BoardDir()); got != 0 {
		t.Errorf("a current stamp still walked the hub: %d board syncs", got)
	}
	if got := commitCount(t, h.BoardDir()); got != boardBefore {
		t.Errorf("board commits %d -> %d; want none", boardBefore, got)
	}
	if got := commitCount(t, h.PrimeRecords()); got != primeBefore {
		t.Errorf("prime commits %d -> %d; want none", primeBefore, got)
	}
}

func TestEnsure_MidMergePairIsLeftAloneAndRetried(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	tests := []struct {
		name string
		mark func(t *testing.T, h *hubforge.Hub) (clear func())
	}{
		{"fabric merge record", func(t *testing.T, h *hubforge.Hub) func() { return markMergeRecord(t, h.PairRecordsSibling("pair-a")) }},
		{"foreign MERGE_HEAD", func(t *testing.T, h *hubforge.Hub) func() { return markForeignMerge(t, h.PairCodeWorktree("pair-a")) }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			h := newStaleHub(t)
			geom := geometryOf(h)
			clear := tc.mark(t, h)
			removeConfigWriter(t, geom)

			if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
				t.Fatalf("Ensure: %v", err)
			}

			if _, found := stampKey(t, geom); found {
				t.Errorf("stamp written while a worktree was skipped")
			}
			if _, err := os.Stat(configengine.ConfigWriterPath(geom.BoardDir)); err != nil {
				t.Errorf("config writer file after a walk that skipped a worktree: %v; want it written once the hub-wide commit landed", err)
			}

			clear()
			if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
				t.Fatalf("Ensure after the merge state cleared: %v", err)
			}
			if _, found := stampKey(t, geom); !found {
				t.Errorf("stamp absent after the retry")
			}
		})
	}
}

func TestEnsure_HubWideWalkRendersAndCommitsTheHeddleOverview(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	loomRel := filepath.ToSlash(loomDefaultRel)
	tests := []struct {
		name string
		// seed leaves the board's overview and heddle.json in the state the row walks, in board commits.
		seed func(t *testing.T, h *hubforge.Hub)
		// failedWriteFirst runs a walk whose board write fails first, and expects it to restore the overview.
		failedWriteFirst bool
		// renderFails marks a heddle.json that does not load, so the render fails and the walk goes on.
		renderFails bool
		// wantOverviewCommitted is whether the walk's board commit names the overview.
		wantOverviewCommitted bool
		// wantLoomCommitted is whether the walk's board commit names the loom default the seed deleted.
		wantLoomCommitted bool
	}{
		{
			name: "missing overview",
			seed: func(t *testing.T, h *hubforge.Hub) {
				gitkit.Git(t, h.BoardDir(), "rm", "-q", "--ignore-unmatch", "--", heddleengine.OverviewFileName)
				gitkit.Git(t, h.BoardDir(), "commit", "-q", "--allow-empty", "-m", "fixture: no heddle overview")
			},
			failedWriteFirst:      true,
			wantOverviewCommitted: true,
		},
		{
			name: "stale overview",
			seed: func(t *testing.T, h *hubforge.Hub) {
				gitkit.CommitFile(t, h.BoardDir(), heddleengine.OverviewFileName, "# Heddle\n\nstale\n", "fixture: stale heddle overview")
			},
			failedWriteFirst:      true,
			wantOverviewCommitted: true,
		},
		{
			name: "overview already current",
			seed: func(t *testing.T, h *hubforge.Hub) {
				if changed, err := heddleengine.RenderOverview(h.BoardDir()); err != nil {
					t.Fatalf("RenderOverview: %v", err)
				} else if changed {
					gitkit.Git(t, h.BoardDir(), "add", "--", heddleengine.OverviewFileName)
					gitkit.Git(t, h.BoardDir(), "commit", "-q", "-m", "fixture: current heddle overview")
				}
				deleteBoardLoomDefault(t, h)
			},
			wantLoomCommitted: true,
		},
		{
			name: "heddle store that does not load",
			seed: func(t *testing.T, h *hubforge.Hub) {
				gitkit.CommitFile(t, h.BoardDir(), heddleengine.FileName, "{not json", "fixture: broken heddle.json")
				deleteBoardLoomDefault(t, h)
			},
			renderFails:       true,
			wantLoomCommitted: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			h := newPrimeOnlyHub(t)
			geom := geometryOf(h)
			tc.seed(t, h)
			overview := filepath.Join(h.BoardDir(), heddleengine.OverviewFileName)
			before, beforeErr := os.ReadFile(overview)
			statusBefore := gitkit.GitStatusPorcelain(t, h.BoardDir())

			if tc.failedWriteFirst {
				if err := hubreconcile.EnsureFailingAfterHubWideWrite(geom, hubreconcile.Options{}, errors.New("fixture: failure after the hub-wide write")); err == nil {
					t.Fatalf("EnsureFailingAfterHubWideWrite = nil; want the fixture failure")
				}
				after, afterErr := os.ReadFile(overview)
				if string(after) != string(before) || errors.Is(afterErr, os.ErrNotExist) != errors.Is(beforeErr, os.ErrNotExist) {
					t.Errorf("overview after a failed board write = %q (err %v); want it restored to %q (err %v)", after, afterErr, before, beforeErr)
				}
				if got := gitkit.GitStatusPorcelain(t, h.BoardDir()); got != statusBefore {
					t.Errorf("board status after a failed board write = %q; want %q", got, statusBefore)
				}
			}

			if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
				t.Fatalf("Ensure: %v", err)
			}
			committed := strings.Split(gitkit.Git(t, h.BoardDir(), "log", "-1", "--name-only", "--format="), "\n")
			if got := slices.Contains(committed, heddleengine.OverviewFileName); got != tc.wantOverviewCommitted {
				t.Errorf("the walk's board commit holds %q; want %s committed: %v", committed, heddleengine.OverviewFileName, tc.wantOverviewCommitted)
			}
			if got := slices.Contains(committed, loomRel); got != tc.wantLoomCommitted {
				t.Errorf("the walk's board commit holds %q; want %s committed: %v", committed, loomRel, tc.wantLoomCommitted)
			}
			after, afterErr := os.ReadFile(overview)
			if tc.renderFails {
				if string(after) != string(before) || errors.Is(afterErr, os.ErrNotExist) != errors.Is(beforeErr, os.ErrNotExist) {
					t.Errorf("overview after a failed render = %q (err %v); want it left as %q (err %v)", after, afterErr, before, beforeErr)
				}
				if _, err := heddleengine.RenderOverview(h.BoardDir()); err == nil {
					t.Errorf("RenderOverview = nil error; want the broken heddle.json to still fail")
				}
			} else if changed, err := heddleengine.RenderOverview(h.BoardDir()); err != nil || changed {
				t.Errorf("RenderOverview after the walk = (%v, %v); want (false, nil), the walk having rendered what heddle holds", changed, err)
			}
			if got := gitkit.GitStatusPorcelain(t, h.BoardDir()); got != statusBefore {
				t.Errorf("board status after the walk = %q; want %q, the overview committed", got, statusBefore)
			}
		})
	}
}

// commitTemplate commits module's template as its config file in the records worktree at recordsRoot.
func commitTemplate(t *testing.T, recordsRoot, module string) {
	t.Helper()

	m, _ := configreg.Lookup(module)
	gitkit.CommitFile(t, recordsRoot, configengine.ConfigFileRel(module), m.Template(), "fixture: fixed "+module+".yaml")
}

func TestEnsure_FailedWalkNamesTheFileAndLeavesTheTreeAsItWas(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	tests := []struct {
		name string
		// breakConfig breaks one config file of the hub.
		// It returns the worktree the walk fails in, the repo holding the file, and the file.
		breakConfig func(t *testing.T, h *hubforge.Hub) (worktree, repo, file string)
		// module is the module whose "lym config" the message names; empty when the failure names no module.
		module string
		// repair fixes the broken file before a retry that must stamp the build; nil skips the retry.
		repair func(t *testing.T, h *hubforge.Hub)
		// wantInMessage is text the error message must hold; empty skips the check.
		wantInMessage string
		// wantAbsentFromMessage is text the error message must not hold; empty skips the check.
		wantAbsentFromMessage string
	}{
		{
			name: "unparseable pair config",
			breakConfig: func(t *testing.T, h *hubforge.Hub) (string, string, string) {
				gitkit.CommitFile(t, h.PairRecordsSibling("pair-a"), configengine.ConfigFileRel("loom"), "a: [unclosed\n", "fixture: broken loom.yaml")
				pair := h.PairCodeWorktree("pair-a")
				return pair, h.PairRecordsSibling("pair-a"), configengine.ConfigFile(pair, "loom")
			},
			module: "loom",
			repair: func(t *testing.T, h *hubforge.Hub) { commitTemplate(t, h.PairRecordsSibling("pair-a"), "loom") },
		},
		{
			name: "unreadable pair config",
			breakConfig: func(t *testing.T, h *hubforge.Hub) (string, string, string) {
				pair := h.PairCodeWorktree("pair-a")
				path := configengine.ConfigFile(pair, "loom")
				if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("remove loom.yaml: %v", err)
				}
				if err := os.MkdirAll(path, 0o755); err != nil {
					t.Fatalf("mkdir at loom.yaml: %v", err)
				}
				return pair, h.PairRecordsSibling("pair-a"), path
			},
		},
		{
			name: "unparseable hub-wide config names the default-layer command",
			breakConfig: func(t *testing.T, h *hubforge.Hub) (string, string, string) {
				hubforge.SeedFabricConfig(t, h, "a: [unclosed\n")
				return h.BoardDir(), h.BoardDir(), configengine.ConfigFile(h.BoardDir(), "fabric")
			},
			module:        "fabric",
			wantInMessage: "lym config fabric --layer default",
			repair: func(t *testing.T, h *hubforge.Hub) {
				m, _ := configreg.Lookup("fabric")
				hubforge.SeedFabricConfig(t, h, m.Template())
			},
		},
		{
			name: "a template base that is not a YAML mapping names the base and no config command",
			breakConfig: func(t *testing.T, h *hubforge.Hub) (string, string, string) {
				gitkit.CommitFile(t, h.BoardDir(), configengine.TemplateBaseFileRel("profiles"), "- not\n- a mapping\n", "fixture: corrupt profiles template base")
				return h.BoardDir(), h.BoardDir(), configengine.TemplateBaseFile(h.BoardDir(), "profiles")
			},
			wantInMessage:         "delete it",
			wantAbsentFromMessage: "lym config",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			h := newStaleHub(t)
			geom := geometryOf(h)
			worktree, repo, file := tc.breakConfig(t, h)
			statusBefore := gitkit.GitStatusPorcelain(t, repo)

			err := hubreconcile.Ensure(geom, hubreconcile.Options{})

			var worktreeErr *hubreconcile.WorktreeError
			if !errors.As(err, &worktreeErr) {
				t.Fatalf("Ensure error = %v; want *WorktreeError", err)
			}
			if worktreeErr.Worktree != worktree {
				t.Errorf("WorktreeError names worktree %q; want %q", worktreeErr.Worktree, worktree)
			}
			if !strings.Contains(err.Error(), file) {
				t.Errorf("message %q does not name %s", err.Error(), file)
			}
			if tc.module != "" {
				if worktreeErr.File != file {
					t.Errorf("WorktreeError.File = %q; want %q", worktreeErr.File, file)
				}
				if !strings.Contains(err.Error(), "lym config "+tc.module) {
					t.Errorf("message %q does not name lym config %s", err.Error(), tc.module)
				}
			}
			if tc.wantAbsentFromMessage != "" && strings.Contains(err.Error(), tc.wantAbsentFromMessage) {
				t.Errorf("message %q holds %q", err.Error(), tc.wantAbsentFromMessage)
			}
			if tc.wantInMessage != "" && !strings.Contains(err.Error(), tc.wantInMessage) {
				t.Errorf("message %q does not hold %q", err.Error(), tc.wantInMessage)
			}
			if _, statErr := os.Stat(file); statErr != nil {
				t.Errorf("the failed file is gone after the walk: %v", statErr)
			}
			if status := gitkit.GitStatusPorcelain(t, repo); status != statusBefore {
				t.Errorf("%s status changed by the failed walk:\nbefore:\n%s\nafter:\n%s", repo, statusBefore, status)
			}
			if _, found := stampKey(t, geom); found {
				t.Errorf("stamp written after a failed walk")
			}
			if tc.repair == nil {
				return
			}

			tc.repair(t, h)
			if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
				t.Fatalf("Ensure after the repair: %v", err)
			}
			if _, found := stampKey(t, geom); !found {
				t.Errorf("stamp absent after the repaired walk")
			}
			assertClean(t, repo)
		})
	}
}

// The logger's output is process-global, so this test does not call t.Parallel.
func TestEnsureOrWarn_WarnsWithTheWayForward(t *testing.T) {
	tiergate.Require(t, 1)
	const wayForwardText = "re-run this verb once the reconcile can finish, or run a start verb to retry it"

	tests := []struct {
		name string
		// setup breaks the hub.
		// It returns the call's options, the file or lock the Warn must name, and a repair that fixes the cause.
		// A nil repair skips the second call.
		setup func(t *testing.T, h *hubforge.Hub, geom hubreconcile.Geometry) (opts hubreconcile.Options, wantNamed string, repair func())
	}{
		{
			name: "broken config is warned about, then reconciled once fixed",
			setup: func(t *testing.T, h *hubforge.Hub, geom hubreconcile.Geometry) (hubreconcile.Options, string, func()) {
				gitkit.CommitFile(t, h.PairRecordsSibling("pair-a"), configengine.ConfigFileRel("loom"), "a: [unclosed\n", "fixture: broken loom.yaml")
				repair := func() { commitTemplate(t, h.PairRecordsSibling("pair-a"), "loom") }
				return hubreconcile.Options{}, configengine.ConfigFile(h.PairCodeWorktree("pair-a"), "loom"), repair
			},
		},
		{
			name: "held lock is warned about",
			setup: func(t *testing.T, h *hubforge.Hub, geom hubreconcile.Geometry) (hubreconcile.Options, string, func()) {
				if err := os.MkdirAll(filepath.Dir(geom.LockPath()), 0o755); err != nil {
					t.Fatalf("mkdir lock dir: %v", err)
				}
				held, err := lock.AcquireWriteLock(geom.LockPath())
				if err != nil {
					t.Fatalf("hold lock: %v", err)
				}
				t.Cleanup(func() { _ = held.Release() })
				return hubreconcile.Options{LockWait: 50 * time.Millisecond}, geom.LockPath(), nil
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newStaleHub(t)
			logs := logcapture.Capture(t)
			geom := geometryOf(h)
			opts, wantNamed, repair := tt.setup(t, h, geom)

			hubreconcile.EnsureOrWarn(geom, opts)

			for _, want := range []string{wantNamed, wayForwardText, "`lym beam start`"} {
				if !strings.Contains(logs.String(), want) {
					t.Errorf("EnsureOrWarn log lacks %q:\n%s", want, logs.String())
				}
			}
			if _, found := stampKey(t, geom); found {
				t.Errorf("stamp written after a failed reconcile")
			}
			if repair == nil {
				return
			}

			repair()
			logs.Reset()
			hubreconcile.EnsureOrWarn(geom, opts)

			if strings.Contains(logs.String(), wayForwardText) {
				t.Errorf("EnsureOrWarn warned after the repair:\n%s", logs.String())
			}
			if _, found := stampKey(t, geom); !found {
				t.Errorf("stamp absent after the repaired reconcile")
			}
		})
	}
}

func TestEnsure_ConcurrentCallsLandOneBoardCommit(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := newPrimeOnlyHub(t)
	geom := geometryOf(h)
	deleteBoardLoomDefault(t, h)
	boardBefore := commitCount(t, h.BoardDir())

	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
				t.Errorf("Ensure: %v", err)
			}
		}()
	}
	wg.Wait()

	if got := commitCount(t, h.BoardDir()); got != boardBefore+1 {
		t.Errorf("board commits %d -> %d; want exactly one", boardBefore, got)
	}
}

func TestEnsure_PairDirectoryDeletedIsSkippedAsRemoved(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := newStaleHub(t)
	geom := geometryOf(h)
	if err := os.RemoveAll(h.PairCodeWorktree("pair-a")); err != nil {
		t.Fatalf("remove pair: %v", err)
	}

	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	if _, found := stampKey(t, geom); !found {
		t.Errorf("stamp absent although the removed pair is not a failure")
	}
}

func TestEnsure_UnwiredPairIsLeftUnwrittenAndStampIsWritten(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := newStaleHub(t)
	geom := geometryOf(h)
	junction := filepath.Join(h.PairCodeWorktree("pair-a"), "_lym")
	if err := os.Remove(junction); err != nil {
		t.Fatalf("remove _lym junction: %v", err)
	}
	before := commitCount(t, h.PairRecordsSibling("pair-a"))

	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	if _, err := os.Lstat(junction); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a path now exists at the unwired junction's place (Lstat err %v); Add's wiring would refuse", err)
	}
	if got := commitCount(t, h.PairRecordsSibling("pair-a")); got != before {
		t.Errorf("unwired pair records commits %d -> %d; want none", before, got)
	}
	if _, found := stampKey(t, geom); !found {
		t.Errorf("stamp absent although an incomplete pair is stamp-neutral")
	}
}

// The logger's output is process-global, so this test does not call t.Parallel.
func TestEnsure_UnreachableBoardRemoteSkipsHubWideConfigAndLeavesStampAbsent(t *testing.T) {
	tiergate.Require(t, 1)

	h := newPrimeOnlyHub(t)
	logs := logcapture.Capture(t)
	geom := geometryOf(h)
	deleteBoardLoomDefault(t, h)
	commitOldRunSettings(t, h)
	gitkit.Git(t, h.BoardDir(), "remote", "set-url", "origin", filepath.Join(t.TempDir(), "missing.git"))
	removeConfigWriter(t, geom)
	before := commitCount(t, h.BoardDir())

	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	if got := commitCount(t, h.BoardDir()); got != before {
		t.Errorf("board commits %d -> %d; want nothing written while the remote is unreachable", before, got)
	}
	assertClean(t, h.BoardDir())
	if !strings.Contains(logs.String(), "fetch_failed") {
		t.Errorf("log lacks the fetch-failure Warn:\n%s", logs.String())
	}
	if _, found := stampKey(t, geom); found {
		t.Errorf("stamp written although the hub-wide config was skipped")
	}
	if _, err := os.Stat(configengine.ConfigWriterPath(geom.BoardDir)); err == nil {
		t.Errorf("config writer file written although the hub-wide config was skipped")
	}
	if got := boardRunSettings(t, h); !strings.Contains(got, "code_max_bounces") {
		t.Errorf("entry run_settings = %s; want the old key kept, since a skipped hub-wide write runs no carry", got)
	}
}

// TestEnsure_RenamesUnattendedInThisMachinesLocalFilesOfAMarkedHub walks a hub another machine already reinterpreted:
// the board holds the shared marker, and a pair here still sets the old level in its local beam.yaml.
func TestEnsure_RenamesUnattendedInThisMachinesLocalFilesOfAMarkedHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := newStaleHub(t)
	// The copied hub's board already tracks the marker, as one another machine reinterpreted does.
	if _, err := os.Stat(configengine.ReinterpretedMarker(h.BoardDir(), dobbyengine.AutonomyFullReinterpretationID)); err != nil {
		t.Fatalf("the fixture hub lacks the board marker: %v", err)
	}
	// This machine has not carried the rename, so it holds no marker of its own beside the build stamp.
	carried := filepath.Join(configengine.ScratchDir(h.BoardDir()), "carried-"+dobbyengine.AutonomyFullReinterpretationID)
	if err := os.Remove(carried); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("remove the machine's carried marker: %v", err)
	}
	local := configengine.LocalFile(h.PairCodeWorktree("pair-a"), "beam")
	if err := os.MkdirAll(filepath.Dir(local), 0o755); err != nil {
		t.Fatalf("create the pair's .lym config dir: %v", err)
	}
	if err := os.WriteFile(local, []byte("autonomy: unattended\n"), 0o644); err != nil {
		t.Fatalf("seed the pair's local beam.yaml: %v", err)
	}

	if err := hubreconcile.Ensure(geometryOf(h), hubreconcile.Options{}); err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	var written map[string]any
	data, err := os.ReadFile(local)
	if err != nil {
		t.Fatalf("read the pair's local beam.yaml: %v", err)
	}
	if err := yaml.Unmarshal(data, &written); err != nil || written["autonomy"] != "full" {
		t.Errorf("pair local beam.yaml = %q, %v; want autonomy full", data, err)
	}
	want := local + " beam.autonomy: unattended is retired; it now reads full"
	if mailed := orchMail.lines(h.BoardDir()); !slices.ContainsFunc(mailed, func(line string) bool { return strings.Contains(line, want) }) {
		t.Errorf("notices = %q; want one holding %q", mailed, want)
	}
}

// TestEnsure_RenamesRetiredBeamValuesInEveryWorktreesOwnFile walks a marked hub.
// Its prime and pair still set renamed values in their own tracked beam.yaml.
// Each file is rewritten and committed, and the orch is told of each.
func TestEnsure_RenamesRetiredBeamValuesInEveryWorktreesOwnFile(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := newStaleHub(t)
	if _, err := os.Stat(configengine.ReinterpretedMarker(h.BoardDir(), dobbyengine.AutonomyFullReinterpretationID)); err != nil {
		t.Fatalf("the fixture hub lacks the board marker: %v", err)
	}
	beamRel := configengine.ConfigFileRel("beam")
	gitkit.CommitFile(t, h.PrimeRecords(), beamRel, "pull_request: merge\n", "fixture: the prime's beam.yaml sets a renamed value")
	gitkit.CommitFile(t, h.PairRecordsSibling("pair-a"), beamRel, "autonomy: unattended\nmax_runs: 3\n", "fixture: the pair's beam.yaml sets a renamed value")

	if err := hubreconcile.Ensure(geometryOf(h), hubreconcile.Options{}); err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	mailed := strings.Join(orchMail.lines(h.BoardDir()), "\n")
	for _, tt := range []struct {
		records, code string
		want          map[string]any
		wantLine      string
	}{
		{h.PrimeRecords(), h.PrimeWorktree(), map[string]any{"pull_request": "trail"}, "beam.pull_request: merge is retired; it now reads trail"},
		{h.PairRecordsSibling("pair-a"), h.PairCodeWorktree("pair-a"), map[string]any{"autonomy": "full", "max_runs": 3}, "beam.autonomy: unattended is retired; it now reads full"},
	} {
		var got map[string]any
		data := readOrEmpty(t, filepath.Join(tt.records, beamRel))
		if err := yaml.Unmarshal([]byte(data), &got); err != nil || !maps.Equal(got, tt.want) {
			t.Errorf("%s beam.yaml = %q, %v; want %v", tt.records, data, err, tt.want)
		}
		assertClean(t, tt.records)
		if want := configengine.ConfigFile(tt.code, "beam") + " " + tt.wantLine; !strings.Contains(mailed, want) {
			t.Errorf("orch mail = %q; want a reconcile notice naming %q", mailed, want)
		}
	}
}

// TestEnsure_MovesTheBoardsPerTaskBeamSettingsIntoThePrime walks a board whose beam.yaml holds per-task beam settings.
// One the prime's own beam.yaml leaves unset moves into that file, committed in the prime;
// one the prime sets is only dropped, and the board's file keeps its beam.max_runs.
// A second walk finds nothing to move.
func TestEnsure_MovesTheBoardsPerTaskBeamSettingsIntoThePrime(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := newPrimeOnlyHub(t)
	geom := geometryOf(h)
	beamRel := configengine.ConfigFileRel("beam")
	gitkit.CommitFile(t, h.BoardDir(), beamRel, "autonomy: true\npull_request: \"trail\"\nmax_runs: 5\n", "fixture: per-task beam settings in the board's beam.yaml")
	gitkit.CommitFile(t, h.PrimeRecords(), beamRel, "pull_request: \"off\"\n", "fixture: the prime sets its own pull_request")
	gitkit.Git(t, h.BoardDir(), "remote", "remove", "origin")
	readValues := func(dir string) map[string]any {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(dir, beamRel))
		if err != nil {
			t.Fatalf("read %s: %v", beamRel, err)
		}
		var values map[string]any
		if err := yaml.Unmarshal(data, &values); err != nil {
			t.Fatalf("parse %q: %v", data, err)
		}
		return values
	}
	subject := "lym: move the hub's beam settings into the prime for build " + fabricengine.BinaryLabel()
	movedCommits := func() int {
		t.Helper()
		return strings.Count(gitkit.Git(t, h.PrimeRecords(), "log", "--format=%s"), subject)
	}

	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	if got, want := readValues(h.PrimeRecords()), map[string]any{"autonomy": true, "pull_request": "off"}; !maps.Equal(got, want) {
		t.Errorf("prime beam.yaml = %v; want %v", got, want)
	}
	if got, want := readValues(h.BoardDir()), map[string]any{"max_runs": 5}; !maps.Equal(got, want) {
		t.Errorf("board beam.yaml = %v; want %v", got, want)
	}
	if got := movedCommits(); got != 1 {
		t.Errorf("prime commits titled %q = %d; want 1", subject, got)
	}
	assertClean(t, h.PrimeRecords())
	assertClean(t, h.BoardDir())
	mailed := strings.Join(orchMail.lines(h.BoardDir()), "\n")
	for _, want := range []string{"beam.yaml beam.autonomy: true moved", "beam.yaml beam.pull_request: trail is dropped"} {
		if !strings.Contains(mailed, want) {
			t.Errorf("orch mail = %q; want a reconcile notice naming %q", mailed, want)
		}
	}
	if key, found := stampKey(t, geom); !found || key != runningKey() {
		t.Errorf("stamp = (%q, %v); want the running key", key, found)
	}

	if err := os.Remove(geom.StampPath()); err != nil {
		t.Fatalf("remove the stamp: %v", err)
	}
	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("second Ensure: %v", err)
	}
	if got := movedCommits(); got != 1 {
		t.Errorf("prime commits titled %q after a second walk = %d; want still 1", subject, got)
	}
}

// boardBeamSettings is a board beam.yaml holding one per-task beam setting and one worktree-wide key.
const boardBeamSettings = "autonomy: true\nmax_runs: 5\n"

// commitBoardBeamSettings gives the hub a board beam.yaml for the walk to move and no board remote.
// It returns the beam.yaml path relative to a records or board checkout.
func commitBoardBeamSettings(t *testing.T, h *hubforge.Hub) string {
	t.Helper()
	beamRel := configengine.ConfigFileRel("beam")
	gitkit.CommitFile(t, h.BoardDir(), beamRel, boardBeamSettings, "fixture: a per-task beam setting in the board's beam.yaml")
	gitkit.Git(t, h.BoardDir(), "remote", "remove", "origin")
	return beamRel
}

// TestEnsure_KeepsAMovedBeamSettingInTheBoardUntilThePrimesUpstreamHoldsIt walks a hub.
// The prime's records branch tracks an upstream.
// The first walk moves the setting into the prime and keeps it in the board's file, leaving the stamp stale;
// once the prime's branch is pushed, the next walk drops it from the board.
func TestEnsure_KeepsAMovedBeamSettingInTheBoardUntilThePrimesUpstreamHoldsIt(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := newPrimeOnlyHub(t)
	geom := geometryOf(h)
	beamRel := commitBoardBeamSettings(t, h)
	records := h.PrimeRecords()
	branch := gitkit.CurrentBranch(t, records)
	// The board's checkout shares its repository with the prime's records, so removing the board's origin removed theirs.
	// The prime's upstream is therefore a second remote of the same bare repository.
	const primeUpstream = "prime-upstream"
	gitkit.Git(t, records, "remote", "add", primeUpstream, h.RecordsBare)
	gitkit.Git(t, records, "push", "--set-upstream", primeUpstream, branch)
	boardFile, primeFile := filepath.Join(h.BoardDir(), beamRel), filepath.Join(records, beamRel)

	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	if got := readOrEmpty(t, boardFile); got != boardBeamSettings {
		t.Errorf("board beam.yaml = %q; want %q, kept until the prime's upstream holds the move", got, boardBeamSettings)
	}
	if got := readOrEmpty(t, primeFile); !strings.Contains(got, "autonomy: true") {
		t.Errorf("prime beam.yaml = %q; want the moved autonomy", got)
	}
	if _, found := stampKey(t, geom); found {
		t.Errorf("stamp written although the board keeps a setting for the prime's upstream")
	}
	mailed := strings.Join(orchMail.lines(h.BoardDir()), "\n")
	if want := "beam.yaml beam.autonomy: true moved"; !strings.Contains(mailed, want) || !strings.Contains(mailed, "until the prime's upstream branch holds the move") {
		t.Errorf("orch mail = %q; want a reconcile notice naming %q and the wait for the prime's upstream", mailed, want)
	}
	commitsAfterMove := commitCount(t, records)

	gitkit.Git(t, records, "push", primeUpstream, branch)
	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("second Ensure: %v", err)
	}

	if got := readOrEmpty(t, boardFile); strings.Contains(got, "autonomy") || !strings.Contains(got, "max_runs: 5") {
		t.Errorf("board beam.yaml = %q after the push; want autonomy dropped and max_runs kept", got)
	}
	if got := commitCount(t, records); got != commitsAfterMove {
		t.Errorf("prime records commits %d -> %d after the push; want no second move commit", commitsAfterMove, got)
	}
	if key, found := stampKey(t, geom); !found || key != runningKey() {
		t.Errorf("stamp = (%q, %v); want the running key", key, found)
	}
}

// readOrEmpty returns the file's content, "" when it is absent.
func readOrEmpty(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

// TestEnsure_LeavesBothBeamFilesWhenThePrimeCannotTakeTheMove walks a hub whose prime cannot take the move:
// a merge in progress, an uncommitted or untracked beam.yaml, or a commit that fails.
// Both files keep their bytes, the prime gets no commit and the stamp stays absent.
func TestEnsure_LeavesBothBeamFilesWhenThePrimeCannotTakeTheMove(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	tests := []struct {
		name    string
		arrange func(t *testing.T, h *hubforge.Hub, beamRel string)
		wantErr bool
	}{
		{
			name: "MidMerge",
			arrange: func(t *testing.T, h *hubforge.Hub, _ string) {
				markMergeRecord(t, h.PrimeRecords())
			},
		},
		{
			name: "UncommittedEdit",
			arrange: func(t *testing.T, h *hubforge.Hub, beamRel string) {
				gitkit.CommitFile(t, h.PrimeRecords(), beamRel, "max_runs: 2\n", "fixture: the prime's beam.yaml")
				if err := os.WriteFile(filepath.Join(h.PrimeRecords(), beamRel), []byte("max_runs: 4\n"), 0o644); err != nil {
					t.Fatalf("edit the prime's beam.yaml: %v", err)
				}
			},
		},
		{
			name: "UntrackedFile",
			arrange: func(t *testing.T, h *hubforge.Hub, beamRel string) {
				gitkit.Git(t, h.PrimeRecords(), "rm", "-q", "--ignore-unmatch", "--", filepath.ToSlash(beamRel))
				gitkit.Git(t, h.PrimeRecords(), "commit", "-q", "--allow-empty", "-m", "fixture: no tracked beam.yaml")
				path := filepath.Join(h.PrimeRecords(), beamRel)
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatalf("create the prime's config dir: %v", err)
				}
				if err := os.WriteFile(path, []byte("max_runs: 4\n"), 0o644); err != nil {
					t.Fatalf("write the prime's beam.yaml: %v", err)
				}
			},
		},
		{
			name: "RejectedCommit",
			arrange: func(t *testing.T, h *hubforge.Hub, beamRel string) {
				gitkit.CommitFile(t, h.PrimeRecords(), beamRel, "max_runs: 2\n", "fixture: the prime's beam.yaml")
				// A rejecting hook fails the commit after its file is staged.
				hook := gitkit.Git(t, h.PrimeRecords(), "rev-parse", "--path-format=absolute", "--git-path", "hooks/pre-commit")
				if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
					t.Fatalf("create the hooks dir: %v", err)
				}
				if err := os.WriteFile(hook, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
					t.Fatalf("write the pre-commit hook: %v", err)
				}
			},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newPrimeOnlyHub(t)
			geom := geometryOf(h)
			beamRel := commitBoardBeamSettings(t, h)
			tt.arrange(t, h, beamRel)
			primeFile := filepath.Join(h.PrimeRecords(), beamRel)
			primeBefore, commitsBefore := readOrEmpty(t, primeFile), commitCount(t, h.PrimeRecords())

			if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); (err != nil) != tt.wantErr {
				t.Fatalf("Ensure() error = %v; want an error: %v", err, tt.wantErr)
			}

			if got := readOrEmpty(t, primeFile); got != primeBefore {
				t.Errorf("prime beam.yaml = %q; want %q, unchanged", got, primeBefore)
			}
			if got := readOrEmpty(t, filepath.Join(h.BoardDir(), beamRel)); got != boardBeamSettings {
				t.Errorf("board beam.yaml = %q; want %q, unchanged", got, boardBeamSettings)
			}
			if got := commitCount(t, h.PrimeRecords()); got != commitsBefore {
				t.Errorf("prime records commits %d -> %d; want none", commitsBefore, got)
			}
			if staged := gitkit.Git(t, h.PrimeRecords(), "diff", "--cached", "--name-only"); staged != "" {
				t.Errorf("prime records hold %q staged; want nothing", staged)
			}
			if _, found := stampKey(t, geom); found {
				t.Errorf("stamp written although the beam setting still waits to move")
			}
		})
	}
}

// TestEnsure_ABoardWriteThatFailsAfterTheMoveKeepsTheValueInBothFiles walks a hub twice.
// The first walk's hub-wide write fails once the prime has committed the moved value.
func TestEnsure_ABoardWriteThatFailsAfterTheMoveKeepsTheValueInBothFiles(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := newPrimeOnlyHub(t)
	geom := geometryOf(h)
	beamRel := commitBoardBeamSettings(t, h)
	boardFile, primeFile := filepath.Join(h.BoardDir(), beamRel), filepath.Join(h.PrimeRecords(), beamRel)
	commitsBefore := commitCount(t, h.PrimeRecords())

	if err := hubreconcile.EnsureFailingAfterHubWideWrite(geom, hubreconcile.Options{}, errors.New("the board write is made to fail")); err == nil {
		t.Fatal("EnsureFailingAfterHubWideWrite() = nil; want the failure")
	}

	if got := readOrEmpty(t, boardFile); got != boardBeamSettings {
		t.Errorf("board beam.yaml = %q; want %q, restored", got, boardBeamSettings)
	}
	if got := readOrEmpty(t, primeFile); !strings.Contains(got, "autonomy: true") {
		t.Errorf("prime beam.yaml = %q; want the moved autonomy", got)
	}
	if got := commitCount(t, h.PrimeRecords()); got != commitsBefore+1 {
		t.Fatalf("prime records commits %d -> %d; want the move commit alone", commitsBefore, got)
	}

	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("second Ensure: %v", err)
	}

	if got := readOrEmpty(t, boardFile); strings.Contains(got, "autonomy") || !strings.Contains(got, "max_runs: 5") {
		t.Errorf("board beam.yaml = %q after the second walk; want autonomy dropped and max_runs kept", got)
	}
	if got := commitCount(t, h.PrimeRecords()); got != commitsBefore+1 {
		t.Errorf("prime records commits %d -> %d after the second walk; want no second move commit", commitsBefore, got)
	}
}

// TestEnsure_KeepsARefusedBeamValueInTheBoardAndStamps walks a board whose one per-task beam setting its key refuses.
// The value stays in the board's file, the orch is told, and nothing is left for a later walk to move.
func TestEnsure_KeepsARefusedBeamValueInTheBoardAndStamps(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := newPrimeOnlyHub(t)
	geom := geometryOf(h)
	beamRel := configengine.ConfigFileRel("beam")
	const refused = "autonomy: \"true\"\n"
	gitkit.CommitFile(t, h.BoardDir(), beamRel, refused, "fixture: a refused value in the board's beam.yaml")
	gitkit.Git(t, h.BoardDir(), "remote", "remove", "origin")
	commitsBefore := commitCount(t, h.PrimeRecords())

	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	if got := readOrEmpty(t, filepath.Join(h.BoardDir(), beamRel)); got != refused {
		t.Errorf("board beam.yaml = %q; want %q, unchanged", got, refused)
	}
	if got := commitCount(t, h.PrimeRecords()); got != commitsBefore {
		t.Errorf("prime records commits %d -> %d; want none", commitsBefore, got)
	}
	mailed := strings.Join(orchMail.lines(h.BoardDir()), "\n")
	if want := "beam.yaml beam.autonomy: true is not a value the key takes"; !strings.Contains(mailed, want) {
		t.Errorf("orch mail = %q; want a reconcile notice naming %q", mailed, want)
	}
	if key, found := stampKey(t, geom); !found || key != runningKey() {
		t.Errorf("stamp = (%q, %v); want the running key", key, found)
	}
}

// commitOldRunSettings commits a board whose one entry holds a run_settings object with an old loom key.
func commitOldRunSettings(t *testing.T, h *hubforge.Hub) {
	t.Helper()
	gitkit.CommitFile(t, h.BoardDir(), "board.json", `{"version":1,"entries":[{"id":0,"slug":"rs","title":"RS","kind":"task","labels":["bug"],`+
		`"run_settings":{"loom":{"code_max_bounces":2},"drift":{"scope":"full"}}}]}`, "fixture: an entry with an old run_settings key")
}

// boardRunSettings returns the run_settings of the board's first entry, as compact JSON with sorted keys.
func boardRunSettings(t *testing.T, h *hubforge.Hub) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(h.BoardDir(), "board.json"))
	if err != nil {
		t.Fatalf("read board.json: %v", err)
	}
	var board struct {
		Entries []struct {
			RunSettings map[string]any `json:"run_settings"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(data, &board); err != nil || len(board.Entries) == 0 {
		t.Fatalf("parse board.json %s: %v", data, err)
	}
	settings, err := json.Marshal(board.Entries[0].RunSettings)
	if err != nil {
		t.Fatalf("marshal run_settings: %v", err)
	}
	return string(settings)
}

func TestEnsure_CarriesMovedRunSettingsOnTheBoard(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := newPrimeOnlyHub(t)
	geom := geometryOf(h)
	commitOldRunSettings(t, h)
	gitkit.Git(t, h.BoardDir(), "remote", "remove", "origin")
	const carried = `{"drift":{"scope":"full"},"loom":{"code":{"max_bounces":2}}}`
	const old = `{"drift":{"scope":"full"},"loom":{"code_max_bounces":2}}`

	if err := hubreconcile.EnsureFailingRunSettingsCarry(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("EnsureFailingRunSettingsCarry: %v", err)
	}
	if got := boardRunSettings(t, h); got != old {
		t.Errorf("run_settings after a failed carry = %s; want %s, rolled back", got, old)
	}
	if _, found := stampKey(t, geom); found {
		t.Errorf("stamp written although the carry failed")
	}

	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if got := boardRunSettings(t, h); got != carried {
		t.Errorf("run_settings = %s; want %s", got, carried)
	}
	var notices []string
	for _, line := range orchMail.lines(h.BoardDir()) {
		if strings.Contains(line, "run_settings keys to their new names") {
			notices = append(notices, line)
		}
	}
	if want := "rs moved loom.code_max_bounces to loom.code.max_bounces"; len(notices) != 1 || !strings.Contains(notices[0], want) {
		t.Errorf("run_settings notices = %q; want one holding %q", notices, want)
	}
}

// TestEnsure_CarriesATemplateChangeIntoASeedOnlyConfigFile walks a board with no remote.
// The walk commits locally, asks for the board's detached sync and stamps the build without waiting on a push.
func TestEnsure_CarriesATemplateChangeIntoASeedOnlyConfigFile(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := newPrimeOnlyHub(t)
	geom := geometryOf(h)
	const lightDarn = "  darn:\n    loom: {code: {max_bounces: 1, hard_max_bounces: 2, reviewer_model: \"opus[medium]\"}}\n"
	const lightDarnSolo = "  darn:\n    loom: {code: {max_bounces: 1, hard_max_bounces: 2, reviewer_fan: \"\", reviewer_model: \"opus[medium]\"}}\n"
	const solidDarn = "  darn:\n    loom: {code: {max_bounces: 2, hard_max_bounces: 3, reviewer_model: \"opus[medium]\"}}\n"
	const solidDarnBase = "  darn:\n    loom: {code: {max_bounces: 3, hard_max_bounces: 4, reviewer_model: \"opus[medium]\"}}\n"
	const solidDarnTuned = "  darn:\n    loom: {code: {max_bounces: 5, hard_max_bounces: 4, reviewer_model: \"opus[medium]\"}}\n"
	const solidDarnFollowed = "  darn:\n    loom: {code: {max_bounces: 5, hard_max_bounces: 3, reviewer_model: \"opus[medium]\"}}\n"
	olderTemplate := strings.Replace(strings.Replace(runprofile.ConfigTemplate(), lightDarn, lightDarnSolo, 1), solidDarn, solidDarnBase, 1)
	hubProfiles := strings.Replace(olderTemplate, solidDarnBase, solidDarnTuned, 1) + "mine:\n  darn:\n    loom: {code_max_bounces: 3}\n"
	gitkit.CommitFile(t, h.BoardDir(), configengine.ConfigFileRel("profiles"), hubProfiles, "fixture: profiles seeded from an older template, with solid's darn rounds tuned")
	gitkit.CommitFile(t, h.BoardDir(), configengine.TemplateBaseFileRel("profiles"), olderTemplate, "fixture: the older template as the profiles' base")
	gitkit.Git(t, h.BoardDir(), "remote", "remove", "origin")

	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	got, err := os.ReadFile(configengine.ConfigFile(h.BoardDir(), "profiles"))
	if err != nil {
		t.Fatalf("read the board's profiles.yaml: %v", err)
	}
	if strings.Contains(string(got), lightDarnSolo) || !strings.Contains(string(got), lightDarn) {
		t.Errorf("board profiles.yaml = %q; want light's darn block to follow the template and drop its solo fan", got)
	}
	if strings.Contains(string(got), "code_max_bounces") {
		t.Errorf("board profiles.yaml = %q; want the operator's added profile's old key nested", got)
	}
	if !strings.Contains(string(got), solidDarnFollowed) {
		t.Errorf("board profiles.yaml = %q; want the operator's tuned solid code.max_bounces kept and the untouched code.hard_max_bounces updated", got)
	}
	if base, err := os.ReadFile(configengine.TemplateBaseFile(h.BoardDir(), "profiles")); err != nil || !strings.HasSuffix(string(base), runprofile.ConfigTemplate()) {
		t.Errorf("board profiles.template-base = %q, %v; want it to end with the running template", base, err)
	}
	committed := lastWriteCommitFiles(t, h.BoardDir())
	for _, rel := range []string{configengine.ConfigFileRel("profiles"), configengine.TemplateBaseFileRel("profiles")} {
		if !strings.Contains(committed, filepath.ToSlash(rel)) {
			t.Errorf("the walk's board commit holds %q; want it to carry %s", committed, rel)
		}
	}
	assertClean(t, h.BoardDir())
	if got := boardSyncs.count(h.BoardDir()); got != 1 {
		t.Errorf("detached board syncs = %d; want one", got)
	}
	if key, found := stampKey(t, geom); !found || key != runningKey() {
		t.Errorf("stamp = %q (found %v); want the running key, since the walk never waits on the board's push", key, found)
	}
	mailed := orchMail.lines(h.BoardDir())
	for _, want := range []string{
		"profiles.yaml removed light.darn.loom.code.reviewer_fan",
		"profiles.yaml updated solid.darn.loom.code.hard_max_bounces: 4 -> 3",
		"profiles.yaml kept the hub's solid.darn.loom.code.max_bounces: file 5, template 2",
		"profiles.yaml mine.darn moved loom.code_max_bounces to loom.code.max_bounces",
	} {
		if !strings.Contains(strings.Join(mailed, "\n"), want) {
			t.Errorf("orch mail = %q; want a reconcile notice naming %q", mailed, want)
		}
	}

	// The first walk records the template in the base, so a second walk has nothing to carry or report and mails nothing.
	if err := os.Remove(geom.StampPath()); err != nil {
		t.Fatalf("remove the stamp: %v", err)
	}
	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("second Ensure: %v", err)
	}
	if after := orchMail.lines(h.BoardDir()); len(after) != len(mailed) {
		t.Errorf("orch mail after the second walk = %q; want nothing beyond the first walk's", after[len(mailed):])
	}
}

func TestEnsure_MovesOldConfigKeysAndMailsTheMoves(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := newStaleHub(t)
	geom := geometryOf(h)
	const oldKey = "code_max_bounces: 2\n"
	gitkit.CommitFile(t, h.BoardDir(), loomDefaultRel, oldKey, "fixture: an old loom key in the hub base")
	gitkit.Git(t, h.BoardDir(), "remote", "remove", "origin")
	writeOldKey := func(path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
		}
		if err := os.WriteFile(path, []byte(oldKey), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	primeFile := configengine.ConfigFile(h.PrimeWorktree(), "loom")
	pairLocal := configengine.LocalFile(h.PairCodeWorktree("pair-a"), "loom")
	writeOldKey(primeFile)
	writeOldKey(pairLocal)
	moveNotices := func() []string {
		var notices []string
		for _, line := range orchMail.lines(h.BoardDir()) {
			if strings.Contains(line, "moved config keys to their new names") {
				notices = append(notices, line)
			}
		}
		return notices
	}

	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	boardFile := configengine.ConfigFile(h.BoardDir(), "loom")
	for _, path := range []string{boardFile, primeFile, pairLocal} {
		got, err := os.ReadFile(path)
		if err != nil || strings.Contains(string(got), "code_max_bounces") || !strings.Contains(string(got), "max_bounces: 2") {
			t.Errorf("%s = %q, %v; want the old key nested", path, got, err)
		}
	}
	assertClean(t, h.BoardDir())
	assertClean(t, h.PrimeRecords())
	notices := moveNotices()
	if len(notices) != 1 {
		t.Fatalf("move notices = %q; want one", notices)
	}
	for _, path := range []string{boardFile, primeFile, pairLocal} {
		if want := path + " moved loom.code_max_bounces to loom.code.max_bounces"; !strings.Contains(notices[0], want) {
			t.Errorf("move notice = %q; want it to hold %q", notices[0], want)
		}
	}

	if err := os.Remove(geom.StampPath()); err != nil {
		t.Fatalf("remove the stamp: %v", err)
	}
	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("second Ensure: %v", err)
	}
	if got := moveNotices(); len(got) != 1 {
		t.Errorf("move notices after the second walk = %q; want nothing new", got)
	}

	writeOldKey(pairLocal)
	if err := hubreconcile.Ensure(geom, hubreconcile.Options{Pair: filepath.Join(h.Path, "pair-a")}); err != nil {
		t.Fatalf("pair Ensure: %v", err)
	}
	if got, err := os.ReadFile(pairLocal); err != nil || strings.Contains(string(got), "code_max_bounces") {
		t.Errorf("%s = %q, %v after the pair call; want the old key moved", pairLocal, got, err)
	}
	if got := moveNotices(); len(got) != 1 {
		t.Errorf("move notices after the pair call = %q; want the pair call to mail nothing", got)
	}

	// A walk that fails in a pair, after the hub-wide commit, still mails what it moved.
	gitkit.CommitFile(t, h.BoardDir(), loomDefaultRel, oldKey, "fixture: an old loom key in the hub base again")
	gitkit.CommitFile(t, h.PairRecordsSibling("pair-a"), configengine.ConfigFileRel("loom"), "a: [unclosed\n", "fixture: broken loom.yaml")
	if err := os.Remove(geom.StampPath()); err != nil {
		t.Fatalf("remove the stamp: %v", err)
	}
	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err == nil {
		t.Fatal("Ensure over a broken pair config = nil; want the walk to fail")
	}
	notices = moveNotices()
	if want := boardFile + " moved loom.code_max_bounces to loom.code.max_bounces"; len(notices) != 2 || !strings.Contains(notices[1], want) {
		t.Errorf("move notices after the failed walk = %q; want a second one holding %q", notices, want)
	}
}

// lastWriteCommitFiles returns the paths of the board repo's newest commit that is not an append to the event record.
// board is the board repo's path.
func lastWriteCommitFiles(t *testing.T, board string) string {
	t.Helper()
	return gitkit.Git(t, board, "log", "-1", "--name-only", "--format=", "--invert-grep", "--grep=^hub events: append$")
}

// unpushedHubWide is a hub whose board holds a hub-wide config commit that origin has not taken.
// The detached board sync is recorded and never run, so the commit stays unpushed.
// origin is the records remote, and hubWidePath is the config file the commit changed.
// before counts the board's commits before that commit.
// The build stamp is absent, so the next walk of the hub walks it again.
type unpushedHubWide struct {
	hub         *hubforge.Hub
	geom        hubreconcile.Geometry
	board       string
	branch      string
	origin      string
	hubWidePath string
	before      int
}

// arrangeUnpushedHubWide brings the fresh hub h to an unpushedHubWide by running the walk once.
// The walk stamps the build and asks for the board's detached sync, and the stamp is then removed.
func arrangeUnpushedHubWide(t *testing.T, h *hubforge.Hub) *unpushedHubWide {
	t.Helper()

	geom := geometryOf(h)
	board := h.BoardDir()
	deleteBoardLoomDefault(t, h)
	branch := gitkit.CurrentBranch(t, board)
	gitkit.Git(t, board, "push", "-u", "origin", branch)
	origin := gitkit.Git(t, board, "remote", "get-url", "origin")
	before := commitCount(t, board)

	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("first Ensure: %v", err)
	}
	if got := commitCount(t, board); got != before+1 {
		t.Fatalf("board commits %d -> %d; want the hub-wide commit landed locally", before, got)
	}
	if key, found := stampKey(t, geom); !found || key != runningKey() {
		t.Fatalf("stamp = %q (found %v); want the running key although the hub-wide commit was not pushed", key, found)
	}
	// The first walk of a hub also commits each seed-only module's template base, which is no config file.
	var changed []string
	for _, path := range strings.Fields(gitkit.Git(t, board, "show", "--name-only", "--format=", "HEAD")) {
		if !strings.HasSuffix(path, ".template-base") {
			changed = append(changed, path)
		}
	}
	if len(changed) != 1 {
		t.Fatalf("the hub-wide commit changed %v besides the template bases; want one config file", changed)
	}
	if err := os.Remove(geom.StampPath()); err != nil {
		t.Fatalf("remove the stamp: %v", err)
	}

	return &unpushedHubWide{hub: h, geom: geom, board: board, branch: branch, origin: origin, hubWidePath: changed[0], before: before}
}

// moveUpstream commits rel on origin's board branch from a second clone.
func (u *unpushedHubWide) moveUpstream(t *testing.T, rel, content string) {
	t.Helper()

	clone := filepath.Join(t.TempDir(), "second")
	gitkit.Git(t, filepath.Dir(clone), "clone", "--branch", u.branch, u.origin, clone)
	gitkit.CommitFile(t, clone, rel, content, "fixture: upstream moves")
	gitkit.Git(t, clone, "push", "origin", u.branch)
}

// TestEnsure_UnpushedHubWideCommitIsReplayedOverAnUpstreamMovedOnOtherPaths reruns over an unpushed hub-wide commit.
// A rerun with nothing new to commit still asks for the board's sync, so the earlier commit is pushed too.
// Once the upstream moves on other paths, the next walk replays the commit under it and stamps the build.
func TestEnsure_UnpushedHubWideCommitIsReplayedOverAnUpstreamMovedOnOtherPaths(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	// The copy is taken before the Bolt replayer is installed, so no template build runs under it.
	h := newPrimeOnlyHub(t)
	boardkit.InstallReplay(t)
	u := arrangeUnpushedHubWide(t, h)

	if err := hubreconcile.Ensure(u.geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("rerun Ensure: %v", err)
	}
	if got := commitCount(t, u.board); got != u.before+1 {
		t.Fatalf("rerun changed the board commits: %d -> %d; want no new commit", u.before+1, got)
	}
	if got := boardSyncs.count(u.board); got != 2 {
		t.Fatalf("detached board syncs = %d; want one per run, the rerun's carrying the earlier commit", got)
	}
	if err := os.Remove(u.geom.StampPath()); err != nil {
		t.Fatalf("remove the stamp: %v", err)
	}
	u.moveUpstream(t, "moved-upstream.txt", "moved\n")

	if err := hubreconcile.Ensure(u.geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("Ensure over the moved upstream: %v", err)
	}

	if got := commitCount(t, u.board); got != u.before+2 {
		t.Errorf("Ensure over the moved upstream left %d board commits, want the replayed hub-wide commit over the moved upstream (%d)", got, u.before+2)
	}
	if key, found := stampKey(t, u.geom); !found || key != runningKey() {
		t.Errorf("stamp = %q (found %v); want the running key once the hub-wide commit is replayed", key, found)
	}
}

// The logger's output is process-global, so this test does not call t.Parallel.
func TestEnsure_UnpushedHubWideCommitOverAnUpstreamThatChangedTheSameFileLeavesStampAbsent(t *testing.T) {
	tiergate.Require(t, 1)
	// The copy is taken before the Bolt replayer is installed, so no template build runs under it.
	h := newPrimeOnlyHub(t)
	boardkit.InstallReplay(t)
	logs := logcapture.Capture(t)
	u := arrangeUnpushedHubWide(t, h)
	u.moveUpstream(t, u.hubWidePath, "fixer_timeout_min: 7\n")

	if err := hubreconcile.Ensure(u.geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("second Ensure: %v", err)
	}

	if got := commitCount(t, u.board); got != u.before+1 {
		t.Errorf("second Ensure changed the board commits: %d -> %d; want no new commit", u.before+1, got)
	}
	for _, want := range []string{u.hubWidePath, "lym board sync"} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("log lacks the divergence Warn naming %q:\n%s", want, logs.String())
		}
	}
	if _, found := stampKey(t, u.geom); found {
		t.Errorf("stamp written although the hub-wide commit is still unpushed")
	}
}

// refusingSeam is a worktree seam whose render of a made worktree always fails.
type refusingSeam struct{}

func (refusingSeam) Made(fabriclayout.WorktreeEvent) error {
	return errors.New("the seam refuses")
}

func (refusingSeam) TookIn(fabriclayout.WorktreeEvent) error { return nil }

// renderedFiles are the heddle file targets a walk renders into each worktree's anchor.
var renderedFiles = []string{"CLAUDE.local.md", "AGENTS.override.md"}

// TestEnsure_RendersTheHeddleFileTargetsOfEveryWalkedWorktree does not call t.Parallel:
// it installs the process-wide worktree seam.
// The row of a refusing seam runs alone first; the other rows then share heddle's seam and run in parallel.
func TestEnsure_RendersTheHeddleFileTargetsOfEveryWalkedWorktree(t *testing.T) {
	tiergate.Require(t, 1)

	t.Run("FailingSeam", func(t *testing.T) {
		t.Cleanup(fabricengine.InstallWorktreeSeam(refusingSeam{}))
		ensureAndAssertRendered(t, "", func(*hubforge.Hub) []string { return nil })
	})

	t.Cleanup(fabricengine.InstallWorktreeSeam(heddleengine.Seam{}))
	tests := []struct {
		name string
		// pair is the pair directory under the hub that Options.Pair names, empty for the hub-wide walk.
		pair string
		// rendered returns the worktree roots whose anchors end up holding the rendered files.
		rendered func(h *hubforge.Hub) []string
	}{
		{
			name:     "StaleWalk",
			rendered: func(h *hubforge.Hub) []string { return []string{h.PrimeWorktree(), h.PairCodeWorktree("pair-a")} },
		},
		{
			name:     "PairCall",
			pair:     "pair-a",
			rendered: func(h *hubforge.Hub) []string { return []string{h.PairCodeWorktree("pair-a")} },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ensureAndAssertRendered(t, tt.pair, tt.rendered)
		})
	}
	t.Run("PairRegisteredDuringTheWalkIsReconciledBeforeTheStamp", func(t *testing.T) {
		t.Parallel()

		h := newPrimeOnlyHub(t)
		geom := geometryOf(h)
		listings := 0
		hook := func() {
			listings++
			if listings != 1 {
				return
			}
			hubforge.AddPair(t, h, "late")
			for _, name := range renderedFiles {
				if err := os.Remove(filepath.Join(h.PairCodeWorktree("late"), name)); err != nil && !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("remove %s from the late pair: %v", name, err)
				}
			}
		}

		if err := hubreconcile.EnsureWithHooks(geom, hubreconcile.Options{}, hook, nil); err != nil {
			t.Fatalf("Ensure: %v", err)
		}

		for _, name := range renderedFiles {
			content, err := os.ReadFile(filepath.Join(h.PairCodeWorktree("late"), name))
			if err != nil || !strings.HasPrefix(string(content), heddleengine.Marker) {
				t.Errorf("%s of the late pair = %q, %v; want a file rendered by the walk", name, content, err)
			}
		}
		assertClean(t, h.PairRecordsSibling("late"))
		if _, found := stampKey(t, geom); !found {
			t.Errorf("stamp absent after the walk")
		}
	})
}

// ensureAndAssertRendered removes the rendered files from every worktree of a stale hub and walks it.
// pair names the pair directory of a single-pair call, empty for the hub-wide walk.
// It asserts that the anchors of the worktree roots rendered returns hold the files again, and no other anchor does.
// It also asserts that only the hub-wide walk stamps the build.
func ensureAndAssertRendered(t *testing.T, pair string, rendered func(h *hubforge.Hub) []string) {
	t.Helper()

	h := newStaleHub(t)
	geom := geometryOf(h)
	worktrees, err := fabricengine.CodeWorktrees(h.PrimeWorktree())
	if err != nil {
		t.Fatalf("CodeWorktrees() error = %v", err)
	}
	for _, w := range worktrees {
		for _, name := range renderedFiles {
			if err := os.Remove(filepath.Join(w.Anchor, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("remove %s from %s: %v", name, w.Anchor, err)
			}
		}
	}
	options := hubreconcile.Options{}
	if pair != "" {
		options.Pair = filepath.Join(h.Path, pair)
	}

	if err := hubreconcile.Ensure(geom, options); err != nil {
		t.Fatalf("Ensure() error = %v; want nil whatever the seam does", err)
	}

	want := rendered(h)
	for _, w := range worktrees {
		for _, name := range renderedFiles {
			content, err := os.ReadFile(filepath.Join(w.Anchor, name))
			if slices.Contains(want, w.Path) {
				if err != nil || !strings.HasPrefix(string(content), heddleengine.Marker) {
					t.Errorf("%s of %s = %q, %v; want a file rendered by heddle", name, w.Path, content, err)
				}
			} else if !errors.Is(err, os.ErrNotExist) {
				t.Errorf("%s of %s = %q, %v; want it absent", name, w.Path, content, err)
			}
		}
	}
	key, found := stampKey(t, geom)
	if wantStamp := pair == ""; wantStamp != (found && key == runningKey()) {
		t.Errorf("stamp = %q (found %v); want the running key written: %v", key, found, wantStamp)
	}
}
