// farmssh.go starts the farm's server over SSH: `lym gate farm start` and the start a gate call runs in the background.
// It also starts the pairing a gate call runs in the background for a hub not yet paired with this machine's farm.

package gatecli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/netstate"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/lymnet/farmcore"
	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/peerengine"
)

// sshProgram is the client that reaches the farm machine.
const sshProgram = peerengine.SSHProgram

// sshConnectSeconds bounds the connect of an SSH start, so a farm machine that is off costs a start no longer.
const sshConnectSeconds = peerengine.SSHConnectSeconds

// farmUsageExit is the exit code of the farm modes on a command line they do not know.
const farmUsageExit = 2

// farmLinePrefix opens the line the farm modes print on stderr when they refuse.
const farmLinePrefix = "lym farm:"

// sshStartBound bounds a whole SSH login to a farm machine: the connect and the command word's answer.
const sshStartBound = 2 * time.Minute

// sshUnreachableExit is ssh's exit code when it reaches no shell on the destination.
const sshUnreachableExit = 255

// farmStartLogCap is the size in bytes past which a background start or pairing empties its log before it writes to it.
const farmStartLogCap int64 = 1 << 20

// errFarmUnreachable says the farm machine did not answer over SSH.
var errFarmUnreachable = errors.New("the farm machine does not answer over SSH")

// errFarmKeyRefused says the farm machine answered over SSH and refused this machine's key.
// A farm machine does so until it is linked with this one and runs its tier runs, which authorizes the key.
var errFarmKeyRefused = errors.New("refuses this machine's key")

// errFarmUnasked says no login was made, since this machine holds no key for the farm machine's destination.
var errFarmUnasked = errors.New("this machine has no linked peer at that destination, so it holds no key the farm machine takes")

// peerKeyPath returns the path of this machine's private key file for peer.
func peerKeyPath(peer string) (string, error) {
	dirs, err := netstate.PeerDirs()
	if err != nil {
		return "", err
	}
	return dirs.KeyPath(peer), nil
}

// sshTarget is an SSH destination as this machine's ssh resolves it.
type sshTarget struct {
	user string
	host string
	port string
}

// parseSSHConfig reads the user, host name and port from the output of `ssh -G`.
func parseSSHConfig(output string) sshTarget {
	var target sshTarget
	for line := range strings.Lines(output) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), " ")
		switch key {
		case "user":
			target.user = value
		case "hostname":
			target.host = value
		case "port":
			target.port = value
		}
	}
	return target
}

// resolveSSHTarget returns destination as this machine's ssh resolves it, with its config files applied.
// It refuses a destination that logs in as another user than the farm user, root above all:
// the farm's server runs as the farm user, and this machine's key is never authorized for root.
func resolveSSHTarget(ctx context.Context, destination string) (sshTarget, error) {
	cmd := exec.CommandContext(ctx, sshProgram, "-G", "--", destination)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	logger.Debug("gate farm: resolving the farm's SSH destination", "destination", destination)
	printed, err := cmd.Output()
	logger.Debug("gate farm: ssh -G ended", "destination", destination, "err", err)
	if err != nil {
		return sshTarget{}, fmt.Errorf("resolve the SSH destination %s with `ssh -G`: %v: %s; way forward: fix the destination with `lym gate farm pair --ssh <destination>` from the prime",
			destination, err, strings.TrimSpace(stderr.String()))
	}
	target := parseSSHConfig(string(printed))
	if target.user != lymdirs.FarmUserName {
		return sshTarget{}, fmt.Errorf("the SSH destination %s logs in as %q, and the farm's server runs as the farm user %s, never as root; "+
			"way forward: run `lym peer start` on the farm machine, which prints the root step that makes the farm user, "+
			"then run `lym gate farm pair --ssh ssh://%s@%s` from the prime, then re-run the same command",
			destination, target.user, lymdirs.FarmUserName, lymdirs.FarmUserName, net.JoinHostPort(target.host, target.port))
	}
	return target, nil
}

// farmToolPackages are the packages of the tools every farm run needs, whose versions lym checks against a floor.
var farmToolPackages = []string{"git", "tmux"}

// farmSetupPackages returns the OS packages the farm machine needs for the hub of cfg, each once:
// the tools every farm run needs, the packages gate.farm.packages names,
// and those of the libraries that the toolchains of the hub's farm language and of gate.farm.toolchains' languages load.
// It refuses a name that is no Debian package name, since the name is written into a root command.
func farmSetupPackages(cfg gateslot.Config) ([]string, error) {
	packages := slices.Clone(farmToolPackages)
	add := func(names []string) {
		for _, name := range names {
			if !slices.Contains(packages, name) {
				packages = append(packages, name)
			}
		}
	}
	add(cfg.Farm.Packages)
	for _, language := range append([]string{string(farmLanguage(cfg))}, cfg.Farm.Toolchains...) {
		if farm, ok := cfg.Languages.FarmOf(language); ok {
			add(farm.SystemPackages)
		}
	}
	for _, name := range packages {
		if !langtable.IsDebianPackageName(name) {
			return nil, fmt.Errorf("%s names %q, which is no Debian package name; way forward: fix it with `lym config gate --set %s=[...]`, then re-run the same command",
				keyName(gateslot.FarmPackagesKey), name, gateslot.FarmPackagesKey)
		}
	}
	return packages, nil
}

// checkHubOrigin returns an error naming the way forward unless the prime of the hub of location has an origin remote.
// The farm's machine is told the hub by its origin.
func checkHubOrigin(location *lymcwd.Location) error {
	if _, err := fabricengine.HubOriginURL(location.HubPath); err != nil {
		return fmt.Errorf("read the hub's origin: %w; way forward: run `git -C <prime> remote add origin <url>` in the hub, then re-run the same command", err)
	}
	return nil
}

// sshRefusal returns the error of a login on destination whose ssh reached no shell there, printed being ssh's stderr.
// A changed host key and a refused key each name their own way forward.
// A refused key's error wraps errFarmKeyRefused.
// Every other cause returns an error wrapping errFarmUnreachable.
// A farm machine that has not run `lym peer start` holds no line for this machine's key, so it refuses the login.
func sshRefusal(destination string, target sshTarget, printed string) error {
	switch {
	case strings.Contains(printed, "Host key verification failed"):
		// known_hosts names a host on another port than ssh's own in brackets.
		known := target.host
		if target.port != "22" {
			known = "[" + target.host + "]:" + target.port
		}
		return fmt.Errorf("ssh refuses the host key of %s: %s; way forward: when the farm machine's distribution was reinstalled, remove the old key with `ssh-keygen -R '%s'`, then re-run the same command",
			destination, printed, known)
	// The bracket tells a refused login from a connect the system denies, which names no authentication methods.
	case strings.Contains(printed, "Permission denied ("):
		self, err := machinename.Name()
		if err != nil {
			self = "<this machine's name>"
		}
		return fmt.Errorf("the farm machine at %s %w: %s; way forward: unless the farm machine already runs tier runs for every sender, "+
			"the operator runs `%s` there, keeping the names it covers already in the list, since the flag replaces it; "+
			"the operator then runs `lym peer start` there and the root steps it prints, and `lym peer join --send` here, "+
			"each from a shell outside any lym session, then re-run the same command",
			destination, errFarmKeyRefused, printed, peerengine.FarmForCommand(nil, self))
	}
	return fmt.Errorf("%w at %s: %s", errFarmUnreachable, destination, printed)
}

// entryFailure returns the error of a login to destination that failed with err.
// what names the request the login made, and printed is ssh's stderr.
// Exit 255 is sshRefusal's.
// Exit farmUsageExit says the installed lym there is older than the farm entry, and names the ways past it.
// An exit whose stderr holds a farm line carries that line, which names its way forward.
// Any other exit names the operator's run of `lym peer start` and the peer setup script it prints.
// A forced command whose installed lym is missing, cut short or crashing prints no farm line.
func entryFailure(what, destination string, target sshTarget, err error, printed string) error {
	printed = strings.TrimSpace(printed)
	var exited *exec.ExitError
	if errors.As(err, &exited) {
		switch exited.ExitCode() {
		case sshUnreachableExit:
			return sshRefusal(destination, target, printed)
		case farmUsageExit:
			return fmt.Errorf("%s on %s failed: the lym installed there is older than the farm entry: %s; "+
				"way forward: install a signed release of this build or later there, "+
				"or the operator runs the peer setup script that `lym peer start` writes and prints on that machine, "+
				"with the operator's lym of this build, from a shell outside any lym session",
				what, destination, printed)
		}
		for line := range strings.Lines(printed) {
			if line = strings.TrimSpace(line); strings.HasPrefix(line, farmLinePrefix) {
				return fmt.Errorf("%s on %s failed: %s", what, destination, line)
			}
		}
	}
	return fmt.Errorf("%s on %s failed: %v: %s; way forward: the operator runs `lym peer start` on that machine and the peer setup script it prints, "+
		"which installs the lym the forced command runs, from a shell outside any lym session, then re-run the same command",
		what, destination, err, printed)
}

// startFarmOverSSH starts the farm's server on the farm machine of the chosen peer of the hub of location.
// It refuses while no peer is chosen, with the cause and its way forward.
// It starts the hub's listener first when none runs, and starts no server while the chosen peer's farm is connected.
// It returns a line saying what it did.
// An error wrapping errFarmUnreachable says the farm machine did not answer over SSH.
// A caller holds the farm directory's start lock, so two starts never run at once.
func startFarmOverSSH(ctx context.Context, location *lymcwd.Location, cfg gateslot.Config) (string, error) {
	_, peer := choosePeerFarm(cfg)
	if peer.Bar != farmcore.PeerChosen {
		return "", errors.New(peerCause(peer, cfg))
	}
	if err := ensureFarmListener(location); err != nil {
		return "", fmt.Errorf("start the farm listener: %w; way forward: re-run the same command", err)
	}
	record, live, err := readListener(farmPaths(location))
	if err != nil {
		return "", fmt.Errorf("read the farm listener's state: %w; way forward: re-run the same command", err)
	}
	if live {
		if machine := connectedFarmOf(record, peer.Name); machine != "" {
			return fmt.Sprintf("the farm on %s is connected, so nothing was started", machine), nil
		}
	}
	return startFarmServer(ctx, farmcore.PeerEntry{Name: peer.Name, Destination: peer.Destination})
}

// connectedFarmOf returns the machine name of peer's farm that the live listener that wrote record holds, "" for none.
func connectedFarmOf(record farmlisten.State, peer string) string {
	if farms := record.For(peer).Farms; len(farms) > 0 && farms[0].Peer == peer {
		return farms[0].Machine
	}
	return ""
}

// startFarmServer starts the farm's server on the farm machine of peer, which takes a login at peer's destination.
// A server that already runs there goes on, and serves every peer.
// It returns a line saying what it did, which holds the line the farm machine printed.
// An error wrapping errFarmUnreachable says the farm machine did not answer over SSH.
func startFarmServer(ctx context.Context, peer farmcore.PeerEntry) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, sshStartBound)
	defer cancel()
	target, err := resolveSSHTarget(ctx, peer.Destination)
	if err != nil {
		return "", err
	}
	keyPath, err := peerKeyPath(peer.Name)
	if err != nil {
		return "", fmt.Errorf("locate this machine's key for peer %s: %w; way forward: set HOME, or on Windows LOCALAPPDATA, to an absolute path, then re-run the same command", peer.Name, err)
	}
	cmd := peerengine.SSHCommand(ctx, keyPath, peer.Destination, nil, peerengine.EntryStart)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	logger.Info("gate farm: starting the farm's server over SSH", "destination", peer.Destination, "peer", peer.Name)
	err = cmd.Run()
	logger.Info("gate farm: the SSH start ended", "destination", peer.Destination, "exit", cmd.ProcessState.ExitCode(), "err", err)
	if err != nil {
		return "", entryFailure("the start", peer.Destination, target, err, stderr.String())
	}
	return fmt.Sprintf("started the farm's server at %s, which the peer services of the two machines connect to this hub once its start probe passes; "+
		"the farm machine says: %s", peer.Destination, strings.TrimSpace(stdout.String())), nil
}

// farmStartCmd builds `lym gate farm start`.
func farmStartCmd() *cobra.Command {
	var repin bool
	cmd := &cobra.Command{
		Use:         "start",
		Short:       "start the farm's server over SSH unless a farm is connected",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `start reaches the farm machine of the hub's chosen peer over SSH as the farm user, with this machine's key for that peer.
It sends the word start, and the farm machine's entry starts the farm's server there, unless one runs.
The peer services of the two machines then connect that server to the hub's listener.
The chosen peer's destination replaces ` + keyName(gateslot.FarmSSHKey) + `, and start refuses while no peer is chosen, naming the way forward.
A hub with several live peers starts the chosen peer's server alone.
start refuses a chosen peer that serves as its own user, which starts its own server:
run ` + "`lym machine start`" + ` on that peer.
start fetches no lym: the farm's lym changes by a newer signed release,
or by the operator's run of the peer setup script that ` + "`lym peer start`" + ` writes and prints on the farm machine.
start first starts the hub's listener when none runs, and starts nothing while the chosen peer's farm is connected.
The farm's slots are its machine's pool, which every peer shares and its server reads at every lease.
Concurrent starts run one, and a later one answers that a start runs.
--repin makes the listener send the farm a repin naming the release key this machine trusts,
which is the only way the farm's release pin is replaced.
It refuses on a machine that trusts no release key,
and the farm takes the repin only on a connection whose hub's token passed the handshake.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			clihelp.SetExit(cmd.Context(), runFarmStart(cmd.Context(), cmd.OutOrStdout(), repin))
			return nil
		},
	}
	cmd.Flags().BoolVar(&repin, "repin", false, "replace the farm's release pin with the key this machine trusts")
	return cmd
}

// runFarmStart starts the farm's server of the hub that contains the seam cwd over SSH, and returns the verb's exit code.
// With repin it also has the hub's listener send the farm this machine's release key to pin.
// A machine that trusts no release key is refused that before anything else is read.
func runFarmStart(ctx context.Context, out io.Writer, repin bool) int {
	refuse := func(format string, args ...any) int {
		return output.Err(out, "gate farm start: "+fmt.Sprintf(format, args...))
	}
	if repin {
		dirs, err := netstate.ReleaseDirs()
		if err != nil {
			return refuse("resolve this machine's state directory: %v; way forward: take the step it names, then re-run the same command", err)
		}
		_, linked, err := lymrelease.Trusted(dirs)
		if err != nil {
			return refuse("read this machine's release trust: %v; way forward: take the step it names, then re-run the same command", err)
		}
		if !linked {
			return refuse("--repin pins the release key this machine trusts, and it trusts none; way forward: run `lym machine release key` " +
				"on the machine that signs releases or `lym machine release trust` on a receiver, then the same command again")
		}
	}
	cwd, err := lymcwd.CwdFrom(ctx)
	if err != nil {
		return refuse("cannot read the working directory: %v; way forward: re-run the same command", err)
	}
	location, inHub, err := resolveHub(cwd)
	if err != nil {
		return refuse("%v; way forward: re-run the same command", err)
	}
	if !inHub {
		return refuse("no hub contains %s; way forward: run it from a directory inside the hub's worktrees", cwd)
	}
	cfg, err := gateslot.LoadConfig(configDirs(location, true))
	if err != nil {
		return refuse("cannot read the hub's gate config: %v; way forward: take the step it names, then re-run the same command", err)
	}
	if !cfg.Farm.Enabled {
		return refuse("%s is false; way forward: run `lym config gate --set %s=true` from the prime%s", keyName(gateslot.FarmEnabledKey), gateslot.FarmEnabledKey, roleClause)
	}
	// A barred choice leaves gate.farm.ssh empty for a hub that names only peers, so it is checked before that key is.
	// A hub that names neither key has no peer cause to name.
	namesFarm := cfg.Farm.SSH != "" || len(cfg.Farm.Peers) > 0
	cfg, peer := choosePeerFarm(cfg)
	if namesFarm && peer.Bar != farmcore.PeerChosen {
		return refuse("%s", peerCause(peer, cfg))
	}
	// Ahead of the empty destination below, which this peer's reads would otherwise answer for.
	if peer.OwnUser {
		return refuse("the hub's chosen peer %s serves as its own user, so no login here starts its server; "+
			"way forward: run `lym machine start` on %s", peer.Name, peer.Name)
	}
	if peer.Bar == farmcore.PeerChosen && peer.Destination == "" {
		return refuse("the hub's chosen peer %s names no login of the farm user, so nothing here can start its server; "+
			"way forward: the operator runs `lym peer start` on %s and the root steps it prints, from a shell outside any lym session", peer.Name, peer.Name)
	}
	if !FarmPaired(location) || cfg.Farm.SSH == "" {
		return refuse("the hub holds no farm token, or %s is empty; way forward: run `lym gate farm pair --ssh ssh://%s@<farm machine>:2222` from the prime",
			keyName(gateslot.FarmSSHKey), lymdirs.FarmUserName)
	}
	farmDir := filepath.Dir(farmPaths(location).Lock)
	if err := os.MkdirAll(farmDir, 0o700); err != nil {
		return refuse("create the farm directory: %v; way forward: re-run the same command", err)
	}
	// Marked ahead of the start lock, so the farm a running start brings up is sent the repin.
	if repin {
		if err := farmlisten.MarkRepin(farmPaths(location)); err != nil {
			return refuse("%v; way forward: re-run the same command", err)
		}
	}
	held, acquired, err := lock.TryAcquireWriteLock(filepath.Join(farmDir, lymdirs.FarmStartLockName))
	if err != nil {
		return refuse("lock the farm's start: %v; way forward: re-run the same command", err)
	}
	if !acquired {
		if repin {
			return refuse("another start of the farm's server runs, so the listener is not asked for the repin; " +
				"way forward: run the same command again once that start ends")
		}
		return output.Ok(out, map[string]any{"started": false, "outcome": "another start of the farm's server runs"})
	}
	defer held.Release()
	if err := runproc.Register(fabriclayout.RunProcDir(location.HubPath), runproc.HubOwner, runproc.SelfRecord(runproc.RoleFarmStarter)); err != nil {
		logger.Warn("gate farm start: could not register the start as a hub process", "err", err)
	}

	outcome, err := startFarmOverSSH(ctx, location, cfg)
	switch {
	case errors.Is(err, errFarmUnreachable):
		return refuse("%v; way forward: check that the farm machine is on, is linked with this machine and has run `lym peer start`, then re-run the same command", err)
	case err != nil:
		return refuse("%v", err)
	}
	if repin {
		if err := farmlisten.AskRepin(ctx, farmPaths(location)); err != nil {
			return refuse("the farm's listener did not take the repin: %v; "+
				"way forward: run the same command again; the next farm connection sends the repin anyway", err)
		}
	}
	return output.Ok(out, map[string]any{"started": true, "outcome": outcome})
}

// farmStartStamp returns the start stamp in the farm directory of paths.
// Its modification time is when a gate call last started the farm's server.
func farmStartStamp(paths farmlisten.Paths) string {
	return filepath.Join(filepath.Dir(paths.Lock), lymdirs.FarmStartStampName)
}

// lastFarmStart returns when a gate call last started the farm's server of the listener of paths.
// It returns the zero time when none did.
func lastFarmStart(paths farmlisten.Paths) time.Time {
	return stampTime(farmStartStamp(paths))
}

// stampTime returns the modification time of the stamp file at path, the zero time when there is none.
func stampTime(path string) time.Time {
	info, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}

// touchStamp writes the stamp file at path and dates it now.
func touchStamp(path string, now time.Time) error {
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		return err
	}
	return os.Chtimes(path, now, now)
}

// startDetachedFarmVerb starts `lym gate farm` with args, detached, in the anchor worktree of location.
// Its output goes to the log logName names in the hub's farm directory, emptied first once it passes farmStartLogCap.
func startDetachedFarmVerb(location *lymcwd.Location, logName string, args ...string) error {
	lym, err := selfexec.LymBinary()
	if err != nil {
		return err
	}
	logPath := filepath.Join(filepath.Dir(farmPaths(location).Lock), logName)
	flags := os.O_WRONLY | os.O_CREATE | os.O_APPEND
	if info, err := os.Stat(logPath); err == nil && info.Size() > farmStartLogCap {
		flags |= os.O_TRUNC
	}
	log, err := os.OpenFile(logPath, flags, 0o600)
	if err != nil {
		return err
	}
	defer log.Close()
	cmd := exec.Command(lym, append([]string{"gate", "farm"}, args...)...)
	cmd.Dir = location.AnchorPath()
	cmd.Stdout = log
	cmd.Stderr = log
	proc.Detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	logger.Info("gate farm: started a detached farm verb", "args", args, "pid", cmd.Process.Pid, "log", logPath)
	proc.Reap(cmd)
	return nil
}

// joinFarmInBackground starts `lym gate farm pair` detached in the hub of location when a pairing of the hub is due.
// One is due once the hub has a chosen peer, peer.
// listed is the hub's gate.farm.peers.
// With it empty, the one farm machine paired with this machine makes a pairing due too.
// That machine's record must name its SSH destination and list a paired hub.
// It is not due while the join stamp dates a pairing a gate call started less than the join retry span ago.
// The pairing takes that destination, so the hub's later calls use the farm the hub is paired with.
// It touches the join stamp first, so the gate calls of the next retry span start none.
// A call that finds a pairing due decides again under the farm directory's join lock, so concurrent calls start one.
// The pairing's output goes to the join log in the hub's farm directory.
func joinFarmInBackground(location *lymcwd.Location, peer farmcore.PeerChoice, listed []string) error {
	stateDir, err := standalonestate.UserStateDir()
	if err != nil {
		return err
	}
	_, unpaired := pairedFarmDestination(stateDir)
	farmDir := filepath.Dir(farmPaths(location).Lock)
	stamp := filepath.Join(farmDir, lymdirs.FarmJoinStampName)
	due := func(now time.Time) bool {
		return farmcore.JoinDue(farmcore.JoinFacts{
			MachinePaired: peer.Name != "" || (len(listed) == 0 && unpaired == nil),
			SinceLastJoin: now.Sub(stampTime(stamp)),
		})
	}
	if !due(time.Now()) {
		return nil
	}
	if err := os.MkdirAll(farmDir, 0o700); err != nil {
		return err
	}
	held, err := lock.AcquireWriteLock(filepath.Join(farmDir, lymdirs.FarmJoinLockName))
	if err != nil {
		return err
	}
	defer held.Release()
	now := time.Now()
	if !due(now) {
		return nil
	}
	if err := touchStamp(stamp, now); err != nil {
		return err
	}
	return startDetachedFarmVerb(location, lymdirs.FarmJoinLogName, "pair")
}

// startFarmInBackground starts `lym gate farm start` detached when cfg names an SSH destination and a start is due.
// It starts nothing while peer, the call's chosen peer, is barred.
// A chosen peer that takes no login as the farm user leaves cfg with no SSH destination, so nothing starts for it either.
// A start is due while the listener is live with no farm, neither draining nor expecting a lost farm to connect again,
// and no gate call started the server within the start retry span.
// It touches the start stamp first, so the gate calls of the next retry span start none.
// The start's output goes to the start log in the hub's farm directory, emptied first once it passes farmStartLogCap.
func startFarmInBackground(location *lymcwd.Location, cfg gateslot.Config, peer farmcore.PeerChoice) error {
	if cfg.Farm.SSH == "" || peer.Bar != farmcore.PeerChosen {
		return nil
	}
	paths := farmPaths(location)
	record, live, err := readListener(paths)
	if err != nil {
		return err
	}
	record = record.For(peer.Name)
	stamp := farmStartStamp(paths)
	now := time.Now()
	due := farmcore.StartDue(farmcore.StartFacts{
		Live: live, FarmConnected: len(record.Farms) > 0, Draining: record.Draining, Redialing: record.Redialing(now),
		SinceLastStart: now.Sub(lastFarmStart(paths)),
	})
	if !due {
		return nil
	}
	if err := touchStamp(stamp, now); err != nil {
		return err
	}
	return startDetachedFarmVerb(location, lymdirs.FarmStartLogName, "start")
}
