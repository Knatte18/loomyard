// deploycommand_test.go covers the operator's `%lym deploy` over a real hub, whose deploy script never runs.

package slackengine_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/slackdeploy"
	"github.com/Knatte18/loomyard/internal/slackengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// deployRow is one answer to `%lym deploy` and what is written after it.
type deployRow struct {
	name string
	// user writes text once the first answer stands, at seconds after that answer, and repeats it a second later.
	// An empty text is the confirmation of the commit the answer named.
	user    string
	text    string
	seconds int
	// handledAfter is how long after the answer the relay reads the text.
	handledAfter time.Duration
	// landing lands a commit between the answer and the text.
	landing bool
	// unconfigured reports that the hub has no deploy script yet.
	unconfigured bool
	// released reports that the text releases the deploy.
	released bool
	// wantAnswer is a fragment of the first answer to text, empty for none.
	wantAnswer string
	// namesOffered reports that wantAnswer goes on with the commit the first answer named.
	namesOffered bool
}

// deployHub is the real hub the deploy rows share.
type deployHub struct {
	hub     *hubforge.Hub
	deploys slackengine.Deploys
	branch  string
}

// actions returns the actions on the hub's board.
func (d deployHub) actions(t *testing.T) []boardengine.Task {
	t.Helper()
	tasks, err := boardengine.ReadTasks(fabriclayout.BoardDir(d.hub.Path))
	if err != nil {
		t.Fatalf("ReadTasks = %v", err)
	}
	var actions []boardengine.Task
	for _, task := range tasks {
		if task.Kind == boardengine.KindAction {
			actions = append(actions, task)
		}
	}
	return actions
}

// run asks for a deploy, writes what tt says after the answer, and checks the answers and the board.
func (d deployHub) run(t *testing.T, tt deployRow) {
	t.Helper()
	h := newHarness(t)
	h.startAt("100.000000")
	seams := h.hub.hub()
	seams.Deploys = d.deploys
	h.in = slackengine.NewInbound(h.geom, h.mailbox, h.slack, seams, h.clock, h.keeper)
	tip := gitkit.RevParse(t, d.hub.CodeBare, d.branch)
	short := tip[:12]
	confirm := "%lym deploy " + short

	h.say("1759999990.000001", "%lym deploy")
	h.mustReadC1()
	wantOffer := []string{"installed now: unknown", "would deploy: " + short, "`" + confirm + "`"}
	if tt.unconfigured {
		wantOffer = []string{"nothing was deployed", "this hub has no deploy script", "action.scripts"}
	}
	offers := h.slack.texts()
	if len(offers) != 1 {
		t.Fatalf("answers = %q; want exactly one", offers)
	}
	for _, fragment := range wantOffer {
		if !strings.Contains(offers[0], fragment) {
			t.Errorf("answer = %q; want it to contain %q", offers[0], fragment)
		}
	}

	h.clock.Advance(tt.handledAfter)
	wantAnswer := tt.wantAnswer
	if tt.namesOffered {
		wantAnswer += short
	}
	if tt.landing {
		landed := gitkit.CommitOnBare(t, d.hub.CodeBare, d.branch, "landed.txt", "1\n", "A landing")
		wantAnswer += landed[:12]
	}
	text := tt.text
	if text == "" {
		text = confirm
	}
	for repeat := range 2 {
		h.slack.add(testChannel, slackengine.Message{TS: fmt.Sprintf("%d.000001", 1760000000+tt.seconds+repeat), User: tt.user, Text: text})
		h.mustReadC1()
	}
	answers := h.slack.texts()[1:]
	if wantAnswer == "" && len(answers) != 0 || wantAnswer != "" && (len(answers) != 2 || !strings.Contains(answers[0], wantAnswer)) {
		t.Errorf("answers = %q; want the first to contain %q", answers, wantAnswer)
	}

	actions := d.actions(t)
	if !tt.released {
		if len(actions) != 0 {
			t.Errorf("actions = %+v; want none released", actions)
		}
		return
	}
	if len(actions) != 1 || actions[0].Status != nil || actions[0].OperatorRelease != "ship" || actions[0].OperatorReleaseCommit != tip {
		t.Fatalf("actions = %+v; want one released by the operator for %s", actions, tip)
	}
	if name := actions[0].Handle + " `" + actions[0].Slug + "`"; !strings.Contains(answers[0], name) {
		t.Errorf("answer = %q; want it to name the action %s", answers[0], name)
	}
	d.wantResult(t, h, actions[0].Slug, tip)
}

// wantResult runs the released action slug to done at commit, as its run does.
// It checks that its result is posted once, when it has ended.
func (d deployHub) wantResult(t *testing.T, h *harness, slug, commit string) {
	t.Helper()
	report := func() {
		t.Helper()
		if err := h.in.ReportDeploys(context.Background()); err != nil {
			t.Fatalf("ReportDeploys = %v", err)
		}
	}
	board, err := boardengine.OpenHub(d.hub.Path)
	if err != nil {
		t.Fatalf("OpenHub = %v", err)
	}
	before := len(h.slack.texts())
	report()
	if _, started, err := board.StartNextAction("r1", "m"); err != nil || !started {
		t.Fatalf("StartNextAction = %v, %v; want the released action started", started, err)
	}
	report()
	if settled, err := board.SettleAction(slug, "r1", boardengine.ActionOutcome{Status: boardengine.StatusDone, Commit: commit}); err != nil || !settled {
		t.Fatalf("SettleAction = %v, %v; want the action settled", settled, err)
	}
	report()
	report()
	results, notices := h.slack.texts()[before:], h.relayNotices()
	want := fmt.Sprintf("the deploy `%s` is done at the commit %s", slug, commit)
	if len(results) != 1 || results[0] != want {
		t.Errorf("results = %q; want %q once", results, want)
	}
	if len(notices) != 1 || !strings.Contains(notices[0], "nothing is asked of you") {
		t.Errorf("notices = %q; want one that asks for nothing", notices)
	}
}

func TestDeployIsReleasedOnceAndOnlyByTheOperatorsConfirmationOfTheLastAnswer(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	hub := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	d := deployHub{hub: hub, deploys: slackdeploy.New(hub.Location), branch: gitkit.CurrentBranch(t, hub.PrimeWorktree())}
	// The rows share the hub and its board, so they run in turn, and only the last releases anything.
	run := func(tt deployRow) {
		t.Run(tt.name, func(t *testing.T) { d.run(t, tt) })
	}
	run(deployRow{name: "NoDeployScript", user: testOperator, seconds: 60, unconfigured: true, wantAnswer: "no answer waits"})
	hubforge.SeedBoltConfig(t, hub, map[string]string{"action": "scripts:\n  ship:\n    command: exit 1\n    operator_release: true\n    replaces_lym: true\n"})
	for _, tt := range []deployRow{
		{name: "AskedAgainAndNotConfirmed", user: testOperator, text: "%lym deploy", seconds: 60, wantAnswer: "nothing is deployed yet"},
		{name: "AnotherCommit", user: testOperator, text: "%lym deploy fedcba987654", seconds: 60, wantAnswer: "the last answer named ", namesOffered: true},
		{name: "WrittenTooLate", user: testOperator, seconds: 901, wantAnswer: "more than 15 minutes"},
		{name: "ReadTooLate", user: testOperator, seconds: 60, handledAfter: 16 * time.Minute, wantAnswer: "more than 15 minutes"},
		{name: "WrittenBeforeTheAnswer", user: testOperator, seconds: -5, wantAnswer: "written before the answer"},
		{name: "AnotherSlackUser", user: "U2", seconds: 60},
		{name: "ACommitLandedSince", user: testOperator, seconds: 60, landing: true, wantAnswer: "the newest commit is now "},
		{name: "ConfirmedInTime", user: testOperator, seconds: 60, released: true, wantAnswer: "released the deploy of ", namesOffered: true},
	} {
		run(tt)
	}
}
