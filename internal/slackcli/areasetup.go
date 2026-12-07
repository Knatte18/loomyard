// areasetup.go implements `lym area slack-setup`, which names the Slack operator of a hub that runs in a closed area.

package slackcli

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/areacli"
	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/slackengine"
)

// areaSetupCommand is the command line of the verb, as its refusals name it.
const areaSetupCommand = "lym area slack-setup"

// AreaSlackSetupCmd returns the `slack-setup` verb of the area command.
// It records the Slack operator of the area hub at or above the working directory, from outside the area.
// It writes the hub's setup file alone.
func AreaSlackSetupCmd() *cobra.Command {
	c := productionCLI()
	c.newSlack = func(baseURL, token string) slackChecks { return slackengine.NewAPI(baseURL, token, &http.Client{}) }
	var operator string
	annotations := operatorAnnotations()
	annotations[clihelp.SkipStencilSeedAnnotation] = clihelp.AnnotationEnabled
	cmd := &cobra.Command{
		Use:         "slack-setup --operator <user-id>",
		Short:       "name the Slack operator of an area hub",
		Annotations: annotations,
		Long: `slack-setup checks the operator with Slack and only then records them for the
area hub at or above the working directory, in its area state directory, which
no process inside the area writes. A running relay takes up a new operator at
its next wake. Run it from a host shell; inside an area it refuses, and so does
a directory under no area hub.

Example:
  lym area slack-setup --operator U0123456789`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return c.runVerb(cmd, func() (map[string]any, error) { return c.areaSetup(cmd.Context(), operator) })
		},
	}
	cmd.Flags().StringVar(&operator, "operator", "", "Slack user id of the operator whose messages the relay forwards")
	_ = cmd.MarkFlagRequired("operator")
	return cmd
}

// areaSetup records operator for the area hub at or above the verb's working directory once Slack confirms the user.
func (c *slackCLI) areaSetup(ctx context.Context, operator string) (map[string]any, error) {
	if err := c.refuseInsideArea(areaSetupCommand); err != nil {
		return nil, err
	}
	cwd, err := lymcwd.CwdFrom(ctx)
	if err != nil {
		return nil, err
	}
	canonical, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return nil, fmt.Errorf("slack: the working directory %s does not resolve: %w; way forward: run `%s` from a directory of the area hub", cwd, err, areaSetupCommand)
	}
	hubPath, found, err := areacli.FindAreaHub(canonical)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("slack: no area hub lies at or above %s; way forward: run `%s` from a directory of an area hub, or `lym slack setup` in a hub with no area", canonical, areaSetupCommand)
	}
	// Only the setup file and the machine's token are used, and neither depends on the hub's shortname.
	geom, err := hubgeom.SlackGeometryOf(areaengine.HostProc().NewAreaJudge(), hubPath, "")
	if err != nil {
		return nil, err
	}
	return recordOperator(ctx, c, geom, areaSetupCommand, operator)
}
