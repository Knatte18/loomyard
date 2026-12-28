// hook_test.go covers the hidden hook verb over the real claude engine's hook payloads and a fake strand client,
// and the cut of a reply to creel's line limit.

package slackcli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/testkit/promptrec"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// hookJSON renders fields as the JSON object Claude Code passes a hook on standard input.
func hookJSON(fields map[string]any) string {
	payload, err := json.Marshal(fields)
	if err != nil {
		panic(err)
	}
	return string(payload)
}

// promptInput returns the payload of a UserPromptSubmit hook.
func promptInput(prompt string) string {
	return hookJSON(map[string]any{"hook_event_name": "UserPromptSubmit", "prompt": prompt})
}

// stopInput returns the payload of a Stop hook.
func stopInput(reply string) string {
	return hookJSON(map[string]any{"hook_event_name": "Stop", "last_assistant_message": reply})
}

// transcriptMark stands for the session's transcript path in a payload, which the test replaces.
const transcriptMark = "TRANSCRIPT"

// transcribed adds the session's transcript path, and promptID when it is not empty, to the hook payload.
func transcribed(payload, promptID string) string {
	fields := map[string]any{}
	if err := json.Unmarshal([]byte(payload), &fields); err != nil {
		panic(err)
	}
	fields["transcript_path"] = transcriptMark
	if promptID != "" {
		fields["prompt_id"] = promptID
	}
	return hookJSON(fields)
}

// readEntry returns the creel log's entry of by reading the message id with subject from the hub's SLACK program.
func readEntry(id int64, by, subject string) creelengine.LogEntry {
	return creelengine.LogEntry{Event: "read", ID: id, By: by, From: "hub:SLACK", Subject: subject, At: fixedClock{}.Now()}
}

func TestHook(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		awayLine    = "operator is away since 2026-11-05 12:00 +00:00: ask nothing you may settle yourself"
		presentLine = "operator is present since 2026-11-05 12:00 +00:00"
		otherOrch   = "hub:other:orch"
	)
	remote, typed := promptrec.Remote, promptrec.Typed
	backNotice := []sentNotice{{receiver: "hub:orch", body: "[slack relay] " + presentLine}}
	question := readEntry(5, "hub:orch", "how is it going?")
	startsRelay := []string{"ensure", "await"}
	tests := []struct {
		name        string
		engine      string
		stdin       string
		strand      string
		outsidePane bool
		present     bool
		postErr     error
		clientErr   error
		buttons     []string
		// log is the hub's creel log, and answered the id of the last Slack message a reply answered.
		log      []creelengine.LogEntry
		answered int64
		// transcript is the session's transcript, and a row that sets it has remote control connected.
		// undecided is the prompt an earlier hook left for later.
		transcript string
		undecided  string
		// goal makes the orch's beam work towards an approved goal at full auto.
		goal bool
		// wantLine is the line handed to the session, empty for no output.
		wantLine string
		// wantAnswer holds fragments of the line handed to the session, for a row that sets no wantLine.
		wantAnswer  []string
		wantRefusal []string
		wantBack    bool
		// wantGone makes the operator, present before, away from the orch afterwards.
		wantGone bool
		// wantCalls lists the relay seams the hook reached.
		wantCalls     []string
		wantPosts     []sentPost
		wantAnswered  int64
		wantUndecided string
		wantNotices   []sentNotice
	}{
		{name: "PromptThroughRemoteControlKeepsTheAway", stdin: transcribed(promptInput("hello"), remote.PromptID),
			transcript: remote.Line, wantLine: awayLine},
		{name: "PromptTypedInARemoteControlledSessionEndsTheAway", stdin: transcribed(promptInput("hello"), typed.PromptID),
			transcript: remote.Line + typed.Line, wantLine: presentLine, wantBack: true},
		{name: "MessageTakenInDuringATurnMailStartedKeepsTheAway", stdin: transcribed(promptInput("hello"), promptrec.Mail.PromptID),
			transcript: promptrec.Mail.Line + promptrec.MailAPIRequest.Line, wantLine: awayLine},
		{name: "PromptNotInTheTranscriptYetIsLeftForLater", stdin: transcribed(promptInput("hello"), typed.PromptID),
			transcript: remote.Line, wantLine: awayLine, wantUndecided: typed.PromptID},
		{name: "PromptAfterAnUndecidedRemoteMessageKeepsTheAway", stdin: transcribed(promptInput("[creel] mail"), "p3"),
			transcript: remote.Line, undecided: remote.PromptID, wantLine: awayLine},
		{name: "PromptAfterAnUndecidedTypedLineEndsTheAway", stdin: transcribed(promptInput("[creel] mail"), "p3"),
			transcript: typed.Line, undecided: typed.PromptID, wantLine: presentLine, wantBack: true},
		{name: "PromptFromOutsideTheOrchsPaneLeavesTheUndecidedPrompt", stdin: transcribed(promptInput("[creel] mail"), "p3"),
			transcript: remote.Line, undecided: typed.PromptID, outsidePane: true, wantLine: awayLine, wantUndecided: typed.PromptID},
		{name: "StopFromOutsideTheOrchsPaneLeavesTheUndecidedPrompt", stdin: transcribed(stopInput("done"), ""),
			transcript: remote.Line, undecided: typed.PromptID, outsidePane: true, wantUndecided: typed.PromptID},
		{name: "StopOfARemoteMessagesTurnKeepsTheAway", stdin: transcribed(stopInput("done"), ""),
			transcript: remote.Line, undecided: remote.PromptID},
		{name: "StopOfATypedLinesTurnEndsTheAwayByMail", stdin: transcribed(stopInput("done"), ""),
			transcript: typed.Line, undecided: typed.PromptID, wantBack: true, wantNotices: backNotice},
		{name: "StopWithNoRecordOfThePromptEndsTheAwayByMail", stdin: transcribed(stopInput("done"), ""),
			transcript: remote.Line, undecided: typed.PromptID, wantBack: true, wantNotices: backNotice},
		{name: "PromptSlashCommandCarriesTheAwayLine", stdin: promptInput("/compact"), wantLine: awayLine},
		{name: "PromptOfMailCarriesTheAwayLine", stdin: promptInput("[creel] mail"), wantLine: awayLine},
		{name: "PromptOpeningLymPrefixCarriesTheAwayLine", stdin: promptInput("[lym] Your last turn ended on an API error. Carry on."), wantLine: awayLine},
		{name: "PromptOfARestartCarriesTheAwayLine", stdin: promptInput("[lym orch] Your session was resumed."), wantLine: awayLine},
		{name: "PromptOfALaunchCarriesTheAwayLine",
			stdin: promptInput("Read /run/prompt.md in full first; it is your complete, authoritative instructions."), wantLine: awayLine},
		{name: "PromptThatAlreadyStatesTheAwayGetsNoSecondLine", stdin: promptInput("[creel] read the role. The " + awayLine + ".")},
		{name: "PromptTaskNotificationCarriesTheAwayLine", stdin: promptInput("<task-notification>done</task-notification>"), wantLine: awayLine},
		{name: "PromptOfMailWhilePresentCarriesNothing", stdin: promptInput("[creel] mail"), present: true},
		{name: "PromptTypedWhilePresentCarriesNothing", stdin: promptInput("hello"), present: true},
		{name: "PromptOutsideAnOrchIsRefused", stdin: promptInput("hello"), strand: "hub:impl", wantRefusal: []string{"no orch's pane", "hub:impl"}},
		{name: "PromptTypedByTheOperatorEndsTheAway", stdin: promptInput("hello"), wantLine: presentLine, wantBack: true},
		{name: "PromptTypedAtABeamWithoutAGoalEndsTheAway", stdin: promptInput("hello"), strand: "hub:b:orch", wantLine: presentLine, wantBack: true},
		{name: "PromptTypedInAGoalProjectAtFullAutoKeepsTheAway", stdin: promptInput("hello"), strand: "hub:b:orch", goal: true, wantLine: awayLine},
		{name: "PromptAfterAnUndecidedTypedLineInAGoalProjectKeepsTheAway", stdin: transcribed(promptInput("[creel] mail"), "p3"), strand: "hub:b:orch",
			goal: true, transcript: typed.Line, undecided: typed.PromptID, wantLine: awayLine},
		{name: "StopOfATypedLinesTurnInAGoalProjectKeepsTheAway", stdin: transcribed(stopInput("done"), ""), strand: "hub:b:orch",
			goal: true, transcript: typed.Line, undecided: typed.PromptID},
		{name: "PromptFromOutsideTheOrchsPaneIsRefused", stdin: promptInput("hello"), outsidePane: true,
			wantRefusal: []string{"outside the pane", "hub:orch"}},
		{name: "AwayCommandTypedWhilePresentMakesThemAwayAndStartsTheRelay", stdin: promptInput("%lym away"), present: true, wantGone: true,
			wantAnswer: []string{"`%lym away`", "lym ran it", "you are away from hub:orch", awayLine}, wantCalls: startsRelay},
		{name: "AwayCommandThroughRemoteControlMakesThemAway", stdin: transcribed(promptInput("%lym away"), remote.PromptID),
			transcript: remote.Line, present: true, wantGone: true, wantAnswer: []string{"lym ran it", awayLine}, wantCalls: startsRelay},
		{name: "AwayCommandTypedWhileAwayKeepsTheAway", stdin: transcribed(promptInput(" %LYM Away "), typed.PromptID),
			transcript: remote.Line + typed.Line, wantAnswer: []string{"lym ran it", awayLine}, wantCalls: startsRelay},
		{name: "BackCommandEndsTheAway", stdin: promptInput("%lym back"), wantBack: true,
			wantAnswer: []string{"`%lym back`", "lym ran it", "you are present at hub:orch", presentLine}},
		{name: "StatusCommandKeepsTheAway", stdin: promptInput("%lym status"),
			wantAnswer: []string{"`%lym status`", "lym ran it", "you are away from hub:orch", "app id is unknown"}},
		{name: "UnknownCommandChangesNothingAndListsTheCommands", stdin: promptInput("%lym awya"),
			wantAnswer: []string{"lym ran nothing", "`%lym away`", "`%lym back`", "`%lym status`"}},
		{name: "CommandWithMoreWordsChangesNothing", stdin: promptInput("%lym back now"), wantAnswer: []string{"lym ran nothing"}},
		{name: "ApproveCommandIsAnsweredAsSlackOnly", stdin: promptInput("%lym approve osl"),
			wantAnswer: []string{"`%lym approve osl`", "lym ran nothing", "only in Slack"}},
		{name: "DeployCommandIsAnsweredAsSlackOnly", stdin: promptInput("%lym deploy 0123456789ab"),
			wantAnswer: []string{"`%lym deploy 0123456789ab`", "lym ran nothing", "only in Slack"}},
		{name: "CommandWithoutTheSignIsATypedLine", stdin: promptInput("lym away"), wantLine: presentLine, wantBack: true},
		{name: "SignLaterInASentenceIsATypedLine", stdin: promptInput("what does %lym away do?"), wantLine: presentLine, wantBack: true},
		{name: "InjectedCommandRunsNothing", stdin: promptInput(`[creel] inject #3 from "hub:impl": %lym back`), wantLine: awayLine},
		{name: "CommandFromOutsideTheOrchsPaneIsRefused", stdin: promptInput("%lym back"), outsidePane: true,
			wantRefusal: []string{"outside the pane", "hub:orch"}},
		{name: "StopForwardsTheTrimmedAnswerToTheOperatorsMessageMarked", stdin: stopInput(" done "),
			log: []creelengine.LogEntry{question}, wantPosts: []sentPost{{"hub:SLACK", "done", true}}, wantAnswered: 5},
		{name: "StopOfATurnOtherMailStartedForwardsNothing", stdin: stopInput("done"),
			log: []creelengine.LogEntry{{Event: "read", ID: 6, By: "hub:orch", From: "hub:LOOM", Subject: "a run stopped", At: fixedClock{}.Now()}}},
		{name: "StopAfterTheOperatorsMessageWasAnsweredForwardsNothing", stdin: stopInput("done"),
			log: []creelengine.LogEntry{question}, answered: 5, wantAnswered: 5},
		{name: "StopAfterANoticeOfTheRelayForwardsNothing", stdin: stopInput("done"),
			log: []creelengine.LogEntry{readEntry(7, "hub:orch", "[slack relay] "+awayLine)}},
		{name: "StopAfterAnotherOrchReadItsMessageForwardsNothing", stdin: stopInput("done"),
			log: []creelengine.LogEntry{readEntry(8, otherOrch, "how is it going?")}},
		{name: "StopWhileTheOrchsButtonIsOffSendsNothingEvenWithAnotherOrchsButtonOn", stdin: stopInput("done"),
			log: []creelengine.LogEntry{question}, buttons: []string{otherOrch}},
		{name: "StopOfABeamOrchWhoseOwnButtonIsOnForwardsToTheSlackProgram", stdin: stopInput("done"), strand: "hub:b:orch",
			log: []creelengine.LogEntry{readEntry(9, "hub:b:orch", "and here?")}, buttons: []string{"hub:b:orch"},
			wantPosts: []sentPost{{"hub:SLACK", "done", true}}, wantAnswered: 9},
		{name: "StopWithNoReplyPostsNothingAndTakesTheMessage", stdin: stopInput("  "), log: []creelengine.LogEntry{question}, wantAnswered: 5},
		{name: "StopWhilePresentDoesNothing", stdin: stopInput("done"), present: true, log: []creelengine.LogEntry{question}},
		{name: "StopOutsideAnOrchIsRefused", stdin: stopInput("done"), strand: "hub:impl", wantRefusal: []string{"no orch's pane", "hub:impl"}},
		{name: "StopWhoseStrandClientCannotBeBuiltIsRefused", stdin: stopInput("done"),
			clientErr: errors.New("creel is down"), wantRefusal: []string{"creel is down"}},
		{name: "StopWhosePostFailsIsRefusedNamingTheReceiverAndTakesTheMessage", stdin: stopInput("done"),
			log: []creelengine.LogEntry{question}, postErr: errors.New("creel refused"),
			wantRefusal: []string{"hub:SLACK", "creel refused"}, wantPosts: []sentPost{{"hub:SLACK", "done", true}}, wantAnswered: 5},
		{name: "SubagentPromptDoesNothing",
			stdin: hookJSON(map[string]any{"hook_event_name": "UserPromptSubmit", "prompt": "hello", "agent_id": "a1"})},
		{name: "SubagentStopForwardsNothing", log: []creelengine.LogEntry{question},
			stdin: hookJSON(map[string]any{"hook_event_name": "Stop", "last_assistant_message": "done", "agent_id": "a1"})},
		{name: "OtherEventDoesNothing", stdin: hookJSON(map[string]any{"hook_event_name": "PostToolUse"})},
		{name: "PayloadThatIsNoJSONObjectIsRefused", stdin: "not json", wantRefusal: []string{"parse hook input"}},
		{name: "UnknownEngineIsRefusedNamingTheRegisteredOnes", engine: "nosuch", stdin: promptInput("hello"),
			wantRefusal: []string{`"nosuch"`, "claude"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t, nil)
			if tt.strand != "" {
				h.strand = tt.strand
			}
			h.goalKeepsAway = tt.goal
			wantAway := []string{otherOrch}
			if !tt.present {
				h.storeAway(h.strand)
				if !tt.wantBack {
					wantAway = append([]string{h.strand}, wantAway...)
				}
			}
			if tt.wantGone {
				wantAway = append([]string{h.strand}, wantAway...)
			}
			h.storeAway(otherOrch)
			if tt.answered != 0 {
				if err := h.geom.Away.MarkAnswered(h.strand, tt.answered); err != nil {
					t.Fatalf("MarkAnswered = %v", err)
				}
			}
			if tt.undecided != "" {
				if err := h.geom.Away.MarkUndecided(h.strand, tt.undecided, fixedClock{}.Now()); err != nil {
					t.Fatalf("MarkUndecided = %v", err)
				}
			}
			stdin := tt.stdin
			if tt.transcript != "" {
				path := filepath.Join(h.dir, "session.jsonl")
				if err := os.WriteFile(path, []byte(tt.transcript), 0o644); err != nil {
					t.Fatalf("write the transcript: %v", err)
				}
				stdin = strings.Replace(stdin, transcriptMark, path, 1)
				h.env = map[string]string{"CLAUDE_CODE_BRIDGE_SESSION_ID": "cse_01"}
			}
			buttons := tt.buttons
			if buttons == nil {
				buttons = []string{"hub:orch"}
			}
			h.storeForwarding(buttons...)
			h.client.log = tt.log
			// The harness's own caller sits in no pane.
			if !tt.outsidePane {
				h.caller = paneIn(h.strand)
			}
			h.client.postErr, h.clientErr = tt.postErr, tt.clientErr
			engine := tt.engine
			if engine == "" {
				engine = "claude"
			}

			code, out := h.runRaw(stdin, "hook", engine)

			if tt.wantRefusal != nil {
				if code != 1 {
					t.Errorf("hook = exit %d; want 1", code)
				}
				for _, want := range tt.wantRefusal {
					if !strings.Contains(out, want) {
						t.Errorf("hook printed %q; want it to name %q", out, want)
					}
				}
			} else if tt.wantAnswer != nil {
				if code != 0 {
					t.Errorf("hook = exit %d; want 0", code)
				}
				for _, want := range append([]string{`"additionalContext"`}, tt.wantAnswer...) {
					if !strings.Contains(out, want) {
						t.Errorf("hook printed %q; want it to hold %q", out, want)
					}
				}
			} else {
				want := ""
				if tt.wantLine != "" {
					want = `{"hookSpecificOutput":{"hookEventName":"UserPromptSubmit","additionalContext":"` + tt.wantLine + `"}}`
				}
				if code != 0 || strings.TrimSpace(out) != want {
					t.Errorf("hook = exit %d, %q; want exit 0 and %q", code, out, want)
				}
			}
			if diff := cmp.Diff(wantAway, h.awayOrchs()); diff != "" {
				t.Errorf("orchs the operator is away from mismatch (-want +got):\n%s", diff)
			}
			away, err := h.geom.Away.Read(h.strand)
			if err != nil || away.Answered != tt.wantAnswered || away.Undecided != tt.wantUndecided {
				t.Errorf("answered message and undecided prompt = %d, %q, %v; want %d, %q",
					away.Answered, away.Undecided, err, tt.wantAnswered, tt.wantUndecided)
			}
			if diff := cmp.Diff(tt.wantCalls, h.calls, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("seam calls mismatch (-want +got):\n%s", diff)
			}
			// A change at a prompt reaches the orch with the prompt itself, so only a turn end mails one.
			if diff := cmp.Diff(tt.wantNotices, h.notices, cmp.AllowUnexported(sentNotice{}), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("notices mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantPosts, h.client.posts, cmp.AllowUnexported(sentPost{}), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("posts mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestFitReply(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	cut := replyLimit - len(replyCutNote)
	// The two-byte rune starts at cut-1, so the byte at cut is its continuation and the cut falls back to cut-1.
	multiByte := strings.Repeat("a", cut-1) + "é" + strings.Repeat("a", replyLimit)
	tests := []struct {
		name  string
		reply string
		want  string
	}{
		{"ShortReplyIsReturnedWhole", "hello", "hello"},
		{"ReplyAtTheLimitIsReturnedWhole", strings.Repeat("a", replyLimit), strings.Repeat("a", replyLimit)},
		{"LongASCIIReplyIsCutToTheLimitWithTheNote", strings.Repeat("a", replyLimit+1), strings.Repeat("a", cut) + replyCutNote},
		{"CutInsideARuneFallsBackToItsStart", multiByte, strings.Repeat("a", cut-1) + replyCutNote},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := fitReply(tt.reply)
			if got != tt.want {
				t.Errorf("fitReply(%d bytes) = %d bytes ending %q; want %d bytes", len(tt.reply), len(got), got[max(0, len(got)-20):], len(tt.want))
			}
			if !utf8.ValidString(got) || len(got) > replyLimit {
				t.Errorf("fitReply(%d bytes) = %d bytes, valid UTF-8 %v; want valid UTF-8 within %d bytes", len(tt.reply), len(got), utf8.ValidString(got), replyLimit)
			}
		})
	}
}
