// pause.go implements the generic `pause` verb body: with no flag it sets the shared pause-requested flag the running phase machine consumes at its next producer boundary, and with --before, --after or --clear it records or removes a stop condition the engine fires at a named producer.

package shedverbs

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/spf13/cobra"
)

// pauseFlags are the values of the pause verb's four flags.
type pauseFlags struct {
	// before and after name the producer a condition is recorded for, empty when the flag is absent.
	before string
	after  string
	// clear removes both recorded conditions.
	clear bool
	// by is the caller label stored beside the request the pause records, empty when the flag is absent.
	by string
}

// conditional reports whether a condition flag is present;
// --by alone is a label, not a condition.
func (f pauseFlags) conditional() bool {
	return f.before != "" || f.after != "" || f.clear
}

// applyPauseConditions returns cur with the flags applied, and the envelope keys the answer adds.
// --before and --after record the condition in their slot, replacing a recorded one, and leave pause_requested alone.
// Each also stores the --by label in its own slot, replacing the recorded label with its condition.
// --clear removes both conditions and their labels and leaves pause_requested alone.
func applyPauseConditions(cur shedengine.Status, flags pauseFlags, producers []shedengine.ProducerDef) (shedengine.Status, map[string]any, error) {
	if flags.clear && (flags.before != "" || flags.after != "") {
		return cur, nil, errors.New("shedverbs: pause --clear cannot be combined with --before or --after; way forward: run pause --clear alone, then pause --before or --after")
	}
	names := make([]string, len(producers))
	for i, def := range producers {
		names[i] = def.Name
	}
	for _, target := range []string{flags.before, flags.after} {
		if target == "" {
			continue
		}
		if !slices.Contains(names, target) {
			return cur, nil, fmt.Errorf("shedverbs: pause target %s names no producer; way forward: re-run pause with --before or --after naming one of: %s", target, strings.Join(names, ", "))
		}
	}

	extras := map[string]any{}
	if flags.clear {
		if cur.PauseBefore != "" {
			extras["removed_before"] = cur.PauseBefore
		}
		if cur.PauseAfter != "" {
			extras["removed_after"] = cur.PauseAfter
		}
		cur.PauseBefore = ""
		cur.PauseAfter = ""
		cur.PauseBeforeBy = ""
		cur.PauseAfterBy = ""
	}
	if flags.before != "" {
		if cur.PauseBefore != "" {
			extras["replaced_before"] = cur.PauseBefore
		}
		cur.PauseBefore = flags.before
		cur.PauseBeforeBy = flags.by
	}
	if flags.after != "" {
		if cur.PauseAfter != "" {
			extras["replaced_after"] = cur.PauseAfter
		}
		cur.PauseAfter = flags.after
		cur.PauseAfterBy = flags.by
	}
	extras["before"] = cur.PauseBefore
	extras["after"] = cur.PauseAfter
	return cur, extras, nil
}

// pauseCmd builds the generic `pause` subcommand from texts (build-time help text) and spec.
// spec must be filled before the command runs;
// a nil spec.BuildShed is legal.
func pauseCmd(texts VerbTexts, spec *Spec) *cobra.Command {
	var flags pauseFlags
	cmd := &cobra.Command{
		Use:         texts.Pause.Use,
		Short:       texts.Pause.Short,
		Long:        texts.Pause.Long,
		Annotations: map[string]string{clihelp.AudienceAnnotation: texts.Pause.Audience},
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			out := cmd.OutOrStdout()

			if flags.by == shedengine.CallerShed {
				clihelp.SetExit(ctx, output.Err(out, "pause --by does not take "+shedengine.CallerShed+", the label of lym's own automatic steps; way forward: re-run pause with your own label, such as --by operator"))
				return nil
			}

			if spec.EnsureStatusLockDir {
				if err := ensureStatusLockDir(spec.DecodeErrPrefix, spec.StatusLockPath); err != nil {
					clihelp.SetExit(ctx, output.Err(out, err.Error()))
					return nil
				}
			}

			var extras map[string]any
			err := state.UpdateJSON(spec.StatusPath, spec.StatusLockPath, func(cur shedengine.Status, found bool) (shedengine.Status, error) {
				if !found {
					return shedengine.Status{}, errors.New(spec.PauseAbsentMessage)
				}
				if !flags.conditional() {
					if spec.Hooks.BarePause != nil {
						return cur, spec.Hooks.BarePause(cur)
					}
					// A repeat request without --by keeps the label the earlier request recorded, bar a trial's or an orch's:
					// those label their own requests, so an unlabelled repeat comes from someone else.
					if flags.by != "" || !cur.PauseRequested || AsksForOwnPause(cur.PauseRequestedBy) {
						cur.PauseRequestedBy = flags.by
					}
					cur.PauseRequested = true
					return cur, nil
				}
				applied, added, err := applyPauseConditions(cur, flags, spec.Routing.Producers)
				extras = added
				return applied, err
			})
			if err != nil {
				clihelp.SetExit(ctx, output.Err(out, err.Error()))
				return nil
			}

			envelope := map[string]any{"status_file": spec.StatusPath}
			for key, value := range extras {
				envelope[key] = value
			}
			clihelp.SetExit(ctx, output.Ok(out, envelope))
			return nil
		},
	}
	cmd.Flags().StringVar(&flags.before, "before", "", "pause before this producer runs")
	cmd.Flags().StringVar(&flags.after, "after", "", "pause after this producer returns a routed running outcome")
	cmd.Flags().BoolVar(&flags.clear, "clear", false, "remove both recorded pause conditions and their labels")
	cmd.Flags().StringVar(&flags.by, "by", "", "free-text label of the caller, such as operator, recorded beside the pause and shown in the paused run's pause_reason; "+shedengine.CallerShed+" is reserved")
	return cmd
}
