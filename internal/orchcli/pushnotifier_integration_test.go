// pushnotifier_integration_test.go proves the program notices over a real hub:
// failed pushes, config reinterpretations and run halts.
// Creel's daemon runs in process on a fake delivery.

package orchcli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/creelcli"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/orchroute"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/relayengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// heldMail is what a test reads of a mail the daemon holds: its strand, signer and first line.
type heldMail struct{ to, from, line string }

// assertHeldMails asserts the mails the hub's daemon logged as posted, in order, and returns their ids.
func assertHeldMails(t *testing.T, h *hubforge.Hub, want ...heldMail) []int64 {
	t.Helper()
	var got []heldMail
	var ids []int64
	for _, entry := range postedMails(t, h) {
		got = append(got, heldMail{entry.To, entry.From, entry.Subject})
		ids = append(ids, entry.ID)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("held mail = %+v; want %+v", got, want)
	}
	return ids
}

// installPushNotifierFrom installs the push notifier from cwd and restores the earlier one at the test's end.
func installPushNotifierFrom(t *testing.T, cwd string) {
	t.Helper()
	t.Cleanup(fabricengine.InstallPushNotifier(func(string, fabriclayout.PushNotice) (bool, error) { return false, nil }))
	InstallPushNotifier(lymcwd.WithCwd(context.Background(), cwd))
}

// recordRefusedPush records failure as a failed push of the hub at hubPath, which calls the installed notifier.
func recordRefusedPush(t *testing.T, hubPath string, failure fabriclayout.FailedPush) {
	t.Helper()
	if err := fabricengine.RecordPushFailure(hubPath, failure, time.Now()); err != nil {
		t.Fatalf("RecordPushFailure: %v", err)
	}
}

// refusedPushLine is the line the notice of failure carries.
func refusedPushLine(failure fabriclayout.FailedPush) string {
	return fmt.Sprintf("a push of %s branch %s failed (%s): %s; way forward: %s", failure.Repo, failure.Branch, failure.Class, failure.Error, fabricengine.FailedPushWayForward(failure))
}

// TestInstallPushNotifier covers the mail each program notice leaves with the daemon.
// A notice's topic tag shows as a newer post of it superseding the mail,
// and its run tag as the run's teardown dropping it.
//
// It runs without t.Parallel: the push notifier and the strand environment variable are process-global.
func TestInstallPushNotifier(t *testing.T) {
	tiergate.Require(t, 1)
	t.Setenv(agentname.StrandNameEnv, "")

	fabricSigner := hubforge.TestShortname + ":" + fabricProgram
	tests := []struct {
		name string
		run  func(t *testing.T)
	}{
		{"ARefusedPushFromTheBoardWorktreeMailsThePrimeOrchUnderItsTopic", func(t *testing.T) {
			h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
			receiver := startHubOrchDaemon(t, h)
			installPushNotifierFrom(t, fabriclayout.BoardDir(h.Path))
			failure := fabriclayout.FailedPush{
				Repo: "code", RepoPath: h.PrimeWorktree(), Branch: "main", Prime: true,
				Class: fabriclayout.PushFailureTransport, Error: "connection refused",
			}

			recordRefusedPush(t, h.Path, failure)
			// A failure of another hub reaches no mail.
			recordRefusedPush(t, t.TempDir(), failure)

			ids := assertHeldMails(t, h, heldMail{receiver, fabricSigner, refusedPushLine(failure)})
			records, err := fabricengine.ListFailedPushes(h.Path)
			if err != nil || len(records) != 1 || !records[0].Notified {
				t.Errorf("ListFailedPushes() = %+v, %v; want one notified record", records, err)
			}
			fabric, err := creelcli.NewProgramClient(h.Location, fabricProgram)
			if err != nil {
				t.Fatalf("NewProgramClient: %v", err)
			}
			if _, err := fabric.PostTagged(receiver, "newer", creelengine.PostTags{Topic: "push/code/main"}); err != nil {
				t.Fatalf("PostTagged: %v", err)
			}
			if got := undeliveredEntries(t, h)[ids[0]].Reason; got != creelengine.SupersededReason {
				t.Errorf("undelivered reason of the failed-push notice = %q; want %q", got, creelengine.SupersededReason)
			}
		}},
		{"ARefusedPushFromAPairIsDroppedWithItsRun", func(t *testing.T) {
			h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
			hubforge.AddPair(t, h, "task1")
			receiver := startHubOrchDaemon(t, h)
			installPushNotifierFrom(t, h.PairCodeWorktree("task1"))
			failure := fabriclayout.FailedPush{
				Repo: "code", RepoPath: h.PairCodeWorktree("task1"), Branch: "task1",
				Class: fabriclayout.PushFailureTransport, Error: "connection refused",
			}

			recordRefusedPush(t, h.Path, failure)

			ids := assertHeldMails(t, h, heldMail{receiver, fabricSigner, refusedPushLine(failure)})
			if dropped, err := dropRunMail(h.Location, "other"); err != nil || dropped != 0 {
				t.Errorf("dropRunMail(other) = %d, %v; want 0, nil", dropped, err)
			}
			if dropped, err := dropRunMail(h.Location, "task1"); err != nil || dropped != 1 {
				t.Fatalf("dropRunMail(task1) = %d, %v; want 1, nil", dropped, err)
			}
			if got := undeliveredEntries(t, h)[ids[0]].Reason; got != creelengine.RunGoneReason {
				t.Errorf("undelivered reason of the failed-push notice = %q; want %q", got, creelengine.RunGoneReason)
			}
		}},
		{"AReconcileNoticeOfThisHubAloneMailsThePrimeOrchAsReconcile", func(t *testing.T) {
			const line = "[reconcile notice] lym build x changed what a value in the hub's config means: drift.yaml capture.dir"
			h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
			receiver := startHubOrchDaemon(t, h)
			location, inHub := hubLocation(lymcwd.WithCwd(context.Background(), fabriclayout.BoardDir(h.Path)))
			if !inHub {
				t.Fatal("hubLocation(board worktree) found no hub")
			}
			notify := reconcileNotifierFor(location)

			if posted, err := notify(t.TempDir(), line); err != nil || posted {
				t.Errorf("notifier(another hub) = %v, %v; want not posted and no error", posted, err)
			}
			if posted, err := notify(fabriclayout.BoltDir(h.Path), line); err != nil || !posted {
				t.Errorf("notifier(this hub) = %v, %v; want posted", posted, err)
			}

			assertHeldMails(t, h, heldMail{receiver, hubforge.TestShortname + ":" + reconcileProgram, line})
		}},
		{"AHaltNoticeCarriesTheRunsAutonomyAndSlug", haltNoticesCarryTheRunsAutonomy},
		{"AnInstallFromOutsideAHubInstallsNothing", func(t *testing.T) {
			calls := 0
			t.Cleanup(fabricengine.InstallPushNotifier(func(string, fabriclayout.PushNotice) (bool, error) {
				calls++
				return true, nil
			}))

			InstallPushNotifier(lymcwd.WithCwd(context.Background(), t.TempDir()))
			recordRefusedPush(t, t.TempDir(), fabriclayout.FailedPush{Repo: "code", Branch: "main", Class: fabriclayout.PushFailureTransport})

			if calls != 1 {
				t.Errorf("sentinel notifier calls = %d; want 1, so the install changed nothing", calls)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, tt.run)
	}
}

// haltNoticesCarryTheRunsAutonomy asserts that a halt notice names the autonomy the run reads when the notice is built.
// The notices are for the task's own value, a hand edit of it, and one sent from the beam for the task.
// Once the beam's run relay tends the run's posts, each notice reaches the relay with the beam's orch as fallback.
func haltNoticesCarryTheRunsAutonomy(t *testing.T) {
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPairWith(t, h, "halt-beam", fabricengine.AddOptions{SkipPush: true, Beam: true})
	hubforge.AddPairWith(t, h, "halt-task", fabricengine.AddOptions{SkipPush: true, Parent: "halt-beam"})
	beamOrch := hubforge.TestShortname + ":halt-beam:orch"
	receiver := startHubOrchDaemon(t, h, beamOrch)
	beam, err := lymcwd.ResolveWorktree(h.PairCodeWorktree("halt-beam"))
	if err != nil {
		t.Fatalf("ResolveWorktree(beam): %v", err)
	}
	task, err := lymcwd.ResolveWorktree(h.PairCodeWorktree("halt-task"))
	if err != nil {
		t.Fatalf("ResolveWorktree(task): %v", err)
	}
	writeBeamAutonomy(t, beam.AnchorPath(), "full")
	writeBeamAutonomy(t, task.AnchorPath(), "halts")

	if posted, err := NotifyParentHalt(task, "CHECK", "the run halted"); err != nil || !posted {
		t.Fatalf("NotifyParentHalt() = %v, %v; want posted", posted, err)
	}
	writeBeamAutonomy(t, task.AnchorPath(), "full")
	if posted, err := NotifyParentHalt(task, "CHECK", "the run halted again"); err != nil || !posted {
		t.Fatalf("NotifyParentHalt() after the hand edit = %v, %v; want posted", posted, err)
	}
	tags := creelengine.PostTags{Run: "halt-task"}
	if posted, err := NotifyRunFromHalt(beam, "halt-task", "CHECK", tags, "the run halted from the beam"); err != nil || !posted {
		t.Fatalf("NotifyRunFromHalt() = %v, %v; want posted", posted, err)
	}

	signer := hubforge.TestShortname + ":CHECK"
	assertHeldMails(t, h,
		heldMail{receiver, signer, "the run halted; autonomy: halts"},
		heldMail{receiver, signer, "the run halted again; autonomy: full"},
		heldMail{receiver, signer, "the run halted from the beam; autonomy: full"},
	)
	if dropped, err := dropRunMail(h.Location, "halt-task"); err != nil || dropped != 3 {
		t.Errorf("dropRunMail(halt-task) = %d, %v; want the three notices dropped", dropped, err)
	}

	// The beam's orch is held, its dobby is live with a fresh tick record, and its run relay has read once.
	if err := orchengine.SaveState(orchroute.Paths(beam), orchengine.State{Phase: orchengine.PhaseIdle, Strand: "beam-guid"}); err != nil {
		t.Fatalf("SaveState(beam): %v", err)
	}
	reedState := &reedengine.ReedState{Strands: []reedengine.Strand{{GUID: "beam-guid", Name: beamOrch}}}
	if err := reedengine.SaveState(filepath.Join(beam.AnchorPath(), lymdirs.DotLymDirName), reedState); err != nil {
		t.Fatalf("reedengine.SaveState(beam): %v", err)
	}
	dobby, err := hubgeom.DobbyGeometry(h.Location, "halt-beam")
	if err != nil {
		t.Fatalf("DobbyGeometry(halt-beam): %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(dobby.LockPath), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", filepath.Dir(dobby.LockPath), err)
	}
	held, acquired, err := lock.TryAcquireWriteLock(dobby.LockPath)
	if err != nil || !acquired {
		t.Fatalf("TryAcquireWriteLock(%q) = (_, %v, %v); want (_, true, nil)", dobby.LockPath, acquired, err)
	}
	t.Cleanup(func() { _ = held.Release() })
	if err := relayengine.WriteTick(relayengine.PathsAt(beam.AnchorPath()), time.Now()); err != nil {
		t.Fatalf("WriteTick(beam): %v", err)
	}
	module := hubforge.TestShortname + ":halt-beam:" + relayengine.ProgramName
	moduleClient, err := creelcli.NewScopedProgramClient(beam, "halt-beam", relayengine.ProgramName)
	if err != nil {
		t.Fatalf("NewScopedProgramClient(module): %v", err)
	}
	if err := moduleClient.ReadAll(func([]creelengine.Message) error { return nil }); err != nil {
		t.Fatalf("module ReadAll(): %v", err)
	}

	notices := []struct {
		name string
		post func() (bool, error)
	}{
		{"NotifyParentHalt", func() (bool, error) { return NotifyParentHalt(task, "CHECK", "a halt") }},
		{"NotifyAsker", func() (bool, error) { return NotifyAsker(task, "halt-task", "CHECK", "a hold") }},
		{"NotifyFrom", func() (bool, error) { return NotifyFrom(beam, "halt-task", "CHECK", "an absent pair") }},
		{"NotifyAskerHalt", func() (bool, error) {
			return NotifyAskerHalt(task, "CHECK", creelengine.PostTags{Run: "halt-task"}, "a stopped session")
		}},
	}

	// The route asks no level: at either level every notice reaches the module, with the beam's orch as fallback.
	for _, level := range []string{"halts", "full"} {
		writeBeamAutonomy(t, task.AnchorPath(), level)
		for _, notice := range notices {
			if posted, err := notice.post(); err != nil || !posted {
				t.Fatalf("%s() = %v, %v; want posted", notice.name, posted, err)
			}
		}
		var rerouted []string
		err = moduleClient.ReadAll(func(messages []creelengine.Message) error {
			for _, message := range messages {
				rerouted = append(rerouted, message.Body+" | "+message.Fallback)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("module ReadAll() after the notices at %s: %v", level, err)
		}
		want := []string{
			"a halt; autonomy: " + level + " | " + beamOrch,
			"a hold | " + beamOrch,
			"an absent pair | " + beamOrch,
			"a stopped session; autonomy: " + level + " | " + beamOrch,
		}
		if !slices.Equal(rerouted, want) {
			t.Errorf("mail of %s at %s = %q; want %q", module, level, rerouted, want)
		}
	}
}
