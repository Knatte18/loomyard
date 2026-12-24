// prreview_session_test.go covers the PR-Review row's interactive session over a real session runner and reed.
// It pins the session the record names, and that a tree dirtied at the stop brings the session back.
// It also holds the session world the other PR-Review tests share.

package landingshed

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/Knatte18/loomyard/internal/pullrequest"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxrec"
)

// recordingStartStop names the tmux recording that starts a session, stops it, starts it again and stops it again.
const recordingStartStop = "session-start-stop"

// firstGUID is the guid of the first strand a session world's reed starts, and secondGUID of the second.
const (
	firstGUID  = tmuxrec.GUIDPrefix + "1"
	secondGUID = tmuxrec.GUIDPrefix + "2"
)

// prSessionWorld is what a PR-Review test's sessions run over:
// the real session runner and reed over a recorded tmux, with the provider engine the one stand-in above reed.
// It counts the row's starts and stops.
type prSessionWorld struct {
	session *tmuxrec.Session
	counted *countedSessions
	// registerDir is the directory the pane registrations write into.
	registerDir string
}

// countedSessions passes each start and stop to the real runner and counts them.
// beforeStop runs once at the first stop, before the strand is stopped.
type countedSessions struct {
	*shuttleengine.Runner
	starts     int
	stops      int
	beforeStop func()
}

// StartSession starts a session as the real runner does, and counts the start.
func (c *countedSessions) StartSession(spec shuttleengine.Spec) (shuttleengine.OpenResult, error) {
	c.starts++
	return c.Runner.StartSession(spec)
}

// StopStrand stops the strand guid names as the real runner does, and counts the stop.
// The first call runs beforeStop, when set, before the strand is stopped.
func (c *countedSessions) StopStrand(guid string) error {
	if fn := c.beforeStop; fn != nil {
		c.beforeStop = nil
		fn()
	}
	c.stops++
	return c.Runner.StopStrand(guid)
}

// newPRSessionWorld builds a session world and fails the test when its reed asks what the recording cannot answer.
func newPRSessionWorld(t testing.TB) *prSessionWorld {
	t.Helper()
	session, replay := tmuxrec.PlaySession(t, recordingStartStop)
	t.Cleanup(func() {
		if unanswered := replay.Unanswered(); len(unanswered) > 0 {
			t.Errorf("recording %s holds no answer to %q", recordingStartStop, unanswered)
		}
	})
	return &prSessionWorld{
		session:     session,
		counted:     &countedSessions{Runner: session.Runner},
		registerDir: filepath.Join(t.TempDir(), "runproc"),
	}
}

// fill points the session seams of deps at the world.
func (w *prSessionWorld) fill(deps *Deps) {
	status := w.session.Reed.Status
	deps.PullRequest.Sessions = w.counted
	deps.PullRequest.SessionLive = reedengine.SessionLiveness(status)
	deps.PullRequest.RegisterSession = reedengine.SessionRegistrar(status, func(pid int) error {
		return runproc.Register(w.registerDir, "the-slug", runproc.ChildRecord(pid, runproc.RoleSession, nil))
	})
}

// recordComparison returns the options a record comparison against want runs under.
// A wanted record that names no session leaves the identity of the session the row started out of the comparison.
func recordComparison(want pullrequest.Record) []cmp.Option {
	if want.StrandGUID != "" {
		return nil
	}
	return []cmp.Option{cmpopts.IgnoreFields(pullrequest.Record{}, "StrandGUID", "StrandName", "SessionID", "Engine", "RunDir")}
}

func TestPRReview_Session(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const url = "https://github.com/acme/widgets/pull/7"
	api := &fakePullRequestAPI{scripts: map[string][]scriptedCall{
		"Create": {{ref: pullrequest.Ref{Number: 7, URL: url}}},
		"Status": {{status: pullrequest.Status{State: pullrequest.StateOpen, HeadSHA: "head-new", Approved: true}}},
	}}
	deps := prReviewTestDeps(t, api)
	sessions := newPRSessionWorld(t)
	sessions.fill(&deps)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	pr := &deps.PullRequest
	var dirty []string
	pr.DirtyPaths = func() ([]string, error) { return dirty, nil }
	pr.Sleep = func(ctx context.Context, _ time.Duration) error {
		cancel()
		return ctx.Err()
	}
	sessions.counted.beforeStop = func() {
		dirty = []string{"wip.go"}
		got, found, err := pullrequest.ReadRecord(pr.RecordPath, pr.RecordLockPath)
		if err != nil || !found || got.RunDir == "" {
			t.Errorf("ReadRecord() at the stop = %+v, %v, %v; want the record with the session's run directory", got, found, err)
		}
		want := pullrequest.Record{
			Number: 7, URL: url, Base: "main", Head: "task", GatedHead: "head-new",
			StrandGUID: firstGUID, StrandName: tmuxrec.Shortname + ":pr-reviewer", SessionID: tmuxrec.SessionID, Engine: "claude",
			RunDir: got.RunDir,
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("record at the stop mismatch (-want +got):\n%s", diff)
		}
	}

	outcome, pointer, err := NewPRReview("PR-Review", deps).Call(ctx)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Call() = %q, %+v, error %v; want the approved row still waiting on the dirty tree when cancelled", outcome, pointer, err)
	}
	if sessions.counted.starts != 2 || sessions.counted.stops != 1 {
		t.Errorf("session starts = %d, stops = %d; want 2 and 1", sessions.counted.starts, sessions.counted.stops)
	}
	if got := sessions.session.Engine.LastSpec.ResumeSessionID; got != tmuxrec.SessionID {
		t.Errorf("second start ResumeSessionID = %q; want the recorded session %q", got, tmuxrec.SessionID)
	}
	if live, err := pr.SessionLive(secondGUID); !live || err != nil {
		t.Errorf("the resumed session is live = %v (%v); want it running", live, err)
	}
}
