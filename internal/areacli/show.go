// show.go is `lym area show`, which prints the hub's path grants as this machine resolves them.
// It also prints the recorded hubs whose creel socket the area cannot reach, and why no area starts.

package areacli

import (
	"context"
	"io"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/output"
)

// shownGrant is one path grant as show prints it.
type shownGrant struct {
	Path   string   `json:"path"`
	Access []string `json:"access"`
}

// shownHub is a recorded hub whose creel socket the area cannot reach.
type shownHub struct {
	Hub        string `json:"hub"`
	Shortname  string `json:"shortname"`
	SocketPath string `json:"socket_path"`
}

// showCmd returns `lym area show`.
func showCmd() *cobra.Command {
	return verb(&cobra.Command{
		Use:   "show",
		Short: "print the hub's area grants and why no area starts",
		Long: `Prints every path grant of the hub's area as this machine resolves it, with
its access names, and each recorded hub whose creel socket lies outside the
granted creel root.
It also prints the area's confinement: it lives in tenter, which lym does not
call yet, so ` + "`lym area start`" + ` refuses and no hub runs in an area.`,
		Args: cobra.NoArgs,
	}, clihelp.AudienceOperator, runShow)
}

// runShow prints the area of the area hub of the working directory.
func runShow(ctx context.Context, out io.Writer, _ []string) int {
	hubPath, ok := outsideAreaHub(ctx, out)
	if !ok {
		return 1
	}
	fields, err := describeArea(hubPath)
	if err != nil {
		return output.Err(out, err.Error())
	}
	return output.Ok(out, fields)
}

// describeArea answers the fields show prints for the hub at hubPath.
func describeArea(hubPath string) (map[string]any, error) {
	p, err := placesOf(hubPath)
	if err != nil {
		return nil, err
	}
	file, err := loadAreaFile(p)
	if err != nil {
		return nil, err
	}
	cfg, err := areaengine.HubConfig(hubPath)
	if err != nil {
		return nil, err
	}
	geom, err := hostGeometry(hubPath, file, cfg)
	if err != nil {
		return nil, err
	}
	grants := []shownGrant{}
	for _, grant := range geom.Grants {
		grants = append(grants, shownGrant{Path: grant.Path, Access: grant.Access})
	}
	records, err := hubregistry.Open(p.userStateDir)
	if err != nil {
		return nil, err
	}
	hubs, err := records.Live()
	if err != nil {
		return nil, err
	}
	unreachable := []shownHub{}
	for _, hub := range hubs {
		if hub.SocketPath != "" && !isWithin(hub.SocketPath, geom.CreelRoot) {
			unreachable = append(unreachable, shownHub{Hub: hub.HubPath, Shortname: hub.Shortname, SocketPath: hub.SocketPath})
		}
	}
	return map[string]any{
		"hub":                     hubPath,
		"path_grants":             grants,
		"hubs_outside_creel_root": unreachable,
		"confinement":             areaengine.CheckConfinement().Error(),
	}, nil
}
