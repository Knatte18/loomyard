// pair.go implements `lym gate farm pair`, which pairs a farm machine with this hub.
// A hub that names no farm machine takes its chosen peer's, or else the one farm machine this machine is paired with.
// A chosen peer that serves as its own user is no login target.
// For it, pair readies this machine's side alone and starts no server.
// It keeps the hub's token and farm server binary and starts the listener.
// It writes the farm machine's one setup script and asks the farm machine over SSH whether it needs running.
// It then starts the farm.
// It names a toolchain of the hub's farm language that the anchor worktree cannot be read for, with the way forward.

package gatecli

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/yamlengine"
	"github.com/Knatte18/lymnet/farmcaller"
	"github.com/Knatte18/lymnet/farmcore"
	"github.com/Knatte18/lymnet/farmlisten"
)

// farmTokenBytes is the length of a farm token.
const farmTokenBytes = 32

// listenerStartBound is how long a start waits for the started listener to record itself.
// listenerStartPoll is how often it looks.
const (
	listenerStartBound = 30 * time.Second
	listenerStartPoll  = 20 * time.Millisecond //lym:one-shot polls one start, which listenerStartBound ends
)

// The first period and the ceiling of the wait for a replaced listener to drain, which doubles in between.
const (
	listenerDrainWaitBase    = time.Second
	listenerDrainWaitCeiling = 8 * time.Second
)

// sshFlag is the `lym gate farm pair` flag, without its dashes, that writes the farm's SSH destination.
const sshFlag = "ssh"

// listenFlag is the `lym gate farm pair` flag, without its dashes, that names the host the hub's listener serves.
const listenFlag = "listen"

// farmServerKeepPrefix opens the name of a farm server copy that a keep is still writing into the hub's binary directory.
const farmServerKeepPrefix = ".keep-"

// farmPairCmd builds `lym gate farm pair`.
func farmPairCmd() *cobra.Command {
	var destination, listenHost string
	cmd := &cobra.Command{
		Use:         "pair",
		Short:       "pair a farm machine with this hub over SSH and write its setup script",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `pair readies this hub's side of the farm and starts the farm's server over SSH.
--ssh writes ` + keyName(gateslot.FarmSSHKey) + `, the farm machine's SSH destination as the farm user ` + lymdirs.FarmUserName + `, such as ssh://` + lymdirs.FarmUserName + `@farm.lan:2222.
It refuses a destination that logs in as any other user, root above all.
A pairing holds for every hub on this machine: without --ssh, a hub whose ` + keyName(gateslot.FarmSSHKey) + ` is empty
takes the chosen peer's destination, or else, with no gate.farm.peers, the paired farm machine's.
--listen names the address of this machine the hub's listener serves, such as its address on a private network.
Without --listen the host ` + keyName(gateslot.FarmListenKey) + ` holds is kept, and a first pairing serves every address of this machine.
Under ` + keyName(gateslot.FarmTransportKey) + ` ssh a first pairing serves this machine's loopback alone, which the SSH forward reaches.
It creates the hub's farm token when there is none, keeps this lym as the farm's server, writes ` + keyName(gateslot.FarmListenKey) + ` and starts the hub's listener.
For a chosen peer that serves as its own user, pair with no --ssh does the steps above alone:
that peer connects by itself once ` + "`lym machine start`" + ` runs on it.
For any other peer it writes the farm machine's setup script, one per farm machine, into the per-user lym state directory and names it.
It writes no SSH key and no sshd setting: the farm machine's peer setup script, which ` + "`lym peer approve`" + ` there names, does.
pair then logs in to the farm machine over SSH as the farm user and asks which of this hub's packages it holds.
A farm machine that refuses this machine's key or does not answer needs both scripts run there, as pair prints.
pair then starts the farm's server over SSH as lym gate farm start does, handing a running farm server the pairing again.
It hands every other live farm-user peer of the hub the pairing too, and prints a line for one whose hand-off fails.
A start that fails for another cause is a refusal naming it.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			clihelp.SetExit(cmd.Context(), runFarmPair(cmd.Context(), cmd.OutOrStdout(), destination, listenHost, pairSeams{}))
			return nil
		},
	}
	cmd.Flags().StringVar(&destination, sshFlag, "", "the farm machine's SSH destination as the farm user, such as ssh://"+lymdirs.FarmUserName+"@farm.lan:2222, written to "+keyName(gateslot.FarmSSHKey))
	cmd.Flags().StringVar(&listenHost, listenFlag, "", "the address of this machine the hub's listener serves, with no port; written to "+keyName(gateslot.FarmListenKey)+" with a free port")
	return cmd
}

// pairSeams are what a pairing takes from outside; a zero field means production's.
type pairSeams struct {
	// dir is the directory the hub is resolved from.
	dir string
	// random is what a new token is read from.
	random io.Reader
	// bind opens a listener on an address, to try whether its port is free.
	bind func(address string) (net.Listener, error)
	// farmBinary returns the path of the lym binary to keep as the farm's server.
	farmBinary func() (string, error)
	// startListener starts the hub's farm listener.
	startListener func(location *lymcwd.Location) error
	// startBound is how long a started listener may take to record itself.
	startBound time.Duration
}

// runFarmPair pairs the hub that contains the seam directory and writes the farm machine's setup script.
// It starts the farm once the farm machine trusts this machine's key, and returns the verb's exit code.
// A non-empty destination is written as the farm's SSH destination once ssh resolves it.
// A non-empty listenHost is the host the hub's listener is to serve.
func runFarmPair(ctx context.Context, out io.Writer, destination, listenHost string, seams pairSeams) int {
	if seams.random == nil {
		seams.random = rand.Reader
	}
	if seams.bind == nil {
		seams.bind = func(address string) (net.Listener, error) { return net.Listen("tcp", address) }
	}
	if seams.farmBinary == nil {
		seams.farmBinary = selfexec.LymBinary
	}
	if seams.startBound == 0 {
		seams.startBound = listenerStartBound
	}
	if seams.startListener == nil {
		seams.startListener = func(location *lymcwd.Location) error {
			return startFarmListener(location, seams.startBound)
		}
	}
	refuse := func(format string, args ...any) int {
		return output.Err(out, "gate farm pair: "+fmt.Sprintf(format, args...))
	}
	if err := hubgeom.RefuseHubDaemonInTent("farm listener", "re-run `lym gate farm pair` from a host shell outside any tent"); err != nil {
		return refuse("%v", err)
	}

	if seams.dir == "" {
		cwd, err := lymcwd.CwdFrom(ctx)
		if err != nil {
			return refuse("cannot read the working directory: %v; way forward: re-run the same command", err)
		}
		seams.dir = cwd
	}
	location, inHub, err := resolveHub(seams.dir)
	if err != nil {
		return refuse("%v; way forward: re-run the same command", err)
	}
	if !inHub {
		return refuse("no hub contains %s; way forward: run it from a directory inside the hub's worktrees", seams.dir)
	}
	dirs := configDirs(location, true)
	cfg, err := gateslot.LoadConfig(dirs)
	if err != nil {
		return refuse("cannot read the hub's gate config: %v; way forward: take the step it names, then re-run the same command", err)
	}
	if !cfg.Farm.Enabled {
		return refuse("%s is false; way forward: run `lym config gate --set %s=true` from the prime%s", keyName(gateslot.FarmEnabledKey), gateslot.FarmEnabledKey, roleClause)
	}
	const deploy = "; way forward: run `go run ./tools/deploy` in lym's repository, then re-run the same command"
	binary, err := seams.farmBinary()
	if err != nil {
		return refuse("cannot locate the running lym: %v%s", err, deploy)
	}
	if _, err := os.Stat(binary); err != nil {
		return refuse("no lym at %s: %v%s", binary, err, deploy)
	}
	hubName, found := fabricengine.ReadShortname(dirs.Board)
	if !found {
		return refuse("the hub has no short name; way forward: record one with `lym fabric shortname <shortname>` from the prime, then re-run the same command")
	}

	stateDir, err := standalonestate.UserStateDir()
	if err != nil {
		return refuse("locate the per-user lym state directory: %v; way forward: set HOME, or on Windows LOCALAPPDATA, to an absolute path, then re-run the same command", err)
	}
	asked := destination
	// A pairing is this machine's.
	// A hub that names no farm machine and no peer takes the one this machine is paired with.
	// A hub that lists peers is paired only with a chosen one.
	if destination == "" && cfg.Farm.SSH == "" && len(cfg.Farm.Peers) == 0 {
		if destination, err = pairedFarmDestination(stateDir); err != nil {
			return refuse("%s is empty, and %v", keyName(gateslot.FarmSSHKey), err)
		}
	}
	if destination != "" {
		if err := gateslot.CheckFarmSSH(destination); err != nil {
			return refuse("--%s %q is no SSH destination; way forward: pass one such as ssh://%s@farm.lan:2222", sshFlag, destination, lymdirs.FarmUserName)
		}
		cfg.Farm.SSH = destination
	}
	cfg, peer := choosePeerFarm(cfg)
	if peer.OwnUser && asked == "" {
		return pairDialingPeer(ctx, out, location, cfg, peer, hubName, listenHost, seams)
	}
	// The chosen peer's destination never replaces --ssh, and a start would choose again, so none is made while they differ.
	otherPeer := otherPeerLine(asked, peer)
	if otherPeer != "" {
		cfg.Farm.SSH = asked
	}
	if cfg.Farm.SSH == "" {
		return refuse("%s", peerCause(peer, cfg))
	}
	if listenHost, err = listenHostOf(listenHost); err != nil {
		return refuse("%v", err)
	}
	packages, err := farmSetupPackages(cfg)
	if err != nil {
		return refuse("%v", err)
	}
	target, err := resolveSSHTarget(ctx, cfg.Farm.SSH)
	if err != nil {
		return refuse("%v", err)
	}
	// Written only now, so a refused destination never stays for the gate calls' background starts to fail on.
	if destination != "" {
		if err := writeMachineKey(dirs, gateslot.FarmSSHKey, destination); err != nil {
			return refuse("write %s: %v; way forward: take the step it names, then re-run the same command", keyName(gateslot.FarmSSHKey), err)
		}
	}

	if _, err := ensureFarmToken(farmTokenPath(location), seams.random); err != nil {
		return refuse("%v", err)
	}
	digest, err := keepFarmServer(binary, farmServerBinDir(location))
	if err != nil {
		return refuse("keep the farm server: %v; way forward: re-run the same command", err)
	}

	paths := farmPaths(location)
	fallbackHost := wildcardHost
	if cfg.Farm.OverSSH() {
		fallbackHost = loopbackHost
	}
	address, changed, err := startPairedListener(location, dirs, cfg.Farm.Listen, listenHost, fallbackHost, seams)
	if err != nil {
		return refuse("%v", err)
	}
	cfg.Farm.Listen = address

	setupScript, setupPackages, err := writeFarmMachineSetup(stateDir, location.HubPath, target, cfg.Farm.SSH, packages)
	if err != nil {
		return refuse("write the farm machine's setup script: %v", err)
	}
	// Only a chosen peer at the destination gives this machine a key to log in with.
	var lacking []string
	probeErr := errFarmUnasked
	if peer.Bar == farmcore.PeerChosen && otherPeer == "" {
		lacking, probeErr = probeFarmPackages(ctx, peer.Name, cfg.Farm.SSH, target, packages)
	}
	var setupLine, farmStart string
	var furtherPeers []string
	// trustsKey stays nil, which encodes as null, for a farm machine that did not answer.
	var trustsKey any
	switch {
	case probeErr == nil:
		trustsKey = true
	case errors.Is(probeErr, errFarmKeyRefused):
		trustsKey = false
	}
	switch {
	case errors.Is(probeErr, errFarmUnreachable), errors.Is(probeErr, errFarmKeyRefused), errors.Is(probeErr, errFarmUnasked):
		setupLine = fmt.Sprintf("Run %s on the farm machine's Windows host, "+
			"then the peer setup script that `lym peer approve` names there, inside its WSL distribution.\n"+
			"The first asks for administrator rights, installs %s, creates the farm user %s and its RAM root, "+
			"points port %s at the distribution, and registers the task %s, which keeps WSL running from every boot; the second opens the login. "+
			"It serves every hub on this machine paired with that farm machine.",
			setupScript, strings.Join(setupPackages, ", "), lymdirs.FarmUserName, target.port, farmSetupTitle)
		startsOnce := "the farm machine answers over SSH"
		switch {
		case errors.Is(probeErr, errFarmKeyRefused):
			startsOnce = "the peer setup script has authorized this machine's key there"
		case errors.Is(probeErr, errFarmUnasked):
			startsOnce = "both machines approve each other as peers"
		}
		farmStart = fmt.Sprintf("the farm's server is not started yet: %v; the hub's gate calls start it once %s", probeErr, startsOnce)
	case probeErr != nil:
		return refuse("wrote the farm machine's setup script %s, but %v", setupScript, probeErr)
	case len(lacking) > 0:
		setupLine = fmt.Sprintf("The farm machine at %s already trusts this machine's key, but lacks %s, which this hub's runs need: "+
			"run %s on it once more, which installs them.", cfg.Farm.SSH, strings.Join(lacking, ", "), setupScript)
	default:
		setupLine = fmt.Sprintf("The farm machine at %s already trusts this machine's key and holds this hub's packages, so this hub needs no setup step there; "+
			"if %s was last run there before it registered the task %s, run it once more, so the task keeps the farm reachable from every boot.",
			cfg.Farm.SSH, setupScript, farmSetupTitle)
	}
	if probeErr == nil {
		notice := farmLackingNotice{SSH: cfg.Farm.SSH, SetupScript: setupScript, Packages: lacking}
		// The notice reaches the operator through later gate calls, which a background pairing's output never does.
		if err := recordFarmLacking(farmLackingPath(location), notice); err != nil {
			logger.Warn("gate farm pair: gate calls cannot warn of the packages the farm machine lacks", "err", err)
		}
	}
	if probeErr == nil && peer.Bar == farmcore.PeerChosen && otherPeer == "" {
		starting, err := lock.AcquireWriteLock(filepath.Join(filepath.Dir(paths.Lock), lymdirs.FarmStartLockName))
		if err != nil {
			return refuse("lock the farm's start: %v; way forward: re-run the same command", err)
		}
		defer starting.Release()
		farmStart, err = startFarmOverSSH(ctx, location, cfg, true)
		switch {
		case errors.Is(err, errFarmUnreachable):
			farmStart = fmt.Sprintf("the farm's server is not started yet: %v; the hub's gate calls start it once the farm machine answers over SSH", err)
		case err != nil:
			return refuse("wrote the farm machine's setup script %s, but the farm's start failed: %v", setupScript, err)
		}
		furtherPeers = handFurtherPeers(ctx, location, cfg, peer, digest)
	}
	if peer.Bar != farmcore.PeerChosen {
		farmStart = "the farm's server is not started: " + peerCause(peer, cfg)
	}
	if otherPeer != "" {
		farmStart = otherPeer
	}
	farmSlots := farmSlotsLine(cfg.Farm.Slots)
	lines := append([]string{setupLine, farmStart}, furtherPeers...)
	lines = append(lines, farmSlots)
	toolchainUnread := anchorToolchainLine(ctx, cfg, location)
	if toolchainUnread != "" {
		lines = append(lines, toolchainUnread)
	}
	if _, err := fmt.Fprintf(out, "%s\n\n", strings.Join(lines, "\n")); err != nil {
		return refuse("print the setup script's path: %v; way forward: re-run the same command", err)
	}
	return output.Ok(out, map[string]any{
		"hub": hubName, "listen": address, "sha256": digest, "listen_changed": changed,
		"ssh": cfg.Farm.SSH, "setup_script": setupScript, "farm_trusts_key": trustsKey, "farm_lacks": lacking,
		"farm_start": farmStart, "further_peers": furtherPeers, "farm_slots": farmSlots, "toolchain_unread": toolchainUnread,
	})
}

// handFurtherPeers hands the hub's pairing to each live farm-user peer after the chosen one, and returns a line for each.
// peer is the call's peer choice, and digest names the kept farm server build the pairings carry.
// The pairing names the language row the hub keeps, which a peer that keeps any row off judges a lease by.
// A peer that serves as its own user is not handed one, since its link writes the pairing at each connection.
// A peer whose hand-off fails gets a line naming it and the cause, never a failed pairing.
func handFurtherPeers(ctx context.Context, location *lymcwd.Location, cfg gateslot.Config, peer farmcore.PeerChoice, digest string) []string {
	var lines []string
	for _, further := range peer.Live[1:] {
		if further.Destination == "" {
			continue
		}
		line, err := handFarmPairing(ctx, location, cfg, further, digest)
		if err != nil {
			line = fmt.Sprintf("the peer %s was handed no pairing: %v", further.Name, err)
		} else {
			line = fmt.Sprintf("the peer %s: %s", further.Name, line)
		}
		lines = append(lines, line)
	}
	return lines
}

// anchorToolchainLine returns why the listener provisions no toolchain of the hub's farm language, with a way forward.
// It returns "" when the anchor worktree of location resolves this machine's toolchain of that language.
// It returns "" too when the hub names no farm language.
// The listener reads the toolchain there, and drains once it can, so the next gate call starts one that provisions it.
func anchorToolchainLine(ctx context.Context, cfg gateslot.Config, location *lymcwd.Location) string {
	language := farmLanguage(cfg)
	if language == "" {
		return ""
	}
	anchor := location.AnchorPath()
	facts := gateslot.FarmFacts(cfg.Languages)
	if _, _, err := farmcaller.CallerToolchain(ctx, facts, language, anchor); err != nil {
		build := buildCommandLine(cfg.Build, location.AnchorRel, location.AnchorRel)
		return fmt.Sprintf("The farm listener reads no %s toolchain in the hub's anchor worktree, "+
			"so a tier run whose toolchain the farm does not already hold stays on this machine: %s; "+
			"the farm listener then drains, and the next gate call starts one that provisions it.",
			language, farmcaller.UnreadToolchainCause(facts, language, "the hub's anchor worktree "+anchor, build, err))
	}
	return ""
}

// listenHostOf returns the host the hub's listener is to serve from the value of --listen.
// A bracketed IPv6 host is taken as its address, since the listener's address is bracketed when it is joined with a port.
// A value that names a port is an error that names the way forward.
func listenHostOf(listenHost string) (string, error) {
	if strings.HasPrefix(listenHost, "[") && strings.HasSuffix(listenHost, "]") {
		listenHost = listenHost[1 : len(listenHost)-1]
	}
	if listenHost != "" {
		if _, _, err := net.SplitHostPort(listenHost); err == nil {
			return "", fmt.Errorf("--%s %q names a port; way forward: pass the host alone, such as this machine's private network address, and pair picks the port",
				listenFlag, listenHost)
		}
	}
	return listenHost, nil
}

// startPairedListener picks the address the hub's listener serves and writes it to the machine layer when it changed.
// It then starts the listener.
// written is the address the config holds now.
// The host is listenHost, or else written's host, or else fallbackHost.
// It returns the address and whether it differs from written.
// Every error names its way forward.
func startPairedListener(location *lymcwd.Location, dirs configengine.Dirs, written, listenHost, fallbackHost string, seams pairSeams) (string, bool, error) {
	paths := farmPaths(location)
	record, recorded, err := farmlisten.ReadState(paths)
	if err != nil {
		return "", false, fmt.Errorf("read the farm listener's state: %w; way forward: re-run the same command", err)
	}
	held := false
	if recorded && record.Address == written {
		if held, err = liveListener(paths, record); err != nil {
			return "", false, fmt.Errorf("read the farm listener's state: %w; way forward: re-run the same command", err)
		}
	}
	address, changed, err := pickListenAddress(written, listenHost, fallbackHost, held, seams.bind)
	if err != nil {
		return "", false, fmt.Errorf("pick a listen address: %w; way forward: bring up the network that holds the address, "+
			"or pass --%s naming another address of this machine, then re-run the same command", err, listenFlag)
	}
	if changed {
		if err := writeMachineKey(dirs, gateslot.FarmListenKey, address); err != nil {
			return "", false, fmt.Errorf("write %s: %w; way forward: take the step it names, then re-run the same command", keyName(gateslot.FarmListenKey), err)
		}
	}
	if err := seams.startListener(location); err != nil {
		return "", false, fmt.Errorf("start the farm listener: %w; way forward: re-run the same command", err)
	}
	return address, changed, nil
}

// pairWithDialingPeer readies this machine's side of a hub whose chosen peer serves as its own user.
// It returns the listen address, and reports whether it differs from the one the config held.
// It makes the hub's token, keeps this lym as the farm's server, picks and writes the address and starts the listener.
// The address's host is listenHost, or else the written one, or else this machine's loopback.
// The peer's relay reaches the loopback.
// It writes no farm setup script and logs in nowhere, since the peer dials this machine itself.
// seams must hold every field a pairing needs.
func pairWithDialingPeer(location *lymcwd.Location, cfg gateslot.Config, peer farmcore.PeerChoice, listenHost string, seams pairSeams) (string, bool, error) {
	binary, err := seams.farmBinary()
	if err != nil {
		return "", false, fmt.Errorf("cannot locate the running lym: %w", err)
	}
	if _, err := ensureFarmToken(farmTokenPath(location), seams.random); err != nil {
		return "", false, err
	}
	if _, err := keepFarmServer(binary, farmServerBinDir(location)); err != nil {
		return "", false, fmt.Errorf("keep the farm server: %w; way forward: re-run the same command", err)
	}
	address, changed, err := startPairedListener(location, configDirs(location, true), cfg.Farm.Listen, listenHost, loopbackHost, seams)
	if err != nil {
		return "", false, err
	}
	logger.Info("gate farm pair: readied the listener of a peer that dials this machine itself", "peer", peer.Name, "address", address)
	return address, changed, nil
}

// pairDialingPeer pairs the hub with a chosen peer that serves as its own user, and returns the verb's exit code.
// It readies this machine's side through pairWithDialingPeer and says that the peer connects by itself.
func pairDialingPeer(ctx context.Context, out io.Writer, location *lymcwd.Location, cfg gateslot.Config, peer farmcore.PeerChoice,
	hubName, listenHost string, seams pairSeams) int {
	refuse := func(format string, args ...any) int {
		return output.Err(out, "gate farm pair: "+fmt.Sprintf(format, args...))
	}
	host, err := listenHostOf(listenHost)
	if err != nil {
		return refuse("%v", err)
	}
	address, changed, err := pairWithDialingPeer(location, cfg, peer, host, seams)
	if err != nil {
		return refuse("%v", err)
	}
	farmStart := fmt.Sprintf("%s serves as its own user, so no login starts its server and it connects to this machine by itself: "+
		"run `lym machine start` on it once each machine approves the other", peer.Name)
	lines := []string{farmStart}
	toolchainUnread := anchorToolchainLine(ctx, cfg, location)
	if toolchainUnread != "" {
		lines = append(lines, toolchainUnread)
	}
	if _, err := fmt.Fprintf(out, "%s\n\n", strings.Join(lines, "\n")); err != nil {
		return refuse("print the pairing's outcome: %v; way forward: re-run the same command", err)
	}
	return output.Ok(out, map[string]any{
		"hub": hubName, "listen": address, "listen_changed": changed, "peer": peer.Name,
		"farm_start": farmStart, "toolchain_unread": toolchainUnread,
	})
}

// farmSlotsLine says which run slot count the farm's server offers once a start names slots, the hub's configured count.
// A running server keeps the larger of its own count and the named one.
// So two hubs that name different counts never replace each other's server.
func farmSlotsLine(slots int) string {
	key := keyName(gateslot.FarmSlotsKey)
	if slots == 0 {
		return fmt.Sprintf("%s names no count, so a running farm server keeps its own, "+
			"and a server this start starts offers two run slots per 16 hardware threads", key)
	}
	return fmt.Sprintf("%s is %d: a running farm server keeps the larger of its own count and %d, "+
		"so a larger count another paired hub names holds; "+
		"a lower count holds once that server is stopped with `kill <pid>` as the farm user on the farm machine and started again with `lym gate farm start`",
		key, slots, slots)
}

// ensureFarmToken returns the token the file at path holds in hex.
// With no file it first writes a new token read from random, readable by its owner alone.
// Concurrent calls on one path return one token.
func ensureFarmToken(path string, random io.Reader) ([]byte, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create the farm directory: %w", err)
	}
	held, err := lock.AcquireWriteLock(path + ".lock")
	if err != nil {
		return nil, fmt.Errorf("lock the farm token: %w", err)
	}
	defer held.Release()
	token, err := readFarmToken(path)
	if !errors.Is(err, fs.ErrNotExist) {
		return token, err
	}
	token = make([]byte, farmTokenBytes)
	if _, err := io.ReadFull(random, token); err != nil {
		return nil, fmt.Errorf("draw a farm token: %w", err)
	}
	// The atomic write leaves no partial token behind, and its file is readable by its owner alone.
	if err := fsx.AtomicWriteBytes(path, []byte(hex.EncodeToString(token))); err != nil {
		return nil, fmt.Errorf("write the farm token: %w", err)
	}
	return token, nil
}

// readFarmToken returns the token the file at path holds in hex.
// With no file it returns an error wrapping fs.ErrNotExist.
func readFarmToken(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read the farm token: %w", err)
	}
	token, err := hex.DecodeString(strings.TrimSpace(string(data)))
	if err != nil || len(token) != farmTokenBytes {
		return nil, fmt.Errorf("%s holds no farm token; way forward: remove that file, then run `lym gate farm pair` again", path)
	}
	return token, nil
}

// keepFarmServer copies farmBinary into binDir under the copy's SHA-256 and returns that digest.
// It replaces a copy already under that name.
func keepFarmServer(farmBinary, binDir string) (string, error) {
	source, err := os.Open(farmBinary)
	if err != nil {
		return "", err
	}
	defer source.Close()
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		return "", err
	}
	// The rename makes the copy appear under its digest only once it is whole.
	partial, err := os.CreateTemp(binDir, farmServerKeepPrefix+"*")
	if err != nil {
		return "", err
	}
	defer os.Remove(partial.Name())
	_, copyErr := io.Copy(partial, source)
	if err := errors.Join(copyErr, partial.Chmod(0o700), partial.Close()); err != nil {
		return "", err
	}
	// The digest is the copy's own, so a binary replaced meanwhile is never stored under another's digest.
	digest, err := gaterun.FileSHA256(partial.Name())
	if err != nil {
		return "", err
	}
	return digest, os.Rename(partial.Name(), filepath.Join(binDir, digest))
}

// pruneFarmServers removes from binDir every kept farm server binary whose SHA-256 inUse does not name,
// so the hub keeps only the builds a start sends or a connected farm runs.
// A copy a keep is still writing stays.
// It tries every file and returns the errors of those it could not remove.
func pruneFarmServers(binDir string, inUse []string) error {
	entries, err := os.ReadDir(binDir)
	if err != nil {
		return err
	}
	var failed []error
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, farmServerKeepPrefix) || slices.Contains(inUse, name) {
			continue
		}
		if err := os.Remove(filepath.Join(binDir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			failed = append(failed, err)
		}
	}
	return errors.Join(failed...)
}

// wildcardHost is the IPv4 host a listener binds to answer on every interface.
const wildcardHost = "0.0.0.0"

// pickListenAddress returns the address the listener is to serve, and whether it differs from written.
// Its host is asked, or else written's host, or else fallback.
// A written address on that host is kept when the hub's own listener holds it, or when bind can open it.
// Otherwise the address is that host with a port the kernel gave.
func pickListenAddress(written, asked, fallback string, held bool, bind func(address string) (net.Listener, error)) (address string, changed bool, err error) {
	writtenHost, _, splitErr := net.SplitHostPort(written)
	host := cmp.Or(asked, writtenHost, fallback)
	if splitErr == nil && writtenHost == host {
		if held {
			return written, false, nil
		}
		if listener, err := bind(written); err == nil {
			return written, false, listener.Close()
		}
	}
	listener, err := bind(net.JoinHostPort(host, "0"))
	if err != nil {
		return "", false, err
	}
	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err := errors.Join(err, listener.Close()); err != nil {
		return "", false, err
	}
	return net.JoinHostPort(host, port), true, nil
}

// writeMachineKey writes value to the gate key key in the machine layer of the gate config.
func writeMachineKey(dirs configengine.Dirs, key, value string) error {
	_, err := configengine.Set(dirs, gateslot.ConfigSpec(), configengine.LayerMachine, []yamlengine.KV{{Key: key, Value: value}})
	return err
}

// startFarmListener starts the farm listener of the hub of location as a detached process and returns once it is bound.
// Concurrent calls start one listener.
// It starts none when one is live on the written address with the hub's token and the SSH forward the config names.
// A listener live on another address, token or forward is ended first when it records no active run.
// One with an active run is instead waited for until it has drained, so no run in flight is cut.
// It fails when the started listener cannot bind, exits or records nothing within bound.
// It refuses inside a tent, where the listener would end with the tent's session and no farm could reach it.
func startFarmListener(location *lymcwd.Location, bound time.Duration) error {
	if err := hubgeom.RefuseHubDaemonInTent("farm listener", farmStartFromHost); err != nil {
		return err
	}
	lockPath, err := farmListenerStartLockPath(location)
	if err != nil {
		return err
	}
	starting, err := lock.AcquireWriteLock(lockPath)
	if err != nil {
		return fmt.Errorf("lock the farm listener's start: %w", err)
	}
	defer starting.Release()
	return startFarmListenerUnderStartLock(location, bound)
}

// farmListenerStartLockPath returns the lock file that serializes the farm listener's starts in the hub of location.
// It creates the directory that holds it.
func farmListenerStartLockPath(location *lymcwd.Location) (string, error) {
	farmDir := filepath.Dir(farmPaths(location).Lock)
	if err := os.MkdirAll(farmDir, 0o700); err != nil {
		return "", err
	}
	return filepath.Join(farmDir, lymdirs.FarmListenerStartLockName), nil
}

// startFarmListenerUnderStartLock starts the farm listener of the hub of location for a caller that holds its start lock.
// It starts none when one is live on the written address with the hub's token and the links of the hub's live peers.
// A listener live on another address, token or link is ended first, or waited for while it records an active run.
// The started listener must be bound within bound.
func startFarmListenerUnderStartLock(location *lymcwd.Location, bound time.Duration) error {
	paths := farmPaths(location)
	cfg, err := gateslot.LoadConfig(configDirs(location, true))
	if err != nil {
		return err
	}
	cfg, peer := choosePeerFarm(cfg)
	record, live, err := readListener(paths)
	if err != nil {
		return err
	}
	if live {
		token, err := readFarmToken(farmTokenPath(location))
		if err != nil {
			return err
		}
		if record.Address == cfg.Farm.Listen && record.TokenSHA256 == farmlisten.TokenDigest(token) && servesLinks(record, cfg, peer) {
			return nil
		}
		if record.ActiveRuns > 0 {
			if err := awaitListenerDrain(paths, record); err != nil {
				return fmt.Errorf("wait for the listener on %s to drain: %w", record.Address, err)
			}
		} else if _, err := runproc.EndRole(fabriclayout.RunProcDir(location.HubPath), runproc.HubOwner, runproc.RoleFarmListener, os.Getpid()); err != nil {
			return fmt.Errorf("end the listener on %s: %w", record.Address, err)
		}
	}
	lym, err := selfexec.LymBinary()
	if err != nil {
		return err
	}
	log, err := os.OpenFile(paths.Log, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer log.Close()
	cmd := exec.Command(lym, "gate", "farm", "listen")
	cmd.Dir = location.AnchorPath()
	// A refusal is an envelope on stdout, so the log takes both streams.
	cmd.Stdout = log
	cmd.Stderr = log
	proc.Detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	logger.Info("gate farm: started the farm listener", "pid", cmd.Process.Pid, "log", paths.Log)
	// The wait also reaps a listener that exits while the caller still runs.
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	return awaitFarmListener(paths, cmd.Process.Pid, exited, bound)
}

// awaitListenerDrain says on stderr that it waits, and returns once the listener that wrote record has exited.
// The listener starts its own drain on a changed address or token, which bounds the wait.
// It reads the listener's lock on a wait that doubles while the lock stays held, and spawns nothing.
// A test wait in the environment replaces the wait's first period and its ceiling alike.
func awaitListenerDrain(paths farmlisten.Paths, record farmlisten.State) error {
	printLine(os.Stderr, fmt.Sprintf("gate farm: waiting for the farm listener on %s to end its %d active runs before the new one starts", record.Address, record.ActiveRuns))
	wait, ceiling := listenerDrainWaitBase, listenerDrainWaitCeiling
	if test := farmlisten.TestWait(); test > 0 {
		wait, ceiling = test, test
	}
	for {
		held, err := farmlisten.Held(paths)
		if err != nil || !held {
			return err
		}
		time.Sleep(wait)
		wait = min(2*wait, ceiling)
	}
}

// awaitFarmListener waits until the listener with pid records itself in paths, and returns its bind failure, if any.
// It fails once exited delivers with no such record, or once bound passes.
func awaitFarmListener(paths farmlisten.Paths, pid int, exited <-chan error, bound time.Duration) error {
	expired := time.After(bound)
	ended := false
	for {
		record, recorded, err := farmlisten.ReadState(paths)
		if err != nil {
			return err
		}
		if recorded && record.PID == pid {
			if record.BindCause != "" {
				return errors.New(record.BindCause)
			}
			return nil
		}
		if ended {
			return fmt.Errorf("the listener, pid %d, exited before it recorded itself; its output is in %s", pid, paths.Log)
		}
		select {
		case <-exited:
			// One more read follows, for a record written just before the exit.
			ended = true
		case <-expired:
			return fmt.Errorf("the listener, pid %d, recorded nothing within %s; its output is in %s", pid, bound, paths.Log)
		case <-time.After(listenerStartPoll):
		}
	}
}
