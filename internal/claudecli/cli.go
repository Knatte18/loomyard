// cli.go builds the `lym claude` cobra group with its account verbs and the status line verb.

package claudecli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

// notInHubMessage is the refusal of a verb run outside a worktree of a hub.
const notInHubMessage = "Claude accounts belong to a hub; way forward: run the verb from a worktree of a hub"

// Command returns the cobra command for `lym claude`: the bare group, its account group and the status line verb.
func Command() *cobra.Command {
	claude := &cobra.Command{
		Use:   "claude",
		Short: "set or show the Claude account of this worktree, and record usage from the status line",
		Long: `claude manages the Claude accounts registered for this hub on this machine, for
the worktree it runs in. account set moves a task worktree to default, auto or a
registered account number from its next Claude session on, and account show
prints the worktree's account, the beam.account it follows and each registered
account's usage. statusline is what Claude Code's status line runs to record an
account's usage.`,
		RunE: clihelp.GroupRunE,
	}
	account := &cobra.Command{
		Use:   "account",
		Short: "set or show the Claude account this worktree runs under",
		RunE:  clihelp.GroupRunE,
	}
	account.AddCommand(accountSetCmd(), accountShowCmd())
	claude.AddCommand(account, statuslineCmd())
	return claude
}

// accountKeeperHere resolves the current worktree and returns the account keeper over it.
// Outside a worktree of a hub it refuses, naming that accounts belong to a hub and the way forward.
func accountKeeperHere() (shuttleengine.AccountKeeper, error) {
	cwd, err := lymcwd.Getwd()
	if err != nil {
		return nil, fmt.Errorf("read the working directory: %w", err)
	}
	location, err := lymcwd.Resolve(cwd)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", notInHubMessage, err)
	}
	dirs := fabricengine.ConfigDirs(location)
	if dirs.Board == "" {
		return nil, errors.New(notInHubMessage)
	}
	keeper, ok := shuttleengines.AccountKeeper(dirs, hubgeom.EngineWorktree(location))
	if !ok {
		return nil, errors.New("no engine keeps accounts; way forward: there is nothing to set or show")
	}
	return keeper, nil
}

// withKeeper runs run over the current worktree's account keeper and sets the exit code it returns.
// A refusal to build the keeper is printed through output.Err.
func withKeeper(cmd *cobra.Command, run func(out io.Writer, keeper shuttleengine.AccountKeeper) int) error {
	if clihelp.ShouldAbort(cmd.Context()) {
		return nil
	}
	out := cmd.OutOrStdout()
	keeper, err := accountKeeperHere()
	if err != nil {
		clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
		return nil
	}
	clihelp.SetExit(cmd.Context(), run(out, keeper))
	return nil
}

// refuseRunSession refuses `account set` from a session whose strand name, strand, carries a task's slug.
// A run's agent never moves its own task's account; the operator or the hub orch does.
// An empty strand, or one with no slug, passes.
func refuseRunSession(strand string) error {
	slug := agentname.TaskSlug(strand)
	if slug == "" {
		return nil
	}
	return fmt.Errorf("account set refuses the session %s of the task %q, since a task's own sessions never move its account; way forward: the operator or the hub orch runs `lym claude account set <value>` in the task's worktree, for example with `env -C <worktree> lym claude account set <value>`",
		strand, slug)
}

// accountSetCmd returns the `claude account set` verb.
func accountSetCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "set <account>",
		Short:       "set the Claude account this task worktree's next session runs under",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `set writes the task worktree's account row: default, auto, or a number
claude.registered_accounts registers whose directory holds a login. auto takes
the registered account whose quota would go unused first. The row takes effect at the
worktree's next Claude launch, which carries the session's transcript over; a
session already running keeps its account. It refuses a number the hub does not
register, naming lym config claude --layer machine to register it. It refuses the
prime and a beam worktree, whose account follows beam.account in its beam.yaml,
and a session of a task's own run.

Example:
  lym claude account set 2
  env -C <worktree> lym claude account set auto`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := refuseRunSession(os.Getenv(agentname.StrandNameEnv)); err != nil {
				if !clihelp.ShouldAbort(cmd.Context()) {
					clihelp.SetExit(cmd.Context(), output.Err(cmd.OutOrStdout(), err.Error()))
				}
				return nil
			}
			return withKeeper(cmd, func(out io.Writer, keeper shuttleengine.AccountKeeper) int {
				if err := keeper.SetAccount(args[0]); err != nil {
					return output.Err(out, err.Error())
				}
				return output.Ok(out, map[string]any{"set": map[string]any{
					"account":      args[0],
					"takes_effect": "at the worktree's next Claude launch; running sessions keep their account",
				}})
			})
		},
	}
}

// accountShowCmd returns the `claude account show` verb.
func accountShowCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "show",
		Short:       "show this worktree's Claude account and each registered account's usage",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `show prints the worktree's account row, the beam.account it follows and the file
that set it, and for each registered account its directory, whether it has headroom,
the window whose headroom a reset would discard fastest (or that it is passed over), the time a usage limit
blocks it until, and each stored usage window with its percentage, threshold and
reset time. Its last line names the account a new auto worktree would take now, and why.
It first migrates a machine file that still holds the retired claude.accounts list,
and registers no account itself.

Example:
  lym claude account show`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return withKeeper(cmd, func(out io.Writer, keeper shuttleengine.AccountKeeper) int {
				text, err := keeper.ShowAccounts()
				if err != nil {
					return output.Err(out, err.Error())
				}
				return output.Ok(out, map[string]any{"lines": strings.Split(text, "\n")})
			})
		},
	}
}

// statuslineCmd returns the `claude statusline` verb Claude Code's status line runs.
func statuslineCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "statusline <account>",
		Short:       "record an account's usage from the status line payload on standard input",
		Hidden:      true,
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceInternal},
		Long: `statusline reads Claude Code's status line payload on standard input and records the
usage windows it reports for the account, default or a registered number. It
prints the status bar's line, such as account2: [5h: 1%] [7d: 0%]. It refuses any
other account and writes nothing, and it never writes or clears a usage limit's
block.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withKeeper(cmd, func(out io.Writer, keeper shuttleengine.AccountKeeper) int {
				input, err := io.ReadAll(cmd.InOrStdin())
				if err != nil {
					return output.Err(out, fmt.Sprintf("read the status line payload: %v", err))
				}
				line, err := keeper.RecordStatusLine(args[0], input)
				if err != nil {
					return output.Err(out, err.Error())
				}
				fmt.Fprintln(out, line)
				return 0
			})
		},
	}
}
