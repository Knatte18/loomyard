// remoteteardown_test.go covers the teardown child's seams that need no real hub:
// RunTeardownChild's hold of the teardown lock and its answer to the parent, and the notice of a failed remote step.

package fabricengine

import (
	"bufio"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// recordNotices installs a push notifier that records every notice it is given until the test ends.
// It returns a reader of the recorded notices.
// It changes process-global state, so the calling test must not be parallel.
func recordNotices(t *testing.T) (notices func() []fabriclayout.PushNotice) {
	t.Helper()
	var got []fabriclayout.PushNotice
	restore := InstallPushNotifier(func(hubPath string, notice fabriclayout.PushNotice) (bool, error) {
		got = append(got, notice)
		return true, nil
	})
	t.Cleanup(restore)
	return func() []fabriclayout.PushNotice { return slices.Clone(got) }
}

// TestNoticeRemoteTeardown covers the one creel notice of a failed remote step, posted through the installed notifier,
// and a process with no notifier installed.
// The rows install the process's push notifier, so neither the test nor its rows are parallel.
func TestNoticeRemoteTeardown(t *testing.T) {
	tiergate.Require(t, 0)
	const slug = "pair"
	job := fabriccore.TeardownJob{Kind: fabriccore.TeardownKindRemove, Slug: slug, Worktree: t.TempDir()}
	failed := remoteOutcome{teardown: fabriccore.TeardownOutcome{TaskKept: "ls-remote refused", TaskFailed: true}}

	t.Run("PostsOneNoticeOfTheFailedStep", func(t *testing.T) {
		notices := recordNotices(t)

		noticeRemoteTeardown("hub", job, failed, "")

		want := []fabriclayout.PushNotice{{
			Line:  "the remote teardown of pair failed at the delete of its task branch on origin: ls-remote refused; way forward: run `lym fabric remove pair --remote` again",
			Topic: "remote-teardown/" + slug,
		}}
		if got := notices(); !slices.Equal(got, want) {
			t.Errorf("noticeRemoteTeardown() posted %q; want %q", got, want)
		}
	})

	t.Run("NoNotifierInstalled", func(t *testing.T) {
		previous := installedPushNotifier.Swap(nil)
		t.Cleanup(func() { installedPushNotifier.Store(previous) })

		noticeRemoteTeardown("hub", job, failed, "")
	})
}

// TestSyncOptionsNotifier covers which notifier a push's options mail through:
// its own Notifier when set, otherwise the process's installed one.
// The rows install the process's push notifier, so neither the test nor its rows are parallel.
func TestSyncOptionsNotifier(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name          string
		setOwn        bool
		wantInstalled int
		wantOwn       int
	}{
		{"NilNotifierFallsBackToTheInstalledOne", false, 1, 0},
		{"OwnNotifierShadowsTheInstalledOne", true, 0, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			installed := recordNotices(t)
			var own []string
			options := SyncOptions{}
			if tt.setOwn {
				options.Notifier = func(hubPath string, notice fabriclayout.PushNotice) (bool, error) {
					own = append(own, notice.Line)
					return true, nil
				}
			}

			notify := options.notifier()
			if notify == nil {
				t.Fatalf("SyncOptions.notifier() = nil; want a notifier")
			}
			if _, err := notify("hub", fabriclayout.PushNotice{Line: "line"}); err != nil {
				t.Fatalf("notifier error = %v; want nil", err)
			}

			if got := len(installed()); got != tt.wantInstalled {
				t.Errorf("installed notifier mails = %d; want %d", got, tt.wantInstalled)
			}
			if len(own) != tt.wantOwn {
				t.Errorf("own notifier mails = %d; want %d", len(own), tt.wantOwn)
			}
		})
	}
}

// TestNoticeRemoteTeardownEnded covers the notice of a teardown that ended before its last step:
// it carries the slug, the reason and a way forward naming the command of every job kind.
// It installs the process's push notifier, so it is not parallel.
func TestNoticeRemoteTeardownEnded(t *testing.T) {
	tiergate.Require(t, 0)
	const slug, reason = "pair", "the child was ended by the signal terminated"
	notices := recordNotices(t)

	NoticeRemoteTeardownEnded("hub", slug, reason)

	got := notices()
	if len(got) != 1 {
		t.Fatalf("NoticeRemoteTeardownEnded() posted %d notices %q; want exactly one", len(got), got)
	}
	for _, want := range []string{slug, "ended before its last step", reason, "`lym fabric remove " + slug + " --remote`", "`lym fabric cleanup --apply --remote`", "discarded the task branch"} {
		if !strings.Contains(got[0].Line, want) {
			t.Errorf("notice = %q; want it to hold %q", got[0].Line, want)
		}
	}
}

// TestRunTeardownChild_NoticesAnUnreadableJob covers a job the child cannot decode.
// The remote steps never run, the error is returned, and one notice names the slug and the way forward.
// It installs the process's push notifier, so it is not parallel.
func TestRunTeardownChild_NoticesAnUnreadableJob(t *testing.T) {
	tiergate.Require(t, 0)
	const slug = "pair"
	notices := recordNotices(t)

	var signal strings.Builder
	if err := RunTeardownChild(t.TempDir(), slug, false, time.Second, strings.NewReader("{not json"), &signal); err == nil {
		t.Fatalf("RunTeardownChild() error = nil; want the decode failure")
	}

	got := notices()
	if len(got) != 1 {
		t.Fatalf("notices = %q; want exactly one", got)
	}
	for _, want := range []string{slug, "reading its job", "way forward", "`lym fabric remove " + slug + " --remote`", "`lym fabric cleanup --apply --remote`", "discarded the task branch"} {
		if !strings.Contains(got[0].Line, want) {
			t.Errorf("notice = %q; want it to hold %q", got[0].Line, want)
		}
	}
}

// TestRunTeardownChild_HoldsTheLockUntilItsInputCloses covers the handover's lock.
// The child answers held and keeps the lock exclusive while the parent still writes.
// It releases the lock once the parent closes the input with no job.
func TestRunTeardownChild_HoldsTheLockUntilItsInputCloses(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const slug = "pair"
	hub := t.TempDir()
	jobReader, jobWriter := io.Pipe()
	signalReader, signalWriter := io.Pipe()

	done := make(chan error, 1)
	go func() {
		err := RunTeardownChild(hub, slug, false, time.Second, jobReader, signalWriter)
		_ = signalWriter.Close()
		done <- err
	}()

	answer, err := bufio.NewReader(signalReader).ReadString('\n')
	if err != nil || answer != teardownHeldSignal+"\n" {
		t.Fatalf("child answer = (%q, %v); want %q", answer, err, teardownHeldSignal)
	}
	if held, acquired, err := lock.TryAcquireReadLock(fabriclayout.TeardownLockPath(hub, slug)); err != nil || acquired {
		if acquired {
			_ = held.Release()
		}
		t.Errorf("TryAcquireReadLock while the child holds the lock = (%v, %v); want (false, nil)", acquired, err)
	}

	_ = jobWriter.Close()
	if err := <-done; err != nil {
		t.Fatalf("RunTeardownChild() error = %v; want nil", err)
	}
	held, acquired, err := lock.TryAcquireWriteLock(fabriclayout.TeardownLockPath(hub, slug))
	if err != nil || !acquired {
		t.Fatalf("TryAcquireWriteLock after the child ended = (%v, %v); want (true, nil)", acquired, err)
	}
	_ = held.Release()
}

// TestRunTeardownChild_AnswersBusyOnAHeldLock covers a child that meets the lock already held.
// It answers busy, reads no job, and leaves the holder's lock alone.
func TestRunTeardownChild_AnswersBusyOnAHeldLock(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		try  bool
	}{
		{"OneAttempt", true},
		{"BoundedWait", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			const slug = "pair"
			hub := t.TempDir()
			if err := ensureTeardownLockDir(hub, slug); err != nil {
				t.Fatalf("ensureTeardownLockDir() error = %v; want nil", err)
			}
			held, acquired, err := lock.TryAcquireWriteLock(fabriclayout.TeardownLockPath(hub, slug))
			if err != nil || !acquired {
				t.Fatalf("TryAcquireWriteLock() = (%v, %v); want (true, nil)", acquired, err)
			}
			t.Cleanup(func() { _ = held.Release() })

			var signal strings.Builder
			if err := RunTeardownChild(hub, slug, tt.try, 50*time.Millisecond, strings.NewReader(`{"kind":"remove"}`), &signal); err != nil {
				t.Fatalf("RunTeardownChild() error = %v; want nil", err)
			}
			if got := signal.String(); got != teardownBusySignal+"\n" {
				t.Errorf("child answer = %q; want %q", got, teardownBusySignal+"\n")
			}
		})
	}
}

// TestTeardownChildArgs covers the child's command line.
// The verb, the slug and the wait are always passed, and the try flag only when set.
func TestTeardownChildArgs(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		try  bool
		want []string
	}{
		{"Wait", false, []string{"fabric", fabriclayout.TeardownChildVerb, "--slug", "s", "--wait", "2s"}},
		{"Try", true, []string{"fabric", fabriclayout.TeardownChildVerb, "--slug", "s", "--wait", "2s", "--try"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := teardownChildArgs("s", tt.try, 2*time.Second); !slices.Equal(got, tt.want) {
				t.Errorf("teardownChildArgs(s, %v, 2s) = %q; want %q", tt.try, got, tt.want)
			}
		})
	}
}
