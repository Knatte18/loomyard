// show.go is `lym area show`, which prints the hub's path grants as this machine resolves them,
// and the contract of the rules the area would run under.
// It also prints the recorded hubs whose creel socket the area cannot reach, and why this kernel cannot run an area.

package areacli

import (
	"context"
	"io"

	"github.com/Knatte18/tenter/tenter"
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
		Short: "print the hub's area grants and the contract of its rules",
		Long: `Prints every path grant of the hub's area as this machine resolves it, with
its access names, and each recorded hub whose creel socket lies outside the
granted creel root.

It also prints the contract of the rules the area runs under: inside, the paths
a process may read, execute and write and the directories it may make sockets
in; outside, the sockets it may connect to, its network, which stays open, and
its signals. When this kernel cannot confine an area, it prints why.

The contract is computed from the area file, the grant list and the machine as
they stand when the command runs. A running area keeps the rules it started
with until it is stopped and started again.`,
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
	grants, err := areaengine.LoadGrants(p.grantsFile())
	if err != nil {
		return nil, err
	}
	geom, err := hostGeometry(hubPath, file, grants)
	if err != nil {
		return nil, err
	}
	shownGrants := []shownGrant{}
	for _, grant := range geom.Grants {
		shownGrants = append(shownGrants, shownGrant{Path: grant.Path, Access: grant.Access})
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
	fields := map[string]any{
		"hub":                     hubPath,
		"path_grants":             shownGrants,
		"hubs_outside_creel_root": unreachable,
		"contract":                areaContract(areaengine.Ruleset(geom, file)),
	}
	if err := tenter.CheckKernel(tenter.LandlockABI()); err != nil {
		fields["kernel_refusal"] = err.Error()
	}
	return fields, nil
}

// areaNetworkReach is the network of a process the area restricts.
// The restriction handles no network right and the area runs in no network namespace of its own.
const areaNetworkReach = "open: the ruleset handles no network right, so a restricted process reaches every host and port the machine reaches"

// areaContract answers the contract of the area's rules, which keeps their order, with the area's open network.
// A contract states the network of a program confined in a network namespace of its own;
// the area restricts its processes in place, so the network the contract states for a closed namespace is replaced.
func areaContract(rules []tenter.Rule) tenter.Contract {
	contract := tenter.ContractOf(rules, tenter.NetworkPolicy{Access: tenter.NetworkAccessNone, LocalTCP: tenter.LocalTCPDeny}, nil)
	contract.Outside.Network = areaNetworkReach
	return contract
}
