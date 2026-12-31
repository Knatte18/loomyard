// notifystamp_integration_test.go holds the pair-hub notice flow, which runs its steps over one real hub:
// the PR-Review mail rows, a verify-budget notice that names the run, and halt notices that carry the run's autonomy.
// It covers which of a run's posts pass its live run relay by, and which outlive its teardown.
// It also drives the pusher verb's guard over the same hub, since that test too sets environment variables.

package loomcli

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/creelcli"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/relayengine"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/creelfake"
	"github.com/Knatte18/loomyard/internal/testkit/envkit"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxrec"
)

// startNoticeOrch records a prime orch strand in the hub's strand state.
// Beside it, it records a strand named each of others.
// It also runs the hub's mail daemon in process until the test ends.
// Every strand reads not live, so a posted mail waits unread in the log the test reads.
// The notice clients connect to this daemon and spawn none of their own.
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

// postedEntries returns the log entry of each mail logged as posted in the hub, oldest first.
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

// postedSubjects returns the subject of each mail logged as posted in the hub, oldest first.
func postedSubjects(t *testing.T, h *hubforge.Hub) []string {
	t.Helper()
	var subjects []string
	for _, entry := range postedEntries(t, h) {
		subjects = append(subjects, entry.Subject)
	}
	return subjects
}

// startNoticeRelay makes the run relay of the hub's prime read as live until the test ends:
// its dobby's lock is held, its tick record is fresh and its mailbox has been read once.
func startNoticeRelay(t *testing.T, h *hubforge.Hub) {
	t.Helper()
	dobby, err := hubgeom.DobbyGeometry(h.Location, h.Location.WorktreeName)
	if err != nil {
		t.Fatalf("DobbyGeometry() = %v; want nil", err)
	}
	if err := os.MkdirAll(filepath.Dir(dobby.LockPath), 0o755); err != nil {
		t.Fatal(err)
	}
	held, acquired, err := lock.TryAcquireWriteLock(dobby.LockPath)
	if err != nil || !acquired {
		t.Fatalf("TryAcquireWriteLock(%q) = (_, %v, %v); want (_, true, nil)", dobby.LockPath, acquired, err)
	}
	t.Cleanup(func() { _ = held.Release() })
	if err := relayengine.WriteTick(relayengine.PathsAt(h.Location.AnchorPath()), time.Now()); err != nil {
		t.Fatalf("WriteTick() = %v; want nil", err)
	}
	relay, err := creelcli.NewProgramClient(h.Location, relayengine.ProgramName)
	if err != nil {
		t.Fatalf("NewProgramClient() = %v; want nil", err)
	}
	if err := relay.ReadAll(func([]creelengine.Message) error { return nil }); err != nil {
		t.Fatalf("the relay's ReadAll() = %v; want nil", err)
	}
}

// requestsAndLastingNoticesPassTheRelay asserts that lym's own requests reach the orch itself under a live run relay.
// It asserts that each notice of work left once the run is over does too, and that it outlives the run's teardown.
// A plain notice of the run goes to the relay, which shows that the relay tends the run's posts.
func requestsAndLastingNoticesPassTheRelay(t *testing.T, h *hubforge.Hub, pair *lymcwd.Location) {
	t.Helper()
	startNoticeRelay(t, h)
	c := &loomCLI{runID: shedrun.SelfRunID, recipe: shedrun.RecipeTapestry}
	if err := c.wire(pair, pair.AnchorPath()); err != nil {
		t.Fatalf("wire() = %v; want nil", err)
	}
	c.env.Landing = envkit.LandingDeps(t, t.TempDir())
	c.cfg.NotifyParentOn = []string{loomshed.NameFinalize}
	seedStencilCopies(t, fabriclayout.StencilsDir(pair.HubPath))
	shed, err := c.newShed()
	if err != nil {
		t.Fatalf("newShed() = %v; want nil", err)
	}
	var rowNotice func(line string) error
	for _, def := range shed.Producers {
		if producer, ok := def.Producer.(rowNoticeProducer); ok {
			rowNotice = producer.notify
		}
	}
	if rowNotice == nil {
		t.Fatalf("newShed() wraps no %s row; want its row notice", loomshed.NameFinalize)
	}
	seats := parentSeats(parentSeatInputs{location: pair, awaitCap: func(loomengine.Perch) time.Duration { return time.Minute }})
	judge := driftDeps(pair, "status.json", "status.lock", driftTables{}).JudgeParent
	landing := seamDeps(pair, shedrun.RecipeTapestry, hubforge.TemplatePairSlug, "main")

	// The board refuses the run's entry as a Sketch, since its vocabulary no longer holds the label the entry carries.
	// It would refuse any other write of the entry for the same reason,
	// so the entry is draft already and leaving it draft writes nothing.
	t.Setenv("BOARD_SKIP_GIT", "1")
	boardkit.WriteBoard(t, h.BoardDir(), `{"id":1,"handle":"T1","slug":"`+hubforge.TemplatePairSlug+
		`","title":"Run","kind":"task","status":"draft","labels":["bug","dropped-label"]}`)
	fileWarnedPart := func(string) error {
		return raddleFileDeps(pair, hubforge.TemplatePairSlug).File(boardengine.RaddleFiling{
			Sketch: hubforge.TemplatePairSlug, Hash: "hash-1", RunEntry: hubforge.TemplatePairSlug, ReleaseParts: true,
			Parts: []boardengine.RaddleEntry{{
				Slug: "filed-part", Title: "Filed part", Kind: boardengine.KindTask, Labels: []string{"bug"},
				Body: "Clone a sandbox hub for the trial.", Record: []byte("record\n"),
			}},
		})
	}
	motif := &loomCLI{runID: shedrun.SelfRunID, recipe: shedrun.RecipeMotif}
	finishRefusedSketch := func(string) error { return motif.commitStatusDeps(pair).Finish() }

	orch, relay := hubforge.TestShortname+":orch-held", hubforge.TestShortname+":"+relayengine.ProgramName
	toParent := func(resolve func() (string, bool, error), post func(strand, line string) error) func(line string) error {
		return func(line string) error {
			strand, _, err := resolve()
			if err != nil {
				return err
			}
			return post(strand, line)
		}
	}
	posts := []struct {
		// line is what the post is given, or for a post that composes its own notice, a part of that notice.
		line string
		post func(line string) error
		want string
		// outlives reports whether the mail stays unread for the orch after the run's teardown.
		outlives bool
	}{
		{"a notice of the running landing", landing.Notify, relay, false},
		{"[discussion-review request]", toParent(seats[loomengine.PerchDiscussion].Resolve, seats[loomengine.PerchDiscussion].Post), orch, false},
		{"[code-review request]", toParent(seats[loomengine.PerchCode].Resolve, seats[loomengine.PerchCode].Post), orch, false},
		{"[drift-judge request]", toParent(judge.Resolve, judge.Post), orch, false},
		{"[row reached]", rowNotice, orch, false},
		{"work left after the landing", landing.NotifyLanded, orch, true},
		{`the body of task "filed-part" names cloning a hub`, fileWarnedPart, orch, true},
		{"the finished run's entry stays a draft task", finishRefusedSketch, orch, true},
	}
	before := len(postedEntries(t, h))
	for _, p := range posts {
		if err := p.post(p.line); err != nil {
			t.Fatalf("post of %q = %v; want nil", p.line, err)
		}
	}

	got := postedEntries(t, h)[before:]
	if len(got) != len(posts) {
		t.Fatalf("posted mail = %+v; want one per post", got)
	}
	for i, p := range posts {
		if got[i].To != p.want || got[i].From != hubforge.TestShortname+":"+loomProgram || !strings.Contains(got[i].Subject, p.line) {
			t.Errorf("mail of %q = %q from %s to %s; want it from the loom program to %s", p.line, got[i].Subject, got[i].From, got[i].To, p.want)
		}
	}

	teardown, err := creelcli.NewProgramClient(h.Location, "TEARDOWN")
	if err != nil {
		t.Fatalf("NewProgramClient() = %v; want nil", err)
	}
	dropped, err := teardown.DropRun(hubforge.TemplatePairSlug)
	if err != nil {
		t.Fatalf("DropRun() = %v; want nil", err)
	}
	for i, p := range posts {
		isDropped := slices.ContainsFunc(dropped, func(mail creelengine.WithdrawnMessage) bool { return mail.ID == got[i].ID })
		if isDropped == p.outlives {
			t.Errorf("mail of %q dropped with the run = %v; want %v", p.line, isDropped, !p.outlives)
		}
	}
}

func TestNoticeFamily_OverAPairHub(t *testing.T) {
	tiergate.Require(t, 1)
	// Not parallel: the strand environment variable is process-global.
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

		// The notice opens with the run's slug, since several runs post to one orch, and carries no autonomy.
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
			{"HandBackOff", "off", func(line string) error { _, err := handBack(sheddriver.Stop{}, line); return err }},
			{"HandBackOn", "on", func(line string) error { _, err := handBack(sheddriver.Stop{}, line); return err }},
			{"PrePushOff", "off", prePush},
			{"PrePushOn", "on", prePush},
		}
		for _, tt := range tests {
			// The stamp is the autonomy the pair's beam.yaml holds when each line is built.
			// The verify-budget step does not read this file.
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
			if !strings.Contains(got[i], tt.name) || !strings.Contains(got[i], "autonomy: "+tt.autonomy) {
				t.Errorf("%s: posted subject = %q; want its line and the autonomy %q", tt.name, got[i], tt.autonomy)
			}
		}
	})

	requestsAndLastingNoticesPassTheRelay(t, h, pair)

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
