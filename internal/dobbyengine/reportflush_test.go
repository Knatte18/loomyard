// reportflush_test.go pins the batched report over a pass harness whose events go to a real event record.
// It covers which landings beam.orch_wake_batched batches and which it posts at once.
// It covers what each flush mails: the batched events of the dobby's runs, each once, and a failed post retried.

package dobbyengine

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// reportCommit is the landing commit of every landed run the report tests list.
const reportCommit = "0123456789abcdef0123456789abcdef01234567"

func reportRunAhead(slug string) RunView {
	return RunView{Slug: slug, State: runStateRunning, Producer: producerRunShed}
}

func reportRunLanded(slug string) RunView {
	return RunView{Slug: slug, State: runStateDone, Producer: "Worktree-Teardown", PastLand: true, Landed: true, LandingCommit: reportCommit}
}

func reportRunUnlanded(slug string) RunView {
	run := reportRunLanded(slug)
	run.Landed, run.LandingCommit = false, ""
	return run
}

func reportRunLandedMotif(slug string) RunView {
	run := reportRunLanded(slug)
	run.Motif = true
	return run
}

// TestReportFlush_TheDefaultKeysBatchIntoOneMailPerInterval pins a dobby with the default keys.
// Two landings and two lym-settle events inside one interval post no notice and one mail listing the four.
// No event of another beam's run, of no run under another beam, or of a done beam reaches the mail.
// A line another machine stamped before the last flush, merged by replay, reaches the next mail once.
func TestReportFlush_TheDefaultKeysBatchIntoOneMailPerInterval(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	h := newReportHarness(t)
	h.fake.runs = []RunView{reportRunAhead("a"), reportRunAhead("b")}
	h.tick(false)
	// A done beam's member reads the prime as its board parent, while the beam's dobby recorded its events.
	done := "done"
	h.fake.tasks = append(h.fake.tasks,
		TaskView{Slug: "beam-done", Kind: "project", Status: &done, BoardParent: "prime"},
		TaskView{Slug: "member", Kind: "task", Status: &done, BoardParent: "prime"})
	settle := func(slug, beam, what string) hubevents.Draft {
		return hubevents.Draft{Entry: hubevents.Entry{Slug: slug}, Kind: hubevents.KindSettle, What: what,
			Class: hubevents.ClassLymSettle, Beam: beam, Delivery: hubevents.DeliveryBatched}
	}
	for _, draft := range []hubevents.Draft{
		settle("a", "prime", "re-ran the landing"),
		settle("", "prime", "dropped a stale stop"),
		settle("other", "prime", "a run of beam-x by its board entry"),
		settle("", "beam-x", "no run, under beam-x"),
		settle("member", "beam-done", "a run of a done beam"),
	} {
		if err := h.d.deps.RecordEvents(draft); err != nil {
			t.Fatalf("RecordEvents(%q) = %v; want nil", draft.What, err)
		}
	}
	h.fake.runs = []RunView{reportRunLanded("a"), reportRunLanded("b")}
	h.tick(false)

	if len(h.fake.notices) != 0 {
		t.Errorf("notices = %q; want none, the landings batched", h.fake.notices)
	}
	if len(h.mails) != 0 {
		t.Errorf("mails before the interval = %q; want none", h.mails)
	}
	h.tickAfter(time.Hour)
	lastFlush := h.clock.now()

	remote := `{"time":"` + lastFlush.Add(-30*time.Minute).UTC().Format(time.RFC3339Nano) + `","id":"remote","machine":"septim","actor":"ly:DOBBY",` +
		`"slug":"c","kind":"run-notice","what":"c: running; agents idle for 31m0s","why":"","class":"run-notice","beam":"prime","delivery":"batched"}` + "\n"
	replay := fabriclayout.ReplayRequest{Dir: h.boltDir, Files: []fabriclayout.ReplayFile{{Path: hubevents.FileRel, After: []byte(remote)}}}
	if _, err := (hubevents.Replayer{}).Apply(replay); err != nil {
		t.Fatalf("Replayer.Apply() = %v; want nil", err)
	}
	h.tickAfter(time.Hour)
	h.tickAfter(time.Hour)

	want := [][]string{
		{
			"- a lym-settle (ly:DOBBY): re-ran the landing",
			"- prime lym-settle (ly:DOBBY): dropped a stale stop",
			"- a landing (ly:DOBBY): a: landed as 0123456789ab",
			"- b landing (ly:DOBBY): b: landed as 0123456789ab",
		},
		{"- c run-notice (ly:DOBBY): c: running; agents idle for 31m0s"},
	}
	if diff := cmp.Diff(want, h.mailLines()); diff != "" {
		t.Errorf("report mails mismatch (-want +got):\n%s", diff)
	}
	span, err := hubevents.ReadSpan(h.boltDir, time.Time{})
	if err != nil {
		t.Fatalf("ReadSpan() = %v; want nil", err)
	}
	var flushes []string
	for _, event := range span.Events {
		if event.Kind == hubevents.KindReportFlush {
			flushes = append(flushes, event.What)
		}
	}
	// The first flush lists four events whose ids are random, so only the lead and the count of ids are pinned.
	if len(flushes) != 2 || !strings.HasPrefix(flushes[0], "reported 4 batched events to the orch: ") ||
		strings.Count(flushes[0], ", ") != 3 || flushes[1] != "reported 1 batched events to the orch: remote" {
		t.Errorf("flush events = %q; want the first naming four ids and the second %q", flushes,
			"reported 1 batched events to the orch: remote")
	}
	if len(h.mails) > 0 && !strings.HasPrefix(h.mails[0], "[dobby report] 4 batched events since the last report:\n") {
		t.Errorf("first mail = %q; want it to open with its head line counting four events", h.mails[0])
	}
}

// TestReportFlush_LandingDelivery pins how each notice of runs a and b past Land reaches the orch, and the mails after.
func TestReportFlush_LandingDelivery(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const landedA, landedB = "[dobby notice] a: landed as 0123456789ab", "[dobby notice] b: landed as 0123456789ab"
	const mailA, mailB = "- a landing (ly:DOBBY): a: landed as 0123456789ab", "- b landing (ly:DOBBY): b: landed as 0123456789ab"
	const unlandedA, unlandedB = "[dobby notice] a: ended without landing; lym batten status a shows the run", "[dobby notice] b: ended without landing; lym batten status b shows the run"
	const sketchA = "[dobby notice] a: the motif run landed and left its entry a Sketch, which runs only once promoted; lym board get a shows it"
	const sketchB = "[dobby notice] b: the motif run landed and left its entry a Sketch, which runs only once promoted; lym board get b shows it"
	tests := []struct {
		name string
		// batched is the dobby's beam.orch_wake_batched.
		batched string
		// failPosts is how many report posts fail before one succeeds.
		failPosts int
		// failAppends fails every append to the event record.
		failAppends bool
		// past builds each run once past Land; nil builds a landed run.
		past        func(slug string) RunView
		wantNotices []string
		wantMails   [][]string
		wantPosts   int
	}{
		{name: "WithTheKeyEmptyEachLandingPostsANoticeAtOnce", batched: "", wantNotices: []string{landedA, landedB}},
		{name: "AFailedPostIsListedByTheNextFlush", batched: "landing", failPosts: 1, wantMails: [][]string{{mailA, mailB}}, wantPosts: 2},
		{name: "ABatchedLandingWhoseAppendFailsPostsAtOnce", batched: "landing", failAppends: true, wantNotices: []string{landedA, landedB}},
		{name: "ARunEndedWithoutLandingPostsAtOnce", batched: "landing", past: reportRunUnlanded, wantNotices: []string{unlandedA, unlandedB}},
		{name: "AMotifRunsSketchLinePostsAtOnce", batched: "landing", past: reportRunLandedMotif, wantNotices: []string{sketchA, sketchB}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newReportHarness(t)
			h.batched, h.failPosts, h.failAppends = tt.batched, tt.failPosts, tt.failAppends
			past := tt.past
			if past == nil {
				past = reportRunLanded
			}

			h.landTwo(past)
			h.tickAfter(time.Hour)
			h.tick(false)
			h.tickAfter(time.Hour)

			if !slices.Equal(h.fake.notices, tt.wantNotices) {
				t.Errorf("notices = %q; want %q", h.fake.notices, tt.wantNotices)
			}
			if diff := cmp.Diff(tt.wantMails, h.mailLines()); diff != "" {
				t.Errorf("report mails mismatch (-want +got):\n%s", diff)
			}
			if h.posts != tt.wantPosts {
				t.Errorf("report posts = %d; want %d", h.posts, tt.wantPosts)
			}
		})
	}
}
