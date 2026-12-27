// cli.go builds the `lym peer` cobra group and the production seams its verbs run through.

package peercli

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/netstate"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/lymnet/farmserve"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/peerservice"
	"github.com/Knatte18/lymnet/tailnet"
)

const (
	// slotsFlag is the flag of the join verb that sets the pool of run slots, and of the gaming verb for its own count.
	slotsFlag = "slots"
	// ownUserFlag is the join verb's flag that serves under the operator's own user.
	ownUserFlag = "own-user"
	// removeFlag is the flag of the keep-off and block verbs that lifts what the verb records.
	removeFlag = "remove"
	// yesFlag is the slots verb's flag that answers its question yes.
	yesFlag = "yes"
)

// deps holds the seams the verbs run through.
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
	// ownTailscale reports whether tailscale is installed on this machine itself.
	ownTailscale func() bool
	// operator returns the login name of the user this process runs as.
	operator func() (string, error)
	// units returns the operator's systemd user manager.
	units func() (farmserve.UserUnits, error)
	// stateEnv returns, as NAME=value, the variables of this process's environment that move lym's state directory.
	stateEnv func() []string
	// threads returns this machine's hardware thread count.
	threads func() int
	// strandName returns the lym strand name this process's environment holds, empty when it names none.
	strandName func() string
	// liveHubs returns the live hubs of this machine with the gate config that decides where their runs may go.
	liveHubs func() ([]linkedHub, error)
	// localBeams returns the slugs of the beams of the hub with the given prime whose beam.gate_host is local.
	// The empty slug stands for the hub's root.
	localBeams func(prime *lymcwd.Location) ([]string, error)
	// sshSession returns the command the login asked for and the login's connection, each empty when sshd set none.
	sshSession func() (command, connection string)
	// terminal reports whether stdin and stderr are both terminals, where the operator can answer a verb's question.
	terminal func() bool
	// confirm shows text to the operator, asks for one yes and returns the answer.
	confirm func(text string) (bool, error)
	// askRound asks the machines of the tailnet who they are, on behalf of the machine called machine.
	askRound func(ctx context.Context, dirs peerengine.Dirs, machine string) ([]peerservice.Found, error)
	// localFinding returns what this machine hears on its local networks.
	localFinding func(dirs peerengine.Dirs) (peerservice.LocalFinding, error)
	// askLocal asks the local networks for the machine called name, on behalf of the one called machine.
	// It returns every machine that answered.
	askLocal func(ctx context.Context, machine, name string) ([]peerservice.LocalMachine, error)
	// tell shows text to the operator while a verb runs.
	tell func(text string)
	// hostKeyOf returns the host key a machine found on the local network shows, as an authorized-keys line.
	hostKeyOf func(ctx context.Context, found peerservice.LocalMachine) (string, error)
	// openAdmission logs in over SSH by login and opens the far end of a join for the machine called machine.
	openAdmission func(ctx context.Context, dirs peerengine.Dirs, login sshLogin, machine string) (sshAdmission, error)
	// slackMachines returns the names of the machines approved over Slack.
	slackMachines func() ([]string, error)
	// farmStatus returns what this machine's farm server says of itself, given lym's state directory.
	farmStatus func(stateDir string) (farmserve.PeerStatus, error)
}

// productionDirs returns the current user's places, with the running lym as the lym to install.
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
	stdin := bufio.NewReader(os.Stdin)
	return deps{
		dirs:     productionDirs,
		machine:  machinename.Name,
		farmUser: peerengine.HasFarmUser,
		wsl:      wslDistro,

		ownTailscale: tailnet.Installed,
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
		strandName: func() string { return os.Getenv(agentname.StrandNameEnv) },
		liveHubs:   liveHubs,
		localBeams: localBeamsOf,
		sshSession: func() (string, string) {
			return os.Getenv(peerengine.OriginalCommandEnv), os.Getenv(peerengine.ConnectionEnv)
		},
		terminal: func() bool { return stdioIsTerminal(os.Stdin, os.Stderr) },
		confirm:  func(text string) (bool, error) { return terminalConfirm(stdin, text) },
		askRound: func(ctx context.Context, dirs peerengine.Dirs, machine string) ([]peerservice.Found, error) {
			_, inWSL := wslDistro()
			status := tailnet.Reader(dirs.TailnetFeedPath(), inWSL && !tailnet.Installed())
			return peerservice.AskRound(ctx, &peerservice.Discovery{Dirs: dirs, Machine: machine, Status: status})
		},
		localFinding: func(dirs peerengine.Dirs) (peerservice.LocalFinding, error) {
			return peerservice.ReadLocalFinding(dirs, time.Now())
		},
		askLocal: func(ctx context.Context, machine, name string) ([]peerservice.LocalMachine, error) {
			return peerservice.LocalAsk{Network: &peerservice.Multicast{}, Machine: machine}.Find(ctx, name)
		},
		// The question that follows shows whether the terminal takes text.
		tell:          func(text string) { _, _ = fmt.Fprint(os.Stderr, text) },
		hostKeyOf:     peerservice.ReadHostKey,
		openAdmission: openAdmission,
		slackMachines: slackMachines,
		farmStatus: func(stateDir string) (farmserve.PeerStatus, error) {
			return farmserve.ReadPeerStatus(farmserve.StatusDirs(stateDir)...)
		},
	}
}

// joinRequestOf returns what the join's flags name.
func joinRequestOf(flags *pflag.FlagSet) joinRequest {
	var request joinRequest
	if flags.Changed(sendFlag) {
		send, _ := flags.GetBool(sendFlag)
		request.send = &send
	}
	if flags.Changed(relayFlag) {
		relay, _ := flags.GetBool(relayFlag)
		request.relay = &relay
	}
	if flags.Changed(farmForFlag) {
		values, _ := flags.GetStringSlice(farmForFlag)
		request.farmFor = farmForOf(values)
	}
	if flags.Changed(trustOrchFlag) {
		values, _ := flags.GetStringSlice(trustOrchFlag)
		trusted := listedMachines(values)
		request.trustOrch = &trusted
	}
	request.slotsGiven = flags.Changed(slotsFlag)
	request.slots, _ = flags.GetInt(slotsFlag)
	request.ownUser, _ = flags.GetBool(ownUserFlag)
	request.ssh, _ = flags.GetString(sshFlag)
	return request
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
		Long: `peer links this machine with others: two joined machines of one tailnet user
link by themselves, and two on one local network by one join that names the
other. Gate tier runs then pass between them as each one's role allows. The record of peers is machine-wide, so every hub on the machine shares
it.`,
		RunE: clihelp.GroupRunE,
	}

	start := &cobra.Command{
		Use:         "start",
		Short:       "ready this machine to link and serve: record its mode and SSH port, write its units, start its processes",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `start readies a machine that lym peer join opted in; before that it refuses,
writing and starting nothing. It records on its first run how this machine serves:
under its own user, or under the farm user when it has one. It records the SSH
port it names to its peers: --ssh-port, else the recorded one, else 2222 in a WSL
distribution and 22 elsewhere. It writes the root-step scripts, keeps lingering
and the systemd user units, and starts the peer service and, in own-user mode on a
machine that runs tier runs, the farm server; on a machine that runs none it
disables the farm server's unit, and an own-user server then stops once its runs
have ended and its disk root is empty. The peer service starts the farm user's
server. A release whose farm server failed to start is tried once more. It prints
each root step the machine still lacks with its command. A WSL distribution with neither a farm user nor a recorded
mode records no mode, and names the Windows script as a missing root step while
that script has not run. Run again, it changes nothing that holds, and it never
changes a recorded mode or role. It runs under a strand.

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
	start.Flags().String(sshPortFlag, "", "the SSH `port` this machine names to its peers and its sshd listens on")
	peer.AddCommand(start)

	slots := &cobra.Command{
		Use:         "slots <count>",
		Short:       "change this machine's pool of run slots, which every peer's runs share",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `slots sets the pool of run slots this machine's farm server offers, which every
peer's runs share. It shows the old and the new pool and this machine's hardware
threads, and asks for one yes at a terminal. --yes answers that question, so the
operator's own login with no terminal can run it. It refuses in a process whose
environment names a lym strand, --yes or not: run it from a shell outside any
lym session. It refuses a count below 1.

Example:
  lym peer slots 4
  lym peer slots 4 --yes`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			yes, _ := cmd.Flags().GetBool(yesFlag)
			clihelp.SetExit(cmd.Context(), runSlots(cmd.OutOrStdout(), d, args[0], yes))
			return nil
		},
	}
	slots.Flags().Bool(yesFlag, false, "answer the question yes; taken only from a shell outside any lym session")
	peer.AddCommand(slots)

	ramRoot := &cobra.Command{
		Use:         "ram-root [<size-mb>]",
		Short:       "show or set the size of the RAM root of this machine's farm server",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `ram-root shows the size of the RAM root of this machine's farm server, with the
memory, run slots and set size it follows. The root holds the files of the hubs
whose gate.farm.storage is ram, and of every hub while the machine allows no
disk. It also holds the temporary files of runs on disk while it has room for
them. The size is the machine's memory less what the slots' test processes and
the machine's own processes take, and never under the least size; the slots are
this machine's pool of run slots, or two per 16 hardware threads while none is
set.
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

	diskRoot := &cobra.Command{
		Use:         "disk-root [<change>]",
		Short:       "show, set or empty what this machine's farm server keeps on disk",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `disk-root shows whether this machine's farm server may keep files on disk and
the bound set for them. A hub whose gate.farm.storage is disk has its caches,
stores and run files there, within the bound, and what no run has used for a
day goes. A run's temporary files lie in the RAM root instead while that has
room.

off keeps every hub in RAM and empties the disk root once its runs end, and on
allows disk again. A number of MB sets the bound, and auto drops it, so the
default holds: 204800 MB, or half of the disk's free space where that is less.
empty has the farm server empty the disk root, except what an active run holds.
A running farm server takes each change at its next lease or within about a
minute, with no restart.

It refuses a bound under 1 MB. On a farm-user machine with no policy directory
yet it changes the peer record alone and says so.

Example:
  lym peer disk-root
  lym peer disk-root 102400
  lym peer disk-root empty`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			change := ""
			if len(args) == 1 {
				change = args[0]
			}
			clihelp.SetExit(cmd.Context(), runDiskRoot(cmd.OutOrStdout(), d, change))
			return nil
		},
	}
	peer.AddCommand(diskRoot)

	gaming := &cobra.Command{
		Use:         "gaming",
		Short:       "show or set how many threads a WSL farm may use, and which programs lower that while they run",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `gaming shows this farm machine's thread count and gaming mode, with the program
that has it on as running. overridden is true while a count chosen since that
program started stands in place of gaming mode's CPUs; its slot limit still
holds. Each flag sets one value and leaves the others.

--threads is how many threads the farm may use from now on, 0 for every one; the
farm window's keys set the same count. It means whole cores, one last-level cache
after another, from the highest CPU number down. --cpu-order names another order.

Gaming mode lowers that while a listed program runs, and never raises it.
--program names a program by its file name, or a folder for every program under
it; the flags of one call replace the list, and --program "" empties it.
--cpus are the CPUs, as Windows numbers them, the farm keeps to meanwhile, and ""
means no limit. --slots is the most run slots it offers meanwhile, and 0 changes
nothing. Runs that hold a slot finish. A --cpus list naming a CPU the machine
lacks is not applied; %ProgramData%\lymfarm\farm.log on Windows names the cause.

A change takes effect within seconds while the farm is on.
A change refuses in a process whose environment names a lym strand, and on a
machine that is no WSL farm with a farm user.

Example:
  lym peer gaming --threads 24
  lym peer gaming --program game.exe --program 'D:\Games' --cpus 16-31 --slots 1
  lym peer gaming --program ""`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			change, changed := gamingChangeOf(cmd.Flags())
			clihelp.SetExit(cmd.Context(), runGaming(cmd.OutOrStdout(), d, change, changed))
			return nil
		},
	}
	gaming.Flags().StringArray(programFlag, nil, "a `program` name or a folder that turns gaming mode on; repeat it for each entry")
	gaming.Flags().Int(threadsFlag, 0, "how many `threads` the farm may use, 0 for every one")
	gaming.Flags().String(cpuOrderFlag, "", "the `cpus` a thread count takes first, group by group, as in 0-15,16-31; \"\" follows the caches")
	gaming.Flags().String(cpusFlag, "", "the `cpus` the farm keeps to meanwhile, as in 0-7,16")
	gaming.Flags().Int(slotsFlag, 0, "the most run `slots` the farm offers meanwhile")
	peer.AddCommand(gaming)

	join := &cobra.Command{
		Use:         "join [<machine>]",
		Short:       "opt this machine in and set its role, or link it with a machine on its local network",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `join opts this machine in. With no flag on its first run it gives the machine no
role. --send lets its hubs send tier runs to farms, and --farm-for has it run
tier runs for every linked sender or for the machines named. --relay has it
connect two of its peers that have no link of their own. --slots sets the pool of
run slots, --trust-orch names the linked machines whose orch's mail carries an
orch's authority, and --own-user serves under the operator's own user. A later
join changes only what its flags name: --send=false, --relay=false, --farm-for
none and --trust-orch none drop a part, and each list flag replaces its list. A
machine named there is linked already, or found by this join.

Before its question the join asks every machine of the operator's tailnet user
who it is. On a machine that trusts no release key, the one key those machines
name is shown, and the same yes pins it; with two different keys it pins none.

A machine name also links that machine, once it has joined. The join asks the
local network for it, shows its host key for a yes and logs in there over SSH as
this user, or as the one before an @. --ssh does the same for any destination.
Inside WSL a join by name asks no local network: join first, then name a machine
lym peer list shows.

The join shows the role, what it grants and what it drops, and asks for one yes
at a terminal. It then does all lym peer start does and restarts a running peer
service. While a WSL distribution still waits for its Windows script, its join asks
no machine, records the role and starts nothing until the printed scripts run.
A join that links no machine and names an unlinked one records nothing then; run
it again after the script.
The first join forgets the peers an earlier build recorded. It refuses
with no terminal and in a process whose environment names a lym strand: run it
from a shell outside any lym session.

Example:
  lym peer join
  lym peer join operator@laptop
  lym peer join --ssh operator@farm.example.net`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			request := joinRequestOf(cmd.Flags())
			if len(args) == 1 {
				found := foundMachineOf(args[0])
				request.found = &found
			}
			clihelp.SetExit(cmd.Context(), runJoin(cmd.Context(), cmd.OutOrStdout(), d, request))
			return nil
		},
	}
	join.Flags().Bool(sendFlag, false, "let this machine's hubs send tier runs to farms")
	join.Flags().Bool(relayFlag, false, "connect two of this machine's peers that have no link of their own")
	join.Flags().StringSlice(farmForFlag, nil, "run tier runs for `senders`: all, none or a list of linked or found machines")
	join.Flags().Int(slotsFlag, 0, "the pool of run `slots` this machine offers")
	join.Flags().StringSlice(trustOrchFlag, nil, "trust the orch of these linked or found `machines`, or none")
	join.Flags().Bool(ownUserFlag, false, "serve under the operator's own user")
	join.Flags().String(sshFlag, "", "also link the machine at the SSH `destination`, over the operator's own login")
	peer.AddCommand(join)

	admit := &cobra.Command{
		Use:         "admit <machine>",
		Short:       "record the machine that joins over this SSH login; lym peer join --ssh runs it, not an operator",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceInternal},
		Long: `admit is the far end of lym peer join --ssh, which runs it through the
operator's SSH login on this machine. It prints this machine's name, its key for
the caller, its role and its release key as one line, and records nothing until
the caller's line arrives after the operator's yes. It refuses under a strand,
outside an SSH login, on a machine that has not joined, for a blocked machine and
for a line that names another machine than its argument.

Example:
  lym peer admit laptop`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			clihelp.SetExit(cmd.Context(), runAdmit(cmd.Context(), cmd.InOrStdin(), cmd.OutOrStdout(), d, args[0]))
			return nil
		},
	}
	peer.AddCommand(admit)

	leave := &cobra.Command{
		Use:         "leave",
		Short:       "opt this machine out: end every link and stop its peer processes",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `leave opts this machine out. It drops the join, the role and every peer, removes
their relay key lines from the operator's authorized_keys, and stops and disables
the units of the peer service and the farm server. Blocks, kept-off rows, the pool
and the gaming settings stay, and so do this machine's keys. On a machine with the
farm user it names the root command that ends the farm server. lym peer join opts
the machine in again. Run again, it finishes a stop or a disable that failed.

Example:
  lym peer leave`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			clihelp.SetExit(cmd.Context(), runLeave(cmd.Context(), cmd.OutOrStdout(), d))
			return nil
		},
	}
	peer.AddCommand(leave)

	block := &cobra.Command{
		Use:         "block <machine>",
		Short:       "drop a machine and keep it out",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `block drops machine's entry, removes its relay key line and keeps it out: no
lease to or from it starts after, and a run already granted finishes. The peers
known through that machine as a relay alone go with it. A machine with no entry
is blocked by its name, whichever relay introduces it. --remove lifts the block, and the machine is
learned anew; it refuses in a process whose environment names a lym strand.

Example:
  lym peer block laptop
  lym peer block laptop --remove`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			remove, _ := cmd.Flags().GetBool(removeFlag)
			clihelp.SetExit(cmd.Context(), runBlock(cmd.Context(), cmd.OutOrStdout(), d, args[0], remove))
			return nil
		},
	}
	block.Flags().Bool(removeFlag, false, "lift the block of the named machine")
	peer.AddCommand(block)

	forget := &cobra.Command{
		Use:         "forget <machine>",
		Short:       "drop a machine with no block, as for one that was reinstalled",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `forget drops machine's entry and removes its relay key line, and records nothing,
so the machine may be learned again. The peers known through that machine as a
relay alone go with it. It refuses in a process whose environment names a lym
strand: run it from a shell outside any lym session.

Example:
  lym peer forget laptop`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			clihelp.SetExit(cmd.Context(), runForget(cmd.Context(), cmd.OutOrStdout(), d, args[0]))
			return nil
		},
	}
	peer.AddCommand(forget)

	keepOff := &cobra.Command{
		Use:         "keep-off <row>",
		Short:       "never run the gates of a language row on this machine, for its own hubs and its peers' alike",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `keep-off records in the peer record, and in the policy file, a language row whose
gates never run on this machine, for its own hubs and its peers' alike. The row
is a name of the language table; all covers every row. A server refuses a lease
for a tier of a kept-off row and takes the hub's other tiers; a hub whose caller
runs an earlier lym may be judged by one of its rows. --remove lets the named
row run here again. keep-off never moves a hub's runs of that row off this
machine when the hub's farm is off or no linked peer runs tier runs for this
machine, and never moves a beam whose beam.gate_host is local: lym peer list
names each of them. It refuses in a process whose environment names a lym strand:
run it from a shell outside any lym session.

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
		Short:       "list the peers with their links and possible runs, and the machines found but not linked",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `list shows whether this machine joined, its role, pool, blocks and the language
rows kept off it. For each peer it shows the SSH destination, the hubs it named,
its role, the link (tailnet, ssh, via a relay or away) and whether tier runs may
go there and run here, with the cause and way forward of each that may not. A machine that has
not joined lists no peer. It shows each machine found on the local network that
is not linked, and why this one cannot be found there. It names a release this machine's farm server refused or
failed to start on, with the cause. While a row is kept off, it names each hub
and beam whose runs keep-off does not move off this machine: a hub with the farm
off or no linked peer to run its tier runs, and a beam whose beam.gate_host is
local.

Example:
  lym peer list`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			clihelp.SetExit(cmd.Context(), runList(cmd.OutOrStdout(), d))
			return nil
		},
	}
	peer.AddCommand(list)

	link := &cobra.Command{
		Use:         "link <machine>",
		Short:       "relay an admitted peer's session to the peer service; sshd runs it, not an operator",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceInternal},
		Long: `link is the forced command of the key of a machine admitted over SSH. The login
asks for the command peer, and link relays the session to the running peer
service. It refuses any other command, refuses outside a login, and refuses a
machine this machine admitted no login of.

Example:
  lym peer link laptop`,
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
	return peer
}
