// cli.go builds the `lym peer` cobra group and the production seams its verbs run through.

package peercli

import (
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"runtime"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/netstate"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/lymnet/peerengine"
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
	// removeFlag is the keep-off verb's flag that lets the named row run on this machine again.
	removeFlag = "remove"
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
	// threads returns this machine's hardware thread count.
	threads func() int
	// inTent reports whether this process runs inside a tent.
	inTent func() bool
	// strandName returns the lym strand name this process's environment holds, empty when it names none.
	strandName func() string
	// hubFarm returns the peer keys of the hub that holds cwd, and false when cwd lies in no hub.
	hubFarm func(cwd string) (hubFarm, bool, error)
	// liveHubs returns the live hubs of this machine with the gate config the link verb reads.
	liveHubs func() ([]linkedHub, error)
	// localBeams returns the slugs of the beams of the hub with the given prime whose beam.gate_host is local.
	// The empty slug stands for the hub's root.
	localBeams func(prime *lymcwd.Location) ([]string, error)
	// sshSession returns the command the login asked for and the login's connection, each empty when sshd set none.
	sshSession func() (command, connection string)
}

// productionDirs returns the current user's places, with the running lym as the one the peer setup script installs.
// It names the operator's own authorized keys file, which follows HOME, and the PATH of this process.
func productionDirs() (peerengine.Dirs, error) {
	dirs, err := netstate.PeerDirs()
	if err != nil {
		return peerengine.Dirs{}, err
	}
	if dirs.Lym, err = selfexec.LymBinary(); err != nil {
		return peerengine.Dirs{}, fmt.Errorf("resolve the running lym: %w", err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return peerengine.Dirs{}, fmt.Errorf("resolve the operator's home directory: %w", err)
	}
	dirs.AuthorizedKeys = filepath.Join(home, ".ssh", "authorized_keys")
	dirs.Path = os.Getenv("PATH")
	return dirs, nil
}

// productionDeps returns the seams over this machine's own state.
func productionDeps() deps {
	return deps{
		dirs:    productionDirs,
		machine: machinename.Name,
		farmUser: func() bool {
			_, err := user.Lookup(lymdirs.FarmUserName)
			return err == nil
		},
		threads:    runtime.NumCPU,
		inTent:     tenting.Inside,
		strandName: func() string { return os.Getenv(agentname.StrandNameEnv) },
		hubFarm:    hubFarmOf,
		liveHubs:   liveHubs,
		localBeams: localBeamsOf,
		sshSession: func() (string, string) {
			return os.Getenv(peerengine.OriginalCommandEnv), os.Getenv(peerengine.ConnectionEnv)
		},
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
machine with the farm user, --ssh must log in as the farm user, and it also sets
the sshd port the peer setup script writes: the verb names that script.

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
live only once the other machine approves this one too. This machine's farm
server offers the sum of its peers' slots, which approve prints beside the
default count for its hardware threads, naming a sum above the threads; the
sum is never refused. For an offer of own-user
mode it also writes the peer's relay key line into the operator's authorized_keys,
and an offer of another mode removes it. It refuses inside a tent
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
a run already started finishes. It also removes the peer's relay key line from the
operator's authorized_keys. On a machine with the farm user, the peer's key
stays in the farm user's authorized_keys until the operator runs the rewritten
peer setup script as root, and the forced command refuses the peer from now on.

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

	keepOff := &cobra.Command{
		Use:         "keep-off <row>",
		Short:       "never run the gates of a language row on this machine, for its own hubs and its peers' alike",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `keep-off records in the peer record, and in the policy file, a language row whose
gates never run on this machine, for its own hubs and its peers' alike. The row
is a name of the language table; all covers every row. A server refuses leases
of a hub of a kept-off row. --remove lets the named row run here again. It never
moves a hub's runs off this machine when the hub's farm is off or names no peer
but this machine, and never moves a beam whose beam.gate_host is local: lym peer
list names each of them. It refuses inside a tent and in a process whose
environment names a lym strand: run it from a shell outside any lym session.

Example:
  lym peer keep-off all`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			remove, _ := cmd.Flags().GetBool(removeFlag)
			clihelp.SetExit(cmd.Context(), runKeepOff(cmd.OutOrStdout(), d, args[0], remove))
			return nil
		},
	}
	keepOff.Flags().Bool(removeFlag, false, "let the named row run on this machine again")
	peer.AddCommand(keepOff)

	list := &cobra.Command{
		Use:         "list",
		Short:       "list the peers with their link state, and the hub's peers no approval covers",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `list names each peer with its SSH destination, accepted hubs, slots and link
state, and the language rows kept off this machine. Run inside a hub, it also
names every machine in gate.farm.peers that no approval covers, and a
gate.farm.ssh that no approved peer matches, each with its way forward. While
a row is kept off, it names each hub and beam whose runs keep-off does not move
off this machine: a hub with the farm off or no peer but this machine in
gate.farm.peers, and a beam whose beam.gate_host is local.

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

	link := &cobra.Command{
		Use:         "link <machine>",
		Short:       "serve a peer's session to this machine's hubs; sshd runs it, not an operator",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceInternal},
		Long: `link is the forced command of an own-user runner's key on this machine. It reads
the command the login asked for. hubs lists the hubs that are on and name the
machine in gate.farm.peers. hub <shortname> prints that hub's pairing as one
line and relays the session to the hub's farm listener. It refuses inside a
tent, outside a login and for a machine this machine does not approve.

Example:
  lym peer link septim`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			clihelp.SetExit(cmd.Context(), runLink(cmd.Context(), cmd.InOrStdin(), cmd.OutOrStdout(), d, args[0]))
			return nil
		},
	}
	peer.AddCommand(link)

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
