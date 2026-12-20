// cli.go builds the `lym peer` cobra group and the production seams its verbs run through.

package peercli

import (
	"bufio"
	"context"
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
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/netstate"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/lymnet/farmserve"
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
	// yesFlag is the slots verb's flag that answers its question yes.
	yesFlag = "yes"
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
	// wsl reports whether this process runs in a WSL distribution.
	// It also returns the distribution's name, empty when the session sets none.
	wsl func() (string, bool)
	// operator returns the login name of the user this process runs as.
	operator func() (string, error)
	// tailnet returns this machine's tailnet IPv4 address, and false when it has none.
	tailnet func() (string, bool)
	// hostName returns this machine's host name.
	hostName func() (string, error)
	// sshdAnswers reports whether an sshd listens on the loopback address at port.
	sshdAnswers func(port string) bool
	// units returns the operator's systemd user manager.
	units func() (farmserve.UserUnits, error)
	// stateEnv returns, as NAME=value, the variables of this process's environment that move lym's state directory.
	stateEnv func() []string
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
	// terminal reports whether stdin and stderr are both terminals, where the operator can answer the approval's questions.
	terminal func() bool
	// ask shows text to the operator, ends it with prompt and returns the answer line.
	// The approval asks which hubs to admit and which slot cap to take through it.
	ask func(text, prompt string) (string, error)
	// confirm shows text to the operator, asks for one yes and returns the answer.
	confirm func(text string) (bool, error)
	// discovers reports whether this machine runs discovery.
	// It does when the machine has a tailnet address, carries no tag and is no WSL distribution.
	discovers func(ctx context.Context) bool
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
// The approval's questions read stdin through one buffer, so an answer typed ahead reaches the next question.
func productionDeps() deps {
	stdin := bufio.NewReader(os.Stdin)
	return deps{
		dirs:        productionDirs,
		machine:     machinename.Name,
		farmUser:    peerengine.HasFarmUser,
		wsl:         wslDistro,
		tailnet:     tailnetAddress,
		hostName:    os.Hostname,
		sshdAnswers: peerengine.SSHDAnswers,
		operator: func() (string, error) {
			current, err := user.Current()
			if err != nil {
				return "", fmt.Errorf("resolve the operator's login name: %w", err)
			}
			return current.Username, nil
		},
		units: func() (farmserve.UserUnits, error) {
			configHome, err := os.UserConfigDir()
			if err != nil {
				return farmserve.UserUnits{}, fmt.Errorf("resolve the operator's config directory: %w", err)
			}
			return farmserve.UserUnitsOf(configHome), nil
		},
		stateEnv:   standalonestate.StateHomeAssignments,
		threads:    runtime.NumCPU,
		inTent:     tenting.Inside,
		strandName: func() string { return os.Getenv(agentname.StrandNameEnv) },
		hubFarm:    hubFarmOf,
		liveHubs:   liveHubs,
		localBeams: localBeamsOf,
		sshSession: func() (string, string) {
			return os.Getenv(peerengine.OriginalCommandEnv), os.Getenv(peerengine.ConnectionEnv)
		},
		terminal:  func() bool { return stdioIsTerminal(os.Stdin, os.Stderr) },
		ask:       func(text, prompt string) (string, error) { return terminalAsk(stdin, text, prompt) },
		confirm:   func(text string) (bool, error) { return terminalConfirm(stdin, text) },
		discovers: discoversHere,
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

	start := &cobra.Command{
		Use:         "start",
		Short:       "ready this machine to link and serve: record its mode and SSH port, write its units, start its processes",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `start records on its first run how this machine serves: under its own user, or under
the farm user when it has one. It records the SSH port its offers name: --ssh-port,
else the recorded one, else 2222 in a WSL distribution and 22 elsewhere. It writes
the root-step scripts, keeps lingering and the systemd user units of the peer
service and, in own-user mode, the farm server, and starts them. It prints each
root step the machine still lacks with its command. A WSL distribution with
neither a farm user nor a recorded mode records no mode and starts nothing: it
prints the Windows script as the missing root step. Run again, it changes nothing
that holds, and it never changes a recorded mode or serve off. It runs under a
strand and refuses inside a tent.

Example:
  lym peer start --ssh-port 2222`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			sshPort, _ := cmd.Flags().GetString(sshPortFlag)
			clihelp.SetExit(cmd.Context(), runStart(cmd.Context(), cmd.OutOrStdout(), d, sshPort))
			return nil
		},
	}
	start.Flags().String(sshPortFlag, "", "the SSH `port` this machine's offers name and its sshd listens on")
	peer.AddCommand(start)

	offer := &cobra.Command{
		Use:         "offer <machine>",
		Short:       "print the token the machine takes to approve this one",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `offer prints the offer token this machine hands machine, making this machine's key
for that peer when it has none. A machine that serves names where it takes inbound
connections: ssh://<user>@<host>:<port>, with the farm user or, in own-user mode,
the operator's login name while an sshd answers on the port, this machine's tailnet
address else its host name, and the port lym peer start recorded. A WSL
distribution's token names the user and port and no host; --ssh with the Windows
host's tailnet address gives one. A machine in no mode names none. --ssh names a
destination instead; on a machine with the farm user it must log in as the farm
user, at the recorded port. The token also names each hub whose gate.farm.peers
names the machine, with its origin and OS packages.

Example:
  lym peer offer septim`,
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
		Long: `approve records machine as a peer, with the hubs this machine accepts work from
it for and the most slots its runs take at once. It approves the --offer token
printed by lym peer offer on machine, else the offer discovery left pending for
machine, else changes the hubs and slots of a peer already approved. Every form
shows the pairing code, the hubs by origin with their OS packages, the slot cap
and, when this machine trusts no release key, the release key the same yes pins,
and asks for one yes at a terminal. The other machine shows the same code.
Without --hubs it lists the offer's hubs and those accepted already and asks
which to admit, all but those declined before by default. Without --slots it
shows this machine's slot capacity, which Enter keeps and another count
replaces: the retired gate.farm.slots a machine file still sets, else the
largest gate.slots of its live hubs, else two per 16 hardware threads. It
refuses with no terminal, naming --hubs and --slots when they are missing, while
two pending offers name machine, and when the approval would leave the peer with
no hub. With no terminal, for a peer approved already with no offer pending,
it names lym peer slots, which changes the slot cap alone, when no --offer token
is given, --hubs is left out or names the accepted hubs, and --slots is left out
or differs from the cap held. The link is live only once the other machine
approves this one too. This machine's farm server offers the sum of its
peers' slots, which approve prints beside a readable slot capacity, naming a sum
above the threads; the sum is never refused. For an offer of own-user mode it also
writes the peer's relay key line into the operator's authorized_keys, and an
offer of another mode removes it. It refuses inside a tent and in a process
whose environment names a lym strand: run it from a shell outside any lym
session.

Example:
  lym peer approve septim
  lym peer approve septim --offer <token> --hubs git@example.com:org/hub.git --slots 4`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			flags := cmd.Flags()
			request := approveRequest{peer: args[0], hubsGiven: flags.Changed(hubsFlag), slotsGiven: flags.Changed(slotsFlag)}
			request.token, _ = flags.GetString(offerFlag)
			request.hubs, _ = flags.GetStringSlice(hubsFlag)
			request.slots, _ = flags.GetInt(slotsFlag)
			clihelp.SetExit(cmd.Context(), runApprove(cmd.OutOrStdout(), d, request))
			return nil
		},
	}
	approve.Flags().String(offerFlag, "", "the offer `token` the peer printed")
	approve.Flags().StringSlice(hubsFlag, nil, "the origin repositories of the hubs to accept work from the peer for, the whole accepted set; "+
		"every other offered hub is recorded as declined; without it the verb asks which hubs to admit")
	approve.Flags().Int(slotsFlag, 0, "the most `slots` the peer's runs take at once; without it the verb shows this machine's slot capacity to keep or replace")
	peer.AddCommand(approve)

	slots := &cobra.Command{
		Use:         "slots <machine> <count>",
		Short:       "change the slot cap of a peer already approved, keeping its hubs and its link",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `slots sets the most slots machine's runs take at once on this machine, for a
peer this machine approved already; its hubs, key and link stay as they are. It
shows the old and the new cap, the farm server's pool before and after, and this
machine's hardware threads, and asks for one yes at a terminal. --yes answers
that question, so the operator's own login with no terminal can run it. It
refuses inside a tent and in a process whose environment names a lym strand,
--yes or not: run it from a shell outside any lym session. It refuses a count
below 1 and a machine this machine does not approve.

Example:
  lym peer slots septim 4
  lym peer slots septim 4 --yes`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			yes, _ := cmd.Flags().GetBool(yesFlag)
			clihelp.SetExit(cmd.Context(), runSlots(cmd.OutOrStdout(), d, args[0], args[1], yes))
			return nil
		},
	}
	slots.Flags().Bool(yesFlag, false, "answer the question yes; taken only from a shell outside any lym session")
	peer.AddCommand(slots)

	ramRoot := &cobra.Command{
		Use:         "ram-root [<size-mb>]",
		Short:       "show or set the size of the RAM root this machine's farm server keeps its runs' files in",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `ram-root shows the size of the RAM root this machine's farm server keeps its
runs' files in, with the memory, run slots and set size it follows. The size is
the machine's memory less what the slots' test processes and the machine's own
processes take, and never under the least size; the slots are the sum of the
approved peers' caps, or two per 16 hardware threads while no peer is approved.
A size in MB sets the size in place of that, and auto drops the set size. A
running own-user farm server mounts its RAM root again at the new size before
its next grant. On a farm-user machine in WSL the Windows script mounts it: the
verb names that script as lacking while its RAM root differs from a set size,
or by more than 256 MB from the size the memory calls for, and lym peer start
writes the script anew. An own-user machine in WSL gets no Windows script:
WSL's memory, which .wslconfig memory sets and which defaults to half the
host's, bounds the root, and a larger memory there grows it.

It refuses a size under the least size. Except on a farm-user machine in WSL,
it also refuses one above the machine's memory less what the slots' test
processes and the machine's own processes take, though never the least size.
On a farm-user machine in WSL the Windows script fails instead at a set size
above the memory WSL has.

Example:
  lym peer ram-root
  lym peer ram-root 32768
  lym peer ram-root auto`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			size := ""
			if len(args) == 1 {
				size = args[0]
			}
			clihelp.SetExit(cmd.Context(), runRAMRoot(cmd.OutOrStdout(), d, size))
			return nil
		},
	}
	peer.AddCommand(ramRoot)

	join := &cobra.Command{
		Use:         "join <machine>",
		Short:       "name what this machine and another lack before the two can approve each other",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `join reads this machine's peer record, the offers discovery left pending for
machine and the peer service's meetings, and names what each side lacks: the
peer service not started, the root steps, no offer or meeting yet, and the
approval each machine still gives. It starts the peer service here only when a
lym peer start has started it before, and names lym peer start as the lack
otherwise. It ends with the approvals, which stay the operator's, at a terminal
on each machine. It approves nothing and writes no record, policy, pending
offer or meeting. It runs under a strand and refuses inside a tent.

Example:
  lym peer join septim`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			clihelp.SetExit(cmd.Context(), runJoin(cmd.Context(), cmd.OutOrStdout(), d, args[0]))
			return nil
		},
	}
	peer.AddCommand(join)

	revoke := &cobra.Command{
		Use:         "revoke <machine>",
		Short:       "remove a peer, so no lease to or from it starts",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `revoke removes machine from the record: no lease to or from it starts after, and
a run already started finishes. It also removes the peer's relay key line from the
operator's authorized_keys. On a machine with the farm user, the peer's ports stay
parked until this machine's next boot after the drop-in's root step, and a forward
the peer holds ends within a minute.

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
