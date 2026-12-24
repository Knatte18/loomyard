// mailrules_test.go tables the mail verbs' pure checks with each refusal's whole text.

package creelengine

import (
	"errors"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestMailRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		empty    = "creel: the message body is empty"
		overLine = "creel: the message's line is 8193 bytes, over the 8192-byte limit one hook delivery carries; " +
			"write it to a file and mail the file's path"
		orchHeld = " is not one; send ly:orch mail with `lym creel post`, or cycle the orch with `lym orch distill` or `lym orch refresh`"
		stores   = "; nothing was interrupted or posted; way forward: post without --interrupt, " +
			"which stores the mail for the receiver now, or post --interrupt again "
	)
	cause := errors.New("creel: the cause")
	refusalOf := func(kind refusalKind) error {
		return interruptRefusalError("ly:review", &interruptRefusal{kind: kind, err: cause}, cause)
	}
	// The line limits below follow from the bytes a widest line from ly:impl adds beside its body.
	tests := []struct {
		name string
		got  error
		want string
	}{
		{"BodyEmpty", validateBody(""), empty},
		{"BodyBlank", validateBody(" \n\t"), empty},
		{"BodyOverCap", validateBody(strings.Repeat("a", 65537)), "creel: the message body is 65537 bytes, over the 65536-byte limit; write it to a file and mail the file's path"},
		{"BodyAtCap", validateBody(strings.Repeat("a", 65536)), ""},
		{"LineEmpty", validateLine("ly:impl", " "), empty},
		{"LineOverBudget", validateLine("ly:impl", strings.Repeat("a", 8077)), overLine},
		{"LineFits", validateLine("ly:impl", strings.Repeat("a", 8076)), ""},
		{"HoldOfAnotherStrand", checkHoldRequest(StrandSender("ly:impl"), "ly:review"), "creel: ly:impl may not hold another strand; send it mail with `lym creel post`"},
		{"HoldOfItself", checkHoldRequest(StrandSender("ly:impl"), "ly:impl"), ""},
		{"HoldByPrivileged", checkHoldRequest(ProgramSender("ly:BATTEN"), "ly:review"), ""},
		{"OrchHeldByOrch", checkHoldRequest(StrandSender("ly:orch"), "ly:orch"), "creel: only a program may hold an orch strand, and ly:orch" + orchHeld},
		{"OrchHeldByExternal", checkHoldRequest(Sender{Name: "ly:EXTERNAL", Kind: KindExternal}, "ly:orch"), "creel: only a program may hold an orch strand, and ly:EXTERNAL" + orchHeld},
		{"OrchHeldByProgram", checkHoldRequest(ProgramSender("ly:BATTEN"), "ly:orch"), ""},
		{"InterruptUnhooked", refuseUnhookedInterrupt("ly:review", false), "creel: ly:review runs no creel hook delivery, so post --interrupt cannot hand it the post; way forward: lym creel inject --interrupt ly:review <text>, which stops the turn and types the text, or a post without --interrupt, which the receiver gets by its typed notice or reminder"},
		{"InterruptHooked", refuseUnhookedInterrupt("ly:review", true), ""},
		{"RefusedByHold", refusalOf(refusalHold), "creel: the cause" + stores + "after the hold ends"},
		{"RefusedByLiftedPause", refusalOf(refusalPauseLifted), "creel: the pause covering ly:review was lifted before the interrupt, so nothing was interrupted or posted; way forward: run lym creel post --interrupt ly:review <text> again"},
		{"RefusedByUnreadablePause", refusalOf(refusalPauseUnreadable), "creel: the cause" + stores + "once the pause record reads"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := ""
			if tt.got != nil {
				got = tt.got.Error()
			}
			if got != tt.want {
				t.Errorf("%s refusal = %q; want %q", tt.name, got, tt.want)
			}
		})
	}
}
