// mailrules.go holds the mail verbs' pure checks.
// They cover the body and line limits and the refusals of a hold and of a post's interrupt.

package creelengine

import (
	"errors"
	"fmt"
	"math"
	"strings"
)

// validateBody refuses an empty body and one over the cap.
// The cap bounds only a reply to an EXTERNAL sender, which only a waiting post receives and no claim hands out.
func validateBody(body string) error {
	if strings.TrimSpace(body) == "" {
		return errors.New("creel: the message body is empty")
	}
	if len(body) > maxBodyBytes {
		return fmt.Errorf("creel: the message body is %d bytes, over the %d-byte limit; write it to a file and mail the file's path", len(body), maxBodyBytes)
	}
	return nil
}

// LineFits reports whether the line of a message from from with that body fits one claim's byte budget.
// It measures the widest id an int64 takes and the longer, marked form.
// The answer then never depends on the id the post gets or on whether it expects a reply.
// A line within that budget has no more UTF-16 units than a hook field keeps, so a fitting line always arrives whole.
func LineFits(from, body string) bool {
	return len(widestLine(from, body)) <= boundaryClaimBudget
}

// widestLine renders the longest line a message from from with that body can take.
func widestLine(from, body string) string {
	return MessageLine(Message{ID: math.MaxInt64, From: from, Body: body, ExpectReply: true})
}

// validateBodyPresent refuses an empty body.
func validateBodyPresent(body string) error {
	if strings.TrimSpace(body) == "" {
		return errors.New("creel: the message body is empty")
	}
	return nil
}

// lineOverBudget is the refusal of a message whose widest line is over the bytes one hook delivery carries.
func lineOverBudget(widest string) error {
	return fmt.Errorf("creel: the message's line is %d bytes, over the %d-byte limit one hook delivery carries; write it to a file and mail the file's path", len(widest), boundaryClaimBudget)
}

// validateLine refuses an empty body and one whose line does not fit one hook delivery.
func validateLine(from, body string) error {
	if err := validateBodyPresent(body); err != nil {
		return err
	}
	if LineFits(from, body) {
		return nil
	}
	return lineOverBudget(widestLine(from, body))
}

// checkHoldRequest refuses a hold of the strand target that sender may not take.
// A sender without privilege holds only itself, and an orch strand is held by a program only.
func checkHoldRequest(sender Sender, target string) error {
	if !sender.privileged() && sender.Name != target {
		return fmt.Errorf("creel: %s may not hold another strand; send it mail with `lym creel post`", sender.Name)
	}
	if isOrchName(target) && sender.Kind != KindProgram {
		return fmt.Errorf("creel: only a program may hold an orch strand, and %s is not one; send %s mail with `lym creel post`, or cycle the orch with `lym orch distill` or `lym orch refresh`", sender.Name, target)
	}
	return nil
}

// refuseUnhookedInterrupt refuses a post's interrupt of a target without creel's hook delivery.
// Such a target could not be handed the post.
func refuseUnhookedInterrupt(target string, creelHooks bool) error {
	if creelHooks {
		return nil
	}
	return fmt.Errorf("creel: %s runs no creel hook delivery, so post --interrupt cannot hand it the post; way forward: lym creel inject --interrupt %s <text>, which stops the turn and types the text, or a post without --interrupt, which the receiver gets by its typed notice or reminder", target, target)
}

// interruptRefusalError words an interrupt refusal for a post to target, by the refusal's kind.
// cause is the error that carried the refusal, which every wording but a lifted pause's wraps.
func interruptRefusalError(target string, refusal *interruptRefusal, cause error) error {
	switch refusal.kind {
	case refusalHold:
		return fmt.Errorf("%w; nothing was interrupted or posted; way forward: post without --interrupt, which stores the mail for the receiver now, or post --interrupt again after the hold ends", cause)
	case refusalPauseLifted:
		return fmt.Errorf("creel: the pause covering %s was lifted before the interrupt, so nothing was interrupted or posted; way forward: run lym creel post --interrupt %s <text> again", target, target)
	default:
		return fmt.Errorf("%w; nothing was interrupted or posted; way forward: post without --interrupt, which stores the mail for the receiver now, or post --interrupt again once the pause record reads", cause)
	}
}
