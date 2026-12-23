// ensure_integration_test.go drives Ensure through broad flows over real hubforge hubs.
// Each flow keeps to what only git and a real hub show; the walk's decisions are table rows that need no hub.
// One flow walks a stale hub holding every kind of change a walk carries.
// It then walks the hub again, as a pair call and as a failed walk.
// Others cover concurrent walks beside a mid-merge skip and pairs that come and go.
// More cover a failed board write and the fold of the prime's config files into the board's.
// They also cover an unpushed hub-wide commit, a failed pair commit beside another process's write,
// and a walk with no notifier, no working worktree seam and a board remote it cannot reach.
// One more covers a board with no config yet, where the walk marks every reinterpretation and mails nothing.
// The test that swaps the process's notifier and worktree seam runs alone; every other test runs in parallel.

package hubreconcile_test

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/heddleengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubreconcile"
	"github.com/Knatte18/loomyard/internal/languageconfig"
	"github.com/Knatte18/loomyard/internal/loomengine"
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

// removeStamp removes the hub's build stamp, so the next Ensure walks the hub.
func removeStamp(t *testing.T, geom hubreconcile.Geometry) {
	t.Helper()

	if err := os.Remove(geom.StampPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("remove the stamp: %v", err)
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

// assertStamped fails unless the hub's stamp names the running build when want is set, and holds no stamp otherwise.
func assertStamped(t *testing.T, geom hubreconcile.Geometry, want bool, when string) {
	t.Helper()

	key, found := stampKey(t, geom)
	if want && (!found || key != runningKey()) {
		t.Errorf("stamp %s = (%q, %v); want the running key", when, key, found)
	}
	if !want && found {
		t.Errorf("stamp %s = %q; want none", when, key)
	}
}

// writeCurrentStamp marks the hub as reconciled by the test binary's build.
func writeCurrentStamp(t *testing.T, geom hubreconcile.Geometry) {
	t.Helper()

	data, err := json.Marshal(map[string]string{"build_key": runningKey()})
	if err != nil {
		t.Fatalf("marshal stamp: %v", err)
	}
	writeFile(t, geom.StampPath(), string(data))
}

// writeFile writes content to path, creating its directory.
func writeFile(t *testing.T, path, content string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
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

// assertConfigDirClean fails when the board's config dir has uncommitted changes.
// The carry of the board entries leaves board.json and the board's rendered files to the board's own sync,
// so a walk that carries them is judged by the config dir alone.
func assertConfigDirClean(t *testing.T, board string) {
	t.Helper()

	if status := gitkit.Git(t, board, "status", "--porcelain", "--", configengine.ConfigDir(board)); status != "" {
		t.Errorf("the board's config dir is dirty after Ensure:\n%s", status)
	}
}

// assertBoardTrackedCleanBut fails when a tracked path of the board but except has uncommitted changes.
// The walk rewrites an entry's run_settings in board.json and leaves that file to the board's own sync.
// The rendered files stay untracked in the checkout, so only tracked paths are judged.
func assertBoardTrackedCleanBut(t *testing.T, board, except string) {
	t.Helper()

	if status := gitkit.Git(t, board, "status", "--porcelain", "--untracked-files=no", "--", ".", ":(exclude)"+except); status != "" {
		t.Errorf("the board has tracked changes after Ensure outside %s:\n%s", except, status)
	}
}

// markMergeRecord writes a fabric merge record into the records worktree's gitdir.
func markMergeRecord(t *testing.T, recordsDir string) {
	t.Helper()

	path := gitkit.Git(t, recordsDir, "rev-parse", "--path-format=absolute", "--git-path", "fabric-merge.json")
	if err := os.WriteFile(path, []byte(`{"verb":"merge-in","source":"other"}`), 0o644); err != nil {
		t.Fatalf("write merge record: %v", err)
	}
}

// markForeignMerge leaves a MERGE_HEAD in the code worktree's gitdir.
func markForeignMerge(t *testing.T, codeDir string) {
	t.Helper()

	head := gitkit.RevParse(t, codeDir, "HEAD")
	path := gitkit.Git(t, codeDir, "rev-parse", "--path-format=absolute", "--git-path", "MERGE_HEAD")
	if err := os.WriteFile(path, []byte(head+"\n"), 0o644); err != nil {
		t.Fatalf("write MERGE_HEAD: %v", err)
	}
}

// staleHub is a hub with the pair pair-a and no build stamp.
// The test binary builds its template once, however many tests copy it.
// A test whose rules concern the prime alone walks the pair too, as a pair holding the template's config moves nothing.
var staleHub = &hubforge.Registration{
	Key:  "hubreconcile-stale",
	Base: hubforge.Shape{Anchor: ".", Pairs: []string{"pair-a"}},
}

// newStaleHub returns the test's own copy of the staleHub template.
// Its worktrees' anchors are their roots.
func newStaleHub(t *testing.T) *hubforge.Hub {
	t.Helper()
	return hubforge.CopyRegistered(t, staleHub)
}

// newerHubWideKey is a fabric key the running template lacks, as a newer binary writes.
const newerHubWideKey = "newer_fixture_key: 1"

// newerWorktreeKey is a logger key the running template lacks.
// The test plants it in the pair's worktree file.
const newerWorktreeKey = "newer_worktree_key: 1"

// oldLoomKey is a loom config file holding one key under its old name.
const oldLoomKey = "code_max_bounces: 2\n"

// movedLoomKey is what a walk's notice says of a file whose oldLoomKey it moved.
const movedLoomKey = " moved loom.code_max_bounces to loom.code.max_bounces"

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

// TestEnsure_FailedPairCommitKeepsAConfigFileWrittenBesideTheWalk pins the undo of a pair's failed commit.
// The undo covers only the walk's own writes.
// A local override that another process writes after the walk's writes, as an operator may, keeps its bytes.
func TestEnsure_FailedPairCommitKeepsAConfigFileWrittenBesideTheWalk(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := newStaleHub(t)
	geom := geometryOf(h)
	pair := h.PairCodeWorktree("pair-a")
	gitkit.CommitFile(t, h.PairRecordsSibling("pair-a"), configengine.ConfigFileRel("loom"), oldLoomKey, "fixture: an old loom key the walk moves")
	override := configengine.LocalFile(pair, "beam")
	const overrideContent = "autonomy: off\n"
	beforeCommit := func(worktreePath string) {
		if worktreePath != pair {
			return
		}
		if err := os.MkdirAll(filepath.Dir(override), 0o755); err != nil {
			t.Error(err)
		}
		if err := os.WriteFile(override, []byte(overrideContent), 0o644); err != nil {
			t.Error(err)
		}
		// A held index lock fails the commit without a merge.
		for _, repo := range []string{pair, h.PairRecordsSibling("pair-a")} {
			gitDir := strings.TrimSpace(gitkit.Git(t, repo, "rev-parse", "--absolute-git-dir"))
			if err := os.WriteFile(filepath.Join(gitDir, "index.lock"), nil, 0o644); err != nil {
				t.Error(err)
			}
		}
	}

	err := hubreconcile.EnsureWithHooks(geom, hubreconcile.Options{Pair: filepath.Join(h.Path, "pair-a")}, nil, beforeCommit)

	var worktreeErr *hubreconcile.WorktreeError
	if !errors.As(err, &worktreeErr) {
		t.Fatalf("Ensure error = %v; want *WorktreeError from the failed commit", err)
	}
	if got, readErr := os.ReadFile(override); readErr != nil || string(got) != overrideContent {
		t.Errorf("%s = %q, %v after the failed walk; want the override written beside it kept: %q", override, got, readErr, overrideContent)
	}
	if got := readOrEmpty(t, configengine.ConfigFile(pair, "loom")); got != oldLoomKey {
		t.Errorf("loom.yaml = %q after the failed walk; want the walk's own move undone: %q", got, oldLoomKey)
	}
}

// walkCommitFilter limits a git log of the board repo to the commits that are neither an append to the event record
// nor a board write's commit of its own files.
var walkCommitFilter = []string{"--invert-grep", "--grep=^hub events: append$", "--grep=^board write$"}

// walkLog returns a git log of the board repo at board over the commits walkCommitFilter keeps, with the given log arguments.
func walkLog(t *testing.T, board string, args ...string) string {
	t.Helper()
	return gitkit.Git(t, board, append(append([]string{"log"}, args...), walkCommitFilter...)...)
}

// lastWriteCommitFiles returns the paths of the board repo's newest commit that walkCommitFilter keeps.
// board is the board repo's path.
func lastWriteCommitFiles(t *testing.T, board string) []string {
	t.Helper()
	return strings.Fields(walkLog(t, board, "-1", "--name-only", "--format="))
}

// linesHolding returns the lines mailed to board's orch that hold text.
func linesHolding(board, text string) []string {
	var held []string
	for _, line := range orchMail.lines(board) {
		if strings.Contains(line, text) {
			held = append(held, line)
		}
	}
	return held
}

// assertMailed fails unless the lines mailed to board's orch hold each of wants.
func assertMailed(t *testing.T, board string, wants ...string) {
	t.Helper()

	mailed := strings.Join(orchMail.lines(board), "\n")
	for _, want := range wants {
		if !strings.Contains(mailed, want) {
			t.Errorf("orch mail = %q; want a reconcile notice naming %q", mailed, want)
		}
	}
}

// assertSlackFlagMailedOnce fails unless exactly one line mailed to board's orch holds the flag on slack.yaml.
func assertSlackFlagMailedOnce(t *testing.T, board string) {
	t.Helper()

	if flags := linesHolding(board, "slack.yaml remind_after_min 0 needs a decision"); len(flags) != 1 {
		t.Errorf("reinterpretation flags mailed = %q; want one line", flags)
	}
}

// assertReinterpretationDone fails unless the board tracks the test-only reinterpretation's marker,
// and its slack.yaml still holds slack.
func assertReinterpretationDone(t *testing.T, board, slack string) {
	t.Helper()

	if !slices.Contains(gitkit.LsFiles(t, board), fakeMarkerRel()) {
		t.Errorf("the board does not track %s after the walk", fakeMarkerRel())
	}
	if got := readOrEmpty(t, configengine.ConfigFile(board, "slack")); got != slack {
		t.Errorf("board slack.yaml = %q; want %q", got, slack)
	}
}

// foldNotice returns the reconcile notice line for the prime's file of module folded into the board's.
func foldNotice(h *hubforge.Hub, module string) string {
	return module + ".yaml: the prime's " + configengine.ConfigFile(h.PrimeWorktree(), module) +
		" folded into " + configengine.ConfigFile(h.BoardDir(), module)
}

// primeFoldCommits returns how many commits of the records checkout at dir carry the fold subject of the running build.
func primeFoldCommits(t *testing.T, dir string) int {
	t.Helper()

	subject := hubreconcile.PrimeFoldCommitSubjectPrefix + fabricengine.BinaryLabel()
	count := 0
	for _, got := range strings.Split(gitkit.Git(t, dir, "log", "--format=%s"), "\n") {
		if got == subject {
			count++
		}
	}
	return count
}

// renderedFiles are the heddle file targets a walk renders into each worktree's anchor.
var renderedFiles = []string{"CLAUDE.local.md", "AGENTS.override.md"}

// removeRenderedFiles removes the rendered heddle files from each anchor.
func removeRenderedFiles(t *testing.T, anchors ...string) {
	t.Helper()

	for _, anchor := range anchors {
		for _, name := range renderedFiles {
			if err := os.Remove(filepath.Join(anchor, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("remove %s from %s: %v", name, anchor, err)
			}
		}
	}
}

// assertRendered fails unless anchor holds every rendered heddle file when want is set, and none otherwise.
func assertRendered(t *testing.T, anchor string, want bool) {
	t.Helper()

	for _, name := range renderedFiles {
		content, err := os.ReadFile(filepath.Join(anchor, name))
		if want && (err != nil || !strings.HasPrefix(string(content), heddleengine.Marker)) {
			t.Errorf("%s of %s = %q, %v; want a file rendered by heddle", name, anchor, content, err)
		}
		if !want && !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s of %s = %q, %v; want it absent", name, anchor, content, err)
		}
	}
}

// TestEnsure_StaleWalk walks a stale hub holding every kind of change a walk carries.
// Its stamp names the running build, but a deleted repo default makes that stamp stale.
// The board is one commit behind its upstream, so the walk pulls it first.
// The walk keeps keys a newer binary wrote, moves old keys and renames retired values.
// It folds the prime's committed beam.yaml and loom.yaml into the board's files, and the prime commits their removal.
// It applies a reinterpretation, carries a template change into a seed-only file and reseeds the deleted default.
// It moves the hub to two autonomy levels and carries drift.judge_ask_parent's new default through every file kind,
// and a false set again after the carries is kept by the second walk.
// It writes scribe's new skill names into a language.yaml that holds the old ones.
// A second walk commits and mails nothing, yet asks for the board's sync again, so a commit left unpushed is pushed too.
// A pair call reconciles its pair alone.
// A walk that fails in the pair names the file, leaves its tree as it was and still mails what it moved.
func TestEnsure_StaleWalk(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := newStaleHub(t)
	geom := geometryOf(h)
	board := h.BoardDir()
	prime, pair := h.PrimeWorktree(), h.PairCodeWorktree("pair-a")
	primeRecords, pairRecords := h.PrimeRecords(), h.PairRecordsSibling("pair-a")
	beamRel := configengine.ConfigFileRel("beam")
	slackRel := configengine.ConfigFileRel("slack")

	hubforge.SeedFabricConfig(t, h, newerHubWideKey+"\n")
	gitkit.CommitFile(t, pairRecords, configengine.ConfigFileRel("logger"), newerWorktreeKey+"\n", "fixture: a key the template lacks")
	lensesDefault := configengine.ConfigFileRel("lenses")
	gitkit.Git(t, board, "rm", "-q", lensesDefault)
	gitkit.Git(t, board, "commit", "-q", "-m", "fixture: delete lenses default")
	// A hub with no lenses.yaml anywhere has no prime copy to seed the board's default from.
	for _, records := range []string{primeRecords, pairRecords} {
		gitkit.Git(t, records, "rm", "-q", "--ignore-unmatch", "--", lensesDefault)
		gitkit.Git(t, records, "commit", "-q", "--allow-empty", "-m", "fixture: delete lenses file")
	}
	gitkit.CommitFile(t, board, loomDefaultRel, oldLoomKey, "fixture: an old loom key in the hub base")
	boardLoom, primeLoom, pairLoomLocal := configengine.ConfigFile(board, "loom"), configengine.ConfigFile(prime, "loom"), configengine.LocalFile(pair, "loom")
	gitkit.CommitFile(t, primeRecords, loomDefaultRel, oldLoomKey, "fixture: the prime's loom.yaml holds an old key")
	writeFile(t, pairLoomLocal, oldLoomKey)
	gitkit.CommitFile(t, primeRecords, beamRel, "pull_request: \"off\"\n", "fixture: the prime's beam.yaml sets pull_request")
	gitkit.CommitFile(t, pairRecords, beamRel, "autonomy: false\nmax_runs: 3\nautonomy_cells:\n  task-from-note@full: operator\n",
		"fixture: the pair's beam.yaml sets a renamed value and a cell of a folded row")
	// The copied hub's board tracks the markers of the reinterpretations under test.
	// They move the hub to two autonomy levels and carry drift.judge_ask_parent's new default.
	// They also flag the settings that now apply at every level, and rename scribe's skills.
	// This machine has carried the default change into its local drift files.
	// Every one of those steps is made pending again, so the walk carries each file kind.
	var pendingMarkers []string
	for _, id := range []string{
		dobbyengine.AutonomyLevelsReinterpretationID, dobbyengine.ProfileAutonomyLevelsReinterpretationID,
		dobbyengine.AutonomyTwoLevelsReinterpretationID, dobbyengine.ProfileAutonomyTwoLevelsReinterpretationID,
		driftengine.JudgeAskParentDefaultReinterpretationID, driftengine.ProfileJudgeAskParentDefaultReinterpretationID,
		loomengine.RaddleAutoApproveEveryLevelReinterpretationID, loomengine.DiscussionInteractiveEveryLevelReinterpretationID,
		languageconfig.ScribeCodeSkillsReinterpretationID,
	} {
		pendingMarkers = append(pendingMarkers, filepath.ToSlash(configengine.ReinterpretedMarkerRel(id)))
	}
	gitkit.Git(t, board, append([]string{"rm", "-q", "--"}, pendingMarkers...)...)
	gitkit.Git(t, board, "commit", "-q", "-m", "fixture: the reinterpretations under test not yet applied")
	if err := os.Remove(filepath.Join(configengine.ScratchDir(board), "carried-"+driftengine.JudgeAskParentDefaultReinterpretationID)); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("remove the machine's carried marker: %v", err)
	}
	pairBeamLocal := configengine.LocalFile(pair, "beam")
	writeFile(t, pairBeamLocal, "autonomy: off\n")
	gitkit.CommitFile(t, board, beamRel, "autonomy: off\nautonomy_cells:\n  task-from-note@full: operator\n  release-draft@halts: orch\n  resume@halts: operator\n",
		"fixture: the hub's beam.yaml holds the retired level off and cells of folded and removed rows")
	driftRel, motifRel := configengine.ConfigFileRel("drift"), configengine.ConfigFileRel("motif")
	pairDriftLocal := configengine.LocalFile(pair, "drift")
	gitkit.CommitFile(t, board, driftRel, "judge_ask_parent: false\njudge_interactive: true\n", "fixture: the hub's drift.yaml holds an explicit judge_ask_parent false")
	gitkit.CommitFile(t, board, motifRel, "discussion:\n  interactive: true\n", "fixture: the hub's motif.yaml sets discussion.interactive")
	gitkit.CommitFile(t, board, configengine.ConfigFileRel("language"),
		"skills: ['scribe:golang-comments', 'scribe:golang-testing', 'scribe:golang-code', 'scribe:golang-build', 'scribe:python-comments'] # such as scribe:golang-comments\n",
		"fixture: the hub's language.yaml names scribe's old skills beside a new one")
	writeFile(t, pairDriftLocal, "judge_ask_parent: false\n")
	gitkit.CommitFile(t, board, "board.json", `{"version":1,"entries":[{"id":0,"slug":"rs","title":"RS","kind":"task","labels":["bug"],`+
		`"run_settings":{"beam":{"autonomy":"off"},"drift":{"judge_ask_parent":false}}}]}`, "fixture: an entry whose run_settings hold the level off and a judge_ask_parent false")
	gitkit.CommitFile(t, board, slackRel, "remind_after_min: 10\n", "fixture: slack.yaml holding the value the reinterpretation rewrites")
	unmarkReinterpretation(t, board)
	const lightDarn = "  darn:\n    loom: {code: {max_bounces: 1, hard_max_bounces: 2, reviewer_model: \"opus[medium]\"}}\n"
	const lightDarnSolo = "  darn:\n    loom: {code: {max_bounces: 1, hard_max_bounces: 2, reviewer_fan: \"\", reviewer_model: \"opus[medium]\"}}\n"
	// solid's darn block reads as light's, so the replace below finds it once light's block is made solo.
	const solidDarn = lightDarn
	const solidDarnBase = "  darn:\n    loom: {code: {max_bounces: 3, hard_max_bounces: 4, reviewer_model: \"opus[medium]\"}}\n"
	const solidDarnTuned = "  darn:\n    loom: {code: {max_bounces: 5, hard_max_bounces: 4, reviewer_model: \"opus[medium]\"}}\n"
	const solidDarnFollowed = "  darn:\n    loom: {code: {max_bounces: 5, hard_max_bounces: 2, reviewer_model: \"opus[medium]\"}}\n"
	olderTemplate := strings.Replace(strings.Replace(runprofile.ConfigTemplate(), lightDarn, lightDarnSolo, 1), solidDarn, solidDarnBase, 1)
	hubProfiles := strings.Replace(olderTemplate, solidDarnBase, solidDarnTuned, 1) +
		"mine:\n  darn:\n    loom: {code_max_bounces: 3}\n    beam: {autonomy: off}\n    drift: {judge_ask_parent: false}\n"
	gitkit.CommitFile(t, board, configengine.ConfigFileRel("profiles"), hubProfiles, "fixture: profiles seeded from an older template, with solid's darn rounds tuned")
	gitkit.CommitFile(t, board, configengine.TemplateBaseFileRel("profiles"), olderTemplate, "fixture: the older template as the profiles' base")
	writeCurrentStamp(t, geom)
	boardBranch := pushBoardFromSecondClone(t, board)
	// The machine file sits under the board dir's never-tracked .lym, which no reconcile reads or writes.
	const machineBytes = "slots: 1\ntier_parallel:\n  tier0: 8\n"
	machineFile := configengine.MachineFile(board, "gate")
	writeFile(t, machineFile, machineBytes)
	primeBefore, pairBefore := commitCount(t, primeRecords), commitCount(t, pairRecords)
	originBoard := func() string {
		t.Helper()
		return gitkit.Git(t, gitkit.Git(t, board, "remote", "get-url", "origin"), "for-each-ref", "refs/heads/"+boardBranch)
	}
	originBoardBefore := originBoard()

	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	if got := readOrEmpty(t, machineFile); got != machineBytes {
		t.Errorf("machine gate file = %q after Ensure; want it unchanged", got)
	}
	if got := readOrEmpty(t, configengine.ConfigFile(board, "fabric")); !strings.Contains(got, newerHubWideKey) {
		t.Errorf("board fabric.yaml = %q after Ensure; want the newer binary's %q kept", got, newerHubWideKey)
	}
	if got := readOrEmpty(t, configengine.ConfigFile(pairRecords, "logger")); !strings.Contains(got, newerWorktreeKey) {
		t.Errorf("pair logger.yaml = %q after Ensure; want the newer binary's %q kept", got, newerWorktreeKey)
	}
	if got := boardSyncs.count(board); got != 1 {
		t.Errorf("detached board syncs = %d; want one for the board after the hub-wide commit", got)
	}
	if got := originBoard(); got != originBoardBefore {
		t.Errorf("origin board branch %q -> %q; want no synchronous push", originBoardBefore, got)
	}
	wantSubject := "lym: reconcile hub-wide config for build " + fabricengine.BinaryLabel()
	// The carry of the entries' run_settings is a board write, and it commits board.json on top of the hub-wide commit.
	if got := walkLog(t, board, "-1", "--format=%s"); got != wantSubject {
		t.Errorf("hub-wide commit subject = %q; want %q", got, wantSubject)
	}
	if _, err := os.Stat(filepath.Join(board, "moved-upstream.txt")); err != nil {
		t.Errorf("the pulled upstream file moved-upstream.txt is missing: %v", err)
	}
	if got := walkLog(t, board, "-2", "--format=%s"); !strings.Contains(got, "fixture: upstream moves") {
		t.Errorf("hub-wide commit is not on top of the pulled upstream commit; log:\n%s", got)
	}
	committed := lastWriteCommitFiles(t, board)
	for _, rel := range []string{lensesDefault, slackRel, beamRel, loomDefaultRel, fakeMarkerRel(), configengine.ConfigFileRel("profiles"), configengine.TemplateBaseFileRel("profiles")} {
		if !slices.Contains(committed, filepath.ToSlash(rel)) {
			t.Errorf("the walk's board commit holds %q; want it to carry %s", committed, rel)
		}
	}
	if got := readOrEmpty(t, filepath.Join(board, lensesDefault)); got != configengine.SparseBaseHeader {
		t.Errorf("board lenses.yaml = %q; want the reseeded default to hold only the sparse header", got)
	}
	for _, path := range []string{boardLoom, pairLoomLocal} {
		if got := readOrEmpty(t, path); strings.Contains(got, "code_max_bounces") || !strings.Contains(got, "max_bounces: 2") {
			t.Errorf("%s = %q; want the old key nested", path, got)
		}
	}
	for _, folded := range []string{primeLoom, configengine.ConfigFile(prime, "beam")} {
		if _, err := os.Stat(folded); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: stat error = %v; want the prime's file folded into the board's and removed", folded, err)
		}
	}
	noteToTaskCells := map[string]any{"note-to-task@full": "operator"}
	wantPairBeam := map[string]any{"autonomy": "halts", "max_runs": 3, "autonomy_cells": noteToTaskCells}
	for _, tt := range []struct {
		file string
		want map[string]any
	}{
		// The prime's pull_request is folded into the board's file.
		// That file holds the level off, which the reinterpretation rewrites to halts.
		// It also holds cells of folded and removed rows, which the reinterpretation folds into the one note-to-task cell.
		{configengine.ConfigFile(board, "beam"), map[string]any{"pull_request": "off", "autonomy": "halts", "autonomy_cells": noteToTaskCells}},
		{filepath.Join(pairRecords, beamRel), wantPairBeam},
		{pairBeamLocal, map[string]any{"autonomy": "halts"}},
		// The hub's drift.yaml loses the false that once had a meaning at the level off only, and keeps judge_interactive.
		{configengine.ConfigFile(board, "drift"), map[string]any{"judge_interactive": true}},
		// The hub's motif.yaml is only flagged.
		{configengine.ConfigFile(board, "motif"), map[string]any{"discussion": map[string]any{"interactive": true}}},
		// The hub's language.yaml names each code skill once and no build skill.
		{configengine.ConfigFile(board, "language"), map[string]any{"skills": []any{"scribe:golang-code", "scribe:golang-testing", "scribe:python-code"}}},
	} {
		var got map[string]any
		data := readOrEmpty(t, tt.file)
		if err := yaml.Unmarshal([]byte(data), &got); err != nil || !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s = %q, %v; want %v", tt.file, data, err, tt.want)
		}
	}
	if got := yamlValues(t, readOrEmpty(t, pairDriftLocal)); len(got) != 0 {
		t.Errorf("pair local drift.yaml values = %v after the walk; want the judge_ask_parent false carried away", got)
	}
	if got := readOrEmpty(t, configengine.ConfigFile(board, "slack")); got != "remind_after_min: 600\n" {
		t.Errorf("board slack.yaml = %q after the walk; want the value rewritten to 600", got)
	}
	if got := boardRunSettings(t, h); got != `{"beam":{"autonomy":"halts"}}` {
		t.Errorf("board entry run_settings = %s after the walk; want the level off rewritten to halts and the judge_ask_parent false dropped", got)
	}
	profiles := readOrEmpty(t, configengine.ConfigFile(board, "profiles"))
	if !strings.Contains(profiles, "autonomy: \"halts\"") {
		t.Errorf("board profiles.yaml = %q; want the operator's added profile's level off rewritten to halts", profiles)
	}
	if strings.Contains(profiles, "judge_ask_parent") {
		t.Errorf("board profiles.yaml = %q; want the operator's added profile's judge_ask_parent false dropped", profiles)
	}
	if strings.Contains(profiles, lightDarnSolo) || !strings.Contains(profiles, lightDarn) {
		t.Errorf("board profiles.yaml = %q; want light's darn block to follow the template and drop its solo fan", profiles)
	}
	if strings.Contains(profiles, "code_max_bounces") {
		t.Errorf("board profiles.yaml = %q; want the operator's added profile's old key nested", profiles)
	}
	if !strings.Contains(profiles, solidDarnFollowed) {
		t.Errorf("board profiles.yaml = %q; want the operator's tuned solid code.max_bounces kept and the untouched code.hard_max_bounces updated", profiles)
	}
	if base := readOrEmpty(t, configengine.TemplateBaseFile(board, "profiles")); !strings.HasSuffix(base, runprofile.ConfigTemplate()) {
		t.Errorf("board profiles.template-base = %q; want it to end with the running template", base)
	}
	// The prime commits the removal of its two folded files once, and the pair commits its reconciled beam.yaml.
	if primeAfter, pairAfter := commitCount(t, primeRecords), commitCount(t, pairRecords); primeAfter != primeBefore+1 || pairAfter != pairBefore+1 {
		t.Errorf("records commits: prime %d -> %d, pair %d -> %d; want one each", primeBefore, primeAfter, pairBefore, pairAfter)
	}
	if got := primeFoldCommits(t, primeRecords); got != 1 {
		t.Errorf("prime commits titled with the fold subject = %d; want 1", got)
	}
	foldedFiles := strings.Fields(gitkit.Git(t, primeRecords, "show", "--name-only", "--format=", "HEAD"))
	for _, rel := range []string{beamRel, loomDefaultRel} {
		if !slices.Contains(foldedFiles, filepath.ToSlash(rel)) {
			t.Errorf("the prime's fold commit holds %q; want it to remove %s", foldedFiles, rel)
		}
	}
	if got := gitkit.Git(t, pairRecords, "show", "--name-only", "--format=", "HEAD"); got != filepath.ToSlash(beamRel) {
		t.Errorf("the pair's reconcile commit holds %q; want %s alone, the newer binary's logger.yaml left as it is", got, beamRel)
	}
	if got := yamlValues(t, gitkit.Git(t, pairRecords, "show", "HEAD:"+filepath.ToSlash(beamRel))); !reflect.DeepEqual(got, wantPairBeam) {
		t.Errorf("the pair's committed beam.yaml = %v; want %v", got, wantPairBeam)
	}
	for _, dir := range []string{primeRecords, pairRecords} {
		assertClean(t, dir)
	}
	assertBoardTrackedCleanBut(t, board, "board.json")
	assertConfigDirClean(t, board)
	assertMailed(t, board,
		boardLoom+movedLoomKey, pairLoomLocal+movedLoomKey,
		foldNotice(h, "loom"), foldNotice(h, "beam"),
		configengine.ConfigFile(pair, "beam")+" beam.autonomy: false is retired; it now reads halts",
		pairBeamLocal+" beam.autonomy: off is retired; it now reads halts",
		"profiles.yaml removed light.darn.loom.code.reviewer_fan",
		"profiles.yaml updated solid.darn.loom.code.hard_max_bounces: 4 -> 2",
		"profiles.yaml kept the hub's solid.darn.loom.code.max_bounces: file 5, template 1",
		"profiles.yaml mine.darn moved loom.code_max_bounces to loom.code.max_bounces",
	)
	if moves := linesHolding(board, "moved config keys to their new names"); len(moves) != 1 {
		t.Errorf("move notices = %q; want one", moves)
	}
	if rewrites := linesHolding(board, "changed what a value in the hub's config means"); len(rewrites) != 1 || !strings.HasPrefix(rewrites[0], "[reconcile notice]") {
		t.Errorf("reinterpretation notices = %q; want one opening with [reconcile notice]", rewrites)
	} else {
		for _, want := range []string{
			"slack.yaml remind_after_min 10 rewritten to 600",
			"beam.yaml beam.autonomy: off is retired; it now reads halts",
			"profiles.yaml mine.darn beam.autonomy: off is retired; it now reads halts",
			"note-to-task@full", "release-draft@halts", "resume@halts: operator",
			"judge_ask_parent", "judge_interactive", "discussion.interactive",
			"language.yaml renamed scribe:<language>-comments", "language.yaml dropped scribe:<language>-build",
		} {
			if !strings.Contains(rewrites[0], want) {
				t.Errorf("reinterpretation notice = %q; want it to name %q", rewrites[0], want)
			}
		}
	}
	if carries := linesHolding(board, "carried the renaming of beam.autonomy's off, false and true"); len(carries) != 1 || !strings.Contains(carries[0], pairBeamLocal) {
		t.Errorf("carry notices = %q; want one naming %s", carries, pairBeamLocal)
	}
	if carries := linesHolding(board, "carried the change "+driftengine.JudgeAskParentDefaultReinterpretationID); len(carries) != 1 || !strings.Contains(carries[0], pairDriftLocal) {
		t.Errorf("local drift carry notices = %q; want one naming %s", carries, pairDriftLocal)
	}
	assertStamped(t, geom, true, "after the walk")

	// A second walk lands no commit, leaves every per-worktree file byte-identical and mails nothing.
	// The reinterpretation's marker is in place, so slack.yaml's old value, committed again, is left alone.
	gitkit.CommitFile(t, board, slackRel, "remind_after_min: 10\n", "fixture: the old value again after the marker")
	// A judge_ask_parent false set after the carries is a choice, so the walk keeps it in the hub file and the local one.
	gitkit.CommitFile(t, board, driftRel, "judge_ask_parent: false\njudge_interactive: true\n", "fixture: the judge_ask_parent false again after the marker")
	writeFile(t, pairDriftLocal, "judge_ask_parent: false\n")
	removeStamp(t, geom)
	boardAfter, primeAfter, pairAfter := commitCount(t, board), commitCount(t, primeRecords), commitCount(t, pairRecords)
	filesBefore := map[string]map[string]string{"prime": configFilesOf(t, prime), "pair": configFilesOf(t, pair)}
	mailedBefore := len(orchMail.lines(board))
	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("second Ensure: %v", err)
	}
	if got := []int{commitCount(t, board), commitCount(t, primeRecords), commitCount(t, pairRecords)}; !slices.Equal(got, []int{boardAfter, primeAfter, pairAfter}) {
		t.Errorf("board, prime and pair commits after the second walk = %v; want %v", got, []int{boardAfter, primeAfter, pairAfter})
	}
	filesAfter := map[string]map[string]string{"prime": configFilesOf(t, prime), "pair": configFilesOf(t, pair)}
	for name, before := range filesBefore {
		if !maps.Equal(before, filesAfter[name]) {
			t.Errorf("second walk changed the %s config files:\nbefore: %v\nafter: %v", name, before, filesAfter[name])
		}
	}
	if got := readOrEmpty(t, configengine.ConfigFile(board, "slack")); got != "remind_after_min: 10\n" {
		t.Errorf("board slack.yaml = %q after the second walk; want it left alone beside the marker", got)
	}
	if got, want := yamlValues(t, readOrEmpty(t, configengine.ConfigFile(board, "drift"))), map[string]any{"judge_ask_parent": false, "judge_interactive": true}; !reflect.DeepEqual(got, want) {
		t.Errorf("board drift.yaml values = %v after the second walk; want %v kept beside the markers", got, want)
	}
	if got, want := yamlValues(t, readOrEmpty(t, pairDriftLocal)), map[string]any{"judge_ask_parent": false}; !reflect.DeepEqual(got, want) {
		t.Errorf("pair local drift.yaml values = %v after the second walk; want %v kept beside the markers", got, want)
	}
	if got := orchMail.lines(board); len(got) != mailedBefore {
		t.Errorf("orch mail after the second walk = %q; want nothing beyond the first walk's", got[mailedBefore:])
	}

	if got := boardSyncs.count(board); got != 2 {
		t.Errorf("detached board syncs after the second walk = %d; want two, the second walk's carrying any commit left unpushed", got)
	}

	// A pair call reconciles and renders only its pair, mails nothing and writes no stamp.
	removeStamp(t, geom)
	writeFile(t, pairLoomLocal, oldLoomKey)
	removeRenderedFiles(t, prime, pair)
	if err := hubreconcile.Ensure(geom, hubreconcile.Options{Pair: filepath.Join(h.Path, "pair-a")}); err != nil {
		t.Fatalf("pair Ensure: %v", err)
	}
	if got := readOrEmpty(t, pairLoomLocal); strings.Contains(got, "code_max_bounces") {
		t.Errorf("%s = %q after the pair call; want the old key moved", pairLoomLocal, got)
	}
	if got := orchMail.lines(board); len(got) != mailedBefore {
		t.Errorf("orch mail after the pair call = %q; want the pair call to mail nothing", got[mailedBefore:])
	}
	assertRendered(t, pair, true)
	assertRendered(t, prime, false)
	assertStamped(t, geom, false, "after the pair call")

	// A walk that fails in the pair, after the hub-wide commit, names the file and leaves the pair's tree as it was.
	// It still mails what it moved.
	gitkit.CommitFile(t, board, loomDefaultRel, oldLoomKey, "fixture: an old loom key in the hub base again")
	gitkit.CommitFile(t, pairRecords, configengine.ConfigFileRel("loom"), "a: [unclosed\n", "fixture: broken loom.yaml")
	pairStatus := gitkit.GitStatusPorcelain(t, pairRecords)
	brokenFile := configengine.ConfigFile(pair, "loom")

	err := hubreconcile.Ensure(geom, hubreconcile.Options{})

	var worktreeErr *hubreconcile.WorktreeError
	if !errors.As(err, &worktreeErr) {
		t.Fatalf("Ensure over a broken pair config error = %v; want *WorktreeError", err)
	}
	if worktreeErr.Worktree != pair || worktreeErr.File != brokenFile || worktreeErr.Module != "loom" {
		t.Errorf("WorktreeError = {Worktree %q, File %q, Module %q}; want {%q, %q, loom}", worktreeErr.Worktree, worktreeErr.File, worktreeErr.Module, pair, brokenFile)
	}
	if _, statErr := os.Stat(brokenFile); statErr != nil {
		t.Errorf("the failed file is gone after the walk: %v", statErr)
	}
	if status := gitkit.GitStatusPorcelain(t, pairRecords); status != pairStatus {
		t.Errorf("pair records status changed by the failed walk:\nbefore:\n%s\nafter:\n%s", pairStatus, status)
	}
	assertStamped(t, geom, false, "after a failed walk")
	if moves := linesHolding(board, "moved config keys to their new names"); len(moves) != 2 || !strings.Contains(moves[1], boardLoom+movedLoomKey) {
		t.Errorf("move notices after the failed walk = %q; want a second one holding %q", moves, boardLoom+movedLoomKey)
	}
}

// TestEnsure_ConcurrentWalksCommitOnceAndSkipAMidMergeWorktree walks a stale hub with two concurrent calls.
// The calls land one board commit and render heddle's file targets into every worktree.
// A worktree mid-merge is then left unwritten and the stamp absent, so the next verb walks again.
// This holds whether a fabric merge record or a foreign MERGE_HEAD marks the merge.
func TestEnsure_ConcurrentWalksCommitOnceAndSkipAMidMergeWorktree(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := newStaleHub(t)
	geom := geometryOf(h)
	board := h.BoardDir()
	prime, pair := h.PrimeWorktree(), h.PairCodeWorktree("pair-a")
	deleteBoardLoomDefault(t, h)
	removeRenderedFiles(t, prime, pair)
	boardBefore := commitCount(t, board)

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

	if got := commitCount(t, board); got != boardBefore+1 {
		t.Errorf("board commits %d -> %d; want exactly one", boardBefore, got)
	}
	assertRendered(t, prime, true)
	assertRendered(t, pair, true)
	assertStamped(t, geom, true, "after the concurrent walks")

	primeLocal, pairLocal := configengine.LocalFile(prime, "loom"), configengine.LocalFile(pair, "loom")
	writeFile(t, primeLocal, oldLoomKey)
	writeFile(t, pairLocal, oldLoomKey)
	markMergeRecord(t, h.PairRecordsSibling("pair-a"))
	markForeignMerge(t, prime)
	removeStamp(t, geom)
	removeConfigWriter(t, geom)

	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("Ensure over the mid-merge worktrees: %v", err)
	}

	for _, local := range []string{primeLocal, pairLocal} {
		if got := readOrEmpty(t, local); got != oldLoomKey {
			t.Errorf("%s = %q after a walk over its mid-merge worktree; want it left as %q", local, got, oldLoomKey)
		}
	}
	assertStamped(t, geom, false, "while a worktree was skipped")
	if _, err := os.Stat(configengine.ConfigWriterPath(board)); err != nil {
		t.Errorf("config writer file after a walk that skipped a worktree: %v; want it written once the hub-wide write landed", err)
	}
}

// TestEnsure_WalksPairsThatComeAndGo walks a stale hub where a pair is registered during the walk.
// The walk reconciles and renders that pair before the stamp.
// A later walk leaves a pair whose junction is gone unwritten and passes over a pair whose directory is gone;
// neither keeps the stamp from being written.
func TestEnsure_WalksPairsThatComeAndGo(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := newStaleHub(t)
	geom := geometryOf(h)
	listings := 0
	hook := func() {
		listings++
		if listings != 1 {
			return
		}
		hubforge.AddPair(t, h, "late")
		removeRenderedFiles(t, h.PairCodeWorktree("late"))
	}

	if err := hubreconcile.EnsureWithHooks(geom, hubreconcile.Options{}, hook, nil); err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	assertRendered(t, h.PairCodeWorktree("late"), true)
	assertClean(t, h.PairRecordsSibling("late"))
	assertStamped(t, geom, true, "after a walk that met a late pair")

	junction := filepath.Join(h.PairCodeWorktree("pair-a"), "_lym")
	if err := os.Remove(junction); err != nil {
		t.Fatalf("remove _lym junction: %v", err)
	}
	if err := os.RemoveAll(h.PairCodeWorktree("late")); err != nil {
		t.Fatalf("remove the late pair: %v", err)
	}
	before := commitCount(t, h.PairRecordsSibling("pair-a"))
	removeStamp(t, geom)
	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("Ensure over an unwired and a removed pair: %v", err)
	}
	if _, err := os.Lstat(junction); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a path now exists at the unwired junction's place (Lstat err %v); Add's wiring would refuse", err)
	}
	if got := commitCount(t, h.PairRecordsSibling("pair-a")); got != before {
		t.Errorf("unwired pair records commits %d -> %d; want none", before, got)
	}
	assertStamped(t, geom, true, "although an incomplete pair and a removed pair are stamp-neutral")
}

// boardBeamSettings is a board beam.yaml holding one per-task beam setting and one worktree-wide key.
const boardBeamSettings = "autonomy: halts\nmax_runs: 5\n"

// commitBoardBeamSettings gives the hub a board beam.yaml for the prime's to be folded into, and no board remote.
// It returns the beam.yaml path relative to a records or board checkout.
func commitBoardBeamSettings(t *testing.T, h *hubforge.Hub) string {
	t.Helper()
	beamRel := configengine.ConfigFileRel("beam")
	gitkit.CommitFile(t, h.BoardDir(), beamRel, boardBeamSettings, "fixture: a per-task beam setting in the board's beam.yaml")
	gitkit.Git(t, h.BoardDir(), "remote", "remove", "origin")
	return beamRel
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

// TestEnsure_AFailedBoardWriteIsRestoredAndCommittedLater walks a board with no remote.
// The board holds a value a reinterpretation rewrites, a beam.yaml and an entry's old run_settings key,
// and the prime commits a beam.yaml of its own.
// It holds neither the heddle overview nor the profiles' template base.
// A walk whose board write fails restores every board file, the overview and the prime's beam.yaml,
// and the prime makes no commit.
// A walk whose run_settings carry fails commits the board's write and folds the prime's beam.yaml into the board's.
// It leaves the stamp stale.
// The next walk commits the board's write once, carries the run_settings and makes no second fold commit.
// It stamps the build.
func TestEnsure_AFailedBoardWriteIsRestoredAndCommittedLater(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := newStaleHub(t)
	geom := geometryOf(h)
	board := h.BoardDir()
	gitkit.CommitFile(t, board, configengine.ConfigFileRel("slack"), "remind_after_min: 10\n", "fixture: slack.yaml holding the value the reinterpretation rewrites")
	unmarkReinterpretation(t, board)
	// The overview and the profiles template base are dropped from the board,
	// so the failed walk writes them and must remove them again.
	gitkit.Git(t, board, "rm", "-q", "--ignore-unmatch", "--", heddleengine.OverviewFileName, filepath.ToSlash(configengine.TemplateBaseFileRel("profiles")))
	gitkit.Git(t, board, "commit", "-q", "--allow-empty", "-m", "fixture: no heddle overview and no profiles template base")
	beamRel := commitBoardBeamSettings(t, h)
	commitOldRunSettings(t, h)
	const primeBeamSettings = "pull_request: \"off\"\n"
	gitkit.CommitFile(t, h.PrimeRecords(), beamRel, primeBeamSettings, "fixture: the prime's beam.yaml sets pull_request")
	boardBeam, primeBeam := filepath.Join(board, beamRel), filepath.Join(h.PrimeRecords(), beamRel)
	overview := filepath.Join(board, heddleengine.OverviewFileName)
	filesBefore := configFilesOf(t, board)
	statusBefore := gitkit.GitStatusPorcelain(t, board)
	fixtureHead := gitkit.RevParse(t, board, "HEAD")
	primeCommits := commitCount(t, h.PrimeRecords())

	err := hubreconcile.EnsureFailingAfterHubWideWrite(geom, hubreconcile.Options{}, errors.New("fixture: failure after the hub-wide write"))

	var worktreeErr *hubreconcile.WorktreeError
	if !errors.As(err, &worktreeErr) || worktreeErr.Worktree != board {
		t.Fatalf("EnsureFailingAfterHubWideWrite error = %v; want *WorktreeError naming the board %q", err, board)
	}
	if filesAfter := configFilesOf(t, board); !maps.Equal(filesBefore, filesAfter) {
		t.Errorf("the failed walk changed the board's config files:\nbefore: %v\nafter: %v", filesBefore, filesAfter)
	}
	for _, path := range []string{configengine.ReinterpretedMarker(board, fakeReinterpretationID), configengine.TemplateBaseFile(board, "profiles"), overview} {
		if _, statErr := os.Stat(path); !errors.Is(statErr, os.ErrNotExist) {
			t.Errorf("%s exists after the failed walk (stat error %v); want it removed", path, statErr)
		}
	}
	if status := gitkit.GitStatusPorcelain(t, board); status != statusBefore {
		t.Errorf("board status changed by the failed walk:\nbefore:\n%s\nafter:\n%s", statusBefore, status)
	}
	if got := readOrEmpty(t, primeBeam); got != primeBeamSettings {
		t.Errorf("prime beam.yaml = %q; want %q, restored with the board's files", got, primeBeamSettings)
	}
	if got := commitCount(t, h.PrimeRecords()); got != primeCommits {
		t.Fatalf("prime records commits %d -> %d; want none after the failed board write", primeCommits, got)
	}
	assertClean(t, h.PrimeRecords())
	assertStamped(t, geom, false, "after a failed walk")

	const old = `{"drift":{"scope":"full"},"loom":{"code_max_bounces":2}}`
	if err := hubreconcile.EnsureFailingRunSettingsCarry(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("EnsureFailingRunSettingsCarry: %v", err)
	}
	if got := boardRunSettings(t, h); got != old {
		t.Errorf("run_settings after a failed carry = %s; want %s, rolled back", got, old)
	}
	assertStamped(t, geom, false, "although the carry failed")

	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if got, want := boardRunSettings(t, h), `{"drift":{"scope":"full"},"loom":{"code":{"max_bounces":2}}}`; got != want {
		t.Errorf("run_settings = %s; want %s", got, want)
	}
	if carries := linesHolding(board, "run_settings keys to their new names"); len(carries) != 1 || !strings.Contains(carries[0], "rs"+movedLoomKey) {
		t.Errorf("run_settings notices = %q; want one holding %q", carries, "rs"+movedLoomKey)
	}
	if got, want := yamlValues(t, readOrEmpty(t, boardBeam)), map[string]any{"autonomy": "halts", "max_runs": 5, "pull_request": "off"}; !maps.Equal(got, want) {
		t.Errorf("board beam.yaml = %v; want %v, the prime's pull_request folded in", got, want)
	}
	if _, statErr := os.Stat(primeBeam); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("prime beam.yaml: stat error = %v; want the file folded into the board's and removed", statErr)
	}
	if got := commitCount(t, h.PrimeRecords()); got != primeCommits+1 {
		t.Errorf("prime records commits %d -> %d; want the fold commit alone", primeCommits, got)
	}
	if got := primeFoldCommits(t, h.PrimeRecords()); got != 1 {
		t.Errorf("prime commits titled with the fold subject = %d; want 1", got)
	}
	if commits := strings.Fields(gitkit.Git(t, board, "log", "--format=%H", fixtureHead+"..HEAD", "--", fakeMarkerRel())); len(commits) != 1 {
		t.Errorf("walk commits touching %s = %v; want exactly one", fakeMarkerRel(), commits)
	}
	if !slices.Contains(gitkit.LsFiles(t, board), heddleengine.OverviewFileName) {
		t.Errorf("the board does not track %s after the walks", heddleengine.OverviewFileName)
	}
	for _, file := range heddleengine.BoltFiles() {
		if changed, err := file.Render(board); err != nil || changed {
			t.Errorf("render %s after the walks = (%v, %v); want (false, nil), the walk having rendered what heddle holds", file.Name, changed, err)
		}
	}
	assertConfigDirClean(t, board)
	assertStamped(t, geom, true, "after the carry")
}

// TestEnsure_FoldsThePrimesConfigIntoTheBoard walks a hub whose prime commits a beam.yaml and a loom.yaml of its own.
// The board's beam.yaml holds a per-task and a worktree-wide setting.
// The walk lays each prime file over the board's file of its module and removes the prime's file.
// The prime's value wins on a key both set, and a key only the board sets stays.
// The prime commits that removal once, with the fold subject, and the walk mails a line for each file folded.
// A second walk folds and commits nothing.
// The board's slack.yaml holds a value the reinterpretation flags,
// and a mail the notifier reports not posted leaves the walk done.
func TestEnsure_FoldsThePrimesConfigIntoTheBoard(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := newStaleHub(t)
	geom := geometryOf(h)
	board, records := h.BoardDir(), h.PrimeRecords()
	beamRel := commitBoardBeamSettings(t, h)
	loomRel := configengine.ConfigFileRel("loom")
	gitkit.CommitFile(t, board, configengine.ConfigFileRel("slack"), "remind_after_min: 0\n", "fixture: slack.yaml holding a value the reinterpretation flags")
	unmarkReinterpretation(t, board)
	orchMail.answer(board, mailAnswer{unposted: true})
	gitkit.CommitFile(t, records, beamRel, "pull_request: \"off\"\nmax_runs: 6\n", "fixture: the prime's beam.yaml")
	gitkit.CommitFile(t, records, loomRel, "code:\n  max_bounces: 2\n", "fixture: the prime's loom.yaml")
	commitsBefore := commitCount(t, records)

	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	if got, want := yamlValues(t, readOrEmpty(t, filepath.Join(board, beamRel))), map[string]any{"autonomy": "halts", "pull_request": "off", "max_runs": 6}; !maps.Equal(got, want) {
		t.Errorf("board beam.yaml = %v; want %v, the prime's max_runs winning", got, want)
	}
	if got, found := yamlValueAt(t, []byte(readOrEmpty(t, filepath.Join(board, loomRel))), "code.max_bounces"); !found || got != 2 {
		t.Errorf("board loom.yaml code.max_bounces = %v (found %v); want 2, the prime's value", got, found)
	}
	for _, rel := range []string{beamRel, loomRel} {
		if _, err := os.Stat(filepath.Join(records, rel)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("prime %s: stat error = %v; want the file folded into the board's and removed", rel, err)
		}
	}
	if got := commitCount(t, records); got != commitsBefore+1 {
		t.Errorf("prime records commits %d -> %d; want the fold commit alone", commitsBefore, got)
	}
	if got, want := gitkit.Git(t, records, "log", "-1", "--format=%s"), hubreconcile.PrimeFoldCommitSubjectPrefix+fabricengine.BinaryLabel(); got != want {
		t.Errorf("prime's newest commit subject = %q; want %q", got, want)
	}
	removed := strings.Fields(gitkit.Git(t, records, "show", "--name-only", "--format=", "HEAD"))
	for _, rel := range []string{beamRel, loomRel} {
		if !slices.Contains(removed, filepath.ToSlash(rel)) {
			t.Errorf("the prime's fold commit holds %q; want it to remove %s", removed, rel)
		}
	}
	assertClean(t, records)
	assertClean(t, board)
	assertMailed(t, board, foldNotice(h, "beam"), foldNotice(h, "loom"))
	assertSlackFlagMailedOnce(t, board)
	assertReinterpretationDone(t, board, "remind_after_min: 0\n")
	assertStamped(t, geom, true, "after the fold")

	removeStamp(t, geom)
	boardCommits := commitCount(t, board)
	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("second Ensure: %v", err)
	}
	if got := primeFoldCommits(t, records); got != 1 {
		t.Errorf("prime commits titled with the fold subject after the second walk = %d; want 1", got)
	}
	if got := commitCount(t, records); got != commitsBefore+1 {
		t.Errorf("prime records commits after the second walk = %d; want %d, none added", got, commitsBefore+1)
	}
	if got := commitCount(t, board); got != boardCommits {
		t.Errorf("board commits %d -> %d after the second walk; want none", boardCommits, got)
	}
	if folds := linesHolding(board, "folded into"); len(folds) != 1 {
		t.Errorf("fold notices after both walks = %q; want the first walk's one line alone", folds)
	}
	assertSlackFlagMailedOnce(t, board)
	assertStamped(t, geom, true, "after the second walk")

	// A prime file that an older build's commit restores after the stamp names the running build is folded all the same.
	gitkit.CommitFile(t, records, beamRel, "max_runs: 7\n", "fixture: an older build restores the prime's beam.yaml")
	primeGeom := geom
	primeGeom.PrimeAnchor = records
	if err := hubreconcile.Ensure(primeGeom, hubreconcile.Options{}); err != nil {
		t.Fatalf("Ensure with the prime's beam.yaml restored: %v", err)
	}
	if got, want := yamlValues(t, readOrEmpty(t, filepath.Join(board, beamRel))), map[string]any{"autonomy": "halts", "pull_request": "off", "max_runs": 7}; !maps.Equal(got, want) {
		t.Errorf("board beam.yaml after the restored file's walk = %v; want %v, the restored max_runs folded in", got, want)
	}
	if _, err := os.Stat(filepath.Join(records, beamRel)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("restored prime beam.yaml: stat error = %v; want it folded and removed", err)
	}
}

// TestEnsure_LeavesAPrimeBeamFileItMustNotCommitInto walks a hub whose prime holds a beam.yaml the fold must not commit.
// The prime is mid-merge, or the file holds an uncommitted edit, is untracked or does not parse.
// The prime's file and the board's keep their bytes, and the prime gets no commit.
// Nothing is staged and the stamp stays absent.
// A file that does not parse fails the prime's own step, which names the file to fix or delete.
func TestEnsure_LeavesAPrimeBeamFileItMustNotCommitInto(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	tests := []struct {
		name    string
		arrange func(t *testing.T, h *hubforge.Hub, beamRel string)
		// wantErr is the end of the walk's error; empty means the walk returns none.
		wantErr string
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
				writeFile(t, filepath.Join(h.PrimeRecords(), beamRel), "max_runs: 4\n")
			},
		},
		{
			name: "UntrackedFile",
			arrange: func(t *testing.T, h *hubforge.Hub, beamRel string) {
				gitkit.Git(t, h.PrimeRecords(), "rm", "-q", "--ignore-unmatch", "--", filepath.ToSlash(beamRel))
				gitkit.Git(t, h.PrimeRecords(), "commit", "-q", "--allow-empty", "-m", "fixture: no tracked beam.yaml")
				writeFile(t, filepath.Join(h.PrimeRecords(), beamRel), "max_runs: 4\n")
			},
		},
		{
			name: "UnparseableFile",
			arrange: func(t *testing.T, h *hubforge.Hub, beamRel string) {
				gitkit.CommitFile(t, h.PrimeRecords(), beamRel, "autonomy: [\n", "fixture: a prime beam.yaml that does not parse")
			},
			wantErr: "beam.yaml or delete it, then re-run this command",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newStaleHub(t)
			geom := geometryOf(h)
			beamRel := commitBoardBeamSettings(t, h)
			tt.arrange(t, h, beamRel)
			primeFile := filepath.Join(h.PrimeRecords(), beamRel)
			primeBefore, commitsBefore := readOrEmpty(t, primeFile), commitCount(t, h.PrimeRecords())

			err := hubreconcile.Ensure(geom, hubreconcile.Options{})
			if tt.wantErr == "" && err != nil {
				t.Fatalf("Ensure: %v", err)
			}
			if tt.wantErr != "" && (err == nil || !strings.HasSuffix(err.Error(), tt.wantErr)) {
				t.Errorf("Ensure = %v; want an error ending %q", err, tt.wantErr)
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
			if folds := linesHolding(h.BoardDir(), "folded into"); len(folds) != 0 {
				t.Errorf("fold notices = %q; want none for a file left in the prime", folds)
			}
			assertStamped(t, geom, false, "although the prime's beam.yaml waits to be folded")
		})
	}
}

// TestEnsure_CommitsAPrimeFoldOnTheNextWalkWhenItsCommitIsRejected walks a hub whose prime rejects the removal's commit.
// A held lock on the prime records branch's ref stands for the rejection.
// The board takes the folded value, and the prime's file is removed on disk with nothing staged.
// The walk returns no error and the stamp stays absent.
// Once the lock is released, the next walk commits the removal once and stamps the build.
func TestEnsure_CommitsAPrimeFoldOnTheNextWalkWhenItsCommitIsRejected(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := newStaleHub(t)
	geom := geometryOf(h)
	records := h.PrimeRecords()
	beamRel := commitBoardBeamSettings(t, h)
	gitkit.CommitFile(t, records, beamRel, "max_runs: 2\n", "fixture: the prime's beam.yaml")
	// A held lock on the branch's ref fails the commit after its deletion is staged.
	ref := gitkit.Git(t, records, "symbolic-ref", "HEAD")
	refLock := gitkit.Git(t, records, "rev-parse", "--path-format=absolute", "--git-path", ref+".lock")
	if err := os.MkdirAll(filepath.Dir(refLock), 0o755); err != nil {
		t.Fatalf("create the ref lock's dir: %v", err)
	}
	if err := os.WriteFile(refLock, nil, 0o644); err != nil {
		t.Fatalf("hold the branch's ref lock: %v", err)
	}
	commitsBefore := commitCount(t, records)

	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("Ensure with the prime's commit rejected: %v", err)
	}

	if got, want := yamlValues(t, readOrEmpty(t, filepath.Join(h.BoardDir(), beamRel))), map[string]any{"autonomy": "halts", "max_runs": 2}; !maps.Equal(got, want) {
		t.Errorf("board beam.yaml = %v; want %v, the prime's max_runs folded in", got, want)
	}
	if _, err := os.Stat(filepath.Join(records, beamRel)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("prime beam.yaml: stat error = %v; want the file removed on disk", err)
	}
	if got := commitCount(t, records); got != commitsBefore {
		t.Errorf("prime records commits %d -> %d; want none while the ref lock is held", commitsBefore, got)
	}
	if staged := gitkit.Git(t, records, "diff", "--cached", "--name-only"); staged != "" {
		t.Errorf("prime records hold %q staged; want nothing", staged)
	}
	assertStamped(t, geom, false, "although the prime's removal is not committed")

	if err := os.Remove(refLock); err != nil {
		t.Fatalf("release the branch's ref lock: %v", err)
	}
	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("Ensure once the ref lock is released: %v", err)
	}

	if got := primeFoldCommits(t, records); got != 1 {
		t.Errorf("prime commits titled with the fold subject = %d; want 1", got)
	}
	if got := commitCount(t, records); got != commitsBefore+1 {
		t.Errorf("prime records commits %d -> %d; want the removal commit alone", commitsBefore, got)
	}
	assertClean(t, records)
	assertStamped(t, geom, true, "once the prime's removal is committed")
}

// unpushedHubWide is a hub whose board holds a hub-wide config commit that origin has not taken.
// The detached board sync is recorded and never run, so the commit stays unpushed.
// origin is the records remote, and hubWidePath is the config file the commit changed.
// before counts the board's commits before that commit.
// The build stamp is absent, so the next walk of the hub walks it again.
type unpushedHubWide struct {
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
	assertStamped(t, geom, true, "although the hub-wide commit was not pushed")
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
	removeStamp(t, geom)

	return &unpushedHubWide{geom: geom, board: board, branch: branch, origin: origin, hubWidePath: changed[0], before: before}
}

// moveUpstream commits rel on origin's board branch from a second clone.
func (u *unpushedHubWide) moveUpstream(t *testing.T, rel, content string) {
	t.Helper()

	clone := filepath.Join(t.TempDir(), "second")
	gitkit.Git(t, filepath.Dir(clone), "clone", "--branch", u.branch, u.origin, clone)
	gitkit.CommitFile(t, clone, rel, content, "fixture: upstream moves")
	gitkit.Git(t, clone, "push", "origin", u.branch)
}

// TestEnsure_UnpushedHubWideCommit walks a hub whose board holds a hub-wide commit origin has not taken.
// Once the upstream moves on other paths, the next walk replays the commit under it and stamps the build.
// Once it moves on the commit's own file, the next walk lands nothing and leaves the stamp absent.
func TestEnsure_UnpushedHubWideCommit(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	t.Run("ReplayedOverAnUpstreamMovedOnOtherPaths", func(t *testing.T) {
		t.Parallel()
		// The copy is taken before the Bolt replayer is installed, so no template build runs under it.
		h := newStaleHub(t)
		boardkit.InstallReplay(t)
		u := arrangeUnpushedHubWide(t, h)
		u.moveUpstream(t, "moved-upstream.txt", "moved\n")

		if err := hubreconcile.Ensure(u.geom, hubreconcile.Options{}); err != nil {
			t.Fatalf("Ensure over the moved upstream: %v", err)
		}

		if got := commitCount(t, u.board); got != u.before+2 {
			t.Errorf("Ensure over the moved upstream left %d board commits, want the replayed hub-wide commit over the moved upstream (%d)", got, u.before+2)
		}
		assertStamped(t, u.geom, true, "once the hub-wide commit is replayed")
	})
	t.Run("LeftUnstampedOverAnUpstreamThatChangedTheSameFile", func(t *testing.T) {
		t.Parallel()
		// The copy is taken before the Bolt replayer is installed, so no template build runs under it.
		h := newStaleHub(t)
		boardkit.InstallReplay(t)
		u := arrangeUnpushedHubWide(t, h)
		u.moveUpstream(t, u.hubWidePath, "fixer_timeout_min: 7\n")

		if err := hubreconcile.Ensure(u.geom, hubreconcile.Options{}); err != nil {
			t.Fatalf("second Ensure: %v", err)
		}

		if got := commitCount(t, u.board); got != u.before+1 {
			t.Errorf("second Ensure changed the board commits: %d -> %d; want no new commit", u.before+1, got)
		}
		assertStamped(t, u.geom, false, "although the hub-wide commit is still unpushed")
	})
}

// TestEnsure_FirstConfigWriteMarksEveryReinterpretationAndMailsNothing walks a board that holds no config.
// A clone that stopped before its config write leaves such a board.
// The hub holds no earlier value whose meaning a build changed,
// so the walk commits every reinterpretation's marker and mails the orch nothing.
func TestEnsure_FirstConfigWriteMarksEveryReinterpretationAndMailsNothing(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := newStaleHub(t)
	geom := geometryOf(h)
	board := h.BoardDir()
	configRel, err := filepath.Rel(board, configengine.ConfigDir(board))
	if err != nil {
		t.Fatalf("filepath.Rel(%q, config dir) = %v; want nil", board, err)
	}
	gitkit.Git(t, board, "rm", "-r", "-q", "--", filepath.ToSlash(configRel))
	gitkit.Git(t, board, "commit", "-q", "-m", "fixture: a board with no config written yet")
	removeStamp(t, geom)

	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("Ensure() error = %v; want nil", err)
	}

	if mailed := orchMail.lines(board); len(mailed) != 0 {
		t.Errorf("orch mail = %q; want none on a hub's first config write", mailed)
	}
	tracked := gitkit.LsFiles(t, board)
	wantMarkers := []string{fakeMarkerRel()}
	for _, module := range configreg.Modules() {
		for _, change := range module.Reinterpretations {
			wantMarkers = append(wantMarkers, filepath.ToSlash(configengine.ReinterpretedMarkerRel(change.ID)))
		}
	}
	for _, marker := range wantMarkers {
		if !slices.Contains(tracked, marker) {
			t.Errorf("the board does not track %s after the first config write", marker)
		}
	}
}

// refusingSeam is a worktree seam whose render of a made worktree always fails.
type refusingSeam struct{}

func (refusingSeam) Made(fabriclayout.WorktreeEvent) error {
	return errors.New("the seam refuses")
}

func (refusingSeam) TookIn(fabriclayout.WorktreeEvent) error { return nil }

// TestEnsure_WithoutANotifierOrAWorkingSeam walks a hub with no notifier and a worktree seam that refuses.
// The hub's board remote cannot be reached.
// It does not call t.Parallel: it swaps the process's notifier and worktree seam and captures the logger.
// The walk skips the hub-wide write and logs the fetch failure, yet reconciles the worktrees and ends without an error.
// Nothing is committed on the board or carried, and neither the stamp nor the config writer file is written.
// No worktree is rendered, and the old key the walk moved in the pair is logged for want of a notifier.
func TestEnsure_WithoutANotifierOrAWorkingSeam(t *testing.T) {
	tiergate.Require(t, 1)

	h := newStaleHub(t)
	geom := geometryOf(h)
	board := h.BoardDir()
	prime, pair := h.PrimeWorktree(), h.PairCodeWorktree("pair-a")
	t.Cleanup(fabricengine.InstallWorktreeSeam(refusingSeam{}))
	uninstallOrchMail()
	t.Cleanup(func() { uninstallOrchMail = hubreconcile.InstallNotifier(orchMail.send) })
	removeRenderedFiles(t, prime, pair)
	pairLoomLocal := configengine.LocalFile(pair, "loom")
	writeFile(t, pairLoomLocal, oldLoomKey)
	commitOldRunSettings(t, h)
	gitkit.Git(t, board, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "missing.git"))
	removeConfigWriter(t, geom)
	// The pair's moved key is recorded as a hub event, which the board commits apart from any config write.
	newestWrite := func() string {
		t.Helper()
		return gitkit.Git(t, board, "log", "-1", "--format=%H", "--invert-grep", "--grep=^hub events: append$")
	}
	before := newestWrite()
	logs := logcapture.Capture(t)

	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("Ensure() error = %v; want nil whatever the seam, the notifier and the board's remote do", err)
	}

	for _, want := range []string{"fetch_failed", "no notifier is installed"} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("log lacks %q:\n%s", want, logs.String())
		}
	}
	if got := readOrEmpty(t, pairLoomLocal); strings.Contains(got, "code_max_bounces") {
		t.Errorf("%s = %q; want the old key moved although the hub-wide write was skipped", pairLoomLocal, got)
	}
	if got := newestWrite(); got != before {
		t.Errorf("newest board commit besides the event record %s -> %s; want nothing written while the remote is unreachable", before, got)
	}
	assertClean(t, board)
	assertStamped(t, geom, false, "although the hub-wide config was skipped")
	if _, err := os.Stat(configengine.ConfigWriterPath(board)); err == nil {
		t.Errorf("config writer file written although the hub-wide config was skipped")
	}
	if got := boardRunSettings(t, h); !strings.Contains(got, "code_max_bounces") {
		t.Errorf("entry run_settings = %s; want the old key kept, since a skipped hub-wide write runs no carry", got)
	}
	assertRendered(t, prime, false)
	assertRendered(t, pair, false)
	if mailed := orchMail.lines(board); len(mailed) != 0 {
		t.Errorf("recorded mail = %q; want none while no notifier is installed", mailed)
	}
}
