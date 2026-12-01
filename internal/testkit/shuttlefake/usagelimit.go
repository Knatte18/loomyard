// usagelimit.go holds the opt-in engines that read a provider's usage limit.
// A consumer whose runs a real shuttle runner holds at a usage limit builds on them.

package shuttlefake

import (
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

const (
	// UsageLimitLine is the events line the usage-limit engines read as a turn end the provider's usage limit ended.
	UsageLimitLine = "usage-limit"
	// TurnStartLine is the events line UsageLimitSignalEngine reads as the start of a turn.
	TurnStartLine = "turn-start"
)

// UsageLimitEngine embeds Engine and adds the usage-limit readings and an account switch that moves nothing.
// A line equal to UsageLimitLine is read as an EventStop carrying that line as its Raw;
// any other line is read as the embedded Engine reads it.
// The limit states ResetsAt as its reset, or none while ResetsAt is zero.
// Set ResetsAt before the run under test reads the limit.
type UsageLimitEngine struct {
	*Engine
	ResetsAt time.Time
}

var (
	_ shuttleengine.UsageLimitReader = (*UsageLimitEngine)(nil)
	_ shuttleengine.ActivityReader   = (*UsageLimitEngine)(nil)
	_ shuttleengine.AccountSwitcher  = (*UsageLimitEngine)(nil)
)

// ParseEvents reads each non-blank line of data alone.
func (e *UsageLimitEngine) ParseEvents(data []byte) ([]shuttleengine.Event, error) {
	var events []shuttleengine.Event
	for _, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if trimmed == UsageLimitLine {
			events = append(events, shuttleengine.Event{Kind: shuttleengine.EventStop, Message: "usage limit", Raw: []byte(trimmed)})
			continue
		}
		parsed, err := e.Engine.ParseEvents([]byte(line))
		if err != nil {
			return nil, err
		}
		events = append(events, parsed...)
	}
	return events, nil
}

// TurnEndUsageLimited reports whether turnEnd is the UsageLimitLine.
func (e *UsageLimitEngine) TurnEndUsageLimited(turnEnd shuttleengine.Event) bool {
	return string(turnEnd.Raw) == UsageLimitLine
}

// TurnEndActivity reads the UsageLimitLine as an API-error turn end the usage limit caused.
func (e *UsageLimitEngine) TurnEndActivity(turnEnd shuttleengine.Event) shuttleengine.TurnEndActivity {
	if !e.TurnEndUsageLimited(turnEnd) {
		return shuttleengine.TurnEndActivity{}
	}
	return shuttleengine.TurnEndActivity{
		APIError:     true,
		APIErrorText: "usage limit",
		UsageLimit:   shuttleengine.UsageLimit{Limited: true, ResetsAt: e.ResetsAt},
	}
}

// SwitchAccount answers that the worktree stays on its account, so the limit is waited out.
func (e *UsageLimitEngine) SwitchAccount(string, shuttleengine.Event) (bool, error) {
	return false, nil
}

// UsageLimitSignalEngine embeds UsageLimitEngine and adds the shuttleengine.SessionSignalParser reading.
// UsageLimitLine is read as an API-error turn end and TurnStartLine as a turn start; every other line is skipped.
type UsageLimitSignalEngine struct {
	*UsageLimitEngine
}

var _ shuttleengine.SessionSignalParser = (*UsageLimitSignalEngine)(nil)

// ParseSessionSignals returns the signals of data's complete lines in file order, and the bytes consumed.
func (e *UsageLimitSignalEngine) ParseSessionSignals(data []byte) ([]shuttleengine.SessionSignal, int) {
	end := strings.LastIndexByte(string(data), '\n') + 1
	var signals []shuttleengine.SessionSignal
	for _, line := range strings.Split(string(data[:end]), "\n") {
		switch trimmed := strings.TrimSpace(line); trimmed {
		case UsageLimitLine:
			signals = append(signals, shuttleengine.SessionSignal{Kind: shuttleengine.SessionSignalAPIErrorTurnEnd, Event: true, Raw: []byte(trimmed)})
		case TurnStartLine:
			signals = append(signals, shuttleengine.SessionSignal{Kind: shuttleengine.SessionSignalTurnStart, Raw: []byte(trimmed)})
		}
	}
	return signals, end
}
