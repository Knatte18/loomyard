//go:build !windows

// strayfiles_integration_test.go covers the failure of a tier run that leaves new untracked files in its git worktree.
// One repository serves a flow of steps through runTier, runTierChecked and runGreenAware, each over its own file names.
// The tier command is a POSIX shell, so the file is left out of the Windows build.
// The wording of the stray-file line is covered where it is built, in internal/gaterun.
// It is Tier 1: it spawns git and a shell.

package gatecli

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// newStrayRepo returns a git repository root that ignores `*.ignored` and holds no other file.
func newStrayRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	gitkit.Git(t, root, "init", "-q")
	gitkit.CommitFile(t, root, ".gitignore", "*.ignored\n", "ignore")
	return root
}

// strayRequest returns a request rooted at root that writes its stderr lines to stderr.
func strayRequest(root string, stderr io.Writer) testRequest {
	return testRequest{root: root, stderr: stderr, timeoutUnit: 30 * time.Second, pipeWaitDelay: defaultPipeWaitDelay}
}

// strayRun returns a tier1 run of command with one invocation in each of dirs.
func strayRun(command string, dirs ...string) tierRun {
	var invocations []invocation
	for _, dir := range dirs {
		invocations = append(invocations, invocation{dir: dir})
	}
	return tierRun{number: 1, tier: gateslot.Tier{Command: command, Counter: counterGoJSON, TimeoutMin: 1}, invocations: invocations}
}

// strayLinePrefix returns the opening of the stray-file line that names files.
func strayLinePrefix(files ...string) string {
	quoted := make([]string, len(files))
	for i, name := range files {
		quoted[i] = strconv.Quote(name)
	}
	return "gate test: tier1 left new untracked files in the worktree: " + strings.Join(quoted, ", ") + "; "
}

func TestRunTierStrayFiles(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	root := newStrayRepo(t)
	if err := os.WriteFile(filepath.Join(root, "before.txt"), []byte("untracked\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := []string{"PATH=" + os.Getenv("PATH")}

	// The steps run one after another: each leaves files in the one repository that the next step's listing starts from,
	// so each names files of its own.
	runs := []struct {
		name    string
		command string
		// wantExit is the tier's exit code.
		wantExit int
		// wantNamed are the files the stray-file line names, in order; nil means no line.
		wantNamed []string
	}{
		{name: "ANewFileFailsAPassingTier", command: "mkdir -p internal/p && touch internal/p/.lock", wantExit: 1, wantNamed: []string{"internal/p/.lock"}},
		{name: "AFailingTierKeepsItsExitCode", command: "touch z.lock a.lock; exit 3", wantExit: 3, wantNamed: []string{"a.lock", "z.lock"}},
		{name: "AFileUntrackedBeforeTheRunIsNotNamed", command: "touch before.txt"},
		{name: "AnIgnoredFileIsNotNamed", command: "touch out.ignored"},
		{name: "AFileTheRunRemovesIsNotNamed", command: "touch gone.lock && rm gone.lock"},
	}
	for _, tt := range runs {
		t.Run(tt.name, func(t *testing.T) {
			var stderr bytes.Buffer

			result := runTier(context.Background(), io.Discard, strayRun(tt.command, root), env, strayRequest(root, &stderr))

			if result.refusal != "" || result.record.ExitCode != tt.wantExit {
				t.Fatalf("runTier() = refusal %q, exit %d; want exit %d and no refusal", result.refusal, result.record.ExitCode, tt.wantExit)
			}
			wantOutcome := "failed"
			if tt.wantExit == 0 {
				wantOutcome = "passed"
			}
			if result.record.Outcome != wantOutcome {
				t.Errorf("runTier() outcome = %q; want %q", result.record.Outcome, wantOutcome)
			}
			if tt.wantNamed == nil {
				if stderr.Len() != 0 || len(result.causes) != 0 {
					t.Errorf("runTier() stderr = %q, causes = %q; want neither", stderr.String(), result.causes)
				}
				return
			}
			wantPrefix := strayLinePrefix(tt.wantNamed...)
			line, oneLine := strings.CutSuffix(stderr.String(), "\n")
			if !oneLine || strings.Contains(line, "\n") || !strings.HasPrefix(line, wantPrefix) || !strings.Contains(line, "; way forward: ") {
				t.Fatalf("runTier() stderr = %q; want one line opening %q with a way forward", stderr.String(), wantPrefix)
			}
			if !slices.Contains(result.causes, line) || !strings.Contains(string(result.log), line+"\n") {
				t.Errorf("runTier() causes = %q, log = %q; want the line in both", result.causes, result.log)
			}
		})
	}

	t.Run("ADirectoryOutsideEveryRepositoryIsNotCheckedAndSaysSo", func(t *testing.T) {
		outside := t.TempDir()
		var stderr bytes.Buffer

		result := runTier(context.Background(), io.Discard, strayRun("touch new.lock", outside), env, strayRequest(outside, &stderr))

		if result.refusal != "" || result.record.ExitCode != 0 || len(result.causes) != 0 {
			t.Errorf("runTier() = refusal %q, exit %d, causes %q; want a pass with no cause",
				result.refusal, result.record.ExitCode, result.causes)
		}
		wantPrefix := "gate test: tier1 is not checked for files it leaves in the worktree " + outside + ", "
		line, oneLine := strings.CutSuffix(stderr.String(), "\n")
		if !oneLine || strings.Contains(line, "\n") || !strings.HasPrefix(line, wantPrefix) || !strings.Contains(line, "; way forward: ") {
			t.Errorf("runTier() stderr = %q; want one line opening %q with a way forward", stderr.String(), wantPrefix)
		}
	})

	t.Run("ARefusedRunNamesNoStrayFile", func(t *testing.T) {
		var stderr bytes.Buffer
		// The first invocation leaves a file; the second starts in a directory that does not exist, which refuses the run.
		run := strayRun("touch r.lock", root, filepath.Join(root, "missing"))

		result := runTier(context.Background(), io.Discard, run, env, strayRequest(root, &stderr))

		if result.refusal == "" {
			t.Fatalf("runTier() refusal = %q; want one for a shell that cannot start", result.refusal)
		}
		if strings.Contains(stderr.String(), "untracked files") || len(result.causes) != 0 {
			t.Errorf("runTier() stderr = %q, causes = %q; want no stray-file line for a refused run", stderr.String(), result.causes)
		}
	})

	t.Run("EveryAttemptIsHeldToTheFirstListing", func(t *testing.T) {
		before, err := gaterun.UntrackedFiles(root)
		if err != nil {
			t.Fatalf("UntrackedFiles() = %v; want the repository listed", err)
		}

		first := runTierChecked(context.Background(), io.Discard, strayRun("touch a1.lock; exit 1", root), env, strayRequest(root, io.Discard), before, true)
		var stderr bytes.Buffer
		second := runTierChecked(context.Background(), io.Discard, strayRun("true", root), env, strayRequest(root, &stderr), before, true)

		if first.record.ExitCode != 1 {
			t.Fatalf("first attempt exit = %d; want 1", first.record.ExitCode)
		}
		if second.record.ExitCode != 1 || !strings.Contains(stderr.String(), `"a1.lock"`) {
			t.Errorf("second attempt = exit %d, stderr %q; want exit 1 naming the file the first attempt left", second.record.ExitCode, stderr.String())
		}
	})

	t.Run("ACopiesRunNamesTheStrayFileOnceAndRecordsItAsFailedRunCause", func(t *testing.T) {
		var stderr bytes.Buffer
		request := strayRequest(root, &stderr)
		request.copiesRun = 2
		run := strayRun("touch c.lock", root)

		result := runTier(context.Background(), io.Discard, run, env, request)

		line, _ := strings.CutSuffix(stderr.String(), "\n")
		if result.record.ExitCode != 1 || len(result.causes) != 1 || result.causes[0] != line || !strings.Contains(line, `"c.lock"`) {
			t.Fatalf("runTier() = exit %d, causes %q, stderr %q; want exit 1 and the stray-file line once", result.record.ExitCode, result.causes, stderr.String())
		}
		exe := &execution{request: request}

		exe.addFailedRuns(run, result, "run.log")

		if len(exe.failed) != 1 || exe.failed[0].label != runLabel(run) || !slices.Equal(exe.failed[0].causes, []string{line}) {
			t.Errorf("addFailedRuns() failed = %+v; want one run labelled %q holding the stray-file line", exe.failed, runLabel(run))
		}
	})

	t.Run("TheGreenAwarePathFailsATierThatLeavesAStrayFile", func(t *testing.T) {
		var out, stderr bytes.Buffer
		exe := &execution{
			ctx:       context.Background(),
			out:       &out,
			request:   strayRequest(root, &stderr),
			env:       env,
			runLogDir: t.TempDir(),
			callID:    "stray",
		}

		end := exe.runGreenAware(strayRun("touch s.lock", root))

		if end.code != 1 || end.halt || !strings.Contains(stderr.String(), `"s.lock"`) {
			t.Fatalf("runGreenAware() = %+v, stderr %q; want exit 1 and no halt, naming s.lock", end, stderr.String())
		}
		if len(exe.failed) != 1 || !slices.ContainsFunc(exe.failed[0].causes, func(cause string) bool { return strings.Contains(cause, `"s.lock"`) }) {
			t.Errorf("runGreenAware() failed = %+v; want one failed run holding the stray-file line", exe.failed)
		}
	})
}
