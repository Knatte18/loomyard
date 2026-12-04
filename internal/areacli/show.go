// show.go is `lym area show`, which prints the kernel's Landlock ABI and the ruleset an area would run under.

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

// rightNames names each Landlock filesystem right of areaengine.HandledAccess, in the kernel header's bit order.
var rightNames = []string{
	"execute", "write_file", "read_file", "read_dir", "remove_dir", "remove_file", "make_char", "make_dir", "make_reg",
	"make_sock", "make_fifo", "make_block", "make_sym", "refer", "truncate", "ioctl_dev", "resolve_unix",
}

// shownRule is one rule of the ruleset as show prints it.
type shownRule struct {
	Path   string   `json:"path"`
	Rights []string `json:"rights"`
	Source string   `json:"source"`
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
		Short: "print the kernel's Landlock support and the hub's area ruleset",
		Long: `Prints the kernel's Landlock ABI, every socket grant and every Landlock path
of the hub's area with its rights and its source, derived or file, and each
recorded hub whose creel socket lies outside the granted creel root.`,
		Args: cobra.NoArgs,
	}, clihelp.AudienceOperator, runShow)
}

// runShow prints the ruleset of the area hub of the working directory.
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
	geom, err := hostGeometry(hubPath, file)
	if err != nil {
		return nil, err
	}
	rules, sockets := []shownRule{}, []shownRule{}
	for _, rule := range areaengine.Ruleset(geom, file) {
		shown := shownRule{Path: rule.Path, Rights: rightsOf(rule.Access), Source: rule.Source}
		rules = append(rules, shown)
		if rule.Access&areaengine.AccessResolveUnix != 0 {
			sockets = append(sockets, shown)
		}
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
	fields := map[string]any{"hub": hubPath, "rules": rules, "socket_grants": sockets, "hubs_outside_creel_root": unreachable}
	abi, abiErr := areaengine.LandlockABI()
	fields["landlock_abi"] = abi
	if abiErr != nil {
		fields["landlock_abi_error"] = abiErr.Error()
	}
	return fields, nil
}

// rightsOf names the rights of the access mask.
func rightsOf(access uint64) []string {
	names := []string{}
	for bit, name := range rightNames {
		if access&(1<<bit) != 0 {
			names = append(names, name)
		}
	}
	return names
}
