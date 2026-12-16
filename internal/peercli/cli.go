// cli.go builds the `lym peer` cobra group and the production seams its verbs run through.

package peercli

import (
	"errors"
	"os"
	"os/user"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/peerengine"
	"github.com/Knatte18/loomyard/internal/tenting"
)

const (
	// hubsFlag is the approve verb's flag that names the hubs accepted from the peer.
	hubsFlag = "hubs"
	// offerFlag is the approve verb's flag that carries the peer's offer token.
	offerFlag = "offer"
	// slotsFlag is the approve verb's flag that caps the peer's runs.
	slotsFlag = "slots"
	// sshFlag is the offer verb's flag that names where this machine takes inbound connections.
	sshFlag = "ssh"
	// ownUserFlag is the serve on verb's flag that serves under the operator's own user.
	ownUserFlag = "own-user"
)

// hubFarm is the part of a hub's gate config that names the peers its runs may go to.
type hubFarm struct {
	// Peers is gate.farm.peers.
	Peers []string
	// SSH is gate.farm.ssh.
	SSH string
}

// deps holds the seams the verbs run through, so a test hands in directories, a name and a hub of its own.
// A hand-built deps sets every field the path under test calls.
type deps struct {
	// dirs returns the places of the peer record, the keys and the policy file.
	dirs func() (peerengine.Dirs, error)
	// machine returns this machine's name.
	machine func() (string, error)
	// farmUser reports whether the farm user exists on this machine.
	farmUser func() bool
	// inTent reports whether this process runs inside a tent.
	inTent func() bool
	// strandName returns the lym strand name this process's environment holds, empty when it names none.
	strandName func() string
	// hubFarm returns the peer keys of the hub that holds cwd, and false when cwd lies in no hub.
	hubFarm func(cwd string) (hubFarm, bool, error)
}

// productionDeps returns the seams over this machine's own state.
func productionDeps() deps {
	return deps{
		dirs:    peerengine.UserDirs,
		machine: machinename.Name,
		farmUser: func() bool {
			_, err := user.Lookup(lymdirs.FarmUserName)
			return err == nil
		},
		inTent:     tenting.Inside,
		strandName: func() string { return os.Getenv(agentname.StrandNameEnv) },
		hubFarm:    hubFarmOf,
	}
}

// hubFarmOf reads the farm peer keys of the hub that holds cwd.
// A directory outside every hub, and a hub with no gate config yet, report no hub.
func hubFarmOf(cwd string) (hubFarm, bool, error) {
	location, err := lymcwd.Resolve(cwd)
	if err != nil {
		return hubFarm{}, false, nil
	}
	config, err := gateslot.LoadConfig(fabricengine.ConfigDirs(location))
	if errors.Is(err, gateslot.ErrConfigAbsent) {
		return hubFarm{}, false, nil
	}
	if err != nil {
		return hubFarm{}, true, err
	}
	return hubFarm{Peers: config.Farm.Peers, SSH: config.Farm.SSH}, true, nil
}

// Command returns the cobra command for `lym peer`.
func Command() *cobra.Command {
	return newCommand(productionDeps())
}

// newCommand builds the `lym peer` group over d.
func newCommand(d deps) *cobra.Command {
	peer := &cobra.Command{
		Use:   "peer",
		Short: "link this machine with another so each runs the other's gate tier runs",
		Long: `peer links this machine with another one: each machine approves the other, and
only then may either run the other's gate tier runs. The record of peers is
machine-wide, so every hub on the machine shares it.`,
		RunE: clihelp.GroupRunE,
	}

	offer := &cobra.Command{
		Use:         "offer <machine>",
		Short:       "print the token the machine takes to approve this one",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `offer prints the offer token this machine hands machine, making this machine's key
for that peer when it has none. It needs a release key this machine trusts. On a
machine with the farm user, --ssh must log in as the farm user.

Example:
  lym peer offer septim --ssh ssh://lymfarm@septim.lan:22`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			ssh, _ := cmd.Flags().GetString(sshFlag)
			clihelp.SetExit(cmd.Context(), runOffer(cmd.OutOrStdout(), d, args[0], ssh))
			return nil
		},
	}
	offer.Flags().String(sshFlag, "", "the SSH `destination` this machine takes inbound connections at")
	peer.AddCommand(offer)

	approve := &cobra.Command{
		Use:         "approve <machine>",
		Short:       "approve a machine to run this machine's gate tier runs from the hubs named",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `approve records machine as a peer from its offer token, with the hubs this machine
accepts work from it for and the most slots its runs take at once. Run without
--offer, it changes the hubs and slots of a peer already approved. The link is
live only once the other machine approves this one too. It refuses inside a tent
and in a process whose environment names a lym strand: run it from a shell
outside any lym session.

Example:
  lym peer approve septim --offer <token> --hubs git@example.com:org/hub.git`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			token, _ := cmd.Flags().GetString(offerFlag)
			hubs, _ := cmd.Flags().GetStringSlice(hubsFlag)
			slots, _ := cmd.Flags().GetInt(slotsFlag)
			clihelp.SetExit(cmd.Context(), runApprove(cmd.OutOrStdout(), d, args[0], token, hubs, slots))
			return nil
		},
	}
	approve.Flags().String(offerFlag, "", "the offer `token` the peer printed")
	approve.Flags().StringSlice(hubsFlag, nil, "the origin repositories of the hubs to accept work from the peer for")
	approve.Flags().Int(slotsFlag, 1, "the most `slots` the peer's runs take at once")
	peer.AddCommand(approve)

	revoke := &cobra.Command{
		Use:         "revoke <machine>",
		Short:       "remove a peer, so no lease to or from it starts",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `revoke removes machine from the record: no lease to or from it starts after, and
a run already started finishes. On a machine with the farm user, the peer's key
stays in the farm user's authorized_keys until the peer setup script runs again,
and the forced command refuses the peer from now on.

Example:
  lym peer revoke septim`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			clihelp.SetExit(cmd.Context(), runRevoke(cmd.OutOrStdout(), d, args[0]))
			return nil
		},
	}
	peer.AddCommand(revoke)

	list := &cobra.Command{
		Use:         "list",
		Short:       "list the peers with their link state, and the hub's peers no approval covers",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `list names each peer with its SSH destination, accepted hubs, slots and link
state. Run inside a hub, it also names every machine in gate.farm.peers that no
approval covers, and a gate.farm.ssh that no approved peer matches, each with
its way forward.

Example:
  lym peer list`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			out := cmd.OutOrStdout()
			cwd, err := lymcwd.CwdFrom(cmd.Context())
			if err != nil {
				clihelp.SetExit(cmd.Context(), outputErr(out, "list", err.Error()))
				return nil
			}
			clihelp.SetExit(cmd.Context(), runList(out, d, cwd))
			return nil
		},
	}
	peer.AddCommand(list)

	serve := &cobra.Command{
		Use:   "serve",
		Short: "start or stop taking new work from peers",
		Long:  `serve switches whether this machine takes new work from its peers.`,
		RunE:  clihelp.GroupRunE,
	}
	serveOn := &cobra.Command{
		Use:         "on",
		Short:       "take new work from approved peers",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `on lets this machine take new work from the peers it approves. --own-user records
that this machine serves under the operator's own user; a machine with the farm
user's policy directory still has the policy file written. It refuses inside a tent
and in a process whose environment names a lym strand: run it from a shell
outside any lym session.

Example:
  lym peer serve on`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			ownUser, _ := cmd.Flags().GetBool(ownUserFlag)
			clihelp.SetExit(cmd.Context(), runServe(cmd.OutOrStdout(), d, true, ownUser))
			return nil
		},
	}
	serveOn.Flags().Bool(ownUserFlag, false, "serve under the operator's own user")
	serveOff := &cobra.Command{
		Use:         "off",
		Short:       "stop new leases from every peer while running ones finish",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `off stops new leases from every peer; runs already started finish.

Example:
  lym peer serve off`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			clihelp.SetExit(cmd.Context(), runServe(cmd.OutOrStdout(), d, false, false))
			return nil
		},
	}
	serve.AddCommand(serveOn, serveOff)
	peer.AddCommand(serve)
	return peer
}
