// run.go implements the generic `run` verb body: it runs a *shedengine.Shed's whole phase machine in one call,
// from wherever the status file's current_producer currently sits,
// and reports the result as a JSON envelope.

package shedverbs

import (
	"errors"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/spf13/cobra"
)

// runCmd builds the generic `run` subcommand from texts (build-time help text) and spec.
// spec must be filled before the command runs.
func runCmd(texts VerbTexts, spec *Spec) *cobra.Command {
	return &cobra.Command{
		Use:         texts.Run.Use,
		Short:       texts.Run.Short,
		Long:        texts.Run.Long,
		Annotations: map[string]string{clihelp.AudienceAnnotation: texts.Run.Audience, clihelp.RunProcessAnnotation: clihelp.AnnotationEnabled, clihelp.WaitingProcessAnnotation: clihelp.AnnotationEnabled},
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			ctx := cmd.Context()
			out := cmd.OutOrStdout()

			if spec.Hooks.PreRun != nil {
				if err := spec.Hooks.PreRun(ctx); err != nil {
					clihelp.SetExit(ctx, output.Err(out, err.Error()))
					return nil
				}
			}

			if spec.BuildShed == nil {
				clihelp.SetExit(ctx, output.Err(out, "shedverbs: run: no BuildShed constructor configured"))
				return nil
			}
			shed, err := spec.BuildShed()
			if err != nil {
				clihelp.SetExit(ctx, output.Err(out, err.Error()))
				return nil
			}

			result, runErr := shed.Run(ctx)

			// PostRun stays here, before either envelope is written and on the hard-error arm below too;
			// Hooks.PostRun's field doc says why that placement is load-bearing.
			var extras map[string]any
			if spec.Hooks.PostRun != nil {
				extras = spec.Hooks.PostRun(ctx, result, runErr)
			}

			if runErr != nil {
				msg := runErr.Error()
				if errors.Is(runErr, shedengine.ErrShedBusy) && spec.RunBusyMessage != "" {
					msg = spec.RunBusyMessage
				}
				clihelp.SetExit(ctx, output.ErrFields(out, msg, extras))
				return nil
			}

			envelope := map[string]any{
				"outcome":         string(result.Outcome),
				"halted_producer": result.HaltedProducer,
				"reason":          result.Reason,
				"history_length":  len(result.History),
			}
			for k, v := range extras {
				envelope[k] = v
			}
			clihelp.SetExit(ctx, output.Ok(out, envelope))
			return nil
		},
	}
}
