// events_test.go tests the parsing of events.jsonl on a fixture JSONL of Stop, non-Stop, garbage, and blank lines.
// It pins the lenient skip of unrecognized lines, that Raw keeps each event's exact line, and the live-ask signal.

package claudeengine

import (
	"bytes"
	"testing"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestParseEvents_LenientFixture(t *testing.T) {
	tiergate.Require(t, 0)
	c := New()
	events, err := c.ParseEvents([]byte(fixtureJSONL))
	if err != nil {
		t.Fatalf("ParseEvents() error: %v", err)
	}

	if len(events) != 2 {
		t.Fatalf("ParseEvents() returned %d events; want 2 (fixture events: %+v)", len(events), events)
	}

	if events[0].Kind != shuttleengine.EventStop {
		t.Errorf("events[0].Kind = %v; want EventStop", events[0].Kind)
	}
	if events[0].Message != "first message" {
		t.Errorf("events[0].Message = %q; want %q", events[0].Message, "first message")
	}
	wantRaw0 := `{"hook_event_name":"Stop","last_assistant_message":"first message","session_id":"s1"}`
	if !bytes.Equal(events[0].Raw, []byte(wantRaw0)) {
		t.Errorf("events[0].Raw = %q; want %q", events[0].Raw, wantRaw0)
	}

	if events[1].Kind != shuttleengine.EventStop {
		t.Errorf("events[1].Kind = %v; want EventStop", events[1].Kind)
	}
	if events[1].Message != "second message" {
		t.Errorf("events[1].Message = %q; want %q", events[1].Message, "second message")
	}
	// Raw keeps the line's surrounding whitespace, which the parse itself trims.
	wantRaw1 := `  {"hook_event_name":"Stop","last_assistant_message":"second message","session_id":"s1"}  `
	if !bytes.Equal(events[1].Raw, []byte(wantRaw1)) {
		t.Errorf("events[1].Raw = %q; want %q", events[1].Raw, wantRaw1)
	}
}

func TestParseEvents_LiveAsk(t *testing.T) {
	tiergate.Require(t, 0)
	c := New()
	const line = `{"hook_event_name":"PreToolUse","tool_name":"AskUserQuestion","tool_input":{"questions":[{"question":"Which approach?"},{"question":"Proceed now?"}]}}`
	events, err := c.ParseEvents([]byte(line))
	if err != nil {
		t.Fatalf("ParseEvents() error: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("ParseEvents() returned %d events; want 1", len(events))
	}
	if events[0].Kind != shuttleengine.EventAsk {
		t.Errorf("events[0].Kind = %v; want EventAsk", events[0].Kind)
	}
	wantMessage := "Which approach?\nProceed now?"
	if events[0].Message != wantMessage {
		t.Errorf("events[0].Message = %q; want %q", events[0].Message, wantMessage)
	}
	if !bytes.Equal(events[0].Raw, []byte(line)) {
		t.Errorf("events[0].Raw = %q; want %q", events[0].Raw, line)
	}
}

func TestParseEvents_LiveAsk_UnexpectedShape(t *testing.T) {
	tiergate.Require(t, 0)
	c := New()
	const line = `{"hook_event_name":"PreToolUse","tool_name":"AskUserQuestion","tool_input":{"unexpected":true}}`
	events, err := c.ParseEvents([]byte(line))
	if err != nil {
		t.Fatalf("ParseEvents() error: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("ParseEvents() returned %d events; want 1", len(events))
	}
	// The hook_event_name and tool_name pair makes the line an ask, even with an unexpected tool_input.
	if events[0].Kind != shuttleengine.EventAsk {
		t.Errorf("events[0].Kind = %v; want EventAsk", events[0].Kind)
	}
	if events[0].Message != "" {
		t.Errorf("events[0].Message = %q; want empty (unexpected tool_input shape)", events[0].Message)
	}
}

func TestParseEvents_PreToolUse_OtherToolSkipped(t *testing.T) {
	tiergate.Require(t, 0)
	c := New()
	const line = `{"hook_event_name":"PreToolUse","tool_name":"Agent","tool_input":{}}`
	events, err := c.ParseEvents([]byte(line))
	if err != nil {
		t.Fatalf("ParseEvents() error: %v", err)
	}
	if len(events) != 0 {
		t.Errorf("ParseEvents() returned %d events; want 0 (non-AskUserQuestion PreToolUse skipped)", len(events))
	}
}

// fixtureJSONL mirrors a Stop-hook events.jsonl.
// Its garbage line simulates a partial or truncated append.
const fixtureJSONL = `{"hook_event_name":"Stop","last_assistant_message":"first message","session_id":"s1"}
{this is not valid json
{"hook_event_name":"SessionStart","session_id":"s1"}

` + `  {"hook_event_name":"Stop","last_assistant_message":"second message","session_id":"s1"}  ` + "\n"
