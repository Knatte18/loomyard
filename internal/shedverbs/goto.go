// goto.go implements the generic `goto` verb body: it moves a halted run onto a named row and leaves it paused.

package shedverbs

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/spf13/cobra"
)

// RunGoto moves the run spec describes onto the producer row named target,
// leaves it paused and returns the moved status.
// by is the caller label recorded on the goto entry, and the empty string records none.
// An error that wraps shedengine.ErrShedBusy means another holder has the run.
func RunGoto(ctx context.Context, spec *Spec, target, by string) (shedengine.Status, error) {
	if spec.Hooks.PreGoto != nil {
		if err := spec.Hooks.PreGoto(ctx, target); err != nil {
			return shedengine.Status{}, err
		}
	}

	if spec.EnsureStatusLockDir {
		if err := ensureStatusLockDir(spec.DecodeErrPrefix, spec.StatusLockPath); err != nil {
			return shedengine.Status{}, err
		}
	}

	return shedengine.Goto(shedengine.GotoRequest{
		StatusPath:     spec.StatusPath,
		LockPath:       spec.LockPath,
		StatusLockPath: spec.StatusLockPath,
		Producers:      spec.Routing.Producers,
		Target:         target,
		By:             by,

		RunID:                   spec.RunID,
		Commands:                spec.Commands,
		MissingStatusWayForward: spec.MissingStatusWayForward,
		PauseWayForward:         spec.PauseWayForward,
		Guard:                   spec.GotoGuard,
		AdmitRunning:            spec.GotoAdmitRunning,
		Admitted:                spec.GotoAdmitted,
	})
}

// recordingGoto returns a copy of s whose written goto is also recorded with the reason why.
// The move is recorded even when the recipe's own GotoAdmitted hook fails, since it is already written.
func (s *Spec) recordingGoto(why string) *Spec {
	recording := *s
	if s.RecordGoto == nil {
		return &recording
	}
	recording.GotoAdmitted = func(target string) error {
		s.RecordGoto(target, why)
		if s.GotoAdmitted == nil {
			return nil
		}
		return s.GotoAdmitted(target)
	}
	return &recording
}

// gotoCmd builds the generic `goto` subcommand.
// spec.BuildShed may be nil.
func gotoCmd(texts VerbTexts, spec *Spec) *cobra.Command {
	cmd := &cobra.Command{
		Use:         texts.Goto.Use,
		Short:       texts.Goto.Short,
		Long:        texts.Goto.Long,
		Annotations: map[string]string{clihelp.AudienceAnnotation: texts.Goto.Audience},
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			out := cmd.OutOrStdout()

			by := spec.Caller
			if flagBy, _ := cmd.Flags().GetString("by"); flagBy != "" {
				if flagBy != shedengine.CallerShed {
					clihelp.SetExit(ctx, output.Err(out, "goto --by takes only "+shedengine.CallerShed+", the label of lym's own automatic steps; way forward: re-run goto without --by"))
					return nil
				}
				by = flagBy
			}

			target, _ := cmd.Flags().GetString("to")
			if target == "" {
				names := make([]string, len(spec.Routing.Producers))
				for i, def := range spec.Routing.Producers {
					names[i] = def.Name
				}
				clihelp.SetExit(ctx, output.Err(out, fmt.Sprintf("goto requires --to <producer>; way forward: re-run goto with --to naming one of: %s", strings.Join(names, ", "))))
				return nil
			}

			why, _ := cmd.Flags().GetString("why")
			st, err := RunGoto(ctx, spec.recordingGoto(why), target, by)
			if err != nil {
				if errors.Is(err, shedengine.ErrShedBusy) {
					clihelp.SetExit(ctx, output.ErrFields(out, err.Error(), map[string]any{"kind": shedengine.ShedBusyKind}))
					return nil
				}
				clihelp.SetExit(ctx, output.Err(out, err.Error()))
				return nil
			}

			clihelp.SetExit(ctx, output.Ok(out, map[string]any{
				"status_file":      spec.StatusPath,
				"run_id":           spec.RunID,
				"current_producer": st.CurrentProducer,
				"state":            string(st.State),
			}))
			return nil
		},
	}
	cmd.Flags().String("to", "", "the producer row to move the run onto")
	cmd.Flags().String("why", "", "the reason for this call, recorded in the hub's event record")
	cmd.Flags().String("by", "", "the caller label lym's own automatic steps record; accepts "+shedengine.CallerShed+" alone")
	_ = cmd.Flags().MarkHidden("by")
	return cmd
}
