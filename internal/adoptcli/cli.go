// cli.go builds the cobra command for the adopt module and renders the adopt's envelope.

package adoptcli

import (
	"context"
	"fmt"

	"github.com/Knatte18/loomyard/internal/battencli"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/sandboxhub"
	"github.com/spf13/cobra"
)

// Command returns the cobra command for the adopt module.
func Command() *cobra.Command {
	var req request
	var flags callFlags
	cmd := &cobra.Command{
		Use:   "adopt [<subject>...]",
		Short: "take over beam projects, or root, and the runs under them from another machine",
		// ArbitraryArgs lets the command pass a subject to RunE, where cobra would reject it as an unknown command.
		Args:        cobra.ArbitraryArgs,
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to carry on work on this machine that another of the operator's machines was running.

Records this machine as the owner of each subject named, a beam or the word root, and
carries on the runs under it here. A beam moves with its pair and the runs whose parent
is its worktree; a nested beam keeps its owner. root moves the prime and the runs whose
parent is the prime. A task is never named: it moves with its beam or with root.
It runs from the prime and from any beam.

It prints each step as it ends: a pushed Bolt commit writes the hold, the owners and
this machine's registry entry, each pair is added from origin, or completed when it stands
half-made, each run another machine left is taken over with a pushed entry, the hub catches up, root also deploys, the
workspace follows, and the hub's adopt gate runs in each subject's worktree. Each subject is brought up after the check;
an orch session passes --no-orch by default. The envelope then names
"lym beam start <subject>" for each orch that is down. A green check clears the hold. A failing
one keeps the hold, with its try counts, and files a fix task unless the refusal says why none
was filed; the call exits non-zero. A re-run goes on from the tracked state. While another machine holds the hub, a plain
adopt refuses, naming it and its time. --take-hold moves that hold here and is the operator's alone.
A dev build refuses outside its sandbox hubs.

--here pulls Bolt and ends owned_here when no other machine owns the subject,
and does nothing in a worktree that is neither the prime nor a beam.
--archives runs no step.

Example:
  lym adopt payments
  lym adopt root
  lym adopt --all
  lym adopt --here
  lym adopt --archives root`,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			out := cmd.OutOrStdout()
			location, prime, err := resolveCall(ctx)
			if err != nil {
				err = movedHubCause(ctx, "lym adopt", err)
				clihelp.SetExit(ctx, output.Err(out, err.Error()))
				return nil
			}
			req.Slugs = args
			if flags.Archives {
				deps, err := hubArchiveDeps(prime)
				if err != nil {
					clihelp.SetExit(ctx, output.Err(out, err.Error()))
					return nil
				}
				clihelp.SetExit(ctx, runArchives(deps, req, flags, out))
				return nil
			}
			if err := sandboxhub.RefuseDevBuild(prime.HubPath); err != nil {
				clihelp.SetExit(ctx, output.Err(out, fmt.Sprintf("lym adopt: %v", err)))
				return nil
			}
			if err := orchcli.RefuseMovedHub(prime.HubPath); err != nil {
				clihelp.SetExit(ctx, output.Err(out, fmt.Sprintf("lym adopt: %v", err)))
				return nil
			}
			deps, err := hubCallerDeps(prime)
			if err != nil {
				clihelp.SetExit(ctx, output.Err(out, err.Error()))
				return nil
			}
			deps.Worktree = location.WorktreeName
			clihelp.SetExit(ctx, runAdopt(deps, req, flags, out))
			return nil
		},
	}
	cmd.Flags().BoolVar(&req.All, "all", false, "adopt root and every open self-driven beam project")
	cmd.Flags().BoolVar(&req.TakeHold, "take-hold", false, "move another machine's hold over the same subjects here; the operator's alone")
	cmd.Flags().BoolVar(&req.NoOrch, "no-orch", false, "start each dobby and leave its orch down")
	cmd.Flags().BoolVar(&flags.Here, "here", false, "adopt the subject of the worktree this runs in when another machine owns it")
	cmd.Flags().BoolVar(&flags.Archives, "archives", false, "list the owner archive tags of the named subjects whose commits origin's branches lack")
	cmd.AddCommand(checkCmd())
	return cmd
}

// resolveCall returns the location of the command's working directory and the prime of the hub it belongs to.
func resolveCall(ctx context.Context) (location, prime *lymcwd.Location, err error) {
	cwd, err := lymcwd.CwdFrom(ctx)
	if err != nil {
		return nil, nil, err
	}
	location, err = lymcwd.Resolve(cwd)
	if err != nil {
		return nil, nil, err
	}
	prime, err = battencli.ResolveBattenPrime(location)
	return location, prime, err
}

// movedHubCause returns why the worktree of the command did not resolve.
// A hub that holds the working directory gives its refusal, headed by verb, when it was moved or copied by hand.
// So does one whose move did not finish.
// Every other call gets err back.
func movedHubCause(ctx context.Context, verb string, err error) error {
	cwd, cwdErr := lymcwd.CwdFrom(ctx)
	if cwdErr != nil {
		return err
	}
	if moved := orchcli.RefuseMovedHubAbove(cwd); moved != nil {
		return fmt.Errorf("%s: %w", verb, moved)
	}
	return err
}

// adoptFields returns the fields of the adopt envelope for result.
// The always-present fields are slugs and prime_recorded.
// Every other field appears only when result holds its value.
func adoptFields(result outcome) map[string]any {
	slugs := result.Slugs
	if slugs == nil {
		slugs = []slugOutcome{}
	}
	fields := map[string]any{
		"slugs":          slugs,
		"prime_recorded": result.PrimeRecorded,
	}
	if result.Hold != nil {
		fields["hold"] = result.Hold
	}
	if result.FixTask != "" {
		fields["fix_task"] = result.FixTask
	}
	if result.PrimeCheck != "" {
		fields["prime_check"] = result.PrimeCheck
	}
	if len(result.CheckLines) > 0 {
		fields["check_lines"] = result.CheckLines
	}
	if result.Deploy != nil {
		fields["deploy"] = result.Deploy
	}
	if len(result.Warnings) > 0 {
		fields["warnings"] = result.Warnings
	}
	if result.PrimeBeamSteps != nil {
		fields["prime_beam_steps"] = result.PrimeBeamSteps
	}
	if result.PrimeBeamWarning != "" {
		fields["prime_beam_warning"] = result.PrimeBeamWarning
	}
	if result.PrimeBeamWayForward != "" {
		fields["prime_beam_way_forward"] = result.PrimeBeamWayForward
	}
	if command := archivesCommand(result); command != "" {
		fields["archives"] = command
	}
	return fields
}
