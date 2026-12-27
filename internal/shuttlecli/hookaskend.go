// hookaskend.go implements the hidden hook-ask-end verb for a session's after-tool-call hooks:
// it records in the run's events file that a call which waited on an answer has ended.

package shuttlecli

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

// hookAskEndCmd builds the hidden hook-ask-end verb for a session's after-tool-call hooks.
// It prints nothing on success;
// a failure goes to standard error and the exit code is 0 either way, so the hook never disturbs the session.
func hookAskEndCmd() *cobra.Command {
	return &cobra.Command{
		Use:    shuttleengine.AskEndHookVerb + " <engine> <events-file>",
		Short:  "record the end of a call that waited on an answer in a run's events file (run by the hook)",
		Hidden: true,
		Annotations: map[string]string{
			clihelp.AudienceAnnotation:        clihelp.AudienceInternal,
			clihelp.SkipStencilSeedAnnotation: clihelp.AnnotationEnabled,
		},
		Long: `hook-ask-end reads the engine's after-tool-call hook input from standard input.
When the call that ended had a permission dialog or question open, it appends that
end to the run's events file, so the session no longer reads as asking.
It needs no hub and reads no config. A failure goes to standard error, and the
exit code is always 0.`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			if err := hookAskEnd(cmd, args[0], args[1]); err != nil {
				fmt.Fprintln(cmd.ErrOrStderr(), "shuttle: "+err.Error())
			}
			return nil
		},
	}
}

// hookAskEnd records the call end that the hook input on the command's standard input describes.
// It goes through the named engine and lands in the events file at eventsPath.
func hookAskEnd(cmd *cobra.Command, engine, eventsPath string) error {
	recorder, ok := shuttleengines.AskEndRecorder(engine)
	if !ok {
		return fmt.Errorf("the engine %q has no ask-end hook; the registered engines: %s", engine, strings.Join(shuttleengines.Names(), ", "))
	}
	payload, err := io.ReadAll(cmd.InOrStdin())
	if err != nil {
		return fmt.Errorf("could not read the hook input: %w", err)
	}
	return recorder.RecordAskEnd(eventsPath, payload)
}
