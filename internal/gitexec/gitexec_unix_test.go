//go:build !windows

// gitexec_unix_test.go holds the gitexec tests whose ext:: remote is a shell script.

package gitexec_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRun_RemoteBounds(t *testing.T) {
	tiergate.Require(t, 1)
	// Git's ext:: transport stands in for a remote, such as one that accepts and never answers, with no network.
	// The rows are serial: they set process-global state,
	// such as test seams, the kill reporter, the pause network gate and the environment.
	// A deadline ends its attempt once the row's remote is ready, so no row sits out a deadline in real time.
	// The deadline reported in the error is still the configured one.
	const deadline = time.Second
	gitexec.SetRemoteDeadlineForTest(t, deadline)

	var mu sync.Mutex
	// kill is one kill report: the command's args and the error from killing its process group.
	type kill struct {
		args     []string
		groupErr error
	}
	var kills []kill
	gitexec.SetKillReporter(func(args []string, pid int, groupErr error) {
		mu.Lock()
		defer mu.Unlock()
		kills = append(kills, kill{args: args, groupErr: groupErr})
	})
	t.Cleanup(func() { gitexec.SetKillReporter(nil) })

	scriptDir := t.TempDir()
	pidFile := filepath.Join(scriptDir, "pid")
	hang := filepath.Join(scriptDir, "hang.sh")
	printEnv := filepath.Join(scriptDir, "env.sh")
	for path, body := range map[string]string{
		hang:     "#!/bin/sh\necho $$ > " + pidFile + "\nexec sleep 300\n",
		printEnv: "#!/bin/sh\nenv >&2\nexit 1\n",
	} {
		if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	repoDir := t.TempDir()
	// A hang script is ready once it has written its pid, so a loaded machine's git start-up never reaches the deadline.
	hangStarted := func() bool {
		written, err := os.ReadFile(pidFile)
		return err == nil && strings.TrimSpace(string(written)) != ""
	}

	if !t.Run("a remote command waits while a pause covers the process, a local one does not", func(t *testing.T) {
		marker := filepath.Join(scriptDir, "ran")
		touch := filepath.Join(scriptDir, "touch.sh")
		if err := os.WriteFile(touch, []byte("#!/bin/sh\ntouch "+marker+"\nexit 0\n"), 0o755); err != nil {
			t.Fatalf("write %s: %v", touch, err)
		}
		recordPath := filepath.Join(t.TempDir(), pauserecord.RecordFileName)
		setLive := func(entries ...pauserecord.Entry) {
			t.Helper()
			if _, err := pauserecord.Update(recordPath, time.Now(), func(r *pauserecord.Record) error {
				r.Live = entries
				return nil
			}); err != nil {
				t.Fatalf("update the pause record: %v", err)
			}
		}
		setLive(pauserecord.Entry{Scope: pauserecord.ScopeHub, PausedAt: time.Now()})

		wakes := make(chan struct{}, 100)
		restore := pauserecord.InstallGate(pauserecord.Gate{
			Geometry: pauserecord.Geometry{RecordPath: recordPath},
			Notify:   func(string) {},
			Sleep: func(ctx context.Context, d time.Duration) error {
				wakes <- struct{}{}
				time.Sleep(20 * time.Millisecond)
				return nil
			},
		})
		t.Cleanup(restore)

		finished := make(chan struct{})
		go func() {
			defer close(finished)
			// The ext:: command exits without speaking the protocol, so the call's own error is not the assertion.
			_, _ = gitexec.Run([]string{"-c", "protocol.ext.allow=always", "ls-remote", "ext::" + touch}, repoDir)
		}()

		select {
		case <-wakes:
		case <-time.After(10 * time.Second):
			t.Fatal("the held remote command never woke its wait")
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("marker stat error = %v; want the remote command not to have run while the pause covers the process", err)
		}

		setLive()
		select {
		case <-finished:
		case <-time.After(10 * time.Second):
			t.Fatal("the remote command did not run after the pause was resumed")
		}
		if _, err := os.Stat(marker); err != nil {
			t.Fatalf("marker stat error = %v; want the remote command to have run after the resume", err)
		}

		setLive(pauserecord.Entry{Scope: pauserecord.ScopeHub, PausedAt: time.Now()})
		for len(wakes) > 0 {
			<-wakes
		}
		if _, err := gitexec.Run([]string{"-c", "alias.ok=!true", "ok"}, repoDir); err != nil {
			t.Fatalf("local command under a live pause: %v", err)
		}
		if len(wakes) != 0 {
			t.Fatalf("a local command woke the pause wait %d times; want none", len(wakes))
		}

		// A gate carried on the call's context holds the call with no gate installed,
		// and its context's end frees it unrun.
		restore()
		if err := os.Remove(marker); err != nil {
			t.Fatalf("remove %s: %v", marker, err)
		}
		pass, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		carried := pauserecord.WithGate(pass, pauserecord.Gate{
			Geometry: pauserecord.Geometry{RecordPath: recordPath},
			Notify:   func(string) {},
			Sleep: func(ctx context.Context, d time.Duration) error {
				cancel()
				return ctx.Err()
			},
		})
		if _, err := gitexec.RunContext(carried, []string{"-c", "protocol.ext.allow=always", "ls-remote", "ext::" + touch}, repoDir); !errors.Is(err, context.Canceled) {
			t.Fatalf("RunContext under a carried gate whose context ended = %v; want an error wrapping context.Canceled", err)
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("marker stat error = %v; want the held remote command never to have run", err)
		}
	}) {
		return
	}

	if !t.Run("a hung remote command is killed at the deadline", func(t *testing.T) {
		args := []string{"-c", "protocol.ext.allow=always", "ls-remote", "ext::" + hang}
		armed := gitexec.SetDeadlineForTest(t, hangStarted)
		start := time.Now()
		_, err := gitexec.Run(args, repoDir)
		// The hang script sleeps far past this bound, so a Run that waits on it fails however loaded the machine.
		if elapsed := time.Since(start); elapsed > time.Minute {
			t.Errorf("Run took %v; want it to return after the deadline fires, not after the hang ends", elapsed)
		}

		var gitErr *gitexec.GitError
		if !errors.As(err, &gitErr) || gitErr.Timeout != deadline {
			t.Fatalf("Run error = %v; want a *GitError with Timeout %v", err, deadline)
		}
		if got, want := armed(), []time.Duration{deadline}; !reflect.DeepEqual(got, want) {
			t.Errorf("deadlines armed with %v; want %v", got, want)
		}
		if !gitexec.IsTransportFailure(err) {
			t.Errorf("IsTransportFailure(%v) = false; want true for a timed-out remote command", err)
		}

		mu.Lock()
		recorded := append([]kill(nil), kills...)
		mu.Unlock()
		if len(recorded) != 1 || !reflect.DeepEqual(recorded[0].args, args) || recorded[0].groupErr != nil {
			t.Errorf("kill reports = %v; want one report for %v with a nil group error", recorded, args)
		}

		pidText, err := os.ReadFile(pidFile)
		if err != nil {
			t.Fatalf("read the ext command's pid: %v", err)
		}
		pid, err := strconv.Atoi(strings.TrimSpace(string(pidText)))
		if err != nil {
			t.Fatalf("parse the ext command's pid %q: %v", pidText, err)
		}
		// The killed child is a zombie until it is reaped, so poll for it to disappear.
		for end := time.Now().Add(10 * time.Second); proc.IsAlive(pid) && time.Now().Before(end); {
			time.Sleep(20 * time.Millisecond)
		}
		if proc.IsAlive(pid) {
			t.Errorf("the ext command (pid %d) outlived the process-group kill", pid)
		}
	}) {
		return
	}

	if !t.Run("RunWithinContext ends a hung remote command on its context's cancel, else at its own deadline", func(t *testing.T) {
		args := []string{"-c", "protocol.ext.allow=always", "ls-remote", "ext::" + hang}
		// An earlier hang's pid would make the next one look started before it ran.
		dropPid := func() {
			t.Helper()
			if err := os.Remove(pidFile); err != nil {
				t.Fatalf("remove the previous hang's pid file: %v", err)
			}
		}

		dropPid()
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		go func() {
			tick := time.NewTicker(5 * time.Millisecond)
			defer tick.Stop()
			for !hangStarted() {
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
				}
			}
			cancel()
		}()
		start := time.Now()
		_, err := gitexec.RunWithinContext(ctx, args, repoDir, time.Hour)

		if elapsed := time.Since(start); elapsed > time.Minute {
			t.Errorf("RunWithinContext took %v; want it to return on the cancel, not after the hang ends", elapsed)
		}
		if !errors.Is(err, context.Canceled) {
			t.Errorf("RunWithinContext error = %v; want one wrapping context.Canceled", err)
		}
		if gitexec.IsTransportFailure(err) {
			t.Errorf("IsTransportFailure(%v) = true; want a cancel to say nothing of the host", err)
		}

		own := deadline / 4
		dropPid()
		armed := gitexec.SetDeadlineForTest(t, hangStarted)
		_, err = gitexec.RunWithinContext(context.Background(), args, repoDir, own)

		var gitErr *gitexec.GitError
		if !errors.As(err, &gitErr) || gitErr.Timeout != own {
			t.Fatalf("RunWithinContext error = %v; want a *GitError with Timeout %v", err, own)
		}
		if got, want := armed(), []time.Duration{own}; !reflect.DeepEqual(got, want) {
			t.Errorf("deadlines armed with %v; want only the call's own %v", got, want)
		}
		if !gitexec.IsTransportFailure(err) {
			t.Errorf("IsTransportFailure(%v) = false; want true for a timed-out remote command", err)
		}
	}) {
		return
	}

	if !t.Run("the production stall timer runs its check once the bound passes, and stop cancels a pending one", func(t *testing.T) {
		ran := make(chan struct{}, 1)
		stopFired := gitexec.StartDefaultStallTimerForTest(time.Millisecond, func() { ran <- struct{}{} })
		select {
		case <-ran:
		case <-time.After(10 * time.Second):
			t.Fatal("the production stall timer never ran its check")
		}
		if stopFired() {
			t.Error("stop after the check ran = true; want false")
		}

		stopPending := gitexec.StartDefaultStallTimerForTest(time.Hour, func() { t.Error("the check ran after stop") })
		if !stopPending() {
			t.Error("stop of a pending timer = false; want true")
		}
	}) {
		return
	}

	if !t.Run("the production deadline ends its context with DeadlineExceeded once it passes", func(t *testing.T) {
		ctx, cancel := gitexec.ArmDefaultDeadlineForTest(20 * time.Millisecond)
		defer cancel()
		select {
		case <-ctx.Done():
		case <-time.After(10 * time.Second):
			t.Fatal("the production deadline never ended its context")
		}
		if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
			t.Errorf("context error = %v; want context.DeadlineExceeded", ctx.Err())
		}
	}) {
		return
	}

	// remoteAttempts runs a remote ls-remote against an ext:: command that counts its runs, prints reply and hangs.
	// It returns the command's run count, the call's kill reports and its error.
	remoteAttempts := func(t *testing.T, name, reply string) (int, []kill, error) {
		t.Helper()
		countFile := filepath.Join(scriptDir, name+".count")
		script := filepath.Join(scriptDir, name+".sh")
		body := "#!/bin/sh\necho run >> " + countFile + "\nprintf '" + reply + "'\nexec sleep 300\n"
		if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
			t.Fatalf("write %s: %v", script, err)
		}
		mu.Lock()
		kills = nil
		mu.Unlock()

		_, err := gitexec.Run([]string{"-c", "protocol.ext.allow=always", "ls-remote", "ext::" + script}, repoDir)

		counted, readErr := os.ReadFile(countFile)
		if readErr != nil {
			t.Fatalf("read the ext command's run count: %v", readErr)
		}
		mu.Lock()
		defer mu.Unlock()
		return strings.Count(string(counted), "run\n"), append([]kill(nil), kills...), err
	}

	if !t.Run("a remote that never answers is killed at the stall bound and run once more", func(t *testing.T) {
		// A stall bound under the deadline arms the stall check.
		// The check runs once the attempt's ext command has counted its run,
		// so a loaded machine's git start-up never reaches the check;
		// the long deadline leaves that start-up room.
		const stall = deadline / 5
		gitexec.SetRemoteDeadlineForTest(t, 10*deadline)
		gitexec.SetStallBoundForTest(t, stall)
		countFile := filepath.Join(scriptDir, "silent.count")
		// An attempt is ready once the script has run more times than when the previous check fired.
		// A retried git start arms a check without running the script, so it does not shift the count.
		var firedAt atomic.Int64
		armed := gitexec.SetStallCheckForTest(t, func(int, string) bool {
			counted, err := os.ReadFile(countFile)
			count := int64(strings.Count(string(counted), "run\n"))
			if err != nil || count <= firedAt.Load() {
				return false
			}
			firedAt.Store(count)
			return true
		})
		logs := logcapture.Capture(t)

		runs, recorded, err := remoteAttempts(t, "silent", "")

		var gitErr *gitexec.GitError
		if !errors.As(err, &gitErr) || !gitErr.Stalled || gitErr.Timeout != stall || gitErr.ExitCode != -1 {
			t.Fatalf("Run error = %v; want a stalled *GitError with Timeout %v and exit code -1", err, stall)
		}
		if !gitexec.IsTransportFailure(err) {
			t.Errorf("IsTransportFailure(%v) = false; want true for a stalled remote command", err)
		}
		if runs != 2 || len(recorded) != 2 {
			t.Errorf("runs = %d, kill reports = %d; want 2 of each, the call and its one retry", runs, len(recorded))
		}
		if got, want := armed(), []time.Duration{stall, stall}; !reflect.DeepEqual(got, want) {
			t.Errorf("stall checks armed with %v; want %v, one per attempt", got, want)
		}
		if got := strings.Count(logs.String(), "remote sent no answer, retrying once"); got != 1 {
			t.Errorf("retry warnings = %d; want 1; log:\n%s", got, logs.String())
		}

		runDir, dirErr := lymtemp.Dir()
		if dirErr != nil {
			t.Fatalf("lymtemp.Dir() error = %v", dirErr)
		}
		leftover, globErr := filepath.Glob(filepath.Join(runDir, "git-packet-trace-*"))
		if globErr != nil {
			t.Fatalf("glob the run directory: %v", globErr)
		}
		if len(leftover) != 0 {
			t.Errorf("trace files left after the call = %v; want none", leftover)
		}
	}) {
		return
	}

	if !t.Run("a deadline at or under the stall bound kills a silent remote once, at the deadline", func(t *testing.T) {
		gitexec.SetStallBoundForTest(t, deadline)
		// An always-ready check fires at once if armed, which the row's assertions would catch.
		_ = gitexec.SetStallCheckForTest(t, func(int, string) bool { return true })
		// The deadline ends the attempt once the ext script has counted its run.
		// The shell creates the count file before it writes the count, so the file alone does not show that.
		unarmedCount := filepath.Join(scriptDir, "unarmed.count")
		armed := gitexec.SetDeadlineForTest(t, func() bool {
			counted, err := os.ReadFile(unarmedCount)
			return err == nil && strings.Contains(string(counted), "run\n")
		})

		runs, recorded, err := remoteAttempts(t, "unarmed", "")

		var gitErr *gitexec.GitError
		if !errors.As(err, &gitErr) || gitErr.Stalled || gitErr.Timeout != deadline {
			t.Fatalf("Run error = %v; want a *GitError with Timeout %v that is not stalled", err, deadline)
		}
		if got, want := armed(), []time.Duration{deadline}; !reflect.DeepEqual(got, want) {
			t.Errorf("deadlines armed with %v; want %v", got, want)
		}
		if runs != 1 || len(recorded) != 1 {
			t.Errorf("runs = %d, kill reports = %d; want 1 of each", runs, len(recorded))
		}
	}) {
		return
	}

	if !t.Run("a remote that answers is not stalled, and is killed at the deadline without a retry", func(t *testing.T) {
		const stall = deadline / 5
		gitexec.SetStallBoundForTest(t, stall)
		// The check runs once git has traced the remote's packet, so a loaded machine's git start-up never reaches it.
		var checkRan atomic.Bool
		armed := gitexec.SetStallCheckForTest(t, func(_ int, tracePath string) bool {
			info, err := os.Stat(tracePath)
			if err != nil || info.Size() == 0 {
				return false
			}
			checkRan.Store(true)
			return true
		})
		// The deadline ends the attempt only after the stall check ran and spared the answering remote.
		armedDeadlines := gitexec.SetDeadlineForTest(t, checkRan.Load)

		runs, recorded, err := remoteAttempts(t, "answering", "000eversion 2\\n")

		var gitErr *gitexec.GitError
		if !errors.As(err, &gitErr) || gitErr.Stalled || gitErr.Timeout != deadline {
			t.Fatalf("Run error = %v; want a *GitError with Timeout %v that is not stalled", err, deadline)
		}
		if got, want := armedDeadlines(), []time.Duration{deadline}; !reflect.DeepEqual(got, want) {
			t.Errorf("deadlines armed with %v; want %v", got, want)
		}
		if runs != 1 || len(recorded) != 1 {
			t.Errorf("runs = %d, kill reports = %d; want 1 of each", runs, len(recorded))
		}
		if got, want := armed(), []time.Duration{stall}; !reflect.DeepEqual(got, want) {
			t.Errorf("stall checks armed with %v; want %v", got, want)
		}
		if !checkRan.Load() {
			t.Error("the stall check never ran, so the row did not prove an answering remote is spared")
		}
	}) {
		return
	}

	if !t.Run("a remote command gets the low-speed environment and its own packet trace, over an operator's", func(t *testing.T) {
		const operatorTrace = "/operator/chosen/trace"
		t.Setenv("GIT_TRACE_PACKET", operatorTrace)
		_, err := gitexec.Run([]string{"-c", "protocol.ext.allow=always", "ls-remote", "ext::" + printEnv}, repoDir)
		var gitErr *gitexec.GitError
		if !errors.As(err, &gitErr) {
			t.Fatalf("Run error = %v; want a *GitError from the failing ext command", err)
		}
		for _, want := range []string{"GIT_HTTP_LOW_SPEED_LIMIT=1000", "GIT_HTTP_LOW_SPEED_TIME=60", "GIT_OPTIONAL_LOCKS=0"} {
			if !strings.Contains(gitErr.Stderr, want) {
				t.Errorf("remote command environment lacks %s; stderr: %s", want, gitErr.Stderr)
			}
		}
		if !strings.Contains(gitErr.Stderr, "GIT_TRACE_PACKET=") {
			t.Errorf("remote command environment lacks GIT_TRACE_PACKET; stderr: %s", gitErr.Stderr)
		}
		if strings.Contains(gitErr.Stderr, operatorTrace) {
			t.Errorf("remote command environment keeps the operator's GIT_TRACE_PACKET; stderr: %s", gitErr.Stderr)
		}
	}) {
		return
	}

	t.Run("a local command is neither bounded nor given the low-speed environment or a packet trace", func(t *testing.T) {
		// t.Setenv registers the restore of the operator's value;
		// the unset keeps an exported GIT_TRACE_PACKET out of the child.
		t.Setenv("GIT_TRACE_PACKET", "")
		if err := os.Unsetenv("GIT_TRACE_PACKET"); err != nil {
			t.Fatalf("unset GIT_TRACE_PACKET: %v", err)
		}
		// A never-ready deadline cannot end the command, so only the recorded deadlines show it was not bounded.
		armed := gitexec.SetDeadlineForTest(t, func() bool { return false })
		stdout, err := gitexec.Run([]string{"-c", "alias.localenv=!env", "localenv"}, repoDir)
		if err != nil {
			t.Fatalf("Run error = %v; want a local command to run unbounded", err)
		}
		if got := armed(); len(got) != 0 {
			t.Errorf("deadlines armed with %v; want none for a local command", got)
		}
		if strings.Contains(stdout, "GIT_HTTP_LOW_SPEED") {
			t.Errorf("local command environment holds a low-speed variable; stdout: %s", stdout)
		}
		if strings.Contains(stdout, "GIT_TRACE_PACKET") {
			t.Errorf("local command environment holds GIT_TRACE_PACKET; stdout: %s", stdout)
		}
	})
}
