// Package reviewcli is the `lym review` command.
// It files and releases the board task that reviews a branch or a pull request, through `internal/reviewtask`.
package reviewcli

import (
	"os"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchroute"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/reviewtask"
)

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

// Command returns the review command.
func Command() *cobra.Command {
	var req reviewtask.Request
	cmd := &cobra.Command{
		Use:         "review <branch-or-pull-request-number>",
		Short:       "review someone else's branch in a worktree and a session of its own",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Files a sampler task that reviews a branch origin already holds, and releases
it. The dobby starts it at once, ahead of the queue, and it takes no run slot.
Its pair's code branch tracks origin's at its tip, and its agent runs in the
pair's own session: attach with "lym reed attach" from the pair.

A number names a pull request, whose title and description go into the task;
anything else is a branch name. Write a branch whose name is all digits as
refs/heads/<name>. The slug defaults to the branch name's last segment. The
Code-Review perch is off unless the task's profile turns it on.

Nothing of the pair is ever pushed. It stays while origin holds the branch or
the pull request is open, then the dobby removes it locally. To remove it
sooner, run "lym batten cancel <slug> --remove" while its agent works, or
"lym fabric remove <slug>" once the review is done.

It runs anywhere in the hub and refuses, each naming its way forward:
  - a pull request that is closed, merged or from a fork
  - a branch origin lacks, or one the hub holds a local copy of
  - a slug the board already holds

Example:
  lym review 325
  lym review hanf/login --slug login-review`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			ctx, out := cmd.Context(), cmd.OutOrStdout()
			fail := func(err error) error {
				clihelp.SetExit(ctx, output.Err(out, "lym review: "+err.Error()))
				return nil
			}
			prime, err := primeOfCwd(cmd)
			if err != nil {
				return fail(err)
			}
			config, err := boardengine.HubConfig(prime.HubPath)
			if err != nil {
				return fail(err)
			}
			config.StrandName = os.Getenv(agentname.StrandNameEnv)
			req.Target = args[0]
			filed, err := reviewtask.File(ctx, req, reviewtask.HubDeps(prime, boardengine.New(config)))
			if err != nil {
				return fail(err)
			}
			fields := map[string]any{"slug": filed.Slug, "branch": filed.Branch}
			if filed.PullRequest != 0 {
				fields["pull_request"], fields["url"] = filed.PullRequest, filed.URL
			}
			clihelp.SetExit(ctx, output.Ok(out, fields))
			return nil
		},
	}
	cmd.Flags().StringVar(&req.Slug, "slug", "", "slug of the review task; empty takes the branch name's last segment")
	cmd.Flags().StringVar(&req.Profile, "profile", "", "run profile of the review task, a `lym board profiles` name")
	cmd.Flags().StringVar(&req.Model, "model", "", "model spec of the review agent, <alias>[<effort>] or <engine>:<model-id>[<effort>]; empty takes sampler.agent")
	return cmd
}
