// agent.go is the verb that an agent's launch line starts, which becomes the agent's tent.

package tentcli

import (
	"errors"
	"os"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/tentrun"
)

// agentCmd returns the `tent agent` verb, which only the launch line of an agent runs.
func agentCmd() *cobra.Command {
	var agent shuttleengine.TentAgent
	var kind string
	cmd := &cobra.Command{
		Use:         shuttleengine.TentAgentVerb + " --engine <name> --kind <kind> <program> [<argument>...]",
		Short:       "become the tent of an agent",
		Hidden:      true,
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceInternal},
		Long: `Is what the launch line of an agent runs when tent.agents names its kind.

The process becomes the agent's tent, so it lives as long as the agent. The
tent can write what an agent of the kind may, and each --write folder. When no
tent can start, it prints why and starts nothing.`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, out := cmd.Context(), cmd.OutOrStdout()
			fail := func(err error) error {
				clihelp.SetExit(ctx, output.Err(out, err.Error()))
				return nil
			}
			marker, err := shuttleengine.ParseTentMarker(os.Getenv(shuttleengine.TentRunEnv))
			if err != nil {
				return fail(errors.New("tent: only the launch line of an agent runs this verb; way forward: start the agent through lym"))
			}
			// The process keeps its pid when it becomes the tent, and what it started before that has another.
			marker.PID = os.Getpid()
			cwd, err := lymcwd.CwdFrom(ctx)
			if err != nil {
				return fail(err)
			}
			location, err := lymcwd.Resolve(cwd)
			if err != nil {
				return fail(err)
			}
			agent.Kind = agentconfig.Role(kind)
			hooks := shuttleengine.HookDir(marker.RunDir)
			words, err := hubgeom.AgentTent(ctx, location, agent, hooks, args)
			if err != nil {
				return fail(err)
			}
			if err := os.Setenv(shuttleengine.TentRunEnv, marker.String()); err != nil {
				tentrun.RemoveStartFiles(hooks)
				return fail(err)
			}
			err = become(words, os.Environ())
			tentrun.RemoveStartFiles(hooks)
			return fail(err)
		},
	}
	flags := cmd.Flags()
	flags.StringVar(&agent.Engine, shuttleengine.TentEngineFlag, "", "the engine the agent runs on")
	flags.StringVar(&kind, shuttleengine.TentKindFlag, "", "the kind of agent, as tent.agents names it")
	flags.StringArrayVar(&agent.Writable, shuttleengine.TentWriteFlag, nil, "a folder this one agent writes in")
	_ = cmd.MarkFlagRequired(shuttleengine.TentEngineFlag)
	_ = cmd.MarkFlagRequired(shuttleengine.TentKindFlag)
	return cmd
}
