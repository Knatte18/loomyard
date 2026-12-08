// cli.go builds the `lym area` command group and the rules its verbs share.

package areacli

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
)

// groupName is the name of the command group.
const groupName = "area"

// hostShellWayForward is the way past a verb that only works outside every area.
const hostShellWayForward = "way forward: run it from a host shell, such as a Konsole window"

// Command returns the cobra command tree of the area module.
func Command() *cobra.Command {
	parent := &cobra.Command{
		Use:   groupName,
		Short: "run a hub inside a closed area",
		Long: `area runs a hub's tmux server and every process under it inside a closed area,
so an agent reaches only what the area grants. The area's confinement lives in
tenter, which lym does not call yet, so start refuses and no hub runs in an area.
A hub's area is on while its area file in the user's lym config directory exists
and the hub's ` + configengine.KeyName(areaengine.ConfigModule, areaengine.EnabledKey) + ` is on, which
"lym config ` + areaengine.ConfigModule + ` --set ` + areaengine.EnabledKey + `=true" sets from the prime and which takes effect
at the hub's next start.
init writes the file, show prints the grants, start boots the area, stop
ends every process of the hub and deploy runs the deploy of a landed commit.`,
		RunE: clihelp.GroupRunE,
	}
	parent.AddCommand(initCmd(), showCmd(), startCmd(), stopCmd(), deployCmd(), superviseCmd(), execCmd(), bootSessionCmd(),
		attachClientCmd(), gitCredentialCmd(), placeWindowCmd())
	return parent
}

// verb completes cmd as a verb of the group for audience, running run.
// The verb runs no stencil seed pass, which would read and write a hub whose records its agents write.
func verb(cmd *cobra.Command, audience string, run func(ctx context.Context, out io.Writer, args []string) int) *cobra.Command {
	cmd.Annotations = map[string]string{
		clihelp.AudienceAnnotation:        audience,
		clihelp.SkipStencilSeedAnnotation: clihelp.AnnotationEnabled,
	}
	cmd.Hidden = audience == clihelp.AudienceInternal
	cmd.RunE = clihelp.WrapRunCtx(run)
	return cmd
}

// refuseInside fails when this process runs inside an area.
func refuseInside() error {
	_, inside, err := areaengine.HostProc().Self()
	if err != nil {
		return err
	}
	if inside {
		return errors.New("area: this process runs inside an area, which reaches neither the supervisor's state nor the user bus; " + hostShellWayForward)
	}
	return nil
}

// outsideAreaHub answers the area hub of the invocation's working directory, for a verb that runs outside every area.
// It writes the refusal to out and answers false inside an area, and where no ancestor is an area hub.
func outsideAreaHub(ctx context.Context, out io.Writer) (string, bool) {
	if err := refuseInside(); err != nil {
		output.Err(out, err.Error())
		return "", false
	}
	cwd, err := canonicalCwd(ctx)
	if err != nil {
		output.Err(out, err.Error())
		return "", false
	}
	hubPath, found, err := FindAreaHub(cwd)
	if err != nil {
		output.Err(out, err.Error())
		return "", false
	}
	if !found {
		output.Err(out, noAreaHubRefusal(cwd))
		return "", false
	}
	return hubPath, true
}

// noAreaHubRefusal is the refusal of a verb run where no directory at or above cwd is an area hub.
func noAreaHubRefusal(cwd string) string {
	return fmt.Sprintf("area: no directory at or above %s is an area hub; way forward: run it from inside the hub, "+
		"after `lym area init` there and `lym config %s --set %s=true` from its prime",
		cwd, areaengine.ConfigModule, areaengine.EnabledKey)
}

// canonicalCwd answers the invocation's working directory with its links resolved.
func canonicalCwd(ctx context.Context) (string, error) {
	cwd, err := lymcwd.CwdFrom(ctx)
	if err != nil {
		return "", err
	}
	return canonicalDir(cwd)
}
