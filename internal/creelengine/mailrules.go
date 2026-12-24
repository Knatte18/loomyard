// mailrules.go holds the mail verbs' pure checks.
// They cover the body and line limits and the refusals of a hold and of a post's interrupt.

package creelengine

import (
	"errors"
	"fmt"
	"math"
	"strings"
)

// validateBody returns nil when the body is not blank and is at most the byte cap.
// The cap bounds only a reply to an external sender.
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
// The answer holds for any id the message gets and whether or not it expects a reply.
// A fitting line arrives whole in a hook field.
func LineFits(from, body string) bool {
	return len(widestLine(from, body)) <= boundaryClaimBudget
}

// widestLine renders the longest line a message from from with that body can take.
func widestLine(from, body string) string {
	return MessageLine(Message{ID: math.MaxInt64, From: from, Body: body, ExpectReply: true})
}

// validateBodyPresent returns nil when the body is not blank.
func validateBodyPresent(body string) error {
	if strings.TrimSpace(body) == "" {
		return errors.New("creel: the message body is empty")
	}
	return nil
}

// lineOverBudget returns the error saying the line widest is over one claim's byte budget.
func lineOverBudget(widest string) error {
	return fmt.Errorf("creel: the message's line is %d bytes, over the %d-byte limit one hook delivery carries; write it to a file and mail the file's path", len(widest), boundaryClaimBudget)
}

// validateLine returns nil when the body is not blank,
// and the line of a message from from fits one claim's byte budget.
func validateLine(from, body string) error {
	if err := validateBodyPresent(body); err != nil {
		return err
	}
	if LineFits(from, body) {
		return nil
	}
	return lineOverBudget(widestLine(from, body))
}

// checkHoldRequest returns nil when sender may hold the strand target.
// A sender without privilege holds only itself,
// and an orch strand is held by a program only.
func checkHoldRequest(sender Sender, target string) error {
	if !sender.privileged() && sender.Name != target {
		return fmt.Errorf("creel: %s may not hold another strand; send it mail with `lym creel post`", sender.Name)
	}
	if isOrchName(target) && sender.Kind != KindProgram {
		return fmt.Errorf("creel: only a program may hold an orch strand, and %s is not one; send %s mail with `lym creel post`, or cycle the orch with `lym orch distill` or `lym orch refresh`", sender.Name, target)
	}
	return nil
}

// refuseUnhookedInterrupt returns nil when creelHooks is true.
// A target without creelHooks could not be handed the post.
func refuseUnhookedInterrupt(target string, creelHooks bool) error {
	if creelHooks {
		return nil
	}
	return fmt.Errorf("creel: %s runs no creel hook delivery, so post --interrupt cannot hand it the post; way forward: lym creel inject --interrupt %s <text>, which stops the turn and types the text, or a post without --interrupt, which the receiver gets by its typed notice or reminder", target, target)
}

// interruptRefusalError returns the error for an interrupt of target that refusal turned away.
// The error wraps cause, the error that carried the refusal, except when a pause was lifted.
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
