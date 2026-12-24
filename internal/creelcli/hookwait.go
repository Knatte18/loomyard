// hookwait.go implements the hidden `hook-wait` verb.
// It is the idle waiter that holds a strand open until its session is woken with its mail.

package creelcli

import (
	"errors"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

// hookWaitVerb is the name of the hidden `hook-wait` verb.
const hookWaitVerb = "hook-wait"

// hookWaitCmd builds the hidden `hook-wait` subcommand.
// It prints nothing to standard output.
// When the session is woken with claimed mail and the acknowledgement is sent, the command exits with the wake code;
// otherwise it exits 0.
// The claimed lines can stay on standard error after an exit of 0.
func hookWaitCmd() *cobra.Command {
	return &cobra.Command{
		Use:         hookWaitVerb + " <engine>",
		Short:       "hold the caller strand's idle waiter until the daemon wakes it with its mail (run by the hook)",
		Hidden:      true,
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceInternal, clihelp.WaitingProcessAnnotation: clihelp.AnnotationEnabled},
		Long: `hook-wait reads the engine's hook input from standard input and holds the
caller strand's idle waiter open on the daemon, with no timeout of its own: the
hook entry's timeout bounds it. When the daemon wakes the idle strand with its
mail, hook-wait writes the claimed [creel] lines to standard error as the
engine's wake text, acknowledges them and exits with the engine's wake code, 2
for Claude, which wakes the session with the mail. An engine no hook exit wakes,
Codex, starts the woken turn with the lines itself before they are
acknowledged, and hook-wait then exits 0. The wait is never resumed
once a ring reached it. A call from a subagent or fork, a waiter a newer one
superseded, an unreachable daemon, any refusal, a ring whose lines could not be
written and a ring whose acknowledgement could not be sent exit 0 and print
nothing more, so the waiter exits with the wake code only once it wrote the
lines and sent the acknowledgement, whether or not the daemon confirmed it.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			clihelp.SetExit(cmd.Context(), hookWait(cmd, args[0]))
			return nil
		},
	}
}

// hookWaitExit returns hook-wait's exit code from the wake code, whether lines were written and the call's error.
// It returns 0 when no lines were written, since nothing woke the session.
// It returns 0 when the acknowledgement was not sent, so the mail stays unread.
// Otherwise it returns the wake code, since the session was woken,
// whether or not the acknowledgement was confirmed.
func hookWaitExit(wakeCode int, wroteLines bool, err error) int {
	if !wroteLines || errors.Is(err, creelengine.ErrAckUnsent) {
		return 0
	}
	return wakeCode
}

// wakeSession wakes the idle session whose waiter hook input is payload, with text as the claimed mail lines.
// It returns the exit code of the command, and an error only when the session was not woken.
// If the renderer can wake the session itself, the exit code is 0 and the text is handed to it.
// Otherwise the wake text is written to standard error, and the exit code is the renderer's wake code.
func wakeSession(renderer shuttleengine.ToolBoundaryContextRenderer, payload []byte, text string, stderr io.Writer) (int, error) {
	if waker, ok := renderer.(shuttleengine.IdleWaker); ok {
		return 0, waker.WakeIdle(payload, text)
	}
	out, code := renderer.RewakeOutput(text)
	if _, err := stderr.Write(out); err != nil {
		return 0, err
	}
	return code, nil
}

// hookWait holds a strand's idle waiter for the named engine and returns the exit code the command sets.
// Mail stays unread unless the session was woken with it.
func hookWait(cmd *cobra.Command, engine string) int {
	renderer, ok := shuttleengines.ToolBoundaryRenderer(engine)
	if !ok {
		return 0
	}
	payload, err := io.ReadAll(cmd.InOrStdin())
	if err != nil {
		return 0
	}
	input, err := renderer.HookInput(payload)
	if err != nil || input.Subagent {
		return 0
	}
	client, err := hubClient(cmd.Context())
	if err != nil {
		return 0
	}
	var wakeCode int
	var wroteLines bool
	writeWake := func(resp creelengine.Response) error {
		lines := make([]string, len(resp.Messages))
		for i, msg := range resp.Messages {
			lines[i] = creelengine.MessageLine(msg)
		}
		code, err := wakeSession(renderer, payload, strings.Join(lines, "\n"), cmd.ErrOrStderr())
		if err != nil {
			return err
		}
		wakeCode, wroteLines = code, true
		return nil
	}
	_, err = client.Call(creelengine.Request{Verb: creelengine.VerbHookWait, Wait: true, TakesMail: true}, 0, writeWake)
	return hookWaitExit(wakeCode, wroteLines, err)
}
