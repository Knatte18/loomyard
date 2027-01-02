// pairflow_integration_test.go walks one task pair of a hubforge hub through the seams, refusals and rows over it.
// The flow ends in a resumed run that tears the pair down and the re-entered teardown after it.

package battencli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/shedarbiter"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// taskPairStartCostBound bounds what a Command row may cost beyond its status commit and its command's own process.
// It catches a row that waits tens of seconds on a remote or a fixed delay, far longer than the row's own work.
// It sits far above what scheduling on a loaded machine adds to the row's own work.
const taskPairStartCostBound = 30 * time.Second

//testtiming:keep the start-cost step pins the start-cost bound on a Command row beyond its status commit and its process, a wall-clock bound no other test asserts
func TestTaskPair_ServesEverySeamAndRowThenTearsDownOnAResumedRun(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := copyRegistered(t, &taskHub)
	seedBoardTask(t, h, taskHubSlug, "tapestry")

	// The steps share one hub: each must leave it as the next one needs it, and none may read another's leftovers.
	steps := []struct {
		name string
		run  func(*testing.T, *hubforge.Hub)
	}{
		{"WithTaskWorktree", taskPairStepWithTaskWorktree},
		{"OverviewRefusesOutsideThePrime", taskPairStepOverviewRefusals},
		{"VerbsRefuseFromTheTaskWorktree", taskPairStepNonPrimeRefusal},
		{"Cleanup", taskPairStepCleanup},
		{"StopReport", taskPairStepStopReport},
		{"MarkWatched", taskPairStepMarkWatched},
		{"TaskWorktreeSeams", taskPairStepTaskWorktreeSeams},
		{"StatusFlagsAHaltedBattenOverADoneChild", taskPairStepStatusFlag},
		{"WriteSeedRewrapsADisagreeingChildSeed", taskPairStepWriteSeedRewrap},
		{"CreateRowIsIdempotent", taskPairStepCreateRowIdempotent},
		{"CreateRowRefusesAPairWithoutAnOriginRecord", taskPairStepCreateRowWithoutOrigin},
	}
	if runtime.GOOS != "windows" {
		steps = append(steps, struct {
			name string
			run  func(*testing.T, *hubforge.Hub)
		}{"CommandRows", taskPairStepCommandRows})
	}
	steps = append(steps, []struct {
		name string
		run  func(*testing.T, *hubforge.Hub)
	}{
		{"SiblingDirtRefusesShutdown", taskPairStepSiblingDirt},
		{"ActRuleSetsAParkAsideOnlyUnderResumeParked", taskPairStepActRule},
		{"MidListResumeSkipsTheCompletedCreateRow", taskPairStepMidListResume},
		{"ReEnteredTeardownOverTheGonePairIsDone", taskPairStepReEnteredTeardown},
	}...)

	for _, step := range steps {
		if !t.Run(step.name, func(t *testing.T) { step.run(t, h) }) {
			return
		}
	}
}

// taskPairRemoveIfPresent removes path, and it accepts a path that is already absent.
func taskPairRemoveIfPresent(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("remove %s: %v", path, err)
	}
}

// taskPairChildLocation resolves the task worktree of the hub's pair.
func taskPairChildLocation(t *testing.T, h *hubforge.Hub) *lymcwd.Location {
	t.Helper()
	childLocation, err := taskWorktreeLocation(h.Location, taskHubSlug)
	if err != nil {
		t.Fatalf("resolve child location: %v", err)
	}
	return childLocation
}

// taskPairStepWithTaskWorktree asserts a present task worktree gives the arbiter a seam and a prompt worktree over it,
// and an absent one gives no seam and leaves the prompt worktree on the prime.
func taskPairStepWithTaskWorktree(t *testing.T, h *hubforge.Hub) {
	primePath := h.Location.WorktreePath()
	base := shedarbiter.Deps{Prompt: shedarbiter.PromptInput{Worktree: primePath}}

	tests := []struct {
		name         string
		slug         string
		wantSeam     bool
		wantWorktree string
	}{
		{"a present task worktree gives a seam over it", taskHubSlug, true, h.PairCodeWorktree(taskHubSlug)},
		{"an absent task worktree gives no seam", "no-such-task", false, primePath},
	}
	for _, tt := range tests {
		c := &battenCLI{location: h.Location, slug: tt.slug}

		got, err := c.withTaskWorktree(base)

		if err != nil {
			t.Fatalf("%s: withTaskWorktree() error = %v; want nil", tt.name, err)
		}
		if (got.Worktree != nil) != tt.wantSeam {
			t.Errorf("%s: withTaskWorktree() seam set = %v; want %v", tt.name, got.Worktree != nil, tt.wantSeam)
		}
		if got.Prompt.Worktree != tt.wantWorktree {
			t.Errorf("%s: withTaskWorktree() prompt worktree = %q; want %q", tt.name, got.Prompt.Worktree, tt.wantWorktree)
		}
	}
}

// taskPairStepOverviewRefusals asserts the overview refuses from the task pair, naming the prime.
// It also refuses from a directory that is no git worktree.
func taskPairStepOverviewRefusals(t *testing.T, h *hubforge.Hub) {
	primeName, err := fabricengine.PrimeName(h.Location)
	if err != nil {
		t.Fatalf("prime name: %v", err)
	}

	tests := []struct {
		name    string
		cwd     string
		wantErr string
	}{
		{"the hub's task pair", h.PairCodeWorktree(taskHubSlug), primeName},
		{"a directory that is no git worktree", t.TempDir(), lymcwd.ErrNotAGitRepo.Error()},
	}
	for _, tt := range tests {
		var out bytes.Buffer
		if code := clihelp.ExecuteIn(Command(), tt.cwd, &out, []string{"overview"}); code != 1 {
			t.Errorf("overview from %s exited %d; want 1", tt.name, code)
		}
		envelope.RequireErr(t, out.String(), tt.wantErr)
	}
}

// taskPairStepNonPrimeRefusal asserts all four verbs refuse when run from the task worktree or the records prime.
// From the task worktree the refusal exits 1 and names both the task worktree and the prime worktree.
// From the records prime it names the records sibling, and no run is seeded there.
func taskPairStepNonPrimeRefusal(t *testing.T, h *hubforge.Hub) {
	taskCwd := h.PairCodeWorktree(taskHubSlug)
	primeName := h.Location.WorktreeName

	for _, verb := range []string{"run", "step", "status", "pause"} {
		var out bytes.Buffer
		exitCode := clihelp.ExecuteIn(Command(), taskCwd, &out, []string{verb, "some-slug"})

		if exitCode != 1 {
			t.Fatalf("ExecuteIn(%s) exit code = %d; want 1; output: %s", verb, exitCode, out.String())
		}
		if !strings.Contains(out.String(), taskHubSlug) {
			t.Errorf("%s refusal = %q; want it to name the task worktree %q", verb, out.String(), taskHubSlug)
		}
		if !strings.Contains(out.String(), primeName) {
			t.Errorf("%s refusal = %q; want it to name the prime worktree %q", verb, out.String(), primeName)
		}
	}

	recordsPrimeCwd := h.PrimeRecords()
	for _, verb := range []string{"run", "step", "status", "pause"} {
		var out bytes.Buffer
		exitCode := clihelp.ExecuteIn(Command(), recordsPrimeCwd, &out, []string{verb, "some-slug"})

		if exitCode != 1 {
			t.Fatalf("ExecuteIn(%s) from the records prime exit code = %d; want 1; output: %s", verb, exitCode, out.String())
		}
		for _, want := range []string{"records sibling", "this verb runs from the hub's prime worktree or a beam"} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("%s refusal from the records prime = %q; want it to carry %q", verb, out.String(), want)
			}
		}
	}
	if pathExists(filepath.Join(recordsPrimeCwd, "_lym", "shed", "some-slug")) {
		t.Errorf("a run directory was seeded under the records prime; the refusal must land before the auto-seed")
	}
}

// taskPairRunCleanup runs the cleanup verb from cwd and returns its output and exit code.
func taskPairRunCleanup(cwd string, args ...string) (string, int) {
	var out bytes.Buffer
	code := clihelp.ExecuteIn(Command(), cwd, &out, append([]string{"cleanup"}, args...))
	return out.String(), code
}

// taskPairStepCleanup drives the cleanup verb over a finished run on the prime's records:
// the refusal from the task worktree, the dry run and the applied removal with its records commit and push.
func taskPairStepCleanup(t *testing.T, h *hubforge.Hub) {
	const slug = "finished-task"

	writeCleanupFile(t, shedrun.StatusFile(h.Location, slug), statusJSON(t, "done"))
	writeCleanupFile(t, shedrun.SeedFile(h.Location, slug), []byte("{}"))
	rels := []string{shedrun.SeedRel(h.Location, slug), shedrun.StatusRel(h.Location, slug)}
	if _, committed, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), h.Location, rels, "test: finished run", fabricengine.EnvSyncOptions()); err != nil || !committed {
		t.Fatalf("commit the finished run: committed=%v err=%v", committed, err)
	}
	if _, err := fabricengine.PushPairAnchored(h.Location, fabricengine.EnvSyncOptions(), fabriclayout.PairPush{LockWait: fabriclayout.StatusPushLockWait}); err != nil {
		t.Fatalf("push the finished run: %v", err)
	}

	scratch := shedrun.ScratchDir(h.Location, slug)
	for _, name := range []string{"run.lock", "status.json.lock", "last-commit"} {
		writeCleanupFile(t, filepath.Join(scratch, name), nil)
	}
	runDir := shedrun.RunDir(h.Location, slug)

	assertUntouched := func(t *testing.T, step string) {
		t.Helper()
		if !pathExists(runDir) || !pathExists(filepath.Join(scratch, "last-commit")) {
			t.Errorf("%s: the run directory or its scratch was removed", step)
		}
		if _, found, err := fabricengine.CommittedAnchoredFile(h.Location, shedrun.StatusRel(h.Location, slug)); err != nil || !found {
			t.Errorf("%s: committed status found=%v err=%v, want it still at the records HEAD", step, found, err)
		}
	}

	out, code := taskPairRunCleanup(h.PairCodeWorktree(taskHubSlug), "--apply")
	primeName, err := fabricengine.PrimeName(h.Location)
	if err != nil {
		t.Fatalf("prime name: %v", err)
	}
	envelope.RequireErr(t, out, primeName)
	if code == 0 {
		t.Errorf("cleanup from the task worktree exited 0")
	}
	assertUntouched(t, "refusal")

	out, code = taskPairRunCleanup(h.PrimeWorktree())
	dry := envelope.RequireOK(t, out)
	if code != 0 || dry.Raw["applied"] != false {
		t.Errorf("dry run: code=%d applied=%v", code, dry.Raw["applied"])
	}
	if got := stringsOf(t, dry.Raw["removed"]); !slices.Equal(got, []string{slug}) {
		t.Errorf("dry run removed = %v, want [%s]", got, slug)
	}
	if got := stringsOf(t, dry.Raw["emptied"]); !slices.Equal(got, []string{slug}) {
		t.Errorf("dry run emptied = %v, want [%s]", got, slug)
	}
	assertUntouched(t, "dry run")

	out, code = taskPairRunCleanup(h.PrimeWorktree(), "--apply")
	applied := envelope.RequireOK(t, out)
	if code != 0 || applied.Raw["applied"] != true {
		t.Errorf("apply: code=%d applied=%v", code, applied.Raw["applied"])
	}
	if got := stringsOf(t, applied.Raw["removed"]); !slices.Equal(got, []string{slug}) {
		t.Errorf("apply removed = %v, want [%s]", got, slug)
	}

	if pathExists(runDir) {
		t.Errorf("the run directory survived --apply")
	}
	if _, found, err := fabricengine.CommittedAnchoredFile(h.Location, shedrun.StatusRel(h.Location, slug)); err != nil || found {
		t.Errorf("committed status found=%v err=%v, want it gone from the records HEAD", found, err)
	}
	for _, name := range []string{"run.lock", "status.json.lock"} {
		if !pathExists(filepath.Join(scratch, name)) {
			t.Errorf("lock file %s did not survive --apply", name)
		}
	}
	if pathExists(filepath.Join(scratch, "last-commit")) {
		t.Errorf("scratch file last-commit survived --apply")
	}
}

// taskPairStepStopReport drives the stop-report seam over the real pair.
// It reports none while the driver has not parked, and the path and time of the park marker once it has.
// The drive report and the park marker are removed as the step ends.
func taskPairStepStopReport(t *testing.T, h *hubforge.Hub) {
	c := wireForHub(t, h, taskHubSlug, nil)

	if path, _, found, err := c.env.InnerRun.StopReport(); err != nil || found {
		t.Fatalf("StopReport() = %q, found=%v, %v before the driver parked; want none", path, found, err)
	}

	childLocation := taskPairChildLocation(t, h)
	// The Go driver's start report can be on disk before a park;
	// it is no park marker, so it cannot end the eligible-stop hold.
	driveReport := filepath.Join(shedrun.DriveReportsDir(childLocation, shedrun.SelfRunID), "drive-1.md")
	filekit.Write(t, driveReport, "start report\n")
	if path, _, found, err := c.env.InnerRun.StopReport(); err != nil || found {
		t.Fatalf("StopReport() = %q, found=%v, %v with only a drive report on disk; want none", path, found, err)
	}

	marker := shedrun.ParkMarker(childLocation, shedrun.SelfRunID)
	filekit.Write(t, marker, "/wt/_lym/drive-reports/drive-1.md\n")
	parkedAt := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	if err := os.Chtimes(marker, parkedAt, parkedAt); err != nil {
		t.Fatal(err)
	}

	path, at, found, err := c.env.InnerRun.StopReport()
	if err != nil || !found || path != "/wt/_lym/drive-reports/drive-1.md" || !at.Equal(parkedAt) {
		t.Errorf("StopReport() = %q, %s, found=%v, %v; want the marker's path and file time", path, at, found, err)
	}

	taskPairRemoveIfPresent(t, marker)
	taskPairRemoveIfPresent(t, driveReport)
}

// taskPairStepMarkWatched drives the watched-marker seam over the real pair.
// The marker holds batten's process, scratch directory and row name for a pair created from the prime.
// It is held while the prime's orch state records a strand, and removed once the strand is gone.
// A pair whose origin names a worktree that is absent here walks to the prime, so the marker stays.
// The step ends with the origin's parent worktree restored, and with the marker and the prime's orch state removed.
// It also checks that a parent cache reads a pair's parent again once the pair's origin record has changed or gone.
func taskPairStepMarkWatched(t *testing.T, h *hubforge.Hub) {
	const slug = taskHubSlug
	c := wireForHub(t, h, slug, nil)

	childLocation := taskPairChildLocation(t, h)
	marker := shedrun.BattenWatchedMarker(childLocation, shedrun.SelfRunID)
	orchPaths := orchcli.PrimePaths(h.Location)
	origin, found, err := fabricengine.ReadOriginFor(h.Location, slug)
	if err != nil || !found {
		t.Fatalf("read origin = %+v, found=%v, %v", origin, found, err)
	}
	setOrigin := func(parentWorktree string) {
		t.Helper()
		changed := origin
		changed.ParentWorktree = parentWorktree
		if err := fabricengine.WriteOrigin(fabricengine.NewMutations(""), h.Location, slug, changed); err != nil {
			t.Fatalf("write origin: %v", err)
		}
	}

	// A pair removed and made again under a beam has another origin record than the one the cache read.
	parents := NewDobbyParents(h.Location)
	if got, err := parents.Of(slug); err != nil || got != "" {
		t.Fatalf(`Of(%q) of a pair from the prime = %q, %v; want "", nil`, slug, got, err)
	}
	underBeam := fabriclayout.Origin{ParentBranch: "another-beam", ParentWorktree: "another-beam"}
	if err := fabricengine.WriteOrigin(fabricengine.NewMutations(""), h.Location, slug, underBeam); err != nil {
		t.Fatalf("write origin: %v", err)
	}
	parents.ForgetChangedOrigins()
	if got, err := parents.Of(slug); err != nil || got != "another-beam" {
		t.Errorf("Of(%q) once the pair was made again under a beam = %q, %v; want another-beam, nil", slug, got, err)
	}
	// With the record gone the board decides the parent, and no beam stands above the slug.
	if err := os.Remove(fabricengine.OriginRecordPathFor(h.Location, slug)); err != nil {
		t.Fatalf("remove origin: %v", err)
	}
	parents.ForgetChangedOrigins()
	if got, err := parents.Of(slug); err != nil || got != "" {
		t.Errorf(`Of(%q) once the pair's origin record was gone = %q, %v; want "", nil`, slug, got, err)
	}
	setOrigin(origin.ParentWorktree)

	setStrand := func(strand string) {
		t.Helper()
		if err := orchengine.SaveState(orchPaths, orchengine.State{Strand: strand, Phase: orchengine.PhaseIdle}); err != nil {
			t.Fatalf("save orch state: %v", err)
		}
	}

	steps := []struct {
		name      string
		strand    string
		parent    string
		wantHeld  bool
		wantPidIn bool
	}{
		{name: "StrandRecordedAndPairFromThePrime", strand: "orch-strand", parent: origin.ParentWorktree, wantHeld: true, wantPidIn: true},
		{name: "PairFromAnAbsentWorktreeWalksToThePrimeAndHoldsIt", strand: "orch-strand", parent: "another-worktree", wantHeld: true, wantPidIn: true},
		{name: "StrandRecordedAgainWritesItAgain", strand: "orch-strand", parent: origin.ParentWorktree, wantHeld: true, wantPidIn: true},
		{name: "NoStrandRecordedRemovesIt", strand: "", parent: origin.ParentWorktree},
	}
	watchedBy := func(watcher proc.TreeRecord) shedrun.BattenWatch {
		return shedrun.BattenWatch{PID: watcher.PID, StartTime: watcher.StartTime, ScratchDir: BattenDir(h.Location, slug), Producer: battenrecipe.NameRunShed}
	}
	for _, step := range steps {
		setStrand(step.strand)
		setOrigin(step.parent)
		held, err := c.env.InnerRun.MarkWatched(context.Background())
		if err != nil || held != step.wantHeld {
			t.Fatalf("%s: MarkWatched() = %v, %v; want held=%v", step.name, held, err, step.wantHeld)
		}
		raw, readErr := os.ReadFile(marker)
		if step.wantPidIn {
			if want := shedrun.BattenWatchedContent(watchedBy(proc.SelfRecord())); readErr != nil || !bytes.Equal(raw, want) {
				t.Errorf("%s: marker = %q, %v; want batten's process, scratch directory and row %q", step.name, raw, readErr, want)
			}
		} else if !os.IsNotExist(readErr) {
			t.Errorf("%s: marker read = %q, %v; want it absent", step.name, raw, readErr)
		}
	}

	// The process written is the one passed, the scheduling dobby's while it lives.
	setStrand("orch-strand")
	setOrigin(origin.ParentWorktree)
	dobbyWatch := watchedBy(proc.TreeRecord{PID: 424242, StartTime: "777"})
	if held, err := markBattenWatched(h.Location, childLocation, dobbyWatch); err != nil || !held {
		t.Fatalf("markBattenWatched() = %v, %v; want held", held, err)
	}
	raw, err := os.ReadFile(marker)
	if want := shedrun.BattenWatchedContent(dobbyWatch); err != nil || !bytes.Equal(raw, want) {
		t.Errorf("marker after a process was passed = %q, %v; want %q", raw, err, want)
	}

	taskPairRemoveIfPresent(t, marker)
	taskPairRemoveIfPresent(t, orchPaths.StatePath)
}

// taskPairStepTaskWorktreeSeams drives the seams Run-Shed's wait reads over the real pair.
// After one of them has resolved the task worktree, the seams keep answering once git can no longer resolve it,
// so no check spawns git.
// A pair gone from disk is still refused by name.
// The pair's .git file and its directory are put back before the step ends.
func taskPairStepTaskWorktreeSeams(t *testing.T, h *hubforge.Hub) {
	const slug = taskHubSlug
	c := wireForHub(t, h, slug, nil)

	wantDir, err := c.env.InnerRun.PairDir()
	if err != nil {
		t.Fatalf("PairDir() error = %v; want nil", err)
	}

	worktreePath := fabricengine.WorktreePath(h.Location, slug)
	gitFile := filepath.Join(worktreePath, ".git")
	if err := os.Rename(gitFile, gitFile+".hidden"); err != nil {
		t.Fatal(err)
	}
	if _, err := taskWorktreeLocation(h.Location, slug); err == nil {
		t.Fatal("taskWorktreeLocation() with the pair's .git hidden = nil error; want git's resolution to fail")
	}
	if got, err := c.env.InnerRun.PairDir(); err != nil || got != wantDir {
		t.Errorf("PairDir() = %q, %v with git unable to resolve the pair; want %q from the first resolution", got, err, wantDir)
	}
	if _, _, found, err := c.env.InnerRun.StopReport(); err != nil || found {
		t.Errorf("StopReport() found=%v, %v with git unable to resolve the pair; want none, nil", found, err)
	}
	if err := os.Rename(gitFile+".hidden", gitFile); err != nil {
		t.Fatal(err)
	}

	if err := os.Rename(worktreePath, worktreePath+".moved"); err != nil {
		t.Fatal(err)
	}
	_, absentErr := c.env.InnerRun.PairDir()
	if err := os.Rename(worktreePath+".moved", worktreePath); err != nil {
		t.Fatal(err)
	}
	if absentErr == nil || !strings.Contains(absentErr.Error(), "is not present at") {
		t.Errorf("PairDir() error = %v with the pair gone from disk; want the absent-worktree refusal", absentErr)
	}
}

// taskPairStepStatusFlag pins the status surface over the real pair.
// A failed batten status beside a done child status carries child_done_batten_halted.
// The flag names the run that closes the pair, and the key is omitted once the child status file is gone.
func taskPairStepStatusFlag(t *testing.T, h *hubforge.Hub) {
	const slug = taskHubSlug
	c := wireForHub(t, h, slug, nil)
	c.location, c.slug = h.Location, slug
	seedEntryStatus(t, c, battenrecipe.NameRunShed, shedengine.StateFailed, nil)

	task := taskPairChildLocation(t, h)
	childStatus, childLock := shedrun.StatusFile(task, shedrun.SelfRunID), shedrun.StatusLock(task, shedrun.SelfRunID)
	if err := os.MkdirAll(filepath.Dir(childLock), 0o755); err != nil {
		t.Fatalf("mkdir child status lock dir: %v", err)
	}
	if err := state.WriteJSON(childStatus, childLock, shedengine.Status{State: shedengine.StateDone}); err != nil {
		t.Fatalf("write child status: %v", err)
	}

	statusEnvelope := func() map[string]any {
		t.Helper()
		var out bytes.Buffer
		if exitCode := clihelp.Execute(battenVerbCommand(c, "status"), &out, []string{slug}); exitCode != 0 {
			t.Fatalf("status() exit code = %d; want 0; output: %s", exitCode, out.String())
		}
		var decoded map[string]any
		if err := json.Unmarshal(out.Bytes(), &decoded); err != nil {
			t.Fatalf("decode envelope: %v; output: %s", err, out.String())
		}
		return decoded
	}

	flag, _ := statusEnvelope()[childDoneFlagKey].(string)
	if !strings.Contains(flag, `"lym batten run `+slug+`"`) {
		t.Errorf("status envelope %s = %q; want it to name \"lym batten run %s\"", childDoneFlagKey, flag, slug)
	}

	if err := os.Remove(childStatus); err != nil {
		t.Fatalf("remove child status: %v", err)
	}
	if _, present := statusEnvelope()[childDoneFlagKey]; present {
		t.Errorf("status envelope carries %s with the child status file gone; want it omitted", childDoneFlagKey)
	}
}

// taskPairStepWriteSeedRewrap asserts WriteSeed refuses a real child seed that disagrees with the one it writes.
// The refusal wraps battenshed.ErrDisagreeingChildSeed and leaves no child-recipe record.
// The planted seed is removed as the step ends.
func taskPairStepWriteSeedRewrap(t *testing.T, h *hubforge.Hub) {
	const slug = taskHubSlug
	c := wireForHub(t, h, slug, func(statusPath, statusLockPath string) (shedengine.Status, bool, error) {
		t.Fatal("ReadStatus must not be called: the disagreement refusal fires before any poll")
		return shedengine.Status{}, false, nil
	})

	childLocation := taskPairChildLocation(t, h)
	// The planted seed stands for an operator's hand-seeded or otherwise pre-existing child seed,
	// which might disagree on its params in the same way.
	planted := shedrun.Seed{Recipe: shedrun.RecipeTapestry, Driver: shedrun.DriverGo, Params: map[string]string{"parent": "another-branch"}}
	if err := shedrun.WriteSeed(childLocation, shedrun.SelfRunID, planted); err != nil {
		t.Fatalf("plant a disagreeing child seed: %v", err)
	}

	err := c.env.SeedChild.WriteSeed(context.Background(), shedrun.RecipeTapestry)
	if !errors.Is(err, battenshed.ErrDisagreeingChildSeed) {
		t.Fatalf("WriteSeed() error = %v; want it to wrap battenshed.ErrDisagreeingChildSeed", err)
	}
	if got, err := shedrun.ReadChildRecipe(h.Location, slug); err != nil || got != "" {
		t.Errorf("batten's child-recipe record = %q, %v after a refused seed; want none and nil", got, err)
	}

	taskPairRemoveIfPresent(t, shedrun.SeedFile(childLocation, shedrun.SelfRunID))
}

// taskPairStepCreateRowIdempotent asserts the create row is satisfied by an already-present worktree and advances.
func taskPairStepCreateRowIdempotent(t *testing.T, h *hubforge.Hub) {
	const slug = taskHubSlug
	c := wireForHub(t, h, slug, childDone)
	seedEntryStatus(t, c, battenrecipe.NameWorktreeCreate, shedengine.StateRunning, nil)

	shed, err := battenrecipe.New(c.env, c.shedPaths)
	if err != nil {
		t.Fatalf("battenrecipe.New: %v", err)
	}

	step, err := shed.Step(context.Background())
	if err != nil {
		t.Fatalf("Step (Worktree-Create against an already-present worktree): %v", err)
	}
	if step.Outcome != shedengine.Done {
		t.Errorf("Outcome = %q; want %q -- an already-present worktree satisfies the row", step.Outcome, shedengine.Done)
	}
	if step.Next != battenrecipe.NameSeedChild {
		t.Errorf("Next = %q; want %q -- the run must advance rather than halt", step.Next, battenrecipe.NameSeedChild)
	}
	if !pathExists(h.PairCodeWorktree(slug)) {
		t.Errorf("task worktree missing after the idempotent create row: %s", h.PairCodeWorktree(slug))
	}
}

// taskPairStepCreateRowWithoutOrigin pins that the create row refuses a pair with no origin record.
// Such a pair is left by a SIGKILL between junction wiring and the origin record's write.
// Reporting done at that point seeds the child with no parent param,
// and the child's bootstrap refuses that seed on every resume.
// The origin record is written back as the step ends.
func taskPairStepCreateRowWithoutOrigin(t *testing.T, h *hubforge.Hub) {
	const slug = taskHubSlug
	originPath := fabricengine.OriginRecordPathFor(h.Location, slug)
	originBytes, err := os.ReadFile(originPath)
	if err != nil {
		t.Fatalf("read origin record: %v", err)
	}
	if err := os.Remove(originPath); err != nil {
		t.Fatalf("remove origin record: %v", err)
	}

	c := wireForHub(t, h, slug, func(statusPath, statusLockPath string) (shedengine.Status, bool, error) {
		t.Fatal("ReadStatus must not be called: the create row must refuse before the poll row ever runs")
		return shedengine.Status{}, false, nil
	})

	err = c.env.CreateWorktree(context.Background(), holdNothing)
	if err == nil {
		t.Fatal("CreateWorktree() error = nil; want the incomplete-pair refusal for a pair with no origin record")
	}
	if !strings.Contains(err.Error(), "not fully created") {
		t.Errorf("CreateWorktree() error = %q; want it to contain %q", err.Error(), "not fully created")
	}

	filekit.Write(t, originPath, string(originBytes))
}

// taskPairCommandRowFixture wires a receiver over the hub's pair with every Command row's command writing its own marker.
// It returns the receiver and the marker path of each command key.
func taskPairCommandRowFixture(t *testing.T, h *hubforge.Hub) (*battenCLI, map[string]string) {
	t.Helper()
	c := wireForHub(t, h, taskHubSlug, childDone)

	markerDir := t.TempDir()
	markers := map[string]string{}
	commands := map[string]string{}
	for _, key := range commandRowKeys {
		markers[key] = filepath.Join(markerDir, key)
		commands[key] = "printf %s {slug} > " + markers[key]
	}
	writeBoardBattenCommands(t, h, commands)
	return c, markers
}

// taskPairWriteLocalBatten writes document as the task worktree's local batten.yaml layer,
// which also holds a task's run_settings.
func taskPairWriteLocalBatten(t *testing.T, pair, document string) {
	t.Helper()
	filekit.Write(t, configengine.LocalFile(pair, "batten"), document)
}

// taskPairReadCommandMarker returns the content of the marker file at path and whether it exists.
func taskPairReadCommandMarker(t *testing.T, path string) (string, bool) {
	t.Helper()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", false
	}
	if err != nil {
		t.Fatalf("read marker %s: %v", path, err)
	}
	return string(data), true
}

// taskPairStepCommandRow resumes a fresh shed at row and steps it once, fataling unless that row ends Done.
func taskPairStepCommandRow(t *testing.T, c *battenCLI, row string) {
	t.Helper()
	seedEntryStatus(t, c, row, shedengine.StateRunning, nil)
	shed, err := battenrecipe.New(c.env, c.shedPaths)
	if err != nil {
		t.Fatalf("battenrecipe.New: %v", err)
	}
	step, err := shed.Step(context.Background())
	if err != nil || step.Producer != row || step.Outcome != shedengine.Done {
		t.Fatalf("Step (%s) = producer %q outcome %q, %v; want %q Done", row, step.Producer, step.Outcome, err, row)
	}
}

// taskPairStepGatedOffCommandRow steps row once from a running status, with pause_before set to next, its on_done row.
// It fatals unless the history ends in a skipped entry for row and the run is paused at next, so no later row runs.
func taskPairStepGatedOffCommandRow(t *testing.T, c *battenCLI, row, next string) {
	t.Helper()
	seedEntryStatus(t, c, row, shedengine.StateRunning, nil)
	err := state.UpdateJSON(c.shedPaths.StatusPath, c.shedPaths.StatusLockPath, func(cur shedengine.Status, found bool) (shedengine.Status, error) {
		cur.PauseBefore = next
		return cur, nil
	})
	if err != nil {
		t.Fatalf("record pause_before %s: %v", next, err)
	}
	shed, err := battenrecipe.New(c.env, c.shedPaths)
	if err != nil {
		t.Fatalf("battenrecipe.New: %v", err)
	}
	step, err := shed.Step(context.Background())
	if err != nil {
		t.Fatalf("Step (%s gated off) = %v; want nil", row, err)
	}
	if n := len(step.History); n == 0 || step.History[n-1].Producer != row || step.History[n-1].Outcome != shedengine.OutcomeSkipped {
		t.Errorf("Step (%s gated off) history = %+v; want it to end in a skipped %s entry", row, step.History, row)
	}
	if step.State != shedengine.StatePaused || step.Next != next || step.Producer != "" {
		t.Errorf("Step (%s gated off) = producer %q, state %q, next %q; want no producer called and the run paused at %q", row, step.Producer, step.State, step.Next, next)
	}
}

// taskPairStepCommandRows walks the Command rows over the pair, and a failed subtest ends the walk.
// The step ends with the board default commands empty again.
// The pair's local and tracked batten layers and the commit marker are removed with them.
// So a later run runs no command and resumes at no standing row.
func taskPairStepCommandRows(t *testing.T, h *hubforge.Hub) {
	const slug = taskHubSlug
	pair := h.PairCodeWorktree(slug)
	localLayer := configengine.LocalFile(pair, "batten")
	trackedLayer := configengine.ConfigFile(pair, "batten")

	subtests := []struct {
		name string
		run  func(*testing.T)
	}{
		{"RunTheBoardDefaultCommandsWithEverySwitchOn", func(t *testing.T) {
			c, markers := taskPairCommandRowFixture(t, h)
			taskPairWriteLocalBatten(t, pair, "open_ide: true\n")

			seedEntryStatus(t, c, battenrecipe.NameOpenWindow, shedengine.StateRunning, nil)
			shed, err := battenrecipe.New(c.env, c.shedPaths)
			if err != nil {
				t.Fatalf("battenrecipe.New: %v", err)
			}
			for _, row := range []string{battenrecipe.NameOpenWindow, battenrecipe.NameSeedIDE, battenrecipe.NameOpenIDE} {
				step, err := shed.Step(context.Background())
				if err != nil || step.Producer != row || step.Outcome != shedengine.Done {
					t.Fatalf("Step (%s) = producer %q outcome %q, %v; want %q Done", row, step.Producer, step.Outcome, err, row)
				}
			}
			// Close-Window follows Run-Shed, so it is stepped from a resume at that row.
			taskPairStepCommandRow(t, c, battenrecipe.NameCloseWindow)
			for _, key := range commandRowKeys {
				if got, found := taskPairReadCommandMarker(t, markers[key]); !found || got != slug {
					t.Errorf("marker of %s = %q (found %v); want %q", key, got, found, slug)
				}
			}
		}},
		{"FollowTheTasksLocalSwitch", func(t *testing.T) {
			c, markers := taskPairCommandRowFixture(t, h)

			taskPairWriteLocalBatten(t, pair, "open_ide: true\n")
			taskPairStepCommandRow(t, c, battenrecipe.NameOpenIDE)
			if got, found := taskPairReadCommandMarker(t, markers["open_ide_command"]); !found || got != slug {
				t.Errorf("Open-IDE marker with open_ide on = %q (found %v); want %q", got, found, slug)
			}
			if err := os.Remove(markers["open_ide_command"]); err != nil {
				t.Fatalf("remove the Open-IDE marker: %v", err)
			}

			taskPairWriteLocalBatten(t, pair, "open_ide: false\nopen_window: false\n")
			taskPairStepGatedOffCommandRow(t, c, battenrecipe.NameOpenIDE, battenrecipe.NameRunShed)
			if got, found := taskPairReadCommandMarker(t, markers["open_ide_command"]); found {
				t.Errorf("Open-IDE marker with open_ide off = %q; want none", got)
			}

			taskPairStepGatedOffCommandRow(t, c, battenrecipe.NameOpenWindow, battenrecipe.NameSeedIDE)
			if got, found := taskPairReadCommandMarker(t, markers["open_window_command"]); found {
				t.Errorf("Open-Window marker with open_window off = %q; want none", got)
			}
			taskPairRemoveIfPresent(t, localLayer)
		}},
		{"RefuseACommandSetInTheTasksTrackedLayer", func(t *testing.T) {
			c, markers := taskPairCommandRowFixture(t, h)
			trackedMarker := filepath.Join(t.TempDir(), "tracked")
			tracked := "open_window_command: " + strconv.Quote("printf %s tracked > "+trackedMarker) + "\n"
			filekit.Write(t, trackedLayer, tracked)
			seedEntryStatus(t, c, battenrecipe.NameOpenWindow, shedengine.StateRunning, nil)
			shed, err := battenrecipe.New(c.env, c.shedPaths)
			if err != nil {
				t.Fatalf("battenrecipe.New: %v", err)
			}

			_, err = shed.Step(context.Background())

			for _, want := range []string{`"batten.open_window_command"`, "lym config batten --layer worktree --unset open_window_command"} {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("Step (%s) error = %v; want it to name %q", battenrecipe.NameOpenWindow, err, want)
				}
			}
			for _, marker := range []string{trackedMarker, markers["open_window_command"]} {
				if got, found := taskPairReadCommandMarker(t, marker); found {
					t.Errorf("marker %s = %q; want no command run past the refused load", marker, got)
				}
			}
			taskPairRemoveIfPresent(t, trackedLayer)
		}},
		{"ResumeAtARowAnOlderBinaryLeftStanding", func(t *testing.T) {
			rows := []struct{ row, key string }{
				{battenrecipe.NameOpenWindow, "open_window_command"},
				{battenrecipe.NameSeedIDE, "seed_ide_command"},
			}
			for _, tt := range rows {
				c, markers := taskPairCommandRowFixture(t, h)

				markerPath := shedrun.LastCommitMarker(h.Location, slug)
				if err := os.MkdirAll(filepath.Dir(markerPath), 0o755); err != nil {
					t.Fatalf("mkdir %s: %v", filepath.Dir(markerPath), err)
				}
				if err := state.WriteJSON(markerPath, markerPath+".lock", commitStatusMarker{Producer: tt.row, State: string(shedengine.StateRunning)}); err != nil {
					t.Fatalf("write the commit marker: %v", err)
				}

				taskPairStepCommandRow(t, c, tt.row)
				if got, found := taskPairReadCommandMarker(t, markers[tt.key]); !found || got != slug {
					t.Errorf("%s marker after the resume = %q (found %v); want %q", tt.row, got, found, slug)
				}
			}
		}},
		{"CostUnderTheBoundBeyondTheCommitAndTheProcess", func(t *testing.T) {
			c, _ := taskPairCommandRowFixture(t, h)
			marker := filepath.Join(t.TempDir(), "open-window-start")
			command := "date +%s%N > " + marker + "; sleep 0 &"
			writeBoardBattenCommands(t, h, map[string]string{"open_window_command": command})

			var commitTime time.Duration
			commitStatus := c.shedPaths.CommitStatus
			c.shedPaths.CommitStatus = func(producer, st string) error {
				began := time.Now()
				defer func() { commitTime += time.Since(began) }()
				return commitStatus(producer, st)
			}

			processBegan := time.Now()
			if result, err := runRowCommand(context.Background(), t.TempDir(), command, filepath.Join(t.TempDir(), "process.log"), time.Minute); err != nil || result.ExitCode != 0 {
				t.Fatalf("runRowCommand(%q) = %+v, %v; want exit code 0 and nil", command, result, err)
			}
			processTime := time.Since(processBegan)
			if err := os.Remove(marker); err != nil {
				t.Fatalf("remove the marker the process run wrote: %v", err)
			}

			rows := []struct {
				row     string
				process time.Duration
			}{
				{battenrecipe.NameSeedIDE, 0},
				{battenrecipe.NameOpenWindow, processTime},
			}
			for _, tt := range rows {
				seedEntryStatus(t, c, tt.row, shedengine.StateRunning, nil)
				shed, err := battenrecipe.New(c.env, c.shedPaths)
				if err != nil {
					t.Fatalf("battenrecipe.New: %v", err)
				}
				commitTime = 0
				began := time.Now()
				step, err := shed.Step(context.Background())
				elapsed := time.Since(began)
				if err != nil || step.Producer != tt.row || step.Outcome != shedengine.Done {
					t.Fatalf("Step (%s) = producer %q outcome %q, %v; want %q Done", tt.row, step.Producer, step.Outcome, err, tt.row)
				}
				if cost := elapsed - commitTime - tt.process; cost >= taskPairStartCostBound {
					t.Errorf("%s cost %v beyond its commit (%v) and process (%v); want under %v", tt.row, cost, commitTime, tt.process, taskPairStartCostBound)
				}
				t.Logf("%s: step %v, commit %v, process %v", tt.row, elapsed, commitTime, tt.process)
			}
			if _, found := taskPairReadCommandMarker(t, marker); !found {
				t.Errorf("the Open-Window command wrote no marker at %s", marker)
			}
		}},
		{"RunRowCommandReportsATimeoutAndAnExitCode", func(t *testing.T) {
			dir := t.TempDir()

			start := time.Now()
			result, err := runRowCommand(context.Background(), dir, "sleep 300", filepath.Join(dir, "sleep.log"), 200*time.Millisecond)
			if err != nil || !result.TimedOut {
				t.Fatalf("runRowCommand(sleep 300, 200ms) = %+v, %v; want TimedOut and nil", result, err)
			}
			// The sleep outlasts the minute the test allows, so a run that waits on it fails however loaded the machine.
			if elapsed := time.Since(start); elapsed > time.Minute {
				t.Errorf("runRowCommand(sleep 300, 200ms) took %v; want it ended well before the sleep", elapsed)
			}

			result, err = runRowCommand(context.Background(), dir, "exit 3", filepath.Join(dir, "exit.log"), time.Minute)
			if err != nil || result.TimedOut || result.ExitCode != 3 {
				t.Errorf("runRowCommand(exit 3) = %+v, %v; want exit code 3 and nil", result, err)
			}
		}},
	}
	for _, subtest := range subtests {
		if !t.Run(subtest.name, subtest.run) {
			return
		}
	}

	writeBoardBattenCommands(t, h, nil)
	taskPairRemoveIfPresent(t, localLayer)
	taskPairRemoveIfPresent(t, trackedLayer)
	taskPairRemoveIfPresent(t, shedrun.LastCommitMarker(h.Location, slug))
}

// taskPairStepSiblingDirt asserts Shutdown refuses a dirty sibling worktree.
// The dirt lies outside the record pathspec, and the refusal is fabric's sibling-dirty error.
// It never names --force and leaves the pair in place.
// The stray file is removed as the step ends.
func taskPairStepSiblingDirt(t *testing.T, h *hubforge.Hub) {
	const slug = taskHubSlug
	stray := filepath.Join(fabricengine.RecordsWorktreePath(h.Location, slug), "stray.txt")
	filekit.Write(t, stray, "not a record\n")
	c := wireForHub(t, h, slug, childDone)

	_, err := c.env.Teardown.Shutdown(context.Background())
	if err == nil {
		t.Fatal("Teardown.Shutdown() = nil; want the sibling-dirt refusal")
	}
	if !errors.Is(err, fabricengine.ErrPairSiblingDirty) {
		t.Errorf("Teardown.Shutdown() error = %v; want it to wrap ErrPairSiblingDirty", err)
	}
	if strings.Contains(err.Error(), "--force") {
		t.Errorf("Teardown.Shutdown() error = %q; want it to never name --force", err.Error())
	}
	if !pathExists(h.PairCodeWorktree(slug)) {
		t.Error("task worktree is gone after the refused shutdown; want the pair left in place")
	}
	if !pathExists(stray) {
		t.Error("the sibling's stray file is gone after the refused shutdown; want the sibling untouched")
	}

	taskPairRemoveIfPresent(t, stray)
}

// taskPairStepActRule arms a receiver over a run parked on the pair.
// The armed verdict waits on the park, and under --resume-parked it does not.
// The park is cleared and the child's status file removed as the step ends, so a later run does not wait on it.
func taskPairStepActRule(t *testing.T, h *hubforge.Hub) {
	const slug = taskHubSlug
	task, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(slug))
	if err != nil {
		t.Fatalf("lymcwd.ResolveWorktree() error = %v", err)
	}
	childStatus := shedrun.StatusFile(task, shedrun.SelfRunID)
	status := shedengine.Status{CurrentProducer: loomshed.NameAheadAwait, State: shedengine.StateRunning}
	if err := state.WriteJSON(childStatus, shedrun.StatusLock(task, shedrun.SelfRunID), status); err != nil {
		t.Fatalf("write the child's status file: %v", err)
	}
	setParked := func(parked string, message string) {
		t.Helper()
		err := loomshed.UpdatePlanAhead(loomengine.PlanAheadRecordPath(task), loomengine.PlanAheadRecordLockPath(task), func(loomshed.PlanAheadRecord, bool) (loomshed.PlanAheadRecord, error) {
			return loomshed.PlanAheadRecord{Parked: parked}, nil
		})
		if err != nil {
			t.Fatalf("write the plan-ahead record: %v", err)
		}
		if _, _, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), task, []string{loomengine.PlanAheadRecordRel()}, message, fabricengine.EnvSyncOptions()); err != nil {
			t.Fatalf("commit the plan-ahead record: %v", err)
		}
	}
	setParked(loomshed.NameAheadAwait, "test: park the run")

	for _, resumeParked := range []bool{false, true} {
		c := &battenCLI{resumeParked: resumeParked}
		// Only the verdict reader armAt builds is under test, and armAt builds it before any refusal of the verb.
		_, _ = c.armAt(h.Location, slug, true, "status")
		if c.runVerdict == nil {
			t.Fatal("armAt() left no verdict reader")
		}

		verdict, err := c.runVerdict()

		if err != nil {
			t.Fatalf("runVerdict() with resumeParked = %v: error = %v", resumeParked, err)
		}
		if waitsParked := verdict.Reason == runfsm.ReasonParked; waitsParked == resumeParked {
			t.Errorf("runVerdict() with resumeParked = %v is %q, %q; want a wait on the park only without the flag", resumeParked, verdict.Answer, verdict.Reason)
		}
	}

	setParked("", "test: clear the park")
	taskPairRemoveIfPresent(t, childStatus)
}

// taskPairStepMidListResume asserts a resumed run does not create the pair again.
// The status is seeded at Run-Shed, and the pair must be torn down once the poll row answers Done.
func taskPairStepMidListResume(t *testing.T, h *hubforge.Hub) {
	const slug = taskHubSlug

	c := wireForHub(t, h, slug, childDone)
	c.env.CreateWorktree = func(context.Context, battenshed.HoldPrimeLock) error {
		t.Fatal("CreateWorktree must not run again: the create row already completed before the crash this test simulates")
		return nil
	}
	seedEntryStatus(t, c, battenrecipe.NameRunShed, shedengine.StateBlocked, []shedengine.HistoryEntry{
		{Producer: battenrecipe.NameWorktreeCreate, Outcome: shedengine.Done},
		{Producer: battenrecipe.NameSeedChild, Outcome: shedengine.Done},
	})

	ctx := context.Background()
	if err := c.battenPreRun(ctx); err != nil {
		t.Fatalf("battenPreRun() = %v; want nil", err)
	}
	shed, err := c.specFor("step").BuildShed()
	if err != nil {
		t.Fatalf("BuildShed() = %v; want nil", err)
	}
	result, err := shedfake.StepToStop(ctx, shed)
	if err != nil {
		t.Fatalf("StepToStop() = %v; want nil", err)
	}
	if result.State != shedengine.StateDone {
		t.Errorf("state after the resumed run = %q; want %q (reason: %s)", result.State, shedengine.StateDone, result.Reason)
	}
	if pathExists(h.PairCodeWorktree(slug)) {
		t.Errorf("pair still exists after the resumed run's teardown row completed: %s", h.PairCodeWorktree(slug))
	}

	// The resumed run's persisted history already holds the two pre-seeded entries (create, seed).
	// It also holds whatever these steps appended, so its length is at least 3.
	if len(result.History) < 3 {
		t.Errorf("history length = %d; want at least 3 (the two pre-seeded entries plus this run's own)", len(result.History))
	}
}

// taskPairStepReEnteredTeardown asserts the teardown over the pair the resumed run removed is done.
// A process killed right after the removal leaves this state.
// Shutdown and Remove return nil, and the Worktree-Teardown row ends Done.
func taskPairStepReEnteredTeardown(t *testing.T, h *hubforge.Hub) {
	const slug = taskHubSlug
	c := wireForHub(t, h, slug, childDone)

	if _, err := c.env.Teardown.Shutdown(context.Background()); err != nil {
		t.Fatalf("re-entered Teardown.Shutdown() = %v; want nil", err)
	}
	if err := c.env.Teardown.Remove(context.Background()); err != nil {
		t.Fatalf("re-entered Teardown.Remove() = %v; want nil", err)
	}
	if pathExists(h.PairCodeWorktree(slug)) {
		t.Error("task worktree still present after the teardown; want it removed")
	}

	producer := battenshed.NewWorktreeTeardown(battenrecipe.NameWorktreeTeardown, slug, c.env.Teardown, c.env.PrimeLock, c.env.ScratchDir)

	outcome, pointer, err := producer.Call(context.Background())

	if err != nil || outcome != shedengine.Done {
		t.Errorf("Worktree-Teardown over a gone pair = %q, reason %q, error %v; want Done", outcome, pointer.Reason, err)
	}
}
