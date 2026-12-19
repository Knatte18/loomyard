package claudeengine

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const monitorLaunchTranscript = `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"toolu_1","name":"Monitor","input":{"command":"tail -f x"}}]}}
{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"Monitor started (task mon12345)"}]},"toolUseResult":{"taskId":"mon12345"}}
`

const taskNotification = `{"type":"user","message":{"content":"<task-notification><task-id>mon12345</task-id><status>completed</status></task-notification>"}}
`

func parseOneKind(t *testing.T, line []byte) shuttleengine.Event {
	t.Helper()
	events, err := (&Claude{}).ParseEvents(line)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 {
		t.Fatalf("got %d events, want 1", len(events))
	}
	return events[0]
}

// queueOperationNotification and queuedCommandNotification are the trimmed shapes Claude Code writes.
// They hold a task notification absorbed mid-turn, instead of one arriving as a user message.
const queueOperationNotification = `{"type":"queue-operation","operation":"enqueue","content":"<task-notification>\n<task-id>mon12345</task-id>\n<status>completed</status>\n</task-notification>"}
`

const queuedCommandNotification = `{"attachment":{"type":"queued_command","prompt":"<task-notification>\n<task-id>mon12345</task-id>\n<status>completed</status>\n</task-notification>"}}
`

// bashLaunchTranscript backgrounds one Bash command, and agentLaunchTranscript one Agent call.
const (
	bashLaunchTranscript = `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"toolu_b","name":"Bash","input":{"command":"sleep 99","run_in_background":true}}]}}
{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_b","content":"Command running in background with ID: bqx98765"}]}}
`
	agentLaunchTranscript = `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"toolu_a","name":"Agent","input":{"run_in_background":true}}]}}
{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_a","content":"async launched"}]},"toolUseResult":{"agentId":"agent7654321"}}
`
)

// TestParseEvents_BackgroundTasksKeyIsAuthoritativeOverTranscript pins how a Stop payload reads its outstanding work.
// A background_tasks list is the whole answer, and without one the transcript's unmatched launches are read.
// A turn end with outstanding work is waiting and names it, and one without is a stop carrying no list.
func TestParseEvents_BackgroundTasksKeyIsAuthoritativeOverTranscript(t *testing.T) {
	tiergate.Require(t, 0)
	unmatched := writeTranscript(t, monitorLaunchTranscript)
	absorbedByQueueOperation := writeTranscript(t, monitorLaunchTranscript+queueOperationNotification)
	absorbedByAttachment := writeTranscript(t, monitorLaunchTranscript+queuedCommandNotification)
	absorbedByUserMessage := writeTranscript(t, monitorLaunchTranscript+taskNotification)
	notificationBeforeResult := writeTranscript(t, queueOperationNotification+monitorLaunchTranscript)
	running := []any{map[string]any{"id": "mon12345", "type": "monitor", "status": "running", "command": "tail -f x"}}
	completed := []any{map[string]any{"id": "mon12345", "type": "monitor", "status": "completed"}}
	shell := map[string]any{"id": "bsh12345", "type": "shell", "status": "running", "command": "sleep 600"}
	shellTask := shuttleengine.BackgroundTask{Kind: shuttleengine.BackgroundShell, ID: "bsh12345", Label: "sleep 600", Signal: shuttleengine.SignalPayload}

	tests := []struct {
		name       string
		transcript string
		tasks      any
		want       shuttleengine.EventKind
		// wantOutstanding is checked when set; a stop must carry none.
		wantOutstanding []shuttleengine.BackgroundTask
	}{
		{name: "absent key reads an unmatched launch", transcript: unmatched, want: shuttleengine.EventWaiting},
		{name: "non-list value reads an unmatched launch", transcript: unmatched, tasks: "none", want: shuttleengine.EventWaiting},
		{name: "queue-operation absorbs the launch", transcript: absorbedByQueueOperation, want: shuttleengine.EventStop},
		{name: "queued_command attachment absorbs the launch", transcript: absorbedByAttachment, want: shuttleengine.EventStop},
		{name: "user message notification absorbs the launch", transcript: absorbedByUserMessage, want: shuttleengine.EventStop},
		{name: "notification before the tool result absorbs nothing", transcript: notificationBeforeResult, want: shuttleengine.EventWaiting},
		{name: "non-list value falls back to the transcript", transcript: absorbedByQueueOperation, tasks: "none", want: shuttleengine.EventStop},
		{name: "empty list wins over an unmatched launch", transcript: unmatched, tasks: []any{}, want: shuttleengine.EventStop},
		{name: "empty list over an absorbed launch", transcript: absorbedByQueueOperation, tasks: []any{}, want: shuttleengine.EventStop},
		{name: "non-running entry wins over an unmatched launch", transcript: unmatched, tasks: completed, want: shuttleengine.EventStop},
		{name: "running entry waits over an absorbed launch", transcript: absorbedByQueueOperation, tasks: running, want: shuttleengine.EventWaiting},
		{name: "no list and no transcript is a stop", want: shuttleengine.EventStop},
		{name: "missing transcript is a stop", transcript: filepath.Join(t.TempDir(), "absent.jsonl"), want: shuttleengine.EventStop},
		{
			name: "running forks carry their description as the label",
			tasks: []any{
				map[string]any{"id": "a1", "type": "subagent", "status": "running", "description": "review the diff"},
				map[string]any{"id": "a2", "type": "subagent", "status": "running"},
			},
			want: shuttleengine.EventWaiting,
			wantOutstanding: []shuttleengine.BackgroundTask{
				{Kind: shuttleengine.BackgroundFork, ID: "a1", Label: "review the diff", Signal: shuttleengine.SignalPayload},
				{Kind: shuttleengine.BackgroundFork, ID: "a2", Signal: shuttleengine.SignalPayload},
			},
		},
		{
			name: "a shell entry's label falls back to its description then its id",
			tasks: []any{
				map[string]any{"id": "m1", "type": "monitor", "status": "running", "description": "watch logs"},
				map[string]any{"id": "m2", "type": "monitor", "status": "running"},
			},
			want: shuttleengine.EventWaiting,
			wantOutstanding: []shuttleengine.BackgroundTask{
				{Kind: shuttleengine.BackgroundShell, ID: "m1", Label: "watch logs", Signal: shuttleengine.SignalPayload},
				{Kind: shuttleengine.BackgroundShell, ID: "m2", Label: "m2", Signal: shuttleengine.SignalPayload},
			},
		},
		{
			name:            "the payload list is the whole list, each id once, and the transcript is unread",
			transcript:      writeTranscript(t, agentLaunchTranscript),
			tasks:           []any{shell, shell},
			want:            shuttleengine.EventWaiting,
			wantOutstanding: []shuttleengine.BackgroundTask{shellTask},
		},
		{
			name:       "a transcript-only backgrounded Bash is a shell task",
			transcript: writeTranscript(t, bashLaunchTranscript),
			want:       shuttleengine.EventWaiting,
			wantOutstanding: []shuttleengine.BackgroundTask{
				{Kind: shuttleengine.BackgroundShell, ID: "bqx98765", Label: "sleep 99", Signal: shuttleengine.SignalTranscript},
			},
		},
		{
			name:       "a fork launched without run_in_background is outstanding",
			transcript: writeTranscript(t, forkLaunchTranscript),
			want:       shuttleengine.EventWaiting,
			wantOutstanding: []shuttleengine.BackgroundTask{
				{Kind: shuttleengine.BackgroundFork, ID: "a5e3629456cc7489a", Signal: shuttleengine.SignalTranscript},
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ev := parseOneKind(t, stopLine(t, tc.transcript, tc.tasks))
			if ev.Kind != tc.want || ev.Message != "waiting on it" {
				t.Fatalf("kind = %v, Message = %q; want %v carrying the payload's message", ev.Kind, ev.Message, tc.want)
			}
			if tc.want == shuttleengine.EventStop && ev.Outstanding != nil {
				t.Errorf("Outstanding = %+v; want none on a stop", ev.Outstanding)
			}
			if tc.wantOutstanding != nil && !reflect.DeepEqual(ev.Outstanding, tc.wantOutstanding) {
				t.Errorf("Outstanding = %+v; want %+v", ev.Outstanding, tc.wantOutstanding)
			}
		})
	}
}

func TestTranscriptHasUnmatchedLaunch_BashAndAgentLaunches(t *testing.T) {
	tiergate.Require(t, 0)
	bash := bashLaunchTranscript
	got := transcriptHasUnmatchedLaunch([]byte(bash))
	wantBash := shuttleengine.BackgroundTask{Kind: shuttleengine.BackgroundShell, ID: "bqx98765", Label: "sleep 99", Signal: shuttleengine.SignalTranscript}
	if len(got) != 1 || got[0] != wantBash {
		t.Errorf("backgrounded Bash with no notification = %+v, want [%+v]", got, wantBash)
	}
	note := `{"type":"user","message":{"content":"<task-notification><task-id>bqx98765</task-id></task-notification>"}}` + "\n"
	if got := transcriptHasUnmatchedLaunch([]byte(bash + note)); len(got) != 0 {
		t.Errorf("notification naming the id should match the Bash launch, got %+v", got)
	}

	foreground := strings.Replace(bash, `,"run_in_background":true`, "", 1)
	if got := transcriptHasUnmatchedLaunch([]byte(foreground)); len(got) != 0 {
		t.Errorf("foreground Bash is not a background launch, got %+v", got)
	}

	agent := agentLaunchTranscript
	got = transcriptHasUnmatchedLaunch([]byte(agent))
	wantAgent := shuttleengine.BackgroundTask{Kind: shuttleengine.BackgroundFork, ID: "agent7654321", Signal: shuttleengine.SignalTranscript}
	if len(got) != 1 || got[0] != wantAgent {
		t.Errorf("async Agent launch with no notification = %+v, want [%+v]", got, wantAgent)
	}

	fork := strings.Replace(agent, `"run_in_background":true`, `"subagent_type":"fork"`, 1)
	if got := transcriptHasUnmatchedLaunch([]byte(fork)); len(got) != 1 || got[0] != wantAgent {
		t.Errorf("fork launch with no notification = %+v, want [%+v]", got, wantAgent)
	}
}

// forkLaunchTranscript launches one fork, as Claude Code records it:
// an Agent call with subagent_type fork and no run_in_background flag.
const forkLaunchTranscript = `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"toolu_f","name":"Agent","input":{"description":"lens a","subagent_type":"fork"}}]}}
{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_f","content":"Async agent launched"}]},"toolUseResult":{"agentId":"a5e3629456cc7489a"}}
`

// TestOutstandingForks pins which forks the session transcript reports as still running.
// It reads the transcript from the project directory under HOME, which the test sets, so it is not parallel.
func TestOutstandingForks(t *testing.T) {
	tiergate.Require(t, 0)
	forkNotification := `{"type":"queue-operation","operation":"enqueue","content":"<task-notification>\n<task-id>a5e3629456cc7489a</task-id>\n</task-notification>"}` + "\n"
	wantFork := []shuttleengine.BackgroundTask{{Kind: shuttleengine.BackgroundFork, ID: "a5e3629456cc7489a", Signal: shuttleengine.SignalTranscript}}

	tests := []struct {
		name string
		// transcript is the session transcript's content; when absent is true, no transcript file is written.
		transcript string
		absent     bool
		want       []shuttleengine.BackgroundTask
		wantErr    bool
	}{
		{name: "fork with no notification is outstanding", transcript: forkLaunchTranscript, want: wantFork},
		{name: "fork named by a queued notification has finished", transcript: forkLaunchTranscript + forkNotification},
		{
			name:       "fork launch with no tool result yet is outstanding",
			transcript: strings.SplitAfter(forkLaunchTranscript, "\n")[0],
			want:       []shuttleengine.BackgroundTask{{Kind: shuttleengine.BackgroundFork, Signal: shuttleengine.SignalTranscript}},
		},
		{name: "a background shell is no fork", transcript: monitorLaunchTranscript + forkLaunchTranscript + forkNotification},
		{name: "a missing transcript is an error", absent: true, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			workdir := "/home/op/forks"
			sessionID := "sess-forks"
			if !tt.absent {
				projectDir := filepath.Join(home, ".claude", "projects", encodeForTest(workdir))
				if err := os.MkdirAll(projectDir, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(projectDir, sessionID+".jsonl"), []byte(tt.transcript), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			got, err := New().OutstandingForks(sessionID, workdir)

			if (err != nil) != tt.wantErr {
				t.Fatalf("OutstandingForks() error = %v; want error %v", err, tt.wantErr)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("OutstandingForks() = %+v; want %+v", got, tt.want)
			}
		})
	}
}
