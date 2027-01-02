// hookcommand.go holds the frame of the hidden verbs that a session's hooks run:
// their marks, their exit code, and the reading of their engine and hook input.

package shuttlecli

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

// standsAloneAnnotation is the cobra-annotation key of a shuttle verb that shares no resolution with the others:
// it needs neither the worktree's geometry nor its engines.
const standsAloneAnnotation = "lym.shuttle-stands-alone"

// hookAnnotations returns the annotations of a verb that a session's hook runs.
// They give its audience as lym itself and mark the verb as standing alone.
// They also keep the stencil seed pass out of the session's tool calls.
func hookAnnotations() map[string]string {
	return map[string]string{
		clihelp.AudienceAnnotation:        clihelp.AudienceInternal,
		clihelp.SkipStencilSeedAnnotation: clihelp.AnnotationEnabled,
		standsAloneAnnotation:             clihelp.AnnotationEnabled,
	}
}

// standsAlone reports whether cmd carries the mark of a verb that shares no resolution with the others.
func standsAlone(cmd *cobra.Command) bool {
	return cmd.Annotations[standsAloneAnnotation] == clihelp.AnnotationEnabled
}

// hookCommand completes command, which holds its use, texts and argument check, as a hidden verb that a hook runs.
// The verb runs run on its arguments.
// A failure goes to standard error and the exit code is 0 either way, so the hook never disturbs the session.
func hookCommand(command *cobra.Command, run func(cmd *cobra.Command, args []string) error) *cobra.Command {
	command.Hidden = true
	command.Annotations = hookAnnotations()
	command.RunE = func(cmd *cobra.Command, args []string) error {
		if err := run(cmd, args); err != nil {
			fmt.Fprintln(cmd.ErrOrStderr(), "shuttle: "+err.Error())
		}
		return nil
	}
	return command
}

// hookInput returns the named engine's side of a hook, as lookup finds it, and the hook input on cmd's standard input.
// hook names the hook in the refusal of an engine that has none, such as "ask-end hook".
func hookInput[Hook any](cmd *cobra.Command, engine string, lookup func(engine string) (Hook, bool), hook string) (Hook, []byte, error) {
	engineSide, ok := lookup(engine)
	if !ok {
		return engineSide, nil, fmt.Errorf("the engine %q has no %s; the registered engines: %s", engine, hook, strings.Join(shuttleengines.Names(), ", "))
	}
	payload, err := io.ReadAll(cmd.InOrStdin())
	if err != nil {
		return engineSide, nil, fmt.Errorf("could not read the hook input: %w", err)
	}
	return engineSide, payload, nil
}
