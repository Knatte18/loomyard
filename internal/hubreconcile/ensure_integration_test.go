// ensure_integration_test.go drives Ensure through broad flows over real hubforge hubs.
// One flow walks a stale hub holding every kind of change a walk carries.
// It then walks the hub again, as a pair call and as a failed walk.
// Others cover the skips and retries, pairs that come and go, a failed board write and the hub's beam settings.
// They also cover an unpushed hub-wide commit, a failed pair commit beside another process's write,
// and a walk with no notifier or working worktree seam.
// The test that swaps the process's notifier and worktree seam runs alone; every other test runs in parallel.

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
// Its worktrees' anchors are their roots.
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

// commitTemplate commits module's template as its config file in the records worktree at recordsRoot.
func commitTemplate(t *testing.T, recordsRoot, module string) {
	t.Helper()

	m, _ := configreg.Lookup(module)
	gitkit.CommitFile(t, recordsRoot, configengine.ConfigFileRel(module), m.Template(), "fixture: fixed "+module+".yaml")
}

// lastWriteCommitFiles returns the paths of the board repo's newest commit that is not an append to the event record.
// board is the board repo's path.
func lastWriteCommitFiles(t *testing.T, board string) []string {
	t.Helper()
	return strings.Fields(gitkit.Git(t, board, "log", "-1", "--name-only", "--format=", "--invert-grep", "--grep=^hub events: append$"))
}

// assertLoomDefaultRecommitted fails unless the board tracks loom's repo default again,
// and its newest commit that is not an append to the event record is newer than deletion.
func assertLoomDefaultRecommitted(t *testing.T, board, deletion string) {
	t.Helper()

	if !slices.Contains(gitkit.LsFiles(t, board), filepath.ToSlash(loomDefaultRel)) {
		t.Errorf("the board does not track the reseeded %s after the walk", loomDefaultRel)
	}
	if got := gitkit.Git(t, board, "log", "-1", "--format=%H", "--invert-grep", "--grep=^hub events: append$"); got == deletion {
		t.Errorf("the newest board commit is still the deletion %s; want a commit of the walk", deletion)
	}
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
// It applies a reinterpretation, carries a template change into a seed-only file and reseeds the deleted default.
// A second walk changes nothing, a current stamp skips the walk, and a pair call reconciles its pair alone.
// A walk that fails in the pair names the file, leaves its tree as it was and still mails what it moved;
// once the file is repaired, the next walk stamps the build.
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
	writeFile(t, primeLoom, oldLoomKey)
	writeFile(t, pairLoomLocal, oldLoomKey)
	gitkit.CommitFile(t, primeRecords, beamRel, "pull_request: merge\n", "fixture: the prime's beam.yaml sets a renamed value")
	gitkit.CommitFile(t, pairRecords, beamRel, "autonomy: false\nmax_runs: 3\n", "fixture: the pair's beam.yaml sets a renamed value")
	// The copied hub's board tracks the autonomy levels' markers.
	// This machine has carried the rename into its local files.
	// Every one of those steps is made pending again, so the walk carries the booleans of each file kind.
	levelMarkers := []string{
		filepath.ToSlash(configengine.ReinterpretedMarkerRel(dobbyengine.AutonomyLevelsReinterpretationID)),
		filepath.ToSlash(configengine.ReinterpretedMarkerRel(dobbyengine.ProfileAutonomyLevelsReinterpretationID)),
	}
	gitkit.Git(t, board, append([]string{"rm", "-q", "--"}, levelMarkers...)...)
	gitkit.Git(t, board, "commit", "-q", "-m", "fixture: the autonomy levels' reinterpretations not yet applied")
	if err := os.Remove(filepath.Join(configengine.ScratchDir(board), "carried-"+dobbyengine.AutonomyLevelsReinterpretationID)); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("remove the machine's carried marker: %v", err)
	}
	pairBeamLocal := configengine.LocalFile(pair, "beam")
	writeFile(t, pairBeamLocal, "autonomy: true\n")
	gitkit.CommitFile(t, board, beamRel, "autonomy: true\n", "fixture: the hub's beam.yaml holds the boolean true")
	gitkit.CommitFile(t, board, "board.json", `{"version":1,"entries":[{"id":0,"slug":"rs","title":"RS","kind":"task","labels":["bug"],`+
		`"run_settings":{"beam":{"autonomy":false}}}]}`, "fixture: an entry whose run_settings hold the boolean false")
	gitkit.CommitFile(t, board, slackRel, "remind_after_min: 10\n", "fixture: slack.yaml holding the value the reinterpretation rewrites")
	unmarkReinterpretation(t, board)
	const lightDarn = "  darn:\n    loom: {code: {max_bounces: 1, hard_max_bounces: 2, reviewer_model: \"opus[medium]\"}}\n"
	const lightDarnSolo = "  darn:\n    loom: {code: {max_bounces: 1, hard_max_bounces: 2, reviewer_fan: \"\", reviewer_model: \"opus[medium]\"}}\n"
	const solidDarn = "  darn:\n    loom: {code: {max_bounces: 2, hard_max_bounces: 3, reviewer_model: \"opus[medium]\"}}\n"
	const solidDarnBase = "  darn:\n    loom: {code: {max_bounces: 3, hard_max_bounces: 4, reviewer_model: \"opus[medium]\"}}\n"
	const solidDarnTuned = "  darn:\n    loom: {code: {max_bounces: 5, hard_max_bounces: 4, reviewer_model: \"opus[medium]\"}}\n"
	const solidDarnFollowed = "  darn:\n    loom: {code: {max_bounces: 5, hard_max_bounces: 3, reviewer_model: \"opus[medium]\"}}\n"
	olderTemplate := strings.Replace(strings.Replace(runprofile.ConfigTemplate(), lightDarn, lightDarnSolo, 1), solidDarn, solidDarnBase, 1)
	hubProfiles := strings.Replace(olderTemplate, solidDarnBase, solidDarnTuned, 1) + "mine:\n  darn:\n    loom: {code_max_bounces: 3}\n    beam: {autonomy: true}\n"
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
	if got := gitkit.Git(t, board, "log", "-1", "--format=%s", "--invert-grep", "--grep=^hub events: append$"); got != wantSubject {
		t.Errorf("hub-wide commit subject = %q; want %q", got, wantSubject)
	}
	if _, err := os.Stat(filepath.Join(board, "moved-upstream.txt")); err != nil {
		t.Errorf("the pulled upstream file moved-upstream.txt is missing: %v", err)
	}
	if got := gitkit.Git(t, board, "log", "-2", "--format=%s", "--invert-grep", "--grep=^hub events: append$"); !strings.Contains(got, "fixture: upstream moves") {
		t.Errorf("hub-wide commit is not on top of the pulled upstream commit; log:\n%s", got)
	}
	committed := lastWriteCommitFiles(t, board)
	for _, rel := range []string{lensesDefault, slackRel, fakeMarkerRel(), configengine.ConfigFileRel("profiles"), configengine.TemplateBaseFileRel("profiles")} {
		if !slices.Contains(committed, filepath.ToSlash(rel)) {
			t.Errorf("the walk's board commit holds %q; want it to carry %s", committed, rel)
		}
	}
	if got := readOrEmpty(t, filepath.Join(board, lensesDefault)); got != configengine.SparseBaseHeader {
		t.Errorf("board lenses.yaml = %q; want the reseeded default to hold only the sparse header", got)
	}
	for _, path := range []string{boardLoom, primeLoom, pairLoomLocal} {
		if got := readOrEmpty(t, path); strings.Contains(got, "code_max_bounces") || !strings.Contains(got, "max_bounces: 2") {
			t.Errorf("%s = %q; want the old key nested", path, got)
		}
	}
	for _, tt := range []struct {
		file string
		want map[string]any
	}{
		// The hub file's true is rewritten to halts before the walk moves that per-task value into the prime's own file.
		{filepath.Join(primeRecords, beamRel), map[string]any{"pull_request": "trail", "autonomy": "halts"}},
		{filepath.Join(pairRecords, beamRel), map[string]any{"autonomy": "off", "max_runs": 3}},
		{pairBeamLocal, map[string]any{"autonomy": "halts"}},
	} {
		var got map[string]any
		data := readOrEmpty(t, tt.file)
		if err := yaml.Unmarshal([]byte(data), &got); err != nil || !maps.Equal(got, tt.want) {
			t.Errorf("%s = %q, %v; want %v", tt.file, data, err, tt.want)
		}
	}
	if got := readOrEmpty(t, configengine.ConfigFile(board, "slack")); got != "remind_after_min: 600\n" {
		t.Errorf("board slack.yaml = %q after the walk; want the value rewritten to 600", got)
	}
	if got := boardRunSettings(t, h); got != `{"beam":{"autonomy":"off"}}` {
		t.Errorf("board entry run_settings = %s after the walk; want the boolean false rewritten to off", got)
	}
	profiles := readOrEmpty(t, configengine.ConfigFile(board, "profiles"))
	if !strings.Contains(profiles, "autonomy: \"halts\"") {
		t.Errorf("board profiles.yaml = %q; want the operator's added profile's boolean true rewritten to halts", profiles)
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
	// Each worktree commits its own reconciled files once.
	// The prime commits its loom.yaml and beam.yaml, and the pair its beam.yaml alone.
	// The prime's own commit comes after the one that moves the hub file's autonomy into the prime's beam.yaml.
	if primeAfter, pairAfter := commitCount(t, primeRecords), commitCount(t, pairRecords); primeAfter != primeBefore+2 || pairAfter != pairBefore+1 {
		t.Errorf("records commits: prime %d -> %d, pair %d -> %d; want two and one", primeBefore, primeAfter, pairBefore, pairAfter)
	}
	if got := gitkit.Git(t, pairRecords, "show", "--name-only", "--format=", "HEAD"); got != filepath.ToSlash(beamRel) {
		t.Errorf("the pair's reconcile commit holds %q; want %s alone, the newer binary's logger.yaml left as it is", got, beamRel)
	}
	for _, dir := range []string{primeRecords, pairRecords} {
		assertClean(t, dir)
	}
	assertBoardTrackedCleanBut(t, board, "board.json")
	assertConfigDirClean(t, board)
	assertMailed(t, board,
		boardLoom+movedLoomKey, primeLoom+movedLoomKey, pairLoomLocal+movedLoomKey,
		configengine.ConfigFile(prime, "beam")+" beam.pull_request: merge is retired; it now reads trail",
		configengine.ConfigFile(pair, "beam")+" beam.autonomy: false is retired; it now reads off",
		pairBeamLocal+" beam.autonomy: true is retired; it now reads halts",
		"profiles.yaml removed light.darn.loom.code.reviewer_fan",
		"profiles.yaml updated solid.darn.loom.code.hard_max_bounces: 4 -> 3",
		"profiles.yaml kept the hub's solid.darn.loom.code.max_bounces: file 5, template 2",
		"profiles.yaml mine.darn moved loom.code_max_bounces to loom.code.max_bounces",
	)
	if moves := linesHolding(board, "moved config keys to their new names"); len(moves) != 1 {
		t.Errorf("move notices = %q; want one", moves)
	}
	if rewrites := linesHolding(board, "slack.yaml remind_after_min 10 rewritten to 600"); len(rewrites) != 1 || !strings.HasPrefix(rewrites[0], "[reconcile notice]") {
		t.Errorf("reinterpretation notices = %q; want one opening with [reconcile notice]", rewrites)
	} else {
		for _, want := range []string{"beam.yaml beam.autonomy: true is retired; it now reads halts", "profiles.yaml mine.darn beam.autonomy: true is retired; it now reads halts"} {
			if !strings.Contains(rewrites[0], want) {
				t.Errorf("reinterpretation notice = %q; want it to name %q", rewrites[0], want)
			}
		}
	}
	if carries := linesHolding(board, "carried the renaming of beam.autonomy's false and true"); len(carries) != 1 || !strings.Contains(carries[0], pairBeamLocal) {
		t.Errorf("carry notices = %q; want one naming %s", carries, pairBeamLocal)
	}
	assertStamped(t, geom, true, "after the walk")

	// A second walk lands no commit, leaves every per-worktree file byte-identical and mails nothing.
	// The reinterpretation's marker is in place, so slack.yaml's old value, committed again, is left alone.
	gitkit.CommitFile(t, board, slackRel, "remind_after_min: 10\n", "fixture: the old value again after the marker")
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
	if got := orchMail.lines(board); len(got) != mailedBefore {
		t.Errorf("orch mail after the second walk = %q; want nothing beyond the first walk's", got[mailedBefore:])
	}

	// A current stamp returns before the walk.
	syncs := boardSyncs.count(board)
	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("Ensure over a current stamp: %v", err)
	}
	if got := boardSyncs.count(board); got != syncs {
		t.Errorf("a current stamp still walked the hub: board syncs %d -> %d", syncs, got)
	}
	if got := commitCount(t, board); got != boardAfter {
		t.Errorf("board commits %d -> %d over a current stamp; want none", boardAfter, got)
	}
	if got := commitCount(t, primeRecords); got != primeAfter {
		t.Errorf("prime commits %d -> %d over a current stamp; want none", primeAfter, got)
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

	commitTemplate(t, pairRecords, "loom")
	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("Ensure after the repair: %v", err)
	}
	assertStamped(t, geom, true, "after the repaired walk")
	assertClean(t, pairRecords)
}

// TestEnsure_SkipsAMidMergeWorktreeAndRetries walks a stale hub with two concurrent calls.
// The calls land one board commit and render heddle's file targets into every worktree.
// A worktree mid-merge is then left unwritten and the stamp absent.
// This holds whether a fabric merge record or a foreign MERGE_HEAD marks the merge.
// Once the merge state clears, the next walk reconciles both worktrees and stamps the build.
func TestEnsure_SkipsAMidMergeWorktreeAndRetries(t *testing.T) {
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
	clearRecord := markMergeRecord(t, h.PairRecordsSibling("pair-a"))
	clearMerge := markForeignMerge(t, prime)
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

	clearRecord()
	clearMerge()
	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("Ensure after the merge state cleared: %v", err)
	}
	for _, local := range []string{primeLocal, pairLocal} {
		if got := readOrEmpty(t, local); strings.Contains(got, "code_max_bounces") {
			t.Errorf("%s = %q after the retry; want the old key moved", local, got)
		}
	}
	assertStamped(t, geom, true, "after the retry")
}

// TestEnsure_WalksPairsThatComeAndGo walks a stale hub where a pair is registered during the walk.
// The walk reconciles and renders that pair before the stamp.
// A pair whose junction is gone is then left unwritten, and a pair whose directory is gone is passed over;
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
	before := commitCount(t, h.PairRecordsSibling("pair-a"))
	removeStamp(t, geom)
	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("Ensure over an unwired pair: %v", err)
	}
	if _, err := os.Lstat(junction); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a path now exists at the unwired junction's place (Lstat err %v); Add's wiring would refuse", err)
	}
	if got := commitCount(t, h.PairRecordsSibling("pair-a")); got != before {
		t.Errorf("unwired pair records commits %d -> %d; want none", before, got)
	}
	assertStamped(t, geom, true, "although an incomplete pair is stamp-neutral")

	if err := os.RemoveAll(h.PairCodeWorktree("late")); err != nil {
		t.Fatalf("remove the late pair: %v", err)
	}
	removeStamp(t, geom)
	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("Ensure over a removed pair: %v", err)
	}
	assertStamped(t, geom, true, "although the removed pair is not a failure")
}

// boardBeamSettings is a board beam.yaml holding one per-task beam setting and one worktree-wide key.
const boardBeamSettings = "autonomy: halts\nmax_runs: 5\n"

// commitBoardBeamSettings gives the hub a board beam.yaml for the walk to move and no board remote.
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
// The board holds a value a reinterpretation rewrites, a per-task beam setting and an entry's old run_settings key.
// It holds neither the heddle overview nor the profiles' template base.
// A walk whose board write fails restores every board file and the overview, though the prime keeps its committed move.
// A walk whose run_settings carry fails commits the board's write and leaves the stamp stale;
// the next walk carries the run_settings and stamps the build.
// A later walk renders no overview that is already current, and one whose heddle store does not load still commits.
func TestEnsure_AFailedBoardWriteIsRestoredAndCommittedLater(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := newPrimeOnlyHub(t)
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
	if got := readOrEmpty(t, primeBeam); !strings.Contains(got, "autonomy: halts") {
		t.Errorf("prime beam.yaml = %q; want the moved autonomy, committed before the board write failed", got)
	}
	if got := commitCount(t, h.PrimeRecords()); got != primeCommits+1 {
		t.Fatalf("prime records commits %d -> %d; want the move commit alone", primeCommits, got)
	}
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
	if got := readOrEmpty(t, boardBeam); strings.Contains(got, "autonomy") || !strings.Contains(got, "max_runs: 5") {
		t.Errorf("board beam.yaml = %q; want autonomy dropped and max_runs kept", got)
	}
	if got := commitCount(t, h.PrimeRecords()); got != primeCommits+1 {
		t.Errorf("prime records commits %d -> %d; want no second move commit", primeCommits, got)
	}
	if commits := strings.Fields(gitkit.Git(t, board, "log", "--format=%H", fixtureHead+"..HEAD", "--", fakeMarkerRel())); len(commits) != 1 {
		t.Errorf("walk commits touching %s = %v; want exactly one", fakeMarkerRel(), commits)
	}
	if !slices.Contains(gitkit.LsFiles(t, board), heddleengine.OverviewFileName) {
		t.Errorf("the board does not track %s after the walks", heddleengine.OverviewFileName)
	}
	if changed, err := heddleengine.RenderOverview(board); err != nil || changed {
		t.Errorf("RenderOverview after the walks = (%v, %v); want (false, nil), the walk having rendered what heddle holds", changed, err)
	}
	assertConfigDirClean(t, board)
	assertStamped(t, geom, true, "after the carry")

	// A current overview stays out of the walk's commit.
	deleteBoardLoomDefault(t, h)
	deletion := gitkit.RevParse(t, board, "HEAD")
	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("Ensure over a current overview: %v", err)
	}
	assertLoomDefaultRecommitted(t, board, deletion)
	if committed := lastWriteCommitFiles(t, board); !slices.Contains(committed, filepath.ToSlash(loomDefaultRel)) || slices.Contains(committed, heddleengine.OverviewFileName) {
		t.Errorf("the walk's board commit holds %q; want %s and not %s", committed, loomDefaultRel, heddleengine.OverviewFileName)
	}
	if changed, err := heddleengine.RenderOverview(board); err != nil || changed {
		t.Errorf("RenderOverview after a walk over a current overview = (%v, %v); want (false, nil)", changed, err)
	}

	// A heddle store that does not load leaves the overview as it was, and the walk still commits.
	gitkit.CommitFile(t, board, heddleengine.FileName, "{not json", "fixture: broken heddle.json")
	deleteBoardLoomDefault(t, h)
	deletion = gitkit.RevParse(t, board, "HEAD")
	overviewBefore := readOrEmpty(t, overview)
	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("Ensure over a broken heddle store: %v", err)
	}
	assertLoomDefaultRecommitted(t, board, deletion)
	if committed := lastWriteCommitFiles(t, board); !slices.Contains(committed, filepath.ToSlash(loomDefaultRel)) || slices.Contains(committed, heddleengine.OverviewFileName) {
		t.Errorf("the walk's board commit holds %q; want %s and not %s", committed, loomDefaultRel, heddleengine.OverviewFileName)
	}
	if got := readOrEmpty(t, overview); got != overviewBefore {
		t.Errorf("overview after a failed render = %q; want it left as %q", got, overviewBefore)
	}
	if _, err := heddleengine.RenderOverview(board); err == nil {
		t.Errorf("RenderOverview = nil error; want the broken heddle.json to still fail")
	}
	assertConfigDirClean(t, board)
}

// TestEnsure_MovesTheHubsBeamSettingsIntoThePrime walks a board whose beam.yaml holds per-task beam settings.
// The prime's records branch tracks an upstream that holds the prime's own pull_request.
// The board's autonomy moves into the prime's file and is committed there.
// It stays in the board's file until the upstream holds it.
// The board's pull_request, which the prime's upstream already sets, is dropped.
// Once the prime's branch is pushed, the next walk drops autonomy from the board, and a later walk finds nothing to move.
// The board's slack.yaml holds a value the reinterpretation flags,
// and a mail the notifier reports not posted leaves the walk done.
func TestEnsure_MovesTheHubsBeamSettingsIntoThePrime(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := newPrimeOnlyHub(t)
	geom := geometryOf(h)
	board, records := h.BoardDir(), h.PrimeRecords()
	beamRel := configengine.ConfigFileRel("beam")
	gitkit.CommitFile(t, board, beamRel, "autonomy: halts\npull_request: \"trail\"\nmax_runs: 5\n", "fixture: per-task beam settings in the board's beam.yaml")
	gitkit.CommitFile(t, board, configengine.ConfigFileRel("slack"), "remind_after_min: 0\n", "fixture: slack.yaml holding a value the reinterpretation flags")
	unmarkReinterpretation(t, board)
	gitkit.Git(t, board, "remote", "remove", "origin")
	orchMail.answer(board, mailAnswer{unposted: true})
	gitkit.CommitFile(t, records, beamRel, "pull_request: \"off\"\n", "fixture: the prime sets its own pull_request")
	// The board's checkout shares its repository with the prime's records, so removing the board's origin removed theirs.
	// The prime's upstream is therefore a second remote of the same bare repository.
	branch := gitkit.CurrentBranch(t, records)
	const primeUpstream = "prime-upstream"
	gitkit.Git(t, records, "remote", "add", primeUpstream, h.RecordsBare)
	gitkit.Git(t, records, "push", "--set-upstream", primeUpstream, branch)
	readValues := func(dir string) map[string]any {
		t.Helper()
		var values map[string]any
		data := readOrEmpty(t, filepath.Join(dir, beamRel))
		if err := yaml.Unmarshal([]byte(data), &values); err != nil {
			t.Fatalf("parse %q: %v", data, err)
		}
		return values
	}
	subject := "lym: move the hub's beam settings into the prime for build " + fabricengine.BinaryLabel()
	movedCommits := func() int {
		t.Helper()
		return strings.Count(gitkit.Git(t, records, "log", "--format=%s"), subject)
	}

	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	if got, want := readValues(records), map[string]any{"autonomy": "halts", "pull_request": "off"}; !maps.Equal(got, want) {
		t.Errorf("prime beam.yaml = %v; want %v", got, want)
	}
	if got, want := readValues(board), map[string]any{"autonomy": "halts", "max_runs": 5}; !maps.Equal(got, want) {
		t.Errorf("board beam.yaml = %v; want %v, autonomy kept until the prime's upstream holds the move", got, want)
	}
	if got := movedCommits(); got != 1 {
		t.Errorf("prime commits titled %q = %d; want 1", subject, got)
	}
	assertClean(t, records)
	assertMailed(t, board,
		"beam.yaml beam.autonomy: halts moved", "until the prime's upstream branch holds the move", "beam.yaml beam.pull_request: trail is dropped",
	)
	assertSlackFlagMailedOnce(t, board)
	assertReinterpretationDone(t, board, "remind_after_min: 0\n")
	assertStamped(t, geom, false, "although the board keeps a setting for the prime's upstream")

	gitkit.Git(t, records, "push", primeUpstream, branch)
	commitsAfterMove := commitCount(t, records)
	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("Ensure after the push: %v", err)
	}
	if got := commitCount(t, records); got != commitsAfterMove {
		t.Errorf("prime records commits %d -> %d after the push; want no second move commit", commitsAfterMove, got)
	}
	if got, want := readValues(board), map[string]any{"max_runs": 5}; !maps.Equal(got, want) {
		t.Errorf("board beam.yaml after the push = %v; want %v", got, want)
	}
	assertClean(t, board)
	assertStamped(t, geom, true, "after the push")

	removeStamp(t, geom)
	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("third Ensure: %v", err)
	}
	if got := movedCommits(); got != 1 {
		t.Errorf("prime commits titled %q after the later walks = %d; want still 1", subject, got)
	}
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
			assertStamped(t, geom, false, "although the beam setting still waits to move")
		})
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
	const refused = "autonomy: \"maybe\"\n"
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
	assertMailed(t, h.BoardDir(), "beam.yaml beam.autonomy: maybe is not a value the key takes")
	assertStamped(t, geom, true, "after the walk")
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
// A rerun with nothing new to commit still asks for the board's sync, so the earlier commit is pushed too.
// Once the upstream moves on other paths, the next walk replays the commit under it and stamps the build.
// Once it moves on the commit's own file, the next walk lands nothing and leaves the stamp absent.
func TestEnsure_UnpushedHubWideCommit(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	t.Run("ReplayedOverAnUpstreamMovedOnOtherPaths", func(t *testing.T) {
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
		removeStamp(t, u.geom)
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
		h := newPrimeOnlyHub(t)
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

// refusingSeam is a worktree seam whose render of a made worktree always fails.
type refusingSeam struct{}

func (refusingSeam) Made(fabriclayout.WorktreeEvent) error {
	return errors.New("the seam refuses")
}

func (refusingSeam) TookIn(fabriclayout.WorktreeEvent) error { return nil }

// TestEnsure_WithoutANotifierOrAWorkingSeam walks a hub with no notifier installed and a worktree seam that refuses.
// It does not call t.Parallel: it swaps the process's notifier and worktree seam and captures the logger.
// While the board's remote is unreachable, the walk skips the hub-wide write and logs the fetch failure.
// Nothing is committed or carried, and neither the stamp nor the config writer file is written.
// Once the board has no remote, the walk ends done.
// The reinterpretation's marker is committed, the run_settings are carried and the stamp is written.
// No worktree is rendered.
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
	const slack = "remind_after_min: 0\n"
	gitkit.CommitFile(t, board, configengine.ConfigFileRel("slack"), slack, "fixture: slack.yaml holding a value the reinterpretation flags")
	unmarkReinterpretation(t, board)
	commitOldRunSettings(t, h)
	gitkit.Git(t, board, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "missing.git"))
	removeConfigWriter(t, geom)
	before := commitCount(t, board)
	logs := logcapture.Capture(t)

	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("Ensure with the board's remote unreachable: %v", err)
	}

	if !strings.Contains(logs.String(), "fetch_failed") {
		t.Errorf("log lacks the fetch-failure Warn:\n%s", logs.String())
	}

	if got := commitCount(t, board); got != before {
		t.Errorf("board commits %d -> %d; want nothing written while the remote is unreachable", before, got)
	}
	assertClean(t, board)
	assertStamped(t, geom, false, "although the hub-wide config was skipped")
	if _, err := os.Stat(configengine.ConfigWriterPath(board)); err == nil {
		t.Errorf("config writer file written although the hub-wide config was skipped")
	}
	if got := boardRunSettings(t, h); !strings.Contains(got, "code_max_bounces") {
		t.Errorf("entry run_settings = %s; want the old key kept, since a skipped hub-wide write runs no carry", got)
	}

	gitkit.Git(t, board, "remote", "remove", "origin")
	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("Ensure() error = %v; want nil whatever the seam and the notifier do", err)
	}

	assertReinterpretationDone(t, board, slack)
	assertConfigDirClean(t, board)
	if got := boardRunSettings(t, h); strings.Contains(got, "code_max_bounces") {
		t.Errorf("entry run_settings = %s; want the old key carried", got)
	}
	assertRendered(t, prime, false)
	assertRendered(t, pair, false)
	if mailed := orchMail.lines(board); len(mailed) != 0 {
		t.Errorf("recorded mail = %q; want none while no notifier is installed", mailed)
	}
	assertStamped(t, geom, true, "after the walk")
}
