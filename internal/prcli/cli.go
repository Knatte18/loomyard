// Package prcli is the `lym pr` command.
// Its `review` verb checks out a colleague's pull request in a review pair of its own.
// It opens a review agent in that pair, through `internal/prreview`.
// Its `remove` verb removes that pair with no origin step.
package prcli

import (
	"fmt"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchroute"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/prreview"
)

// Command returns the root cobra command of the pr module.
func Command() *cobra.Command {
	pr := &cobra.Command{
		Use:   "pr",
		Short: "review a pull request someone else opened, in a pair of its own",
		Long: `The verbs on a pull request the hub did not open. A pull request a beam or a
run opened is worked through "lym beam pr" and its run's PR-Review instead.`,
		RunE: clihelp.GroupRunE,
	}
	pr.AddCommand(reviewCmd(), removeCmd())
	return pr
}

// pullRequestNumber parses the pull request number a verb of the given name takes as its argument.
func pullRequestNumber(verb, arg string) (int, error) {
	number, err := strconv.Atoi(arg)
	if err != nil || number <= 0 {
		return 0, fmt.Errorf("lym pr %s: %q is no pull request number; pass the number GitHub shows, such as 325", verb, arg)
	}
	return number, nil
}

// primeOfCwd resolves the prime of the hub the command runs in.
func primeOfCwd(cmd *cobra.Command) (*lymcwd.Location, error) {
	cwd, err := lymcwd.CwdFrom(cmd.Context())
	if err != nil {
		return nil, err
	}
	location, err := lymcwd.Resolve(cwd)
	if err != nil {
		return nil, err
	}
	return orchroute.Prime(location)
}

func reviewCmd() *cobra.Command {
	var model string
	cmd := &cobra.Command{
		Use:         "review <number>",
		Short:       "check out a pull request's branch in a review pair and open a review agent in it",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Reads pull request <number> from the GitHub repository behind origin and
makes the pair pr-<number> from the prime, whose code branch is the pull
request's head branch tracking origin's at its head. Nothing is forked and
the add pushes nothing, and the author's branch moves only when the operator
pushes to it. The pair's records branch is named after the head branch: it is
adopted when origin already holds one of that name. The pair is recorded as a
review pair, so the dobby does not report it as an orphan while the pull
request is open; once it closes or merges, the dobby removes the pair as it
removes an orphan. "lym pr remove <number>" removes it sooner. Both removals
are local and push nothing, where "lym fabric remove" would push the records
branch to origin under the author's name.

It then opens the review agent in the pair as "lym shuttle open" does, with
the role pr-<number>-review and the skills agents.skills gives pr-reviewer,
on the model --model names. An agent that does not open leaves the pair
standing, and agent_error names the open to run by hand.

It runs anywhere in the hub and refuses, each naming its way forward:
  - an origin that is not on GitHub, or no GitHub token
  - a pull request that is closed or merged
  - a pull request from a fork, whose branch origin does not hold
  - a pair pr-<number> that already stands
  - a local branch of the head branch's name, which names deleting the stale
    copy in the prime or reviewing in the worktree that holds it
  - uncommitted tracked changes in the prime

Example:
  lym pr review 325`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			ctx, out := cmd.Context(), cmd.OutOrStdout()
			fail := func(err error) error {
				clihelp.SetExit(ctx, output.Err(out, err.Error()))
				return nil
			}
			number, err := pullRequestNumber("review", args[0])
			if err != nil {
				return fail(err)
			}
			prime, err := primeOfCwd(cmd)
			if err != nil {
				return fail(err)
			}
			heads, err := prreview.OriginHeads(prime)
			if err != nil {
				return fail(err)
			}
			result, err := prreview.Review(ctx, prime, prreview.Request{Number: number, Model: model}, prreview.Deps{Heads: heads, OpenAgent: prreview.OpenAgentWithShuttle})
			if err != nil {
				return fail(err)
			}
			fields := map[string]any{"slug": result.Slug, "branch": result.Branch, "path": result.Path, "url": result.URL, "agent": result.Agent}
			if result.AgentError != "" {
				fields["agent_error"] = result.AgentError
			}
			clihelp.SetExit(ctx, output.Ok(out, fields))
			return nil
		},
	}
	cmd.Flags().StringVar(&model, "model", "", "model spec of the review agent, <alias>[<effort>] or <engine>:<model-id>[<effort>]; empty defers to the provider default")
	return cmd
}

func removeCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:         "remove <number>",
		Short:       "remove a pull request's review pair with no origin step",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Ends the review agent of the pair pr-<number> and removes the pair. The
removal is local: it pushes nothing to origin, so the pair's records branch,
named after the pull request's head branch, never lands there under the
author's name. The pair's uncommitted paths are kept under a local snapshot
tag and its records under a local set-aside tag, which the result names.

It runs anywhere in the hub and refuses, naming the way forward, a pair that
the hub's review-pair record does not name, and a pair with uncommitted
changes unless --force is given.

Example:
  lym pr remove 325`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			ctx, out := cmd.Context(), cmd.OutOrStdout()
			fail := func(err error) error {
				clihelp.SetExit(ctx, output.Err(out, err.Error()))
				return nil
			}
			number, err := pullRequestNumber("remove", args[0])
			if err != nil {
				return fail(err)
			}
			prime, err := primeOfCwd(cmd)
			if err != nil {
				return fail(err)
			}
			slug := prreview.Slug(number)
			result, err := pairteardown.RemoveReviewPair(ctx, prime, slug, force)
			if err != nil {
				return fail(err)
			}
			clihelp.SetExit(ctx, output.Ok(out, map[string]any{"slug": slug, "snapshot_tag": result.Removal.SnapshotTag, "set_aside_tag": result.Removal.SetAsideTag}))
			return nil
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "remove the pair although it holds uncommitted changes")
	return cmd
}
