// run.go implements the `run` shuttle verb: the flag-to-Spec mapper that turns a "lym shuttle run"
// invocation into a blocking shuttleengine.Runner.Run call and prints its classified outcome as a
// single JSON envelope.
// A run's repeatable --skill is loaded in the session's first turn, in the order given, before the prompt.
// The claude engine's session scope turns a plugin on only for a session that preloads one of its skills.
// A skill the session reports missing is asked for once more;
// any skill still unloaded, unknown to the provider, or not confirmed in time is skipped with a logged warning.
// An engine that cannot load skills refuses the run.
// A --anchor hidden run is refused because reed starts no command for a hidden strand.
// A session that died stalled on an API error ends with outcome died and deathCause api-error.

package shuttlecli

import (
	"fmt"
	"os"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/spf13/cobra"
)

// identityFields returns the error-envelope fields naming the run a failed Run call had already
// started, or nil when it failed before any strand existed (a flag, config, or validation error,
// where every field would be empty and an all-empty-string envelope only adds noise).
func identityFields(result shuttleengine.Result) map[string]any {
	if result.StrandGUID == "" && result.SessionID == "" && result.RunDir == "" {
		return nil
	}
	return map[string]any{
		"guid":      result.StrandGUID,
		"sessionId": result.SessionID,
		"runDir":    result.RunDir,
	}
}

// callerMayPush reports whether a session started by the caller of strand name strand may run git push.
// It may for an orchestrator and for a caller with an empty name, which stands outside every strand.
func callerMayPush(strand string) bool {
	if strand == "" {
		return true
	}
	name, err := agentname.Parse(strand)
	return err == nil && name.Role == agentname.RoleOrch
}

// runCmd builds the `run` subcommand, validating flags and blocking on runner.Run
// until a terminal outcome is reached. All outcomes (done/died/timeout) report
// success; only mechanism failures (flag errors, read errors, engine errors) report errors.
func (c *shuttleCLI) runCmd() *cobra.Command {
	var (
		prompt      string
		promptFile  string
		outputFiles []string
		model       string
		advisor     string
		interactive bool
		role        string
		round       string
		parent      string
		anchor      string
		focus       bool
		timeout     time.Duration
		keepPane    bool
		skills      []string
	)

	cmd := &cobra.Command{
		Use:         "run",
		Short:       "run one agent turn and block until it reaches a classified outcome",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator, clihelp.WaitingProcessAnnotation: clihelp.AnnotationEnabled},
		Long: `run starts one shuttle agent, blocks until it reaches a classified
outcome (done/died/timeout), and prints it as one JSON envelope.
A run's output files ARE its return value: "done" means every
--output-file entry now exists.
A turn end without them holds the run: it waits until the outputs exist,
the pane dies or the deadline passes; an interactive run is answered in
its pane.
The session may git push, which checks no secrets, only when your own
shell or an orch starts it.

A run's strand opens in a detached window of its own; --focus=false keeps
the viewer where it is, unless they stand on the paused window, or on the
shell window having typed nothing there.

An --output-file entry is absolute or relative to the WORKTREE ROOT, not
the shell's cwd. The run is refused when one already exists at its start,
since a stale file would satisfy the contract at once.

Example (autonomous):
  lym shuttle run --prompt "review this diff" --output-file review.md --output-file findings.json

Example (interactive, answered in the pane):
  lym shuttle run --prompt-file task.md --output-file result.md --interactive

--model chooses the engine, model and effort as a model spec, the form
lym shuttle open takes:
  <alias>[<effort>]               an alias from the model registry, e.g. sonnet[medium] or luna[high]
  <engine>:<model-id>[<effort>]   an engine and a provider model id, e.g. claude:claude-opus-5-5[max]
The alias's engine runs the session, as the registry names it
(lym shuttle open --list-models prints it), and the bracket overrides the
alias's default effort. Without --model the run gets the engine of
` + engineName() + ` and the provider's default model and effort.
A model the provider reports unknown, on an engine that reads that report,
ends the run at once with outcome api-error and the error in apiError.

--advisor names the model this run alone consults through Claude Code's
advisor tool; codex refuses it.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()

			// PersistentPreRunE has already emitted its own error envelope and recorded an exit
			// code when it aborted, and clihelp.Abort does not stop cobra from running this RunE.
			// Emitting a second envelope after it produced TWO JSON objects on one invocation,
			// which breaks every caller that unmarshals the output as one object — this package's
			// own smoke tests included — and reported the SECONDARY problem after the primary one
			// with nothing saying which to fix first.
			// This guard costs nothing the flag checks below were written for: when the pre-run
			// succeeded, ShouldAbort is false and a bad flag combination is still reported as its
			// own flag error rather than being swallowed by an already-recorded exit code.
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}

			// Validate flag shape before ever touching c.runner, so a bad flag combination is
			// reported as its own flag error.
			havePrompt := prompt != ""
			havePromptFile := promptFile != ""
			if havePrompt == havePromptFile {
				msg := "exactly one of --prompt or --prompt-file is required"
				if havePrompt {
					msg = "--prompt and --prompt-file are mutually exclusive"
				}
				clihelp.SetExit(cmd.Context(), output.Err(out, msg))
				return nil
			}
			if len(outputFiles) == 0 {
				clihelp.SetExit(cmd.Context(), output.Err(out, "--output-file must be given at least once"))
				return nil
			}

			if anchor != string(render.AnchorOwnWindow) {
				msg := fmt.Sprintf("invalid --anchor %q; want %s", anchor, render.AnchorOwnWindow)
				if anchor == string(render.AnchorHidden) {
					msg += fmt.Sprintf(": reed starts no command for a %s strand, so its provider never starts, and --focus=false leaves a viewer on another agent's window where they are", render.AnchorHidden)
				}
				clihelp.SetExit(cmd.Context(), output.Err(out, msg))
				return nil
			}

			promptText := prompt
			if havePromptFile {
				data, err := os.ReadFile(promptFile)
				if err != nil {
					clihelp.SetExit(cmd.Context(), output.Err(out, fmt.Sprintf("read --prompt-file: %v", err)))
					return nil
				}
				promptText = string(data)
			}

			var choice shuttleengine.ModelChoice
			if model != "" {
				resolved, err := c.resolveModelSpec(model)
				if err != nil {
					clihelp.SetExit(cmd.Context(), output.Err(out, fmt.Sprintf("--model: %v", err)))
					return nil
				}
				choice = resolved
			}

			// The text is the operator's own, rendered for no engine, so it is marked hand-written in place of a prompt engine.
			// The worktree may be one whose commits lym never pushes, so the session may push.
			// A caller that is refused the push itself starts a session that gets none either.
			spec := shuttleengine.Spec{
				Prompt:            promptText,
				HandWrittenPrompt: true,
				AllowPush:         callerMayPush(os.Getenv(agentname.StrandNameEnv)),
				OutputFiles:       outputFiles,
				ModelChoice:       choice,
				Advisor:           advisor,
				Interactive:       interactive,
				Role:              role,
				Round:             round,
				Parent:            parent,
				Skills:            skills,
				Display: render.Display{
					Anchor:     render.Anchor(anchor),
					Focus:      focus,
					KeepViewer: !focus,
				},
				Timeout:  timeout,
				KeepPane: keepPane,
			}

			result, err := c.runner.Run(spec)
			if err != nil {
				// A mechanism failure after the strand registered still carries the run's
				// identity (see Run.Wait), and that is exactly when the operator needs it: no
				// cleanup ran, so the run dir is still on disk and the strand may still be
				// live. Emit those three whenever they exist rather than the bare message,
				// which left an operator with nothing to attach to or tear down.
				clihelp.SetExit(cmd.Context(), output.ErrFields(out, err.Error(), identityFields(result)))
				return nil
			}

			fields := map[string]any{
				"outcome":              string(result.Outcome),
				"sessionId":            result.SessionID,
				"guid":                 result.StrandGUID,
				"lastAssistantMessage": result.LastAssistantMessage,
				"runDir":               result.RunDir,
			}
			if result.APIError != "" {
				fields["apiError"] = result.APIError
			}
			if result.DeathCause != "" {
				fields["deathCause"] = result.DeathCause
			}
			clihelp.SetExit(cmd.Context(), output.Ok(out, fields))
			return nil
		},
	}

	cmd.Flags().StringVar(&prompt, "prompt", "", "task prompt text (mutually exclusive with --prompt-file)")
	cmd.Flags().StringVar(&promptFile, "prompt-file", "", "path to a file whose contents become the task prompt")
	cmd.Flags().StringArrayVar(&outputFiles, "output-file", nil, "output file the agent must write (repeatable; required at least once; must not already exist; relative paths resolve against the worktree root)")
	cmd.Flags().StringVar(&model, "model", "", "model spec, <alias>[<effort>] or <engine>:<model-id>[<effort>]; empty defers to "+engineName()+" and the provider default")
	cmd.Flags().StringVar(&advisor, "advisor", "", "model this run alone consults through Claude Code's advisor tool, an alias such as opus or a full model id, at least as capable as the session's model (Claude Code 2.1.322 called it in a lym tmux run); empty sets no advisor")
	cmd.Flags().BoolVar(&interactive, "interactive", false, "run interactively (the agent may ask questions); default is autonomous")
	cmd.Flags().StringVar(&role, "role", "", "role token used to fill the strand-name template")
	cmd.Flags().StringVar(&round, "round", "", "round token used to fill the strand-name template")
	cmd.Flags().StringVar(&parent, "parent", "", "parent strand's guid")
	cmd.Flags().StringVar(&anchor, "anchor", string(render.AnchorOwnWindow), "placement: own-window; hidden is refused, since reed starts no command for a hidden strand")
	cmd.Flags().BoolVar(&focus, "focus", true, "give this strand tmux input focus; false moves the viewer to its window only from a paused or untouched shell window")
	cmd.Flags().DurationVar(&timeout, "timeout", 0, "wall-clock deadline before an in-progress run is classified as timed out (0 = config default)")
	cmd.Flags().BoolVar(&keepPane, "keep-pane", false, `leave the strand and its pane alive after a "done" outcome`)
	cmd.Flags().StringArrayVar(&skills, "skill", nil, "skill the session loads in its first turn, before the prompt; repeatable, loaded in the order given")

	return cmd
}
