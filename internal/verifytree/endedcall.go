// endedcall.go reads, from a verify command's log, the error a gate call ended on before any of its runs failed.

package verifytree

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/output"
)

// EndedCall is a gate call that ended on an error of its own, with no failed run.
type EndedCall struct {
	// Error is the error the call printed.
	Error string
	// ScopeRefused is set when the call could not derive its scope or scan its guard tests.
	// The tree's own code can cause that; it causes no other such end.
	ScopeRefused bool
}

// FindEndedCall returns the gate call that log shows ended on its own error, with no failed run.
// It reports false when log holds no error envelope, as when the gate process was killed.
// It also reports false when log shows a failed run.
func FindEndedCall(log string) (EndedCall, bool) {
	log = strings.ReplaceAll(log, "\r\n", "\n")
	envelope, ended := output.ErrorEnvelopeLine(log)
	if !ended {
		return EndedCall{}, false
	}
	_, _, runFailed := gateslot.FailedTier(log)
	if runFailed || slices.Contains(strings.Split(log, "\n"), gateslot.FailureReportHeader) {
		return EndedCall{}, false
	}
	var fields map[string]any
	if err := json.Unmarshal([]byte(envelope), &fields); err != nil {
		return EndedCall{}, false
	}
	message, _ := fields["error"].(string)
	return EndedCall{Error: message, ScopeRefused: fields[gateslot.ScopeRefusedKey] == true}, true
}
