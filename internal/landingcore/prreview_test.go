// prreview_test.go checks the pull-request review and landing choices over made-up facts.

package landingcore_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/landingcore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// assertNames fails when text lacks one of names, or is non-empty with none wanted.
func assertNames(t *testing.T, text string, names []string) {
	t.Helper()
	if len(names) == 0 && text != "" {
		t.Errorf("reason = %q; want none", text)
	}
	for _, name := range names {
		if !strings.Contains(text, name) {
			t.Errorf("reason = %q; want it to name %q", text, name)
		}
	}
}

func TestJudgePR(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	type facts = landingcore.PRFacts
	type status = landingcore.PRStatus
	open := status{State: landingcore.PROpen, HeadSHA: "g"}
	approved := status{State: landingcore.PROpen, HeadSHA: "g", Approved: true}
	merged := status{State: landingcore.PRMerged, HeadSHA: "g"}
	closed := status{State: landingcore.PRClosed}
	ahead := status{State: landingcore.PROpen, HeadSHA: "x"}
	tests := []struct {
		name    string
		facts   facts
		verdict landingcore.PRVerdict
		stop    bool
		names   []string
	}{
		{"merged reads the lacked commits", facts{Status: merged}, landingcore.PRReadLackedCommits, true, nil},
		{"merged without commits halts", facts{Status: merged, CommitsRead: true, Commits: "c1", Slug: "task"}, landingcore.PRHalt, true, []string{"c1", "lym batten cancel task"}},
		{"merged at another head halts", facts{Status: merged, CommitsRead: true, GatedHead: "h"}, landingcore.PRHalt, true, []string{"lym loom goto Finalize"}},
		{"merged over a dirty tree halts", facts{Status: merged, CommitsRead: true, DirtyList: "f.go"}, landingcore.PRHalt, true, []string{"f.go", "lym loom resume"}},
		{"merged is done", facts{Status: merged, CommitsRead: true}, landingcore.PRDone, true, nil},
		{"closed after an ended review is done", facts{Status: closed, ReviewEnded: true}, landingcore.PRDone, true, nil},
		{"closed, ended and dirty halts", facts{Status: closed, ReviewEnded: true, DirtyList: "f.go"}, landingcore.PRHalt, true, []string{"f.go"}},
		{"closed under continue ends the review", facts{Status: closed, Continue: true}, landingcore.PREndReview, true, nil},
		{"closed under continue waits for the gated head", facts{Status: closed, Continue: true, Head: "h"}, landingcore.PRWaitOn, false, nil},
		{"closed halts", facts{Status: closed, Slug: "task"}, landingcore.PRHalt, false, []string{"lym loom resume", "lym batten cancel task"}},
		{"open after an ended review is done", facts{Status: open, ReviewEnded: true}, landingcore.PRDone, true, nil},
		{"open, ended and dirty halts", facts{Status: open, ReviewEnded: true, DirtyList: "f.go"}, landingcore.PRHalt, true, []string{"f.go"}},
		{"another head is read for hand commits", facts{Status: ahead}, landingcore.PRReadForeignCommits, false, nil},
		{"a hand commit halts", facts{Status: ahead, CommitsRead: true, Commits: "c1", TaskBranch: "tb"}, landingcore.PRHalt, false, []string{"branch tb", "c1", "lym loom resume"}},
		{"an unreadable head halts", facts{Status: ahead, CommitsRead: true, CommitsError: errors.New("gone")}, landingcore.PRHalt, false, []string{"gone"}},
		{"an older head waits", facts{Status: ahead, CommitsRead: true}, landingcore.PRWaitOn, false, nil},
		{"the foreign question asks nothing else", facts{ForeignOnly: true, Status: open, ReviewEnded: true, DirtyList: "f.go"}, landingcore.PRWaitOn, false, nil},
		{"stale text holds an approval", facts{Status: approved, StaleText: true}, landingcore.PRWaitOn, false, nil},
		{"continue ends the review", facts{Status: open, Continue: true}, landingcore.PREndReview, true, nil},
		{"continue waits on a dirty tree", facts{Status: open, Continue: true, DirtyList: "f.go"}, landingcore.PRWaitOn, false, nil},
		{"approval is done", facts{Status: approved}, landingcore.PRDone, true, nil},
		{"requested changes wait", facts{Status: status{State: landingcore.PROpen, HeadSHA: "g", Approved: true, ChangesRequested: true}}, landingcore.PRWaitOn, false, nil},
		{"open waits", facts{Status: open}, landingcore.PRWaitOn, false, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := tt.facts
			if f.GatedHead == "" {
				f.GatedHead = "g"
			}
			if f.Head == "" {
				f.Head = "g"
			}
			got := landingcore.JudgePR(f)
			if got.Verdict != tt.verdict || got.StopSession != tt.stop {
				t.Errorf("JudgePR = %+v; want verdict %d, stop %v", got, tt.verdict, tt.stop)
			}
			assertNames(t, got.Reason, tt.names)
		})
	}
}

func TestPRWake(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	type facts = landingcore.PRWakeFacts
	type answer = landingcore.PRWakeAnswer
	now := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	fresh := now.Add(-time.Second)
	poll := func(f facts) facts {
		f.Ask, f.Now, f.PollInterval = landingcore.PRAskPoll, now, time.Minute
		return f
	}
	wait := func(current time.Duration, moved bool) facts {
		return facts{Ask: landingcore.PRAskNextWait, Current: current, Moved: moved, Floor: time.Second, Ceiling: time.Minute}
	}
	after := func(state landingcore.PRState, f facts) facts {
		f.Ask, f.GateDue, f.Polled, f.State = landingcore.PRAskAfterPoll, true, true, state
		return f
	}
	gate := func(f facts) facts {
		f.Ask, f.Head, f.Number = landingcore.PRAskGate, "h", 7
		if f.HeadAfter == "" {
			f.HeadAfter = "h"
		}
		return f
	}
	tests := []struct {
		name         string
		facts        facts
		want         answer
		reason, mail []string
	}{
		{"a new clean head is due", facts{Head: "h", GatedHead: "g"}, answer{GateDue: true}, nil, nil},
		{"a dirty head is not due", facts{Head: "h", Dirty: true}, answer{}, nil, nil},
		{"a mailed head is not due", facts{Head: "h", MailedHead: "h"}, answer{}, nil, nil},

		{"the first poll reads", poll(facts{}), answer{Poll: landingcore.PRPollRead}, nil, nil},
		{"a fresh entry status is taken", poll(facts{LastPoll: fresh, Pending: true, Force: true}), answer{Poll: landingcore.PRPollPending}, nil, nil},
		{"a recent poll is skipped", poll(facts{LastPoll: fresh}), answer{Poll: landingcore.PRPollSkip}, nil, nil},
		{"a due gate forces a read", poll(facts{LastPoll: fresh, Force: true}), answer{Poll: landingcore.PRPollRead}, nil, nil},
		{"a new continue flag forces a read", poll(facts{LastPoll: fresh, Continue: true}), answer{Poll: landingcore.PRPollRead}, nil, nil},
		{"a seen continue flag does not", poll(facts{LastPoll: fresh, Continue: true, ContinueSeen: true}), answer{Poll: landingcore.PRPollSkip}, nil, nil},

		{"open with a session gates and mails", after(landingcore.PROpen, facts{KeepsSession: true}), answer{CheckForeign: true, Gate: true, Mailable: true}, nil, nil},
		{"merged is not gated", after(landingcore.PRMerged, facts{}), answer{}, nil, nil},
		{"closed without continue mails nothing", after(landingcore.PRClosed, facts{KeepsSession: true}), answer{Gate: true}, nil, nil},
		{"an ended review mails nothing", after(landingcore.PROpen, facts{KeepsSession: true, ReviewEnded: true}), answer{Gate: true}, nil, nil},
		{"no status gates nothing", facts{Ask: landingcore.PRAskAfterPoll, GateDue: true}, answer{}, nil, nil},

		{"a transient failure warns", facts{Ask: landingcore.PRAskPollFailure, Transient: true}, answer{Failure: landingcore.PRFailureWarn}, nil, nil},
		{"and warns once", facts{Ask: landingcore.PRAskPollFailure, Transient: true, Warned: true}, answer{Failure: landingcore.PRFailureQuiet}, nil, nil},
		{"a token failure ends the call", facts{Ask: landingcore.PRAskPollFailure, Transient: true, TokenFailure: true}, answer{Failure: landingcore.PRFailureEnd}, nil, nil},
		{"another failure ends the call", facts{Ask: landingcore.PRAskPollFailure}, answer{Failure: landingcore.PRFailureEnd}, nil, nil},

		{"the wait starts at the floor", wait(0, false), answer{Wait: time.Second}, nil, nil},
		{"the wait doubles", wait(4*time.Second, false), answer{Wait: 8 * time.Second}, nil, nil},
		{"the wait stops at the ceiling", wait(50*time.Second, false), answer{Wait: time.Minute}, nil, nil},
		{"a moved head returns to the floor", wait(50*time.Second, true), answer{Wait: time.Second}, nil, nil},

		{"a moved head discards", gate(facts{HeadAfter: "i"}), answer{GateStep: landingcore.PRGateDiscard}, nil, nil},
		{"a dirtied tree discards", gate(facts{Dirty: true, Halting: true}), answer{GateStep: landingcore.PRGateDiscard}, nil, nil},
		{"an unjudged result halts as given", gate(facts{Halting: true, GateReason: "crash"}), answer{GateStep: landingcore.PRGateHalt}, []string{"crash"}, nil},
		{"a pass pushes", gate(facts{}), answer{GateStep: landingcore.PRGatePass}, nil, nil},
		{"a mailed refusal waits", gate(facts{GateReason: "red", MailedHead: "h"}), answer{GateStep: landingcore.PRGateMailed}, nil, nil},
		{"an unmailable refusal halts", gate(facts{GateReason: "red"}), answer{GateStep: landingcore.PRGateHalt}, []string{"#7", "red", "lym loom resume"}, nil},
		{"a refusal is mailed", gate(facts{GateReason: "red", Mailable: true}), answer{GateStep: landingcore.PRGateMail}, nil, []string{"red", "lym loom pr-continue"}},
		{"a failed post halts", gate(facts{GateReason: "red", Mailable: true, MailTried: true}), answer{GateStep: landingcore.PRGateHalt}, []string{"lym loom resume"}, nil},
		{"a posted refusal is recorded", gate(facts{GateReason: "red", Mailable: true, MailTried: true, MailPosted: true}), answer{GateStep: landingcore.PRGateRecordMailed}, nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := landingcore.PRWake(tt.facts)
			assertNames(t, got.Reason, tt.reason)
			assertNames(t, got.Mail, tt.mail)
			got.Reason, got.Mail = "", ""
			if got != tt.want {
				t.Errorf("PRWake = %+v; want %+v", got, tt.want)
			}
		})
	}
}

func TestNextPROpenStep(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	type facts = landingcore.PROpenFacts
	open := landingcore.PRStatus{State: landingcore.PROpen}
	draft := landingcore.PRStatus{State: landingcore.PROpen, Draft: true}
	closed := landingcore.PRStatus{State: landingcore.PRClosed}
	tests := []struct {
		name  string
		facts facts
		want  landingcore.PROpenStep
	}{
		{"unreadable mode halts", facts{ModeUnreadable: true}, landingcore.PROpenHaltMode},
		{"then the resolver", facts{}, landingcore.PROpenResolve},
		{"its halt halts", facts{Last: landingcore.PROpenResolve, ResolverHalt: true}, landingcore.PROpenHaltResolver},
		{"not open closes the record", facts{Last: landingcore.PROpenResolve}, landingcore.PROpenCloseRecorded},
		{"merge at once is done", facts{Last: landingcore.PROpenResolve, Open: true, MergeAtOnce: true}, landingcore.PROpenDone},
		{"otherwise it opens", facts{Last: landingcore.PROpenResolve, Open: true}, landingcore.PROpenOpen},
		{"no record to close", facts{Last: landingcore.PROpenCloseRecorded}, landingcore.PROpenDone},
		{"a record is read", facts{Last: landingcore.PROpenCloseRecorded, Found: true}, landingcore.PROpenReadToClose},
		{"an open one is closed", facts{Last: landingcore.PROpenReadToClose, Status: open}, landingcore.PROpenClose},
		{"a closed one is dropped", facts{Last: landingcore.PROpenReadToClose, Status: closed}, landingcore.PROpenDropRecord},

		{"a head past an ended review is gated", facts{Last: landingcore.PROpenHold, Found: true, ReviewEnded: true, Head: "h"}, landingcore.PROpenGate},
		{"no record pushes", facts{Last: landingcore.PROpenHold}, landingcore.PROpenPush},
		{"a review under way waits to push", facts{Last: landingcore.PROpenHold, Found: true}, landingcore.PROpenClient},
		{"an unjudged gate halts", facts{Last: landingcore.PROpenGate, GateHalting: true, GateRefused: true}, landingcore.PROpenHaltGate},
		{"a refusal halts", facts{Last: landingcore.PROpenGate, GateRefused: true}, landingcore.PROpenHaltRefused},
		{"a pass pushes", facts{Last: landingcore.PROpenGate}, landingcore.PROpenPush},
		{"an ended review at its head waits", facts{Last: landingcore.PROpenClient, Found: true, ReviewEnded: true}, landingcore.PROpenWaitEnded},
		{"a passed one is dropped", facts{Last: landingcore.PROpenClient, Found: true, ReviewEnded: true, Head: "h"}, landingcore.PROpenDropEnded},
		{"then the text is built", facts{Last: landingcore.PROpenClient}, landingcore.PROpenText},
		{"a record is read back", facts{Last: landingcore.PROpenText, Found: true}, landingcore.PROpenReadStatus},
		{"none is found or opened", facts{Last: landingcore.PROpenText}, landingcore.PROpenFindOrOpen},
		{"an open one is judged first", facts{Last: landingcore.PROpenReadStatus, Status: open}, landingcore.PROpenJudgeForeign},
		{"the gated head is pushed", facts{Last: landingcore.PROpenJudgeForeign, Status: open}, landingcore.PROpenPushFound},
		{"an ungated head is not", facts{Last: landingcore.PROpenJudgeForeign, Status: open, Head: "h", GatedHead: "g"}, landingcore.PROpenEdit},
		{"a draft is readied", facts{Last: landingcore.PROpenPushFound, Status: draft}, landingcore.PROpenMarkReady},
		{"then edited", facts{Last: landingcore.PROpenMarkReady, Status: draft}, landingcore.PROpenEdit},
		{"closed under continue gets a session", facts{Last: landingcore.PROpenPushFound, Status: closed, Continue: true}, landingcore.PROpenSessionClosed},
		{"closed otherwise only waits", facts{Last: landingcore.PROpenPushFound, Status: closed}, landingcore.PROpenWaitClosed},
		{"a found one is edited", facts{Last: landingcore.PROpenFindOrOpen, FoundOpen: true}, landingcore.PROpenEdit},
		{"a new one is recorded", facts{Last: landingcore.PROpenFindOrOpen}, landingcore.PROpenRecord},

		{"an unbuilt text warns", facts{Last: landingcore.PROpenSync, TextFailed: true}, landingcore.PROpenSyncWarnText},
		{"and warns once", facts{Last: landingcore.PROpenSync, TextFailed: true, TextWarned: true}, landingcore.PROpenSyncUnbuilt},
		{"a current text stays", facts{Last: landingcore.PROpenSync, TextCurrent: true}, landingcore.PROpenSyncCurrent},
		{"a stale one is set", facts{Last: landingcore.PROpenSync}, landingcore.PROpenSyncEdit},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := landingcore.NextPROpenStep(tt.facts); got != tt.want {
				t.Errorf("NextPROpenStep(%+v) = %d; want %d", tt.facts, got, tt.want)
			}
		})
	}
}

func TestNextPRSessionStep(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	type facts = landingcore.PRSessionFacts
	tests := []struct {
		name  string
		facts facts
		want  landingcore.PRSessionStep
	}{
		{"a strand is read", facts{Strand: true}, landingcore.PRSessionReadRecorded},
		{"nothing recorded starts", facts{}, landingcore.PRSessionStart},
		{"a live strand is reused", facts{Last: landingcore.PRSessionReadRecorded, Live: true}, landingcore.PRSessionReuse},
		{"a recorded session resumes", facts{Last: landingcore.PRSessionReadRecorded, SessionID: true}, landingcore.PRSessionResume},
		{"a transient start errs", facts{Last: landingcore.PRSessionStartFailed, Transient: true}, landingcore.PRSessionError},
		{"another halts", facts{Last: landingcore.PRSessionStartFailed}, landingcore.PRSessionHalt},
		{"a verdict stops", facts{Last: landingcore.PRSessionCallEnd}, landingcore.PRSessionStop},
		{"a cancel leaves", facts{Last: landingcore.PRSessionCallEnd, Cancelled: true}, landingcore.PRSessionLeave},
		{"a transient end leaves", facts{Last: landingcore.PRSessionCallEnd, Transient: true}, landingcore.PRSessionLeave},
		{"no kept session waits", facts{Last: landingcore.PRSessionCheck}, landingcore.PRSessionWaitOn},
		{"a kept one is read", facts{Last: landingcore.PRSessionCheck, Keeps: true}, landingcore.PRSessionReadKept},
		{"a failed read warns", facts{Last: landingcore.PRSessionReadKept, ReadFailed: true}, landingcore.PRSessionWarnUnread},
		{"and warns once", facts{Last: landingcore.PRSessionReadKept, ReadFailed: true, Warned: true}, landingcore.PRSessionWaitOn},
		{"a live one waits", facts{Last: landingcore.PRSessionReadKept, Live: true}, landingcore.PRSessionWaitOn},
		{"an ended one halts", facts{Last: landingcore.PRSessionReadKept}, landingcore.PRSessionHaltEnded},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := landingcore.NextPRSessionStep(tt.facts); got != tt.want {
				t.Errorf("NextPRSessionStep(%+v) = %d; want %d", tt.facts, got, tt.want)
			}
		})
	}
}

func TestPRLanding(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	type facts = landingcore.PRLandingFacts
	type answer = landingcore.PRLandingAnswer
	step := func(s landingcore.PRLandingStep) answer { return answer{Step: s} }
	open := landingcore.PRStatus{State: landingcore.PROpen}
	closed := landingcore.PRStatus{State: landingcore.PRClosed}
	merged := landingcore.PRStatus{State: landingcore.PRMerged, HeadSHA: "m"}
	mode := func(m string) facts {
		return facts{Last: landingcore.PRNeedReadMode, Mode: m, TrailMode: "trail", ReviewMode: "review"}
	}
	tests := []struct {
		name  string
		facts facts
		want  answer
		names []string
	}{
		{"no mode read needs nothing", facts{}, step(landingcore.PRNeedNo), nil},
		{"the record is read first", facts{ModeWired: true}, step(landingcore.PRNeedReadRecord), nil},
		{"a record needs GitHub", facts{Last: landingcore.PRNeedReadRecord, Found: true}, step(landingcore.PRNeedYes), nil},
		{"then the beam record", facts{Last: landingcore.PRNeedReadRecord, BeamWired: true}, step(landingcore.PRNeedReadBeam), nil},
		{"a recorded beam needs GitHub", facts{Last: landingcore.PRNeedReadBeam, Recorded: true}, step(landingcore.PRNeedYes), nil},
		{"trail needs GitHub", mode("trail"), step(landingcore.PRNeedYes), nil},
		{"review asks the resolver", mode("review"), step(landingcore.PRNeedResolve), nil},
		{"off needs nothing", mode("off"), step(landingcore.PRNeedNo), nil},
		{"the resolver's yes needs GitHub", facts{Last: landingcore.PRNeedResolve, Open: true}, step(landingcore.PRNeedYes), nil},

		{"no mode lands locally", facts{Last: landingcore.PRLandStart}, step(landingcore.PRLandSettle), nil},
		{"a mode is read", facts{Last: landingcore.PRLandStart, ModeWired: true}, step(landingcore.PRLandReads), nil},
		{"a beam with none reads the run's", facts{Last: landingcore.PRLandEntry, BeamWired: true, Found: true}, step(landingcore.PRLandReadStanding), nil},
		{"otherwise the resolver", facts{Last: landingcore.PRLandEntry, Found: true}, step(landingcore.PRLandResolve), nil},
		{"an open standing one merges", facts{Last: landingcore.PRLandReadStanding, Status: open}, answer{Step: landingcore.PRLandSettle, Merge: true, AtOnce: true}, nil},
		{"a closed one is resolved", facts{Last: landingcore.PRLandReadStanding, Status: closed}, step(landingcore.PRLandResolve), nil},
		{"the resolver halts", facts{Last: landingcore.PRLandResolve, Halt: true}, step(landingcore.PRLandHaltResolver), nil},
		{"a recorded beam has its own way", facts{Last: landingcore.PRLandResolve, BeamWired: true, Recorded: true}, step(landingcore.PRLandRecordedBeam), nil},
		{"otherwise the record decides", facts{Last: landingcore.PRLandResolve}, step(landingcore.PRLandDecision), nil},

		{"no and no record lands locally", facts{Last: landingcore.PRLandDecision}, step(landingcore.PRLandSettle), nil},
		{"no drops the record", facts{Last: landingcore.PRLandDecision, Found: true}, step(landingcore.PRLandDropRecorded), nil},
		{"yes without a record halts", facts{Last: landingcore.PRLandDecision, Open: true, Why: "why", Prefix: "pre: "}, step(landingcore.PRLandHalt), []string{"pre: ", "why", "lym loom goto PR-Review"}},
		{"at once opens one", facts{Last: landingcore.PRLandDecision, Open: true, MergeAtOnce: true}, step(landingcore.PRLandOpenClient), nil},
		{"with none it is opened", facts{Last: landingcore.PRLandOpenClient}, answer{Step: landingcore.PRLandSettle, Merge: true, Opens: true, AtOnce: true}, nil},
		{"a record is read", facts{Last: landingcore.PRLandOpenClient, Found: true}, step(landingcore.PRLandReadStatus), nil},
		{"open merges", facts{Last: landingcore.PRLandReadStatus, Status: open}, answer{Step: landingcore.PRLandSettle, Merge: true}, nil},
		{"closed halts", facts{Last: landingcore.PRLandReadStatus, Status: closed, URL: "u", Slug: "task"}, step(landingcore.PRLandHalt), []string{"request u", "lym batten cancel task"}},
		{"closed at once reopens at the merge", facts{Last: landingcore.PRLandReadStatus, Status: closed, MergeAtOnce: true}, answer{Step: landingcore.PRLandSettle, Merge: true, AtOnce: true, Reopens: true}, nil},
		{"closed and ended reopens now", facts{Last: landingcore.PRLandReadStatus, Status: closed, ReviewEnded: true}, answer{Step: landingcore.PRLandReopen, Merge: true}, nil},
		{"merged has no merge left", facts{Last: landingcore.PRLandReadStatus, Status: merged, MergeAtOnce: true}, answer{Step: landingcore.PRLandSettle, AtOnce: true}, nil},

		{"a beam's no lands locally", facts{Last: landingcore.PRLandBeam}, answer{Step: landingcore.PRLandSettle, DropBeamRecord: true}, nil},
		{"a beam's yes reads its pull request", facts{Last: landingcore.PRLandBeam, Open: true}, step(landingcore.PRLandReadBeamStatus), nil},
		{"an open beam one merges", facts{Last: landingcore.PRLandReadBeamStatus, Status: open}, answer{Step: landingcore.PRLandSettle, Merge: true, AtOnce: true, DropBeamRecord: true}, nil},
		{"a closed beam one halts", facts{Last: landingcore.PRLandReadBeamStatus, Status: closed, URL: "u"}, step(landingcore.PRLandHalt), []string{"request u", "lym loom resume"}},
		{"a merged beam one reads the head", facts{Last: landingcore.PRLandReadBeamStatus, Status: merged}, step(landingcore.PRLandReadHead), nil},
		{"merged at the head lands", facts{Last: landingcore.PRLandReadHead, Status: merged, Head: "m"}, answer{Step: landingcore.PRLandSettle, AtOnce: true, DropBeamRecord: true}, nil},
		{"another head reads the lacked commits", facts{Last: landingcore.PRLandReadHead, Status: merged, Head: "h"}, step(landingcore.PRLandReadLacked), nil},
		{"all commits there lands", facts{Last: landingcore.PRLandReadLacked}, answer{Step: landingcore.PRLandSettle, AtOnce: true, DropBeamRecord: true}, nil},
		{"a lacked commit decides as none", facts{Last: landingcore.PRLandReadLacked, Lacked: true}, step(landingcore.PRLandAsNone), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := landingcore.PRLanding(tt.facts)
			assertNames(t, got.Reason, tt.names)
			got.Reason = ""
			if got != tt.want {
				t.Errorf("PRLanding = %+v; want %+v", got, tt.want)
			}
		})
	}
}

func TestMergeRetry(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	type facts = landingcore.MergeRetryFacts
	type answer = landingcore.MergeRetryAnswer
	refused := func(f facts) facts {
		f.Ask = landingcore.MergeAskRefused
		return f
	}
	reason := func(f facts) facts {
		f.Ask, f.URL, f.Slug, f.ModeKey, f.SquashKey = landingcore.MergeAskReason, "u", "task", "mode-key", "squash-key"
		return f
	}
	push := func(f facts) facts {
		f.Ask, f.RefusedKind, f.Branch, f.WayForward = landingcore.MergeAskParentPush, "refused", "main", "fix it"
		return f
	}
	tests := []struct {
		name  string
		facts facts
		want  answer
		kind  landingcore.StopKind
		names []string
	}{
		{"the setting squashes", facts{SquashSet: true}, answer{Squash: true}, 0, nil},
		{"at once squashes", facts{AtOnce: true}, answer{Squash: true}, 0, nil},
		{"otherwise a merge commit", facts{}, answer{}, 0, nil},

		{"another refusal reads the state", refused(facts{}), answer{Step: landingcore.MergeReadState}, 0, nil},
		{"a pending one checks the window", refused(facts{Kind: landingcore.MergeRefusedPending}), answer{Step: landingcore.MergeCheckDeadline}, 0, nil},
		{"and retries inside it", refused(facts{Kind: landingcore.MergeRefusedPending, DeadlineRead: true, BeforeDeadline: true}), answer{Step: landingcore.MergeAgain}, 0, nil},
		{"and halts past it", refused(facts{Kind: landingcore.MergeRefusedPending, DeadlineRead: true}), answer{Step: landingcore.MergeHalt}, 0, nil},
		{"a mergeable one is retried", refused(facts{StateRead: true, MergeableNow: true}), answer{Step: landingcore.MergeCheckDeadline}, 0, nil},
		{"an unmergeable one halts", refused(facts{StateRead: true}), answer{Step: landingcore.MergeHalt}, 0, nil},
		{"a method one halts", refused(facts{Kind: landingcore.MergeRefusedMethod}), answer{Step: landingcore.MergeHalt}, 0, nil},

		{"a mergeable state names the resume", reason(facts{StateRead: true, MergeableNow: true}), answer{}, 0, []string{"retries the merge"}},
		{"uncomputed mergeability names waiting", reason(facts{StateRead: true, Uncomputed: true, Beam: true, Causes: "unknown"}), answer{}, 0, []string{"unknown", "wait until", "lym beam pr status task"}},
		{"a beam's method names squash", reason(facts{Beam: true, Kind: landingcore.MergeRefusedMethod}), answer{}, 0, []string{"a beam always lands by squash", "lym beam pr status task"}},
		{"a beam's refusal names the status", reason(facts{Beam: true}), answer{}, 0, []string{"settle on GitHub", "lym beam pr status task"}},
		{"a trail method names the mode", reason(facts{Kind: landingcore.MergeRefusedMethod, AtOnce: true}), answer{}, 0, []string{"mode-key is trail"}},
		{"a method names the squash key", reason(facts{Kind: landingcore.MergeRefusedMethod}), answer{}, 0, []string{"set squash-key"}},
		{"another refusal names the cancel", reason(facts{StateRead: true, Causes: "conflict"}), answer{}, 0, []string{"conflict", "lym batten cancel task"}},

		{"a done push goes on", push(facts{}), answer{}, landingcore.StopNone, nil},
		{"a refused push halts", push(facts{Refused: true, Owed: true}), answer{}, landingcore.StopHalt, []string{`"main"`, "fix it", "lym loom resume"}},
		{"an owed push is waited out", push(facts{Owed: true}), answer{}, landingcore.StopTransient, []string{`"main"`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := landingcore.MergeRetry(tt.facts)
			if got.Squash != tt.want.Squash || got.Step != tt.want.Step {
				t.Errorf("MergeRetry = %+v; want %+v", got, tt.want)
			}
			wantHaltKind := ""
			if tt.kind == landingcore.StopHalt {
				wantHaltKind = "refused"
			}
			if got.Stop.Kind != tt.kind || got.Stop.HaltKind != wantHaltKind {
				t.Errorf("MergeRetry stop = %+v; want kind %d, halt kind %q", got.Stop, tt.kind, wantHaltKind)
			}
			assertNames(t, got.Reason+got.Stop.Reason, tt.names)
		})
	}
}
