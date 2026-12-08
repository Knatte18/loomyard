// cli.go builds the `lym claude` cobra group: the account verbs, the operator's own sessions and the status line verb.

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
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

// notInHubMessage is the refusal of a verb run outside a worktree of a hub.
const notInHubMessage = "Claude accounts belong to a hub; way forward: run the verb from a worktree of a hub"

// noKeeperMessage is the refusal of a verb when no engine keeps accounts.
const noKeeperMessage = "no engine keeps accounts; way forward: there is nothing to set or show"

// Command returns the cobra command for `lym claude`.
// It holds the account group, login, run and the status line verb.
func Command() *cobra.Command {
	claude := &cobra.Command{
		Use:   "claude",
		Short: "manage this machine's Claude accounts, start Claude on one, and record usage from the status line",
		Long: `claude manages the Claude accounts registered on this machine. account register
and account unregister add and remove an account number for every hub, with its
desktop launcher. A hub names its accounts by letter, and each machine maps a
letter to its own account number. login starts Claude on an account in this
terminal so you can type /login, and run starts your own session on one; both
take a letter or a number. account set pins a task worktree to a letter, or
clears the pin with auto, from its next Claude session on, and account show prints the worktree's account,
the account setting it follows and where it is set, and each registered account's letters and usage.
statusline is what Claude Code's status line runs to record an account's usage.`,
		RunE: clihelp.GroupRunE,
	}
	account := &cobra.Command{
		Use:   "account",
		Short: "register, set or show the Claude accounts",
		RunE:  clihelp.GroupRunE,
	}
	account.AddCommand(accountSetCmd(), accountShowCmd(), accountRegisterCmd(), accountUnregisterCmd())
	claude.AddCommand(account, loginCmd(), runCmd(), statuslineCmd())
	return claude
}

// locationHere resolves the worktree of the working directory.
// Outside a worktree of a hub it refuses, naming that accounts belong to a hub and the way forward.
func locationHere() (*lymcwd.Location, error) {
	cwd, err := lymcwd.Getwd()
	if err != nil {
		return nil, fmt.Errorf("read the working directory: %w", err)
	}
	location, err := lymcwd.Resolve(cwd)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", notInHubMessage, err)
	}
	if fabricengine.ConfigDirs(location).Board == "" {
		return nil, errors.New(notInHubMessage)
	}
	return location, nil
}

// accountKeeperHere resolves the current worktree and returns the account keeper over it.
// Outside a worktree of a hub it refuses, naming that accounts belong to a hub and the way forward.
func accountKeeperHere() (shuttleengine.AccountKeeper, error) {
	location, err := locationHere()
	if err != nil {
		return nil, err
	}
	keeper, ok := shuttleengines.AccountKeeper(fabricengine.ConfigDirs(location), hubgeom.EngineWorktree(location))
	if !ok {
		return nil, errors.New(noKeeperMessage)
	}
	return keeper, nil
}

// machineKeeper returns the account keeper for a machine-wide verb run in the working directory.
func machineKeeper() (shuttleengine.AccountKeeper, error) {
	return machineKeeperAt(workingLocation())
}

// workingLocation returns the worktree the working directory lies in, nil outside every hub.
func workingLocation() *lymcwd.Location {
	cwd, err := lymcwd.Getwd()
	if err != nil {
		return nil
	}
	location, err := lymcwd.Resolve(cwd)
	if err != nil {
		return nil
	}
	return location
}

// machineKeeperAt returns the account keeper for a machine-wide verb run at location.
// At a worktree of a hub it is built over the hub's config directories, and at a nil location over none.
// It is told no worktree.
func machineKeeperAt(location *lymcwd.Location) (shuttleengine.AccountKeeper, error) {
	var dirs configengine.Dirs
	if location != nil {
		dirs = fabricengine.ConfigDirs(location)
	}
	keeper, ok := shuttleengines.AccountKeeper(dirs, shuttleengine.Worktree{})
	if !ok {
		return nil, errors.New(noKeeperMessage)
	}
	return keeper, nil
}

// withKeeper runs run over the current worktree's account keeper and sets the exit code it returns.
// A refusal to build the keeper is printed through output.Err.
func withKeeper(cmd *cobra.Command, run func(out io.Writer, keeper shuttleengine.AccountKeeper) int) error {
	return runWith(cmd, accountKeeperHere, run)
}

// withMachineKeeper runs run over the machine-wide account keeper and sets the exit code it returns.
func withMachineKeeper(cmd *cobra.Command, run func(out io.Writer, keeper shuttleengine.AccountKeeper) int) error {
	return runWith(cmd, machineKeeper, run)
}

// runWith runs run over the keeper build returns and sets the exit code it returns.
// A refusal to build the keeper is printed through output.Err.
func runWith(cmd *cobra.Command, build func() (shuttleengine.AccountKeeper, error), run func(out io.Writer, keeper shuttleengine.AccountKeeper) int) error {
	if clihelp.ShouldAbort(cmd.Context()) {
		return nil
	}
	out := cmd.OutOrStdout()
	keeper, err := build()
	if err != nil {
		clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
		return nil
	}
	clihelp.SetExit(cmd.Context(), run(out, keeper))
	return nil
}

// refuseRunSession refuses `account set` from a session whose strand name, strand, carries a task's slug.
// A run's agent never moves its own task's account; the operator or an orch does.
// An empty strand, one with no slug and an orch's, a beam's orch among them, pass.
func refuseRunSession(strand string) error {
	name, err := agentname.Parse(strand)
	if err != nil || name.Slug == "" || name.Role == agentname.RoleOrch {
		return nil
	}
	slug := name.Slug
	return fmt.Errorf("account set refuses the session %s of the task %q, since a task's own sessions never move its account; way forward: the operator or the hub orch runs `lym claude account set <value>` in the task's worktree, for example with `env -C <worktree> lym claude account set <value>`",
		strand, slug)
}

// accountSetCmd returns the `claude account set` verb.
func accountSetCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "set <account>",
		Short:       "set this worktree's Claude account: a task's pin, or the orch's account in the prime or a beam",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `set with a letter pins a task worktree to that letter on this machine: its
account row is marked as a pin, which wins over the task's board entry and every
beam.task_account and beam.account above it. The letter's number, through
claude.account_numbers, must be registered on this machine and hold a login.
set auto clears the pin, so the task takes its account from the hub again: its
entry's account, else the nearest beam.task_account, else the nearest
beam.account. A row without the pin only records the account a launch took.
The change takes effect at the worktree's next Claude launch, which carries the
session's transcript over; a session already running keeps its account.

Run in the prime or a beam, set writes beam.account in that worktree's beam.yaml
through lym config, which commits it. When the worktree sets no
beam.task_account, it first writes there the account its tasks resolve to now, so
they keep it. It then starts a detached relaunch of the worktree's orch, which
resumes the session on the new account once set has exited. A beam below that
sets no account of its own moves at its next lym beam start, when its orch's
account no longer fits the setting.

It refuses a letter claude.account_letters lacks, and a letter whose number the
machine does not register, naming lym claude account register and the map. It
refuses a session of a task's own run, and a prime or beam whose local override
file holds a key set would write, which would win over that write.

Example:
  lym claude account set B
  env -C <worktree> lym claude account set auto`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			if err := refuseRunSession(os.Getenv(agentname.StrandNameEnv)); err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(cmd.OutOrStdout(), err.Error()))
				return nil
			}
			location, err := locationHere()
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(cmd.OutOrStdout(), err.Error()))
				return nil
			}
			if kind := hubgeom.EngineWorktree(location).Kind; kind != shuttleengine.WorktreeTask {
				return withKeeper(cmd, func(out io.Writer, keeper shuttleengine.AccountKeeper) int {
					taskAccount, err := setPlaceAccount(location, keeper, kind, args[0])
					if err != nil {
						return output.Err(out, err.Error())
					}
					set := map[string]any{
						"account":      args[0],
						"takes_effect": "the orch resumes on it in a detached relaunch once this verb exits; the tasks keep their account",
					}
					if taskAccount != "" {
						set["task_account"] = taskAccount
					}
					return output.Ok(out, map[string]any{"set": set})
				})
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
	var explain bool
	cmd := &cobra.Command{
		Use:         "show",
		Short:       "show this worktree's Claude account and each registered account's usage and forecast",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `show prints the worktree's account row, the account setting it follows and the place
that set it, the account number each of the hub's letters maps to on this machine,
and each registered account by its hub letters and number, such as A, B [1], with its
directory, whether it admits one more session or why not, and the time its current
refusal ends: a usage limit's block's end or the reset of the window that refuses,
and none when nothing refuses or no known reset ends the refusal. An account no hub
letter maps to shows as [2] alone and says that no session of the hub runs on it.
Under each account come its usage windows, each with its percentage, reset time,
reading age and forecast at its horizon, a window the account's plan lacks named
absent and a reading older than its window marked stale; then the sessions active
on it per kind, and its open reservations. Its last line names the account a fresh
auto session would take now, and why. It first migrates a machine file that still
holds the retired claude.accounts list into the machine's account registry.

With --explain it prints instead the latest account picks on this machine, newest
first: each pick's time and the session's kind and model, then each account it
weighed in its order, whether it was chosen and admitted, its total, and each
factor's score, weight and inputs, so you can see why an account was chosen and
tune claude.pacing.

Example:
  lym claude account show
  lym claude account show --explain`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return withKeeper(cmd, func(out io.Writer, keeper shuttleengine.AccountKeeper) int {
				show := keeper.ShowAccounts
				if explain {
					show = keeper.ExplainPicks
				}
				text, err := show()
				if err != nil {
					return output.Err(out, err.Error())
				}
				return output.Ok(out, map[string]any{"lines": strings.Split(text, "\n")})
			})
		},
	}
	cmd.Flags().BoolVar(&explain, "explain", false, "print the latest account picks, newest first, each account with the factor scores that decided the pick")
	return cmd
}

// statuslineCmd returns the `claude statusline` verb Claude Code's status line runs.
// It reads no stencils, so it skips the root's stencil seed pass.
func statuslineCmd() *cobra.Command {
	var call shuttleengine.StatusLineCall
	cmd := &cobra.Command{
		Use:    "statusline <account>",
		Short:  "record an account's usage and the session's launch from the status line payload on standard input",
		Hidden: true,
		Annotations: map[string]string{
			clihelp.AudienceAnnotation:        clihelp.AudienceInternal,
			clihelp.SkipStencilSeedAnnotation: clihelp.AnnotationEnabled,
		},
		Long: `statusline reads Claude Code's status line payload on standard input and records the
usage windows it reports for a registered account number in this machine's usage
record, from a worktree of any hub or from outside every hub. With --launch it also
stamps the launch in the machine's session ledger with its account, hub, kind, model
and last activity, and samples the account's windows and the launches active on it.
The last activity is the --activity stamp's modification time, or without one the
newest write of the session's transcripts. With --launch it then caches the line it
prints for a span shorter than the status line's refresh interval, and the status
line command a launch sets prints that cached line without running lym until it
falls due. A call on default records
nothing and shows the reading. It prints the status bar's line, the account named
by the hub letters that map to it and its number, such as
Account A [1]: [5h: 1%] [7d: 88%], or by its number alone outside every hub, such
as Account [1]. It refuses any other account and writes nothing, and
it never writes or clears a usage limit's block.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			location := workingLocation()
			build := func() (shuttleengine.AccountKeeper, error) { return machineKeeperAt(location) }
			return runWith(cmd, build, func(out io.Writer, keeper shuttleengine.AccountKeeper) int {
				input, err := io.ReadAll(cmd.InOrStdin())
				if err != nil {
					return output.Err(out, fmt.Sprintf("read the status line payload: %v", err))
				}
				call.Account, call.Input = args[0], input
				if location != nil {
					call.Hub = location.HubPath
				}
				line, err := keeper.RecordStatusLine(call)
				if err != nil {
					return output.Err(out, err.Error())
				}
				fmt.Fprintln(out, line)
				return 0
			})
		},
	}
	cmd.Flags().StringVar(&call.Kind, "kind", "", "the kind of session: a run's row name, orch, operator or the role name")
	cmd.Flags().StringVar(&call.Model, "model", "", "the model key the launch resolved")
	cmd.Flags().StringVar(&call.Launch, "launch", "", "the launch's id; without it only the usage reading is recorded")
	cmd.Flags().StringVar(&call.Activity, "activity", "", "the path of the launch's activity stamp, for a launch whose hooks touch one")
	return cmd
}
