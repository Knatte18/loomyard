// interruptguard.go holds the guarded interrupt and the guarded rewind-picker close.
// Every interrupt key shuttle sends into a pane passes the pane guard here.
// The one exception is the rewind-picker close a send makes before it types.
package shuttleengine

import (
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/Knatte18/loomyard/internal/logger"
)

// ErrNoRunningTurn marks an interrupt refused because the pane shows no running turn: there is nothing to stop.
// A caller that only needs the turn stopped treats it as success.
var ErrNoRunningTurn = errors.New("shuttle: the pane shows no running turn, so there is nothing to interrupt; way forward: \"lym creel post <strand> <text>\" gives the agent a turn")

// ErrTurnNotShown marks an interrupt refused because the session's state says a turn runs while its pane shows none.
// No key was sent, and the turn may still be running, so a caller never treats it as a stopped turn.
var ErrTurnNotShown = errors.New("shuttle: the session's state says a turn runs, but its pane shows none, so no interrupt key was sent and the turn may go on; the pane's text is in lym's log; way forward: press Esc in the agent's pane, or interrupt it again")

// ErrRewindPickerOpen marks an operation that found the provider's rewind picker open in the pane.
// It does not wrap the busy-session error, so no caller retries a picker as a busy session.
var ErrRewindPickerOpen = errors.New("shuttle: the rewind picker was open in the pane")

// guardedInterrupt plays the engine's interrupt sequence into guid's pane
// only when it is a ready agent pane that shows a running turn.
// An open rewind picker is closed with one key and yields ErrRewindPickerOpen,
// and a pane with no running turn gets nothing and yields ErrNoRunningTurn.
// It yields ErrTurnNotShown instead, and logs the pane, when stateRunsTurn reports that a turn runs.
// The guard only withholds a key:
// a turn that ends between the capture and the key, or a capture quoting the running-turn hint,
// costs one key on an idle prompt, which opens nothing.
func guardedInterrupt(reed ReedOps, engine Engine, clock Clock, guid string, stateRunsTurn func() bool) error {
	if err := requireReadyAgentPane(reed, engine, guid); err != nil {
		return err
	}
	guard, ok := engine.(InterruptGuard)
	if !ok {
		return fmt.Errorf("shuttle: the engine has no running-turn reading, so no interrupt key is sent to strand %q", guid)
	}
	capture, err := reed.CapturePane(guid)
	if err != nil {
		return fmt.Errorf("shuttle: capture strand %q's pane before the interrupt: %w", guid, err)
	}
	if err := closeRewindPicker(reed, engine, clock, guid, capture); err != nil {
		return err
	}
	if !guard.RunningTurn(capture) {
		// The state is read after the capture, so a turn that ended in between reads as no running turn.
		if stateRunsTurn() {
			logTurnNotShown(reed, guid, capture)
			return fmt.Errorf("%w (strand %q)", ErrTurnNotShown, guid)
		}
		return fmt.Errorf("%w (strand %q)", ErrNoRunningTurn, guid)
	}
	return playInputs(reed, guid, engine.InterruptSequence())
}

// logTurnNotShown logs capture, the text of guid's pane, with the pane's width and height.
func logTurnNotShown(reed ReedOps, guid, capture string) {
	width, height, err := reed.PaneSize(guid)
	if err != nil {
		logger.Warn("shuttle: the pane shows no running turn though the session's state says one runs", "strandGUID", guid, "sizeError", err, "pane", capture)
		return
	}
	logger.Warn("shuttle: the pane shows no running turn though the session's state says one runs", "strandGUID", guid, "width", width, "height", height, "pane", capture)
}

// ErrInterruptClearFailed marks an interrupt whose key was sent but whose clear of the restored prompt did not finish.
// A caller treats the interrupt as sent: the turn was stopped, and only the box may still hold the restored text.
var ErrInterruptClearFailed = errors.New("shuttle: the interrupt key was sent, but clearing the prompt it restored did not finish; treat the interrupt as sent")

// clearRestoredPrompt empties the prompt the provider restored into guid's input box after lym's own interrupt key.
// It sends the provider's restored-prompt clear at most once, never an Escape, C-c or Enter,
// and only when the box holds text, the pane is ready with no running turn and the operator is not active.
// Otherwise it sends nothing and returns nil, and any text stays as a draft for the next send to hold on.
// It does the same for an engine that cannot read the running turn or clear a restored prompt.
// Text that survives the clear is only logged.
// An error wraps ErrInterruptClearFailed.
func clearRestoredPrompt(reed ReedOps, engine Engine, clock Clock, guid string) error {
	clearer, canClear := engine.(RestoredPromptClearer)
	guard, canGuard := engine.(InterruptGuard)
	if !canClear || !canGuard {
		return nil
	}
	read := func() (string, boxReading, error) {
		capture, err := boxCapture(reed, engine, guid)
		if err != nil {
			return "", boxReading{}, err
		}
		return capture, readBox(engine, capture), nil
	}
	settle := guard.InterruptSettle()
	clock.Sleep(settle)
	capture, box, err := read()
	if err != nil {
		return interruptClearFailed(guid, "capture the pane after the interrupt key", err)
	}
	if box.read && strings.TrimSpace(box.text) == "" {
		clock.Sleep(settle)
		if capture, box, err = read(); err != nil {
			return interruptClearFailed(guid, "capture the pane after the interrupt key", err)
		}
	}
	if !box.read || strings.TrimSpace(box.text) == "" {
		return nil
	}
	if engine.Startup(capture) != StartupReady || guard.RunningTurn(capture) {
		return nil
	}
	active, _, err := reed.OperatorActive(guid)
	if err != nil {
		return interruptClearFailed(guid, "read operator activity before the clear", err)
	}
	if active {
		return nil
	}
	if err := playInputs(reed, guid, clearer.RestoredPromptClearSequence(capture)); err != nil {
		return interruptClearFailed(guid, "clear the restored prompt", err)
	}
	clock.Sleep(engine.SubmitSettle())
	_, after, err := read()
	if err != nil {
		return interruptClearFailed(guid, "capture the pane after the clear", err)
	}
	if after.read && strings.TrimSpace(after.text) != "" {
		logger.Info("shuttle: the restored prompt survived its clear, sending nothing more", "strandGUID", guid)
	}
	return nil
}

// interruptClearFailed logs a failure after the interrupt key was sent and returns it wrapping ErrInterruptClearFailed.
func interruptClearFailed(guid, step string, err error) error {
	logger.Warn("shuttle: the interrupt key was sent but the restored-prompt clear failed", "strandGUID", guid, "step", step, "error", err)
	return fmt.Errorf("%w (strand %q: %s: %w)", ErrInterruptClearFailed, guid, step, err)
}

// refuseInterruptKey fails when inputs hold a key of the engine's interrupt sequence or a text holding a control character.
// Keys compare case-insensitively with tmux's "C-[" read as "Escape", since tmux delivers both as the ESC byte;
// a text is typed literally, so an ESC byte in it reaches the pane as the Escape key.
func refuseInterruptKey(engine Engine, inputs []PaneInput) error {
	interruptKeys := map[string]bool{}
	for _, input := range engine.InterruptSequence() {
		if input.Key != "" {
			interruptKeys[canonicalKeyName(input.Key)] = true
		}
	}
	for index, input := range inputs {
		if input.Key != "" && interruptKeys[canonicalKeyName(input.Key)] {
			return fmt.Errorf("shuttle: Inject: the inputs hold the interrupt key %q, which Inject never sends; way forward: \"lym creel interrupt <strand>\" sends it behind the pane guard", input.Key)
		}
		if control := strings.IndexFunc(input.Text, unicode.IsControl); control >= 0 {
			return fmt.Errorf("shuttle: Inject: input %d's text holds the control character %q, which Inject never types; way forward: send a key as a Key input, and the interrupt key through \"lym creel interrupt <strand>\"", index, []rune(input.Text[control:])[0])
		}
	}
	return nil
}

// canonicalKeyName lowercases a tmux key name and reads "C-[" as "escape".
func canonicalKeyName(key string) string {
	key = strings.ToLower(key)
	if key == "c-[" {
		return "escape"
	}
	return key
}

// closePickerBeforeSend closes an open rewind picker in a verified send's pane, so nothing is typed into the picker.
// It does nothing for an engine that cannot read the picker, and a failed capture skips the close.
func closePickerBeforeSend(sc sendContext) error {
	if _, ok := sc.engine.(RewindPickerReader); !ok {
		return nil
	}
	capture, err := sc.reed.CapturePane(sc.guid)
	if err != nil {
		return nil
	}
	return closeRewindPicker(sc.reed, sc.engine, sc.clock, sc.guid, capture)
}

// closeRewindPicker closes the provider's rewind picker when capture shows it, and otherwise does nothing.
// It sends exactly one key, the first key of the engine's interrupt sequence, and never selects an entry.
// It returns ErrRewindPickerOpen whether or not the key closed the picker:
// either the key closed the picker and nothing was typed or interrupted,
// or the picker or another dialog is still on screen.
func closeRewindPicker(reed ReedOps, engine Engine, clock Clock, guid, capture string) error {
	reader, ok := engine.(RewindPickerReader)
	if !ok || !reader.RewindPicker(capture) {
		return nil
	}
	var closeKey []PaneInput
	for _, input := range engine.InterruptSequence() {
		if input.Key != "" {
			closeKey = []PaneInput{input}
			break
		}
	}
	if err := playInputs(reed, guid, closeKey); err != nil {
		return fmt.Errorf("shuttle: close the rewind picker in strand %q: %w", guid, err)
	}
	if guard, ok := engine.(InterruptGuard); ok {
		clock.Sleep(guard.InterruptSettle())
	}
	after, err := reed.CapturePane(guid)
	if err != nil || !readBox(engine, after).read {
		return fmt.Errorf("%w: strand %q: one interrupt key was sent, but the picker or another dialog is still on screen; nothing more was sent, so close it in the pane, then retry", ErrRewindPickerOpen, guid)
	}
	return fmt.Errorf("%w: strand %q: one interrupt key closed it; nothing was typed or interrupted, so read the pane before giving the session a turn", ErrRewindPickerOpen, guid)
}
