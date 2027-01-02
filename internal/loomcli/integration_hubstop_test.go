// integration_hubstop_test.go stops a whole hub with a run at work and starts its dobby again.
// It runs the built lym against a real tmux server.

package loomcli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/creelcli"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shedverbs"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/pollkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestIntegrationHubStop_TheNextDobbyGoesOnWithARunThatWasAtWork(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	tmuxBinaryPath(t)
	exe := lymbin.Build(t)
	h, loc, worktree, slug := newWiredPairFixture(t)
	gitkit.Git(t, h.PrimeWorktree(), "push", "-q", "-u", "origin", "HEAD")
	prime, err := primeOfHub(loc)
	if err != nil {
		t.Fatalf("primeOfHub() error = %v", err)
	}
	// Made before the teardown is registered, so the home outlives the processes that write there.
	env := append(flowVerbEnv(t), "BOARD_SKIP_GIT=1")
	dobbyOutput := filepath.Join(t.TempDir(), "dobby.out")
	registerBootstrapTeardown(t, loc, worktree)
	lym := func(dir string, limit time.Duration, args ...string) {
		t.Helper()
		output, code, err := lymbin.RunWithEnv(exe, dir, env, limit, args...)
		if err != nil || code != 0 {
			t.Fatalf("lym %s = exit %d, error %v; output: %s", strings.Join(args, " "), code, err, output)
		}
	}
	loop := func() (shedverbs.LoopPIDRecord, bool) {
		record, found, err := shedverbs.ReadLoopPIDRecord(shedrun.LoopPIDFile(loc, shedrun.SelfRunID))
		return record, err == nil && found && record.Child.PID != 0 && proc.IsAlive(record.Loop.PID)
	}

	holdDiscussionWriteRunning(t, loc)
	plantStuckAtRecordSeed(t, loc, slug, seedGoRun(t, loc, shedrun.RecipeTapestry))
	lym(worktree, lymVerbTimeout, "loom", "goto", "--to", loomshed.NameDiscussionWrite)
	lym(worktree, lymVerbTimeout, "loom", "resume")
	waitForCurrentProducer(t, loc, loomshed.NameDiscussionWrite, discussionRowPatience)
	var before shedverbs.LoopPIDRecord
	pollkit.WaitFor(t, discussionRowPatience, 50*time.Millisecond, "the run's loop to have a step in flight", func() bool {
		var atWork bool
		before, atWork = loop()
		return atWork
	})
	boardConfig, err := boardengine.LoadConfig(configengine.Dirs{Board: h.BoardDir()}, "board")
	if err != nil {
		t.Fatalf("load the board config: %v", err)
	}
	boardConfig.Path = h.BoardDir()
	board := boardengine.New(boardConfig)
	if _, err := board.UpsertTask(map[string]any{"slug": slug, "title": "Task", "kind": "task", "labels": []string{"bug"}, "recipe": shedrun.RecipeTapestry}); err != nil {
		t.Fatalf("seed the board entry: %v", err)
	}
	if err := board.SetRunStatus(slug, "running · "+loomshed.NameDiscussionWrite); err != nil {
		t.Fatalf("set the board entry's run status: %v", err)
	}
	seedRunningBattenRun(t, prime, slug)

	lym(prime.AnchorPath(), 3*time.Minute, "beam", "stop", "--all", "--detached")

	if _, atWork := loop(); atWork {
		t.Fatal("the run's loop still runs after the hub stop; want it ended")
	}

	output, err := os.Create(dobbyOutput)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = output.Close() }()
	dobby := execkit.Command(exe, "beam", "dobby", h.PrimeWorktree())
	dobby.Dir = h.Path
	dobby.Env = append(os.Environ(), env...)
	dobby.Stdout, dobby.Stderr = output, output
	proc.Detach(dobby)
	if err := dobby.Start(); err != nil {
		t.Fatalf("start the dobby: %v", err)
	}
	exited := make(chan struct{})
	go func() {
		_ = dobby.Wait()
		close(exited)
	}()
	t.Cleanup(func() {
		_ = dobby.Process.Kill()
		<-exited
		// The dobby started this daemon, which outlives it.
		if _, err := creelcli.StopHubDaemon(prime); err != nil {
			t.Errorf("stop the creel daemon the dobby started: %v", err)
		}
	})

	wentOn := pollkit.Until(2*time.Minute, 100*time.Millisecond, func() bool {
		after, atWork := loop()
		return atWork && after.LoopID != before.LoopID
	})
	if !wentOn {
		status, _ := os.ReadFile(shedrun.StatusFile(loc, shedrun.SelfRunID))
		said, _ := os.ReadFile(dobbyOutput)
		t.Fatalf("no new loop steps the run after the dobby's start; want the run to go on; run status: %s; dobby output: %s", status, said)
	}
	waitForCurrentProducer(t, loc, loomshed.NameDiscussionWrite, discussionRowPatience)
}
