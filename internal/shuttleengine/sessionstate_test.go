package shuttleengine

import (
	"reflect"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestSessionFold(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	base := time.Date(2026, 10, 8, 9, 0, 0, 0, time.UTC)
	at := func(seconds int) time.Time { return base.Add(time.Duration(seconds) * time.Second) }
	readAt := at(100)

	turnStart := func(seconds int) SessionSignal {
		return SessionSignal{Kind: SessionSignalTurnStart, At: at(seconds)}
	}
	turnEnd := func(seconds int, tasks ...BackgroundTask) SessionSignal {
		return SessionSignal{Kind: SessionSignalTurnEnd, At: at(seconds), Outstanding: tasks}
	}
	apiErrorTurnEnd := func(seconds int, text string) SessionSignal {
		return SessionSignal{Kind: SessionSignalAPIErrorTurnEnd, At: at(seconds), ErrorText: text}
	}
	ask := func(seconds int) SessionSignal { return SessionSignal{Kind: SessionSignalAsk, At: at(seconds)} }
	callAsk := func(seconds int, agentID, call string) SessionSignal {
		return SessionSignal{Kind: SessionSignalAsk, At: at(seconds), AgentID: agentID, Call: call}
	}
	askEnd := func(seconds int, agentID, call string) SessionSignal {
		return SessionSignal{Kind: SessionSignalAskEnd, At: at(seconds), AgentID: agentID, Call: call}
	}
	idleNotice := func(seconds int) SessionSignal {
		return SessionSignal{Kind: SessionSignalIdleNotice, At: at(seconds)}
	}
	sessionEnd := func(seconds int, reason string, endsProcess bool) SessionSignal {
		return SessionSignal{Kind: SessionSignalSessionEnd, At: at(seconds), Reason: reason, EndsProcess: endsProcess}
	}
	sessionStart := func(seconds int, source SessionStartSource) SessionSignal {
		return SessionSignal{Kind: SessionSignalSessionStart, At: at(seconds), Source: source}
	}
	shell := BackgroundTask{Kind: BackgroundShell, ID: "bsh1", Label: "sleep 600", Signal: SignalPayload}

	// factsWith builds alive facts read at readAt, then applies each change.
	factsWith := func(changes ...func(*SessionFacts)) SessionFacts {
		facts := SessionFacts{Liveness: LivenessAlive, ReadAt: readAt}
		for _, change := range changes {
			change(&facts)
		}
		return facts
	}
	outputs := func(f *SessionFacts) { f.OutputsExist = true }
	interactive := func(f *SessionFacts) { f.Interactive = true }
	unproven := func(f *SessionFacts) { f.Liveness = LivenessUnproven }
	dead := func(f *SessionFacts) { f.Liveness = LivenessDead }
	unreadable := func(f *SessionFacts) { f.EventsUnreadable = true }

	state := func(name SessionStateName, cause string, since time.Time) SessionState {
		return SessionState{Name: name, Cause: cause, Since: since}
	}
	type step struct {
		signals []SessionSignal
		facts   SessionFacts
	}
	tests := []struct {
		name        string
		steps       []step
		wantState   SessionState
		wantHistory []SessionState
		// wantRunningTurn is the expected State().RunningTurn(); the zero value reads no running turn.
		wantRunningTurn bool
	}{
		{
			name:        "no signal at all is unknown, stamped with the reading",
			steps:       []step{{nil, factsWith()}},
			wantState:   state(SessionUnknown, SessionCauseNoSignal, readAt),
			wantHistory: []SessionState{state(SessionUnknown, SessionCauseNoSignal, readAt)},
		},
		{
			name:        "an unreadable events file is unknown, ahead of the no-signal reading",
			steps:       []step{{nil, factsWith(unreadable)}},
			wantState:   state(SessionUnknown, SessionCauseEventsUnreadable, readAt),
			wantHistory: []SessionState{state(SessionUnknown, SessionCauseEventsUnreadable, readAt)},
		},
		{
			name:            "an unproven liveness leaves a running turn busy",
			steps:           []step{{[]SessionSignal{turnStart(1)}, factsWith(unproven)}},
			wantState:       state(SessionBusy, SessionCauseTurn, at(1)),
			wantRunningTurn: true,
			wantHistory:     []SessionState{state(SessionBusy, SessionCauseTurn, at(1))},
		},
		{
			name:        "an unproven liveness leaves an interrupted turn idle-stalled on the interrupt",
			steps:       []step{{[]SessionSignal{sessionStart(1, SessionStartStartup), turnStart(2)}, factsWith(unproven, func(f *SessionFacts) { f.Interrupted, f.InterruptAt = true, at(50) })}},
			wantState:   state(SessionIdleStalled, SessionCauseInterrupt, at(50)),
			wantHistory: []SessionState{state(SessionIdleFresh, SessionCauseSessionStart, at(1)), state(SessionBusy, SessionCauseTurn, at(2)), state(SessionIdleStalled, SessionCauseInterrupt, at(50))},
		},
		{
			name:        "an unreadable events file outranks the signals under an unproven liveness",
			steps:       []step{{[]SessionSignal{turnStart(1)}, factsWith(unproven, unreadable)}},
			wantState:   state(SessionUnknown, SessionCauseEventsUnreadable, readAt),
			wantHistory: []SessionState{state(SessionBusy, SessionCauseTurn, at(1)), state(SessionUnknown, SessionCauseEventsUnreadable, readAt)},
		},
		{
			name:        "a dead process outranks the signals, stamped with the reading",
			steps:       []step{{[]SessionSignal{turnEnd(1)}, factsWith(dead, outputs)}},
			wantState:   state(SessionDead, SessionCauseProcessGone, readAt),
			wantHistory: []SessionState{state(SessionIdleDone, SessionCauseDone, at(1)), state(SessionDead, SessionCauseProcessGone, readAt)},
		},
		{
			name:        "a dead process outranks an unreadable events file",
			steps:       []step{{nil, factsWith(dead, unreadable)}},
			wantState:   state(SessionDead, SessionCauseProcessGone, readAt),
			wantHistory: []SessionState{state(SessionDead, SessionCauseProcessGone, readAt)},
		},
		{
			name:        "a process-ending session end reads dead under an unproven liveness",
			steps:       []step{{[]SessionSignal{turnStart(1), sessionEnd(2, "logout", true)}, factsWith(unproven)}},
			wantState:   state(SessionDead, "logout", at(2)),
			wantHistory: []SessionState{state(SessionBusy, SessionCauseTurn, at(1)), state(SessionDead, "logout", at(2))},
		},
		{
			name:        "a session start after a turn end leaves the state and cause unchanged",
			steps:       []step{{[]SessionSignal{turnEnd(1), {Kind: SessionSignalSessionStart, At: at(2), Source: "compact"}}, factsWith(outputs)}},
			wantState:   state(SessionIdleDone, SessionCauseDone, at(1)),
			wantHistory: []SessionState{state(SessionIdleDone, SessionCauseDone, at(1))},
		},
		{
			name:        "a startup alone is idle-fresh",
			steps:       []step{{[]SessionSignal{sessionStart(1, SessionStartStartup)}, factsWith()}},
			wantState:   state(SessionIdleFresh, SessionCauseSessionStart, at(1)),
			wantHistory: []SessionState{state(SessionIdleFresh, SessionCauseSessionStart, at(1))},
		},
		{
			name:      "a clear session end then a clear start is idle-fresh",
			steps:     []step{{[]SessionSignal{turnEnd(1), sessionEnd(2, "clear", false), sessionStart(3, SessionStartClear)}, factsWith(outputs)}},
			wantState: state(SessionIdleFresh, SessionCauseSessionStart, at(3)),
			wantHistory: []SessionState{
				state(SessionIdleDone, SessionCauseDone, at(1)), state(SessionUnknown, "clear", at(2)), state(SessionIdleFresh, SessionCauseSessionStart, at(3)),
			},
		},
		{
			name:        "a resume after an unmatched turn start is idle-fresh",
			steps:       []step{{[]SessionSignal{turnStart(1), sessionStart(2, SessionStartResume)}, factsWith()}},
			wantState:   state(SessionIdleFresh, SessionCauseSessionStart, at(2)),
			wantHistory: []SessionState{state(SessionBusy, SessionCauseTurn, at(1)), state(SessionIdleFresh, SessionCauseSessionStart, at(2))},
		},
		{
			name:            "a startup after an unmatched turn start stays busy",
			steps:           []step{{[]SessionSignal{turnStart(1), sessionStart(2, SessionStartStartup)}, factsWith()}},
			wantState:       state(SessionBusy, SessionCauseTurn, at(1)),
			wantRunningTurn: true,
			wantHistory:     []SessionState{state(SessionBusy, SessionCauseTurn, at(1))},
		},
		{
			name:            "a compact start inside a running turn stays busy",
			steps:           []step{{[]SessionSignal{turnStart(1), sessionStart(2, SessionStartCompact)}, factsWith()}},
			wantState:       state(SessionBusy, SessionCauseTurn, at(1)),
			wantRunningTurn: true,
			wantHistory:     []SessionState{state(SessionBusy, SessionCauseTurn, at(1))},
		},
		{
			name:        "a start with the empty source changes nothing",
			steps:       []step{{[]SessionSignal{turnEnd(1), sessionStart(2, "")}, factsWith(outputs)}},
			wantState:   state(SessionIdleDone, SessionCauseDone, at(1)),
			wantHistory: []SessionState{state(SessionIdleDone, SessionCauseDone, at(1))},
		},
		{
			name:        "a dead liveness outranks idle-fresh",
			steps:       []step{{[]SessionSignal{sessionStart(1, SessionStartStartup)}, factsWith(dead)}},
			wantState:   state(SessionDead, SessionCauseProcessGone, readAt),
			wantHistory: []SessionState{state(SessionIdleFresh, SessionCauseSessionStart, at(1)), state(SessionDead, SessionCauseProcessGone, readAt)},
		},
		{
			name:        "an unproven liveness leaves idle-fresh",
			steps:       []step{{[]SessionSignal{sessionStart(1, SessionStartStartup)}, factsWith(unproven)}},
			wantState:   state(SessionIdleFresh, SessionCauseSessionStart, at(1)),
			wantHistory: []SessionState{state(SessionIdleFresh, SessionCauseSessionStart, at(1))},
		},
		{
			name:        "a clear session end is unknown with its reason until the next signal",
			steps:       []step{{[]SessionSignal{turnEnd(1), sessionEnd(2, "clear", false)}, factsWith(outputs)}},
			wantState:   state(SessionUnknown, "clear", at(2)),
			wantHistory: []SessionState{state(SessionIdleDone, SessionCauseDone, at(1)), state(SessionUnknown, "clear", at(2))},
		},
		{
			name:            "a turn start after a clear session end reads busy again",
			steps:           []step{{[]SessionSignal{sessionEnd(1, "resume", false), turnStart(2)}, factsWith()}},
			wantState:       state(SessionBusy, SessionCauseTurn, at(2)),
			wantRunningTurn: true,
			wantHistory:     []SessionState{state(SessionUnknown, "resume", at(1)), state(SessionBusy, SessionCauseTurn, at(2))},
		},
		{
			name:            "a turn start is busy on the turn, and a second one records nothing",
			steps:           []step{{[]SessionSignal{turnStart(1), turnStart(2)}, factsWith()}},
			wantState:       state(SessionBusy, SessionCauseTurn, at(1)),
			wantRunningTurn: true,
			wantHistory:     []SessionState{state(SessionBusy, SessionCauseTurn, at(1))},
		},
		{
			name:  "a turn end with outstanding tasks is busy on the background",
			steps: []step{{[]SessionSignal{turnEnd(1, shell)}, factsWith(outputs)}},
			wantState: SessionState{
				Name: SessionBusy, Cause: SessionCauseBackground, Outstanding: []BackgroundTask{shell}, Since: at(1),
			},
			wantHistory: []SessionState{{Name: SessionBusy, Cause: SessionCauseBackground, Outstanding: []BackgroundTask{shell}, Since: at(1)}},
		},
		{
			name:        "a turn end with the outputs present is idle-done",
			steps:       []step{{[]SessionSignal{turnStart(1), turnEnd(2)}, factsWith(outputs)}},
			wantState:   state(SessionIdleDone, SessionCauseDone, at(2)),
			wantHistory: []SessionState{state(SessionBusy, SessionCauseTurn, at(1)), state(SessionIdleDone, SessionCauseDone, at(2))},
		},
		{
			name:        "an autonomous turn end without the outputs is idle-stalled",
			steps:       []step{{[]SessionSignal{turnEnd(1)}, factsWith()}},
			wantState:   state(SessionIdleStalled, SessionCauseNoOutput, at(1)),
			wantHistory: []SessionState{state(SessionIdleStalled, SessionCauseNoOutput, at(1))},
		},
		{
			name:        "an interactive turn end without the outputs is asking",
			steps:       []step{{[]SessionSignal{turnEnd(1)}, factsWith(interactive)}},
			wantState:   state(SessionAsking, SessionCauseAwaitingInput, at(1)),
			wantHistory: []SessionState{state(SessionAsking, SessionCauseAwaitingInput, at(1))},
		},
		{
			name:        "an API-error turn end is idle-stalled with the error's text, outputs or not",
			steps:       []step{{[]SessionSignal{apiErrorTurnEnd(1, "API Error: 529")}, factsWith(outputs)}},
			wantState:   SessionState{Name: SessionIdleStalled, Cause: SessionCauseAPIError, Detail: "API Error: 529", Since: at(1)},
			wantHistory: []SessionState{{Name: SessionIdleStalled, Cause: SessionCauseAPIError, Detail: "API Error: 529", Since: at(1)}},
		},
		{
			name:        "an ask is asking",
			steps:       []step{{[]SessionSignal{turnStart(1), ask(2)}, factsWith()}},
			wantState:   state(SessionAsking, SessionCauseAsk, at(2)),
			wantHistory: []SessionState{state(SessionBusy, SessionCauseTurn, at(1)), state(SessionAsking, SessionCauseAsk, at(2))},
		},
		{
			name: "the end of the asking call, noticed twice, reads busy on the turn again",
			steps: []step{
				{[]SessionSignal{turnStart(1), callAsk(2, "", "write"), ask(3)}, factsWith()},
				{[]SessionSignal{askEnd(4, "", "write")}, factsWith()},
			},
			wantState:       state(SessionBusy, SessionCauseTurn, at(4)),
			wantRunningTurn: true,
			wantHistory:     []SessionState{state(SessionBusy, SessionCauseTurn, at(1)), state(SessionAsking, SessionCauseAsk, at(2)), state(SessionBusy, SessionCauseTurn, at(4))},
		},
		{
			name:        "the end of another call or of another agent's batch leaves it asking",
			steps:       []step{{[]SessionSignal{turnStart(1), callAsk(2, "fork", "write"), askEnd(3, "fork", "read"), askEnd(4, "", "")}, factsWith()}},
			wantState:   state(SessionAsking, SessionCauseAsk, at(2)),
			wantHistory: []SessionState{state(SessionBusy, SessionCauseTurn, at(1)), state(SessionAsking, SessionCauseAsk, at(2))},
		},
		{
			name:            "two agents' asks end only when the batch of each has ended",
			steps:           []step{{[]SessionSignal{turnStart(1), callAsk(2, "", "write"), callAsk(3, "fork", "write"), askEnd(4, "", ""), askEnd(5, "fork", "")}, factsWith()}},
			wantState:       state(SessionBusy, SessionCauseTurn, at(5)),
			wantRunningTurn: true,
			wantHistory:     []SessionState{state(SessionBusy, SessionCauseTurn, at(1)), state(SessionAsking, SessionCauseAsk, at(2)), state(SessionBusy, SessionCauseTurn, at(5))},
		},
		{
			name:            "a dialog of its own beside a call's ask keeps it asking after the call ends",
			steps:           []step{{[]SessionSignal{turnStart(1), callAsk(2, "fork", "write"), callAsk(3, "", "dialog"), askEnd(4, "fork", "write"), askEnd(5, "", "dialog")}, factsWith()}},
			wantState:       state(SessionBusy, SessionCauseTurn, at(5)),
			wantRunningTurn: true,
			wantHistory:     []SessionState{state(SessionBusy, SessionCauseTurn, at(1)), state(SessionAsking, SessionCauseAsk, at(2)), state(SessionBusy, SessionCauseTurn, at(5))},
		},
		{
			name: "an interrupt ends the asks before it, so a later ask is released by its own end",
			steps: []step{
				{[]SessionSignal{turnStart(1), callAsk(2, "", "write")}, factsWith(func(f *SessionFacts) { f.Interrupted, f.InterruptAt = true, at(50) })},
				{[]SessionSignal{callAsk(60, "fork", "write"), askEnd(61, "fork", "write")}, factsWith(func(f *SessionFacts) { f.Interrupted, f.InterruptAt = true, at(50) })},
			},
			wantState: state(SessionIdleStalled, SessionCauseInterrupt, at(50)),
			wantHistory: []SessionState{
				state(SessionBusy, SessionCauseTurn, at(1)), state(SessionAsking, SessionCauseAsk, at(2)), state(SessionIdleStalled, SessionCauseInterrupt, at(50)),
				state(SessionAsking, SessionCauseAsk, at(60)), state(SessionBusy, SessionCauseTurn, at(61)), state(SessionIdleStalled, SessionCauseInterrupt, at(50)),
			},
		},
		{
			name:        "an interrupt read after a later ask has ended releases the ask before it",
			steps:       []step{{[]SessionSignal{turnStart(1), callAsk(2, "", "write"), callAsk(60, "fork", "write"), askEnd(61, "fork", "write")}, factsWith(func(f *SessionFacts) { f.Interrupted, f.InterruptAt = true, at(50) })}},
			wantState:   state(SessionIdleStalled, SessionCauseInterrupt, at(50)),
			wantHistory: []SessionState{state(SessionBusy, SessionCauseTurn, at(1)), state(SessionAsking, SessionCauseAsk, at(2)), state(SessionIdleStalled, SessionCauseInterrupt, at(50))},
		},
		{
			name:        "an idle notice after an ask's end in a running turn is a contradiction",
			steps:       []step{{[]SessionSignal{turnStart(1), callAsk(2, "", "write"), askEnd(3, "", "write"), idleNotice(4)}, factsWith()}},
			wantState:   state(SessionUnknown, SessionCauseContradiction, at(4)),
			wantHistory: []SessionState{state(SessionBusy, SessionCauseTurn, at(1)), state(SessionAsking, SessionCauseAsk, at(2)), state(SessionBusy, SessionCauseTurn, at(3)), state(SessionUnknown, SessionCauseContradiction, at(4))},
		},
		{
			name:        "an idle notice after an ask's end leaves an interrupted turn stalled on the interrupt",
			steps:       []step{{[]SessionSignal{turnStart(1), callAsk(2, "", "write"), askEnd(3, "", "write"), idleNotice(60)}, factsWith(func(f *SessionFacts) { f.Interrupted, f.InterruptAt = true, at(50) })}},
			wantState:   state(SessionIdleStalled, SessionCauseInterrupt, at(50)),
			wantHistory: []SessionState{state(SessionBusy, SessionCauseTurn, at(1)), state(SessionAsking, SessionCauseAsk, at(2)), state(SessionBusy, SessionCauseTurn, at(3)), state(SessionIdleStalled, SessionCauseInterrupt, at(50))},
		},
		{
			name:      "the end of a background fork's ask reads the turn end before it again",
			steps:     []step{{[]SessionSignal{turnEnd(1, shell), callAsk(2, "fork", "write"), askEnd(3, "fork", "")}, factsWith()}},
			wantState: SessionState{Name: SessionBusy, Cause: SessionCauseBackground, Outstanding: []BackgroundTask{shell}, Since: at(1)},
			wantHistory: []SessionState{
				{Name: SessionBusy, Cause: SessionCauseBackground, Outstanding: []BackgroundTask{shell}, Since: at(1)},
				state(SessionAsking, SessionCauseAsk, at(2)),
				{Name: SessionBusy, Cause: SessionCauseBackground, Outstanding: []BackgroundTask{shell}, Since: at(1)},
			},
		},
		{
			name:        "an ask that ends after its turn ended changes nothing",
			steps:       []step{{[]SessionSignal{callAsk(1, "fork", "write"), turnEnd(2), askEnd(3, "fork", "")}, factsWith(outputs)}},
			wantState:   state(SessionIdleDone, SessionCauseDone, at(2)),
			wantHistory: []SessionState{state(SessionAsking, SessionCauseAsk, at(1)), state(SessionIdleDone, SessionCauseDone, at(2))},
		},
		{
			name:        "an idle notice after a turn end changes nothing",
			steps:       []step{{[]SessionSignal{turnEnd(1), idleNotice(2)}, factsWith(outputs)}},
			wantState:   state(SessionIdleDone, SessionCauseDone, at(1)),
			wantHistory: []SessionState{state(SessionIdleDone, SessionCauseDone, at(1))},
		},
		{
			name:        "an idle notice right after a turn start is a contradiction",
			steps:       []step{{[]SessionSignal{turnStart(1), idleNotice(2)}, factsWith()}},
			wantState:   state(SessionUnknown, SessionCauseContradiction, at(2)),
			wantHistory: []SessionState{state(SessionBusy, SessionCauseTurn, at(1)), state(SessionUnknown, SessionCauseContradiction, at(2))},
		},
		{
			name:        "a file edit between a turn start and an idle notice leaves the contradiction",
			steps:       []step{{[]SessionSignal{turnStart(1), {Kind: SessionSignalFileEdit, At: at(2), FilePath: "a.go"}, idleNotice(3)}, factsWith()}},
			wantState:   state(SessionUnknown, SessionCauseContradiction, at(3)),
			wantHistory: []SessionState{state(SessionBusy, SessionCauseTurn, at(1)), state(SessionUnknown, SessionCauseContradiction, at(3))},
		},
		{
			name:  "an interrupt marker turns the busy turn into idle-stalled, stamped with the marker's time",
			steps: []step{{[]SessionSignal{turnStart(0)}, factsWith(func(f *SessionFacts) { f.Interrupted, f.InterruptAt = true, at(50) })}},
			// The turn start has no time here, and its later or missing At changes nothing.
			wantState:   state(SessionIdleStalled, SessionCauseInterrupt, at(50)),
			wantHistory: []SessionState{state(SessionBusy, SessionCauseTurn, at(0)), state(SessionIdleStalled, SessionCauseInterrupt, at(50))},
		},
		{
			name:        "an interrupt marker past an ask turns it into idle-stalled, stamped with the marker's time",
			steps:       []step{{[]SessionSignal{turnStart(1), ask(2)}, factsWith(func(f *SessionFacts) { f.Interrupted, f.InterruptAt = true, at(50) })}},
			wantState:   state(SessionIdleStalled, SessionCauseInterrupt, at(50)),
			wantHistory: []SessionState{state(SessionBusy, SessionCauseTurn, at(1)), state(SessionAsking, SessionCauseAsk, at(2)), state(SessionIdleStalled, SessionCauseInterrupt, at(50))},
		},
		{
			name:        "an interrupt marker older than the ask leaves it asking",
			steps:       []step{{[]SessionSignal{turnStart(1), ask(60)}, factsWith(func(f *SessionFacts) { f.Interrupted, f.InterruptAt = true, at(50) })}},
			wantState:   state(SessionAsking, SessionCauseAsk, at(60)),
			wantHistory: []SessionState{state(SessionBusy, SessionCauseTurn, at(1)), state(SessionAsking, SessionCauseAsk, at(60))},
		},
		{
			name:        "an interrupt marker leaves an interactive turn end's awaiting-input ask alone",
			steps:       []step{{[]SessionSignal{turnStart(1), turnEnd(2)}, factsWith(interactive, func(f *SessionFacts) { f.Interrupted, f.InterruptAt = true, at(50) })}},
			wantState:   state(SessionAsking, SessionCauseAwaitingInput, at(2)),
			wantHistory: []SessionState{state(SessionBusy, SessionCauseTurn, at(1)), state(SessionAsking, SessionCauseAwaitingInput, at(2))},
		},
		{
			name:        "an interrupt marker leaves a busy background turn end and a finished turn alone",
			steps:       []step{{[]SessionSignal{turnStart(1), turnEnd(2, shell)}, factsWith(func(f *SessionFacts) { f.Interrupted, f.InterruptAt = true, at(50) })}},
			wantState:   SessionState{Name: SessionBusy, Cause: SessionCauseBackground, Outstanding: []BackgroundTask{shell}, Since: at(2)},
			wantHistory: []SessionState{state(SessionBusy, SessionCauseTurn, at(1)), {Name: SessionBusy, Cause: SessionCauseBackground, Outstanding: []BackgroundTask{shell}, Since: at(2)}},
		},
		{
			name: "a transcript API-error marker turns the newest turn end into idle-stalled, stamped with the turn end",
			steps: []step{{[]SessionSignal{turnEnd(1)}, factsWith(outputs, func(f *SessionFacts) {
				f.APIError, f.APIErrorText = true, "API Error: 500"
			})}},
			wantState: SessionState{Name: SessionIdleStalled, Cause: SessionCauseAPIError, Detail: "API Error: 500", Since: at(1)},
			wantHistory: []SessionState{
				state(SessionIdleDone, SessionCauseDone, at(1)),
				{Name: SessionIdleStalled, Cause: SessionCauseAPIError, Detail: "API Error: 500", Since: at(1)},
			},
		},
		{
			name: "a transcript API-error marker does not reach a turn end that a turn start follows",
			steps: []step{{[]SessionSignal{turnEnd(1), turnStart(2)}, factsWith(func(f *SessionFacts) {
				f.APIError, f.APIErrorText = true, "API Error: 500"
			})}},
			wantState:       state(SessionBusy, SessionCauseTurn, at(2)),
			wantRunningTurn: true,
			wantHistory:     []SessionState{state(SessionIdleStalled, SessionCauseNoOutput, at(1)), state(SessionBusy, SessionCauseTurn, at(2))},
		},
		{
			name:      "every turn end of one fold is judged with that fold's outputs, and the history keeps each change",
			steps:     []step{{[]SessionSignal{turnStart(1), turnEnd(2, shell), turnEnd(3), turnStart(4), turnEnd(5)}, factsWith(outputs)}},
			wantState: state(SessionIdleDone, SessionCauseDone, at(5)),
			wantHistory: []SessionState{
				state(SessionBusy, SessionCauseTurn, at(1)),
				{Name: SessionBusy, Cause: SessionCauseBackground, Outstanding: []BackgroundTask{shell}, Since: at(2)},
				state(SessionIdleDone, SessionCauseDone, at(3)),
				state(SessionBusy, SessionCauseTurn, at(4)),
				state(SessionIdleDone, SessionCauseDone, at(5)),
			},
		},
		{
			name: "outputs that appear at a later fold with no new signal make the stalled turn end idle-done, stamped with the reading",
			steps: []step{
				{[]SessionSignal{turnStart(1), turnEnd(2)}, factsWith()},
				{nil, factsWith(outputs)},
			},
			wantState: state(SessionIdleDone, SessionCauseDone, readAt),
			wantHistory: []SessionState{
				state(SessionBusy, SessionCauseTurn, at(1)),
				state(SessionIdleStalled, SessionCauseNoOutput, at(2)),
				state(SessionIdleDone, SessionCauseDone, readAt),
			},
		},
		{
			name: "outputs that appear at a later fold make an interactive awaiting-input turn end idle-done",
			steps: []step{
				{[]SessionSignal{turnEnd(1)}, factsWith(interactive)},
				{nil, factsWith(interactive, outputs)},
			},
			wantState:   state(SessionIdleDone, SessionCauseDone, readAt),
			wantHistory: []SessionState{state(SessionAsking, SessionCauseAwaitingInput, at(1)), state(SessionIdleDone, SessionCauseDone, readAt)},
		},
		{
			name: "a stalled turn end reads as asking while a reply is awaited, stamped with the turn end",
			steps: []step{
				{[]SessionSignal{turnEnd(1)}, factsWith()},
				{nil, factsWith(func(f *SessionFacts) { f.AwaitsReply = true })},
				{nil, factsWith()},
			},
			wantState: state(SessionIdleStalled, SessionCauseNoOutput, at(1)),
			wantHistory: []SessionState{
				state(SessionIdleStalled, SessionCauseNoOutput, at(1)),
				state(SessionAsking, SessionCauseAwaitingReply, at(1)),
				state(SessionIdleStalled, SessionCauseNoOutput, at(1)),
			},
		},
		{
			name: "outputs that vanish at a later fold never turn idle-done negative",
			steps: []step{
				{[]SessionSignal{turnEnd(1)}, factsWith(outputs)},
				{nil, factsWith()},
			},
			wantState:   state(SessionIdleDone, SessionCauseDone, at(1)),
			wantHistory: []SessionState{state(SessionIdleDone, SessionCauseDone, at(1))},
		},
		{
			name: "a later fold re-judges only the newest turn end, so a newer turn start is left busy",
			steps: []step{
				{[]SessionSignal{turnEnd(1), turnStart(2)}, factsWith()},
				{nil, factsWith(outputs)},
			},
			wantState:       state(SessionBusy, SessionCauseTurn, at(2)),
			wantRunningTurn: true,
			wantHistory:     []SessionState{state(SessionIdleStalled, SessionCauseNoOutput, at(1)), state(SessionBusy, SessionCauseTurn, at(2))},
		},
		{
			name: "a state from the reading keeps its first Since across folds, and a signal moves it on",
			steps: []step{
				{nil, factsWith(dead)},
				{nil, func() SessionFacts { f := factsWith(dead); f.ReadAt = at(200); return f }()},
				{[]SessionSignal{turnStart(300)}, factsWith(func(f *SessionFacts) { f.ReadAt = at(300) })},
			},
			wantState:       state(SessionBusy, SessionCauseTurn, at(300)),
			wantRunningTurn: true,
			wantHistory:     []SessionState{state(SessionDead, SessionCauseProcessGone, readAt), state(SessionBusy, SessionCauseTurn, at(300))},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var fold SessionFold
			for _, s := range tt.steps {
				fold.Fold(s.signals, s.facts)
			}
			if got := fold.State(); !reflect.DeepEqual(got, tt.wantState) {
				t.Errorf("State() = %+v; want %+v", got, tt.wantState)
			}
			if got := fold.State().RunningTurn(); got != tt.wantRunningTurn {
				t.Errorf("State().RunningTurn() = %v; want %v", got, tt.wantRunningTurn)
			}
			if got := fold.History(); !reflect.DeepEqual(got, tt.wantHistory) {
				t.Errorf("History() = %+v; want %+v", got, tt.wantHistory)
			}
		})
	}
}
