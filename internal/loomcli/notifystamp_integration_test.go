// notifystamp_integration_test.go holds the pair-hub notice flow, which runs its steps over one real hub:
// the PR-Review mail rows, a verify-budget notice that names the run, and halt notices that carry the run's autonomy.
// Creel's daemon runs in process over the hub's own delivery, whose reed reads a recorded tmux.
// It also drives the pusher verb's guard over the same hub, since that test too sets environment variables.

package loomcli

import (
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/creelcli"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/creelfake"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxrec"
)

// startNoticeOrch records a prime orch strand for the hub in reed's state.
// Beside it, it records a strand named each of others.
// It also runs creel's daemon in process over the hub's own delivery.
// The delivery lists the strands reed's state holds, so creel refuses a mail to any other name as to an unknown strand.
// Its reed reads the hub's session over a recorded tmux on which no session runs,
// so every strand reads not live and a posted mail waits unread in the log the test reads.
// The notice clients then connect to the daemon and spawn none of their own.
func startNoticeOrch(t *testing.T, h *hubforge.Hub, others ...string) {
	t.Helper()
	root, err := lymtemp.ProcessRoot()
	if err != nil {
		t.Fatalf("ProcessRoot() = %v; want nil", err)
	}
	geometry, err := hubgeom.CreelGeometry(h.Path, root.Path())
	if err != nil {
		t.Fatalf("CreelGeometry() = %v; want nil", err)
	}
	if err := hubgeom.MakeCreelSocketDir(geometry.SocketPath); err != nil {
		t.Fatalf("MakeCreelSocketDir() = %v; want nil", err)
	}
	receiver := geometry.Shortname + ":orch-held"
	if err := orchengine.SaveState(orchcli.PrimePaths(h.Location), orchengine.State{Phase: orchengine.PhaseIdle, Strand: "g1"}); err != nil {
		t.Fatalf("orchengine.SaveState() = %v; want nil", err)
	}
	reedState := &reedengine.ReedState{Strands: []reedengine.Strand{{GUID: "g1", Name: receiver}}}
	for i, name := range others {
		reedState.Strands = append(reedState.Strands, reedengine.Strand{GUID: "g" + strconv.Itoa(i+2), Name: name})
	}
	if err := reedengine.SaveState(filepath.Join(h.Location.AnchorPath(), lymdirs.DotLymDirName), reedState); err != nil {
		t.Fatalf("reedengine.SaveState() = %v; want nil", err)
	}
	reedGeometry, err := hubgeom.ReedGeometry(h.Location)
	if err != nil {
		t.Fatalf("ReedGeometry() = %v; want nil", err)
	}
	delivery := creelcli.NewHubDelivery(h.Path, tmuxrec.PlayOutside(t, "session-not-started", reedGeometry.SessionName))
	epoch := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)

	ready := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- creelengine.Run(ctx, creelengine.Options{
			Geometry: geometry, Delivery: delivery, Clock: creelfake.NewClock(epoch), PollClock: creelfake.NewClock(epoch),
			ParentPID: proc.ParentPID, Ready: func() { close(ready) },
		})
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("the creel daemon ended before it listened: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("the creel daemon did not listen")
	}
}

// postedEntries returns the log entry of each mail the hub's creel daemon logged as posted, oldest first.
func postedEntries(t *testing.T, h *hubforge.Hub) []creelengine.LogEntry {
	t.Helper()
	reader, err := creelcli.NewProgramClient(h.Location, "CHECK")
	if err != nil {
		t.Fatalf("NewProgramClient() = %v; want nil", err)
	}
	entries, err := reader.Log(creelengine.LogFilter{})
	if err != nil {
		t.Fatalf("Log() = %v; want nil", err)
	}
	var posted []creelengine.LogEntry
	for _, entry := range entries {
		if entry.Event == "posted" {
			posted = append(posted, entry)
		}
	}
	return posted
}

// postedSubjects returns the subject of each mail the hub's creel daemon logged as posted, oldest first.
func postedSubjects(t *testing.T, h *hubforge.Hub) []string {
	t.Helper()
	var subjects []string
	for _, entry := range postedEntries(t, h) {
		subjects = append(subjects, entry.Subject)
	}
	return subjects
}

// TestNoticeFamily_OverAPairHub pins the notices and mails loomcli's seams post, over one hub copy and one creel daemon.
// It runs these steps in order:
// the PR-Review row mails a refused head to its session;
// a darn run's verify-budget notice carries no autonomy.
// The notice opens with the run's slug, since several runs post to one orch;
// then the hand-back seam and the pre-push check post lines stamped with the autonomy.
// The stamp is the autonomy the pair's beam.yaml holds when each line is built.
// The budget step runs before the autonomy step, which writes the beam.yaml the budget step does not read.
// Each notice step compares only the subjects it posted itself.
// A last step pauses the pair and checks the pusher verb's guard with the pair's origin unreachable.
// It runs without t.Parallel: the strand environment variable is process-global.
func TestNoticeFamily_OverAPairHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Setenv(agentname.StrandNameEnv, "")

	h := copyHubTemplate(t, pairHubRegistration)
	again := hubforge.TestShortname + ":pr-again"
	startNoticeOrch(t, h, again)
	pair, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(hubforge.TemplatePairSlug))
	if err != nil {
		t.Fatalf("lymcwd.ResolveWorktree(%s) = %v; want nil", hubforge.TemplatePairSlug, err)
	}

	t.Run("PRReviewGateFailureMail", func(t *testing.T) {
		prReviewGateFailureMailRows(t, h, pair, again)
	})

	t.Run("VerifyBudgetNoticeNamesTheRun", func(t *testing.T) {
		writeConfigFile(t, boardConfigFile(h.Path, "darn"), darnConfig("3"))
		c := &loomCLI{runID: shedrun.SelfRunID, recipe: shedrun.RecipeDarn}
		_, budget, err := c.treeScopeSettings(pair)
		if err != nil {
			t.Fatalf("treeScopeSettings() = _, _, %v; want nil", err)
		}
		before := len(postedSubjects(t, h))

		if err := budget.Notify("Darn-Write gate: the verify gate has run past its 30m0s budget"); err != nil {
			t.Fatalf("Notify() = %v; want nil", err)
		}

		want := []string{"loom " + hubforge.TemplatePairSlug + ": Darn-Write gate: the verify gate has run past its 30m0s budget"}
		if got := postedSubjects(t, h)[before:]; !slices.Equal(got, want) {
			t.Errorf("posted subjects = %q; want %q", got, want)
		}
	})

	t.Run("HaltNoticesCarryTheRunsAutonomy", func(t *testing.T) {
		c := &loomCLI{runID: shedrun.SelfRunID, recipe: shedrun.RecipeTapestry}
		if err := c.wire(pair, pair.AnchorPath()); err != nil {
			t.Fatalf("wire() = %v; want nil", err)
		}
		driverDeps, err := c.goDriverDepsFor(func() error { return nil })
		if err != nil {
			t.Fatalf("goDriverDepsFor() = %v; want nil", err)
		}
		handBack := driverDeps.HandBack.Notify
		prePush := newPrePushCheck(pair, shedrun.SelfRunID).notify
		before := len(postedSubjects(t, h))

		tests := []struct {
			name     string
			autonomy string
			post     func(line string) error
		}{
			{"HandBackHalts", "halts", func(line string) error { _, err := handBack(sheddriver.Stop{}, line); return err }},
			{"HandBackFull", "full", func(line string) error { _, err := handBack(sheddriver.Stop{}, line); return err }},
			{"PrePushHalts", "halts", prePush},
			{"PrePushFull", "full", prePush},
		}
		for _, tt := range tests {
			writeConfigFile(t, configengine.ConfigFile(pair.AnchorPath(), "beam"), "autonomy: "+tt.autonomy+"\n")
			if err := tt.post(tt.name); err != nil {
				t.Fatalf("%s: post = %v; want nil", tt.name, err)
			}
		}

		got := postedSubjects(t, h)[before:]
		if len(got) != len(tests) {
			t.Fatalf("posted subjects = %q; want one per post", got)
		}
		for i, tt := range tests {
			if !strings.Contains(got[i], tt.name) || !strings.Contains(got[i], tt.autonomy) {
				t.Errorf("%s: posted subject = %q; want its line and the autonomy %q", tt.name, got[i], tt.autonomy)
			}
		}
	})

	// The pair is paused with its origin unreachable, so the check logs that it pushes unchecked and the guard passes.
	t.Run("GuardPushesUncheckedOnAPausedPairWithOriginUnreachable", func(t *testing.T) {
		prime, err := lymcwd.ResolveWorktree(h.PrimeWorktree())
		if err != nil {
			t.Fatalf("ResolveWorktree(prime) error = %v; want nil", err)
		}
		geometry, err := hubgeom.PauseGeometry(pair)
		if err != nil {
			t.Fatalf("PauseGeometry(pair) error = %v; want nil", err)
		}
		if _, err := pauserecord.Update(geometry.RecordPath, time.Now(), func(record *pauserecord.Record) error {
			record.Live = append(record.Live, pauserecord.Entry{Scope: "paused", Caller: "EXTERNAL", PausedAt: time.Now()})
			return nil
		}); err != nil {
			t.Fatalf("pause the pair: %v", err)
		}
		t.Setenv("FABRIC_SKIP_GIT", "")
		t.Setenv("FABRIC_SKIP_PUSH", "")
		gitkit.Git(t, pair.WorktreePath(), "remote", "set-url", "origin", "http://127.0.0.1:1/x.git")
		logs := logcapture.Capture(t)
		deps := pusherVerbDeps(prime, runpusher.Target{Location: pair, Slug: hubforge.TemplatePairSlug, Pair: true}, nil, context.Background())

		if err := deps.Guard(); err != nil {
			t.Fatalf("Guard() = %v; want nil with origin unreachable", err)
		}

		if got := logs.String(); !strings.Contains(got, "pushing unchecked") {
			t.Errorf("log = %q; want the check to have run and pushed unchecked", got)
		}
	})
}
