// Package tentcli builds the `lym tent` group, whose one verb for a caller shows how the tents of a hub stand.
// Its hidden verb `lym tent agent` is what an agent's launch line runs, and becomes the agent's tent.
// The package also holds both ends of the door by which an agent in a tent has some lym commands run outside it.
//
// `lym tent status` runs from any worktree of the hub and changes nothing.
// Its envelope carries the hub's switches, the camp, what waits for the operator's yes and what stops a tent.
// It also names the agents that run outside a tent on this machine, or may, each with the reason.
// Only the operator sets the switches, with `lym config tent`, and only the operator says yes, to tenter itself,
// so the group has no verb for either.
//
// # The door
//
// A process that `agentname.TentEnv` marks as inside a tent sends a call of `tentdoor.Rows` out with SendOut.
// It runs every other command itself.
//
// `lym tent doorman <words>...` is what the policy names as the doorman, and tenter starts it outside for each call.
// It is no verb of the group: it runs ahead of the command tree, and an agent's words are all that follow it.
// Admit takes the caller from the label tenter gives, the agent's full name, and never from the call.
// The label's hub and worktree must be those of the folder the tent was started in.
// The process then goes on as the command itself, named as that agent and marked with `agentname.DoorEnv`,
// so a call starts one lym outside and not two.
// The mark holds the worktree whose code the agent may have run, and for an orch its whole hub.
// What a command of an orch starts and leaves running, such as a dobby or a run's driver, inherits the mark.
//
// Tenter stops the command when the call is cut off or its tent ends.
// A gate run that has detached goes on all the same, and the next call joins it.
package tentcli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/tentconfig"
	"github.com/Knatte18/loomyard/internal/tentengine"
)

// Command returns the cobra command for `lym tent`: the bare group and its verbs.
func Command() *cobra.Command {
	tent := &cobra.Command{
		Use:   "tent",
		Short: "how the tents of the hub stand",
		Long: `tent shows how the tents of the hub stand. A tent is where tenter, a program of
its own, runs another program so that it sees only what a policy opens.
With tent.gates on, the tests, builds and verify lines that lym runs start in one.
With tent.agents naming kinds of agent, the agents of those kinds do too: those of
a run, the orch and its helpers. Linux only.`,
		RunE: clihelp.GroupRunE,
	}
	tent.AddCommand(statusCmd(), agentCmd())
	return tent
}

// statusCmd returns the `tent status` verb, which any caller may run since it writes nothing.
func statusCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "status",
		Short:       "print the hub's tent switches, its camp and what waits for your yes",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to see whether the hub's tents can start, and what they wait for.

Prints the switches of the tent config, how the hub's camp stands on this
machine, what waits for your yes with the command to run and where, and what
stops a tent from starting, each with its way forward. A fault in the policy is
listed once the hub has a camp. The words under asked are those of the agents
that ask. Writes nothing; any caller may run it.

Under outside stands each agent that runs outside a tent on this machine, with
its kind, the name tent.agents takes for it, and why it is outside. An agent
with no readable run record is listed with no kind, since lym cannot tell
whether it is in a tent. A Codex session of lym shuttle open is not listed.

A login, or a command the tents may have run outside, is listed once a start or
a renewal of the camp has failed for it. It stays listed after the yes until lym
next starts a tent or keeps the camp. One added to the policy of a running camp
is not.

Example:
  lym tent status`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, out := cmd.Context(), cmd.OutOrStdout()
			fail := func(err error) error {
				clihelp.SetExit(ctx, output.Err(out, err.Error()))
				return nil
			}
			cwd, err := lymcwd.CwdFrom(ctx)
			if err != nil {
				return fail(err)
			}
			location, err := lymcwd.Resolve(cwd)
			if err != nil {
				return fail(err)
			}
			switches, err := tentconfig.LoadConfig(fabricengine.ConfigDirs(location))
			if err != nil {
				return fail(err)
			}
			status := tentengine.ReadStatus(ctx, hubgeom.TentGeometry(location.HubPath))
			outside, err := agentsOutside(location.HubPath)
			if err != nil {
				status.Problems = append(status.Problems, fmt.Sprintf("the agents outside a tent are not all listed: %v; "+
					"way forward: mend what it names, and run `lym tent status` again", err))
			}
			clihelp.SetExit(ctx, output.Ok(out, map[string]any{
				"switches": map[string]any{tentconfig.GatesKey: switches.Gates, tentconfig.AgentsKey: switches.Agents, tentconfig.OutsideTiersKey: switches.OutsideTiers},
				"camp":     status.Camp,
				"waiting":  status.Waiting,
				"problems": status.Problems,
				"outside":  outside,
			}))
			return nil
		},
	}
}
