// pair.go implements `lym gate farm pair`, which pairs a farm machine with this hub.
// A hub that names no farm machine takes its chosen peer's, or else the one farm machine this machine is paired with.
// It keeps the hub's token and farm server binary and starts the listener.
// It writes the farm machine's one setup script and asks the farm machine over SSH whether it needs running.
// It then starts the farm.
// It names a toolchain of the hub's farm language that the anchor worktree cannot be read for, with the way forward.
// It also renders the start script the farm machine keeps.

package gatecli

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/farmcore"
	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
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
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/yamlengine"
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
Pairing a hub with a farm machine leaves its pairings with the others in place.
--listen names the address of this machine the hub's listener serves, such as its address on a private network.
The farm is told to dial that address alone.
Without --listen the host ` + keyName(gateslot.FarmListenKey) + ` holds is kept, and a first pairing serves every address of this machine.
Under ` + keyName(gateslot.FarmTransportKey) + ` ssh a first pairing serves this machine's loopback alone, which the SSH forward reaches.
It creates the hub's farm token when there is none, keeps this lym as the farm's server, writes ` + keyName(gateslot.FarmListenKey) + ` and starts the hub's listener.
It writes the farm machine's setup script, one per farm machine, into the per-user lym state directory and names it.
The script authorizes this machine's key and installs the packages of every hub on this machine paired with that farm machine.
pair then logs in to the farm machine over SSH as the farm user and asks which of this hub's packages it holds.
A farm machine that refuses this machine's key or does not answer needs the script run there.
One that trusts the key needs nothing more for this hub, or the script run once more when it lacks a package this hub names.
pair records the packages it lacks, and the hub's gate calls warn of them until a pairing finds none lacking.
pair then starts the farm's server over SSH as lym gate farm start does, handing a running farm server the pairing again.
It says which run slot count holds.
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
// A non-empty destination is written as the farm's SSH destination once ssh resolves it and a public key is found.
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
	// The chosen peer's destination never replaces --ssh, and a start would choose again, so none is made while they differ.
	otherPeer := otherPeerLine(asked, peer)
	if otherPeer != "" {
		cfg.Farm.SSH = asked
	}
	if cfg.Farm.SSH == "" {
		return refuse("%s", peerCause(peer, cfg))
	}
	// A bracketed IPv6 host is taken as its address, since the listener's address is bracketed when it is joined with a port.
	if strings.HasPrefix(listenHost, "[") && strings.HasSuffix(listenHost, "]") {
		listenHost = listenHost[1 : len(listenHost)-1]
	}
	if listenHost != "" {
		if _, _, err := net.SplitHostPort(listenHost); err == nil {
			return refuse("--%s %q names a port; way forward: pass the host alone, such as this machine's private network address, and pair picks the port",
				listenFlag, listenHost)
		}
	}
	packages, err := farmSetupPackages(cfg)
	if err != nil {
		return refuse("%v", err)
	}
	target, err := resolveSSHTarget(ctx, cfg.Farm.SSH)
	if err != nil {
		return refuse("%v", err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return refuse("read the home directory: %v; way forward: set HOME, then re-run the same command", err)
	}
	publicKey, err := sshPublicKey(target.identityFiles, home)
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
	record, recorded, err := farmlisten.ReadState(paths)
	if err != nil {
		return refuse("read the farm listener's state: %v; way forward: re-run the same command", err)
	}
	held := false
	if recorded && record.Address == cfg.Farm.Listen {
		if held, err = liveListener(paths, record); err != nil {
			return refuse("read the farm listener's state: %v; way forward: re-run the same command", err)
		}
	}
	fallbackHost := wildcardHost
	if cfg.Farm.OverSSH() {
		fallbackHost = loopbackHost
	}
	address, changed, err := pickListenAddress(cfg.Farm.Listen, listenHost, fallbackHost, held, seams.bind)
	if err != nil {
		return refuse("pick a listen address: %v; way forward: bring up the network that holds the address, "+
			"or pass --%s naming another address of this machine, then re-run the same command", err, listenFlag)
	}
	if changed {
		if err := writeMachineKey(dirs, gateslot.FarmListenKey, address); err != nil {
			return refuse("write %s: %v; way forward: take the step it names, then re-run the same command", keyName(gateslot.FarmListenKey), err)
		}
		cfg.Farm.Listen = address
	}
	if err := seams.startListener(location); err != nil {
		return refuse("start the farm listener: %v; way forward: re-run the same command", err)
	}

	setupScript, setupPackages, err := writeFarmMachineSetup(stateDir, location.HubPath, target, cfg.Farm.SSH, publicKey, packages)
	if err != nil {
		return refuse("write the farm machine's setup script: %v", err)
	}
	lacking, probeErr := probeFarmPackages(ctx, cfg.Farm.SSH, target, packages)
	var setupLine, farmStart string
	// trustsKey stays nil, which encodes as null, for a farm machine that did not answer.
	var trustsKey any
	switch {
	case probeErr == nil:
		trustsKey = true
	case errors.Is(probeErr, errFarmKeyRefused):
		trustsKey = false
	}
	switch {
	case errors.Is(probeErr, errFarmUnreachable), errors.Is(probeErr, errFarmKeyRefused):
		setupLine = fmt.Sprintf("Run %s on the farm machine.\n"+
			"It asks for administrator rights, installs %s, creates the farm user %s and its RAM root, "+
			"gives this machine SSH access as that user alone to its WSL distribution on port %s, and keeps WSL running while its window %s is open; "+
			"a reboot leaves the farm down until the script runs again. It serves every hub on this machine paired with that farm machine.",
			setupScript, strings.Join(setupPackages, ", "), lymdirs.FarmUserName, target.port, farmSetupTitle)
		startsOnce := "the farm machine answers over SSH"
		if errors.Is(probeErr, errFarmKeyRefused) {
			startsOnce = "the setup script has authorized this machine's key there"
		}
		farmStart = fmt.Sprintf("the farm's server is not started yet: %v; the hub's gate calls start it once %s", probeErr, startsOnce)
	case probeErr != nil:
		return refuse("wrote the farm machine's setup script %s, but %v", setupScript, probeErr)
	case len(lacking) > 0:
		setupLine = fmt.Sprintf("The farm machine at %s already trusts this machine's key, but lacks %s, which this hub's runs need: "+
			"run %s on it once more, which installs them.", cfg.Farm.SSH, strings.Join(lacking, ", "), setupScript)
	default:
		setupLine = fmt.Sprintf("The farm machine at %s already trusts this machine's key and holds this hub's packages, so this hub needs no setup step there; "+
			"%s, the farm machine's one setup script, runs there again after a reboot or a closed %s window.", cfg.Farm.SSH, setupScript, farmSetupTitle)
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
	}
	if peer.Bar != farmcore.PeerChosen {
		farmStart = "the farm's server is not started: " + peerCause(peer, cfg)
	}
	if otherPeer != "" {
		farmStart = otherPeer
	}
	farmSlots := farmSlotsLine(cfg.Farm.Slots)
	lines := []string{setupLine, farmStart, farmSlots}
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
		"farm_start": farmStart, "farm_slots": farmSlots, "toolchain_unread": toolchainUnread,
	})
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
	if _, _, err := farmlisten.CallerToolchain(ctx, cfg.Languages, language, anchor); err != nil {
		build := buildCommandLine(cfg.Build, location.AnchorRel, location.AnchorRel)
		return fmt.Sprintf("The farm listener reads no %s toolchain in the hub's anchor worktree, "+
			"so a tier run whose toolchain the farm does not already hold stays on this machine: %s; "+
			"the farm listener then drains, and the next gate call starts one that provisions it.",
			language, farmlisten.UnreadToolchainCause(cfg.Languages, language, "the hub's anchor worktree "+anchor, build, err))
	}
	return ""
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
// It starts none when one is live on the written address with the hub's token and the SSH forward the config names.
// A listener live on another address, token or forward is ended first, or waited for while it records an active run.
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
		if record.Address == cfg.Farm.Listen && record.TokenSHA256 == farmlisten.TokenDigest(token) &&
			record.ForwardDestination() == farmForwardDestination(cfg.Farm) && (peer.Name == "" || record.Peer == peer.Name) {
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

// startFetchSeconds bounds a start script's fetch of the farm server from one candidate.
const startFetchSeconds = 300

// startScriptRun is the start script's logic past the values a pairing fills in.
// While the farm holds a release, it runs the installed server once its probe passes, and fetches nothing.
// An installed server that is absent or not the stored release's lym may fail that probe.
// A previous server that is that lym, or the previous release's, then takes its place and runs once its probe passes.
// Nothing is recorded as refused, and without such a server the script stops.
// An installed release whose probe fails otherwise is first recorded as refused by the farm's refuse mode.
// The previous release's lym then takes its place and runs, once its probe passes.
// Without one, the farm holds no release, and the rest applies.
// A probe that passes with another handshake version than the pairing's records and runs nothing.
// While the farm holds no release, it first fetches the pairing's build when the installed server is of another build.
// It does so only while no server runs.
// It never fetches a build the farm's update record refused.
// A fetched build whose probe passes takes the installed server's place, which is kept as the previous one, and runs.
// Otherwise it runs the installed server, or else the previous one, once its probe passes.
// That probe must print the pairing's handshake version.
// When it has not fetched yet, it then fetches the server from the first candidate that answers the bootstrap request.
// It installs and runs that server once its probe passes.
// Every fetch checks the digest of what arrived, and one that fails a check is deleted.
// An installed or previous server whose probe fails on the machine stops the script before any later fetch.
// So does a fetched build whose probe fails on the machine when no installed or previous server exists.
const startScriptRun = `args=(${serve_flags[@]+"${serve_flags[@]}"} "$@")
partial=
trap '[ -z "$partial" ] || rm -f "$partial"' EXIT

# stop prints its cause and exits with the code $2.
stop() {
	echo "lym farm: $1" >&2
	exit "$2"
}

# probe runs the probe of the binary $1 with the script's arguments.
# It succeeds when the probe passes and prints the pairing's handshake version.
# It returns 2 when the probe fails on the machine, 3 when it passes with another version, and 1 when it fails otherwise.
probe() {
	local printed
	printed=$("$1" "$farm_command" "$probe_mode" "${args[@]}")
	case $? in
	0) [ "$printed" = "$version" ] || return 3 ;;
	"$machine_exit") return 2 ;;
	*) return 1 ;;
	esac
}

# stop_on_machine stops the script, since the machine failed a start probe of the binary $1.
stop_on_machine() {
	stop "the machine failed a start probe of $1; way forward: fix each cause named above, then start the farm again" "$machine_exit"
}

# probe_or_stop runs probe on the binary $1, and stops the script when the probe fails on the machine.
probe_or_stop() {
	probe "$1"
	case $? in
	0) return 0 ;;
	2) stop_on_machine "$1" ;;
	*) return 1 ;;
	esac
}

# probe_release runs probe on the release's binary $1.
# It stops the script when the probe fails on the machine, and when it passes with another handshake version.
probe_release() {
	probe "$1"
	case $? in
	0) return 0 ;;
	2) stop_on_machine "$1" ;;
	3) stop "the start probe of $1 passes with another handshake version than $version; way forward: a signed deploy whose lym speaks handshake version $version" 1 ;;
	*) return 1 ;;
	esac
}

# serve replaces the script with the serve mode of the binary $1.
serve() {
	exec "$1" "$farm_command" "$serve_mode" "${args[@]}" <<<"$pairing"
}

# fetch fetches the server of the pairing's SHA-256 into the file $partial names, from the first candidate that answers with it.
# It fails, leaving no fetched file, when no candidate does.
fetch() {
	local candidate host port fetched
	for candidate in "${candidates[@]}"; do
		host=${candidate%:*}
		port=${candidate##*:}
		host=${host#\[}
		host=${host%\]}
		partial=$(mktemp "$dir/$fetch_template") || stop "cannot create a file in $dir" 1
		if timeout "$fetch_seconds" bash -c 'exec 3<>"/dev/tcp/$1/$2" && printf "%s%s\n" "$3" "$4" >&3 && cat <&3' \
			fetch "$host" "$port" "$request" "$sha256" >"$partial" 2>/dev/null &&
			read -r fetched _ < <(sha256sum "$partial") && [ "$fetched" = "$sha256" ] && chmod 0700 "$partial"; then
			return 0
		fi
		rm -f "$partial"
		partial=
	done
	return 1
}

# unlocked runs the command $@ while it holds the server's lock, and fails, running nothing, while a server holds it.
# A running server starts its runners from the installed path, so the installed server is replaced only under the lock.
unlocked() {
	local status=1
	exec 9>>"$lock" || return 1
	if flock -n 9; then
		"$@"
		status=$?
	fi
	exec 9>&-
	return "$status"
}

# install_fetched puts the fetched server in the installed server's place, and keeps the installed one as the previous server.
install_fetched() {
	if [ -e "$server" ]; then
		mv -f "$server" "$previous" || return 1
	fi
	mv -f "$partial" "$server" && partial=
}

# remove_stored stops the script for the cause $1, whose way out is to remove the stored release.
remove_stored() {
	local stored=${release_sig%/*}
	[ -f "$release_sig" ] || stored=${previous_sig%/*}
	stop "$1; way forward: remove the stored release, $stored, on the farm machine as the farm user, then start the farm again" 1
}

# refuse_release runs the refuse mode with the arguments $@, which records the stored release as refused.
# It asks the installed server, and the previous one when that cannot run it.
# While a server holds the lock, it records nothing and hands the pairing to that server.
refuse_release() {
	local binary blocked=
	unlocked true || serve "$server"
	for binary in "$server" "$previous"; do
		[ -x "$binary" ] || continue
		unlocked "$binary" "$farm_command" "$refuse_mode" "$@"
		case $? in
		0) return 0 ;;
		1) blocked=1 ;;
		esac
	done
	[ -z "$blocked" ] || stop "the release could not be recorded as refused; way forward: free the install directory of whatever blocks the write, then start the farm again" 1
	remove_stored "no farm server here can record the release as refused"
}

# run_previous puts the previous server at the installed path and runs it.
run_previous() {
	unlocked mv -f "$previous" "$server" ||
		stop "the previous farm server could not be put at $server; way forward: free the install directory of whatever blocks the write, then start the farm again" 1
	serve "$server"
}

installed=
if [ -f "$server" ]; then
	read -r installed _ < <(sha256sum "$server")
fi

no_previous=
if [ -f "$release_sig" ] || [ -f "$previous_sig" ]; then
	if [ ! -f "$release_sig" ]; then
		refuse_release "$refuse_previous" "a start was cut short while it made the previous release the stored one"
	fi
	probe_release "$server" && serve "$server"
	# A server that is not the stored release's lym, or a missing one, says nothing against that release.
	# A start or an update cut short leaves either.
	if [ -z "$installed" ] || ! grep -qF "$installed" "$release_manifest" 2>/dev/null; then
		if [ -x "$previous" ]; then
			read -r kept _ < <(sha256sum "$previous")
			grep -qF "$kept" "$release_manifest" "$previous_manifest" 2>/dev/null && probe_release "$previous" && run_previous
		fi
		remove_stored "the installed server is not the stored release's lym, and no previous release's server passes its start probe"
	fi
	cause="the start probe of the installed release failed; way forward: deploy a newer signed lym"
	if [ -x "$previous" ] && [ -f "$previous_sig" ]; then
		read -r kept _ < <(sha256sum "$previous")
		if grep -qF "$kept" "$previous_manifest" && probe_release "$previous"; then
			refuse_release "$refuse_previous" "$cause"
			run_previous
		fi
	fi
	refuse_release "$cause"
	no_previous=1
fi

refused=
if [ -f "$record" ] && grep -qF "$sha256" "$record"; then
	refused=1
fi
fallbacks=("$server" "$previous")
# A previous binary beside a release that was just dropped is no release that passes.
[ -z "$no_previous" ] || fallbacks=("$server")
tried=
fetched=
uninstalled=
if [ "$installed" != "$sha256" ] && [ -z "$refused" ] && unlocked true; then
	tried=1
	if fetch; then
		fetched=1
		probe "$partial"
		probed=$?
		if [ "$probed" = 0 ]; then
			if unlocked install_fetched; then
				serve "$server"
			fi
			uninstalled=1
		elif [ -x "$server" ] || [ -x "$previous" ]; then
			echo "lym farm: the farm server of SHA-256 $sha256 failed its start probe, so an installed one starts instead" >&2
		elif [ "$probed" = 2 ]; then
			stop "the machine failed a start probe of $partial; way forward: fix each cause named above, then start the farm again" "$machine_exit"
		fi
		rm -f "$partial"
		partial=
	fi
fi

for binary in "${fallbacks[@]}"; do
	if [ -x "$binary" ] && probe_or_stop "$binary"; then
		serve "$binary"
	fi
done

[ -z "$refused" ] || stop "the farm refused the farm server of SHA-256 $sha256, and no installed or previous one passes its start probe; way forward: a newer signed deploy on the key-holding machine, whose start then bootstraps its new lym, or, on a hub with no release key, a hand deploy of a new lym on the hub's machine" 1

if [ -z "$tried" ] && fetch && probe_or_stop "$partial"; then
	mv -f "$partial" "$server" && serve "$server"
fi
[ -z "$uninstalled" ] || stop "the fetched farm server of SHA-256 $sha256 could not be put in place, and the installed one fails its start probe; way forward: free the install directory of whatever blocks the install, then start the farm again" 1
[ -z "$fetched" ] || stop "neither the farm server of SHA-256 $sha256 nor an installed one passes its start probe; way forward: fix each cause named above, then start the farm again" 1
stop "no candidate answered with the farm server of SHA-256 $sha256: ${candidates[*]}; way forward: check that the hub's machine is up and its farm listener runs, which 'lym gate farm pair' there starts, then start the farm again" 1
`

// renderStartScript returns the bash script that starts the farm server with pairing on its stdin,
// so no part of the pairing is ever in a command line.
// The script hands the server's probe and serve modes a slot count of slots when it is above 0.
// It hands them its own arguments after that count.
func renderStartScript(pairing farmwire.Pairing, slots int) string {
	document, err := json.Marshal(pairing)
	if err != nil {
		panic(err)
	}
	quote := shell.Posix().Quote
	candidates := make([]string, len(pairing.Candidates))
	for i, candidate := range pairing.Candidates {
		candidates[i] = quote(candidate)
	}
	var serveFlags []string
	if slots > 0 {
		serveFlags = []string{quote(farmwire.SlotsFlag), strconv.Itoa(slots)}
	}
	values := []string{
		"#!/usr/bin/env bash",
		"# Starts the farm server of hub " + pairing.Hub + ", first fetching the hub's build when the installed one is another build the farm did not refuse,",
		"# and otherwise fetching it when no installed one passes its probe.",
		"# A farm that holds a release runs the installed or previous release's lym and fetches nothing.",
		"set -u",
		"dir=" + quote(pairing.InstallDir),
		"server=" + quote(path.Join(pairing.InstallDir, lymdirs.FarmServerName)),
		"previous=" + quote(path.Join(pairing.InstallDir, lymdirs.FarmPreviousServerName)),
		"record=" + quote(path.Join(pairing.InstallDir, lymdirs.FarmUpdateRecordName)),
		"lock=" + quote(path.Join(pairing.InstallDir, lymdirs.FarmServerLockName)),
		"release_sig=" + quote(path.Join(pairing.InstallDir, lymdirs.ReleaseDirName, lymdirs.ReleaseSignatureFileName)),
		"release_manifest=" + quote(path.Join(pairing.InstallDir, lymdirs.ReleaseDirName, lymdirs.ReleaseManifestFileName)),
		"previous_sig=" + quote(path.Join(pairing.InstallDir, lymdirs.FarmPreviousReleaseDirName, lymdirs.ReleaseSignatureFileName)),
		"previous_manifest=" + quote(path.Join(pairing.InstallDir, lymdirs.FarmPreviousReleaseDirName, lymdirs.ReleaseManifestFileName)),
		"refuse_mode=" + quote(farmwire.RefuseReleaseMode),
		"refuse_previous=" + quote(farmwire.RefusePreviousFlag),
		"sha256=" + quote(pairing.SHA256),
		"version=" + strconv.Itoa(pairing.HandshakeVersion),
		"request=" + quote(farmwire.BootstrapRequest),
		"farm_command=" + quote(farmwire.FarmCommand),
		"serve_mode=" + quote(farmwire.ServeMode),
		"probe_mode=" + quote(farmwire.ProbeMode),
		"machine_exit=" + strconv.Itoa(farmwire.ProbeMachineExit),
		"fetch_seconds=" + strconv.Itoa(startFetchSeconds),
		"fetch_template=" + quote(lymdirs.FarmFetchPrefix+"XXXXXX"),
		"candidates=(" + strings.Join(candidates, " ") + ")",
		"serve_flags=(" + strings.Join(serveFlags, " ") + ")",
		"pairing=$(cat <<'PAIRING'",
		string(document),
		"PAIRING",
		")",
		"",
	}
	return strings.Join(values, "\n") + "\n" + startScriptRun
}

// renderInstallProgram returns the bash program that writes pairing's start script where farmStartScriptPath names.
// It makes the install directory and the pairing's peer directory for the farm user alone.
// The script passes the server a slot count of slots when it is above 0.
// The program does not run the script.
// It removes an earlier script before it writes, so a failed install leaves none to run.
// Every line ends in a comment, so a carriage return a line picks up on its way is part of no command.
func renderInstallProgram(pairing farmwire.Pairing, slots int) string {
	quote := shell.Posix().Quote
	directory := quote(pairing.InstallDir)
	scriptPath := farmStartScriptPath(pairing)
	script, partial := quote(scriptPath), quote(scriptPath+".new")
	peerDirectory := quote(path.Dir(scriptPath))
	lines := []string{
		"# Writes the farm's start script.",
		"set -eu",
		"umask 077",
		"[ -d " + directory + " ] || mkdir -p -m 0700 " + directory,
		"[ -d " + peerDirectory + " ] || mkdir -p -m 0700 " + peerDirectory,
		"rm -f " + script,
		"{",
	}
	for line := range strings.Lines(renderStartScript(pairing, slots)) {
		lines = append(lines, `printf '%s\n' `+quote(strings.TrimSuffix(line, "\n")))
	}
	lines = append(lines,
		`} | tr -d '\r' > `+partial,
		"chmod 0700 "+partial,
		"mv "+partial+" "+script,
	)
	return strings.Join(lines, " #\n") + " #\n"
}
