// pair.go implements `lym gate farm pair`, which pairs a farm machine with this hub.
// A hub that names no farm machine takes its chosen peer's, or else the one farm machine this machine is paired with.
// A chosen peer that takes no login as the farm user has pair ready this machine's side alone and start no server.
// It makes the hub's token and starts the listener.
// It records the pairing in the farm machine's record.
// It asks the farm machine over SSH which of the hub's packages it lacks.
// It then starts the farm.
// It names a toolchain of the hub's farm language that the anchor worktree cannot be read for, with the way forward.

package gatecli

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/gateslot"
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

// farmPairCmd builds `lym gate farm pair`.
func farmPairCmd() *cobra.Command {
	var destination string
	cmd := &cobra.Command{
		Use:         "pair",
		Short:       "pair a farm machine with this hub over SSH",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `pair readies this hub's side of the farm and starts the farm's server over SSH.
--ssh writes ` + keyName(gateslot.FarmSSHKey) + `, the farm machine's SSH destination as the farm user ` + lymdirs.FarmUserName + `, such as ssh://` + lymdirs.FarmUserName + `@farm.lan:2222.
It refuses a destination that logs in as any other user, root above all.
A pairing holds for every hub on this machine: without --ssh, a hub whose ` + keyName(gateslot.FarmSSHKey) + ` is empty
takes the chosen peer's destination, or else, with no gate.farm.peers, the paired farm machine's.
It creates the hub's farm token when there is none and starts the hub's listener, which opens no TCP port.
The peer services of the two machines carry the token and every run over the link between them.
For a chosen peer that takes no login as the farm user, pair with no --ssh does the steps above alone:
that peer's farm connects by itself once ` + "`lym machine start`" + ` runs on it.
For any other peer it records the pairing in the farm machine's record, one per farm machine, in the per-user lym state directory.
It writes no SSH key and no sshd setting: the farm machine's root steps, which ` + "`lym peer start`" + ` there prints, do.
pair then logs in to the farm machine over SSH as the farm user and asks which of this hub's packages it holds.
A farm machine that refuses this machine's key or does not answer needs ` + "`lym peer start`" + ` run in its distribution, as pair prints.
pair then starts the farm's server over SSH as lym gate farm start does.
It starts the server of every other live farm-user peer of the hub too, and prints a line for one whose start fails.
A start that fails for another cause is a refusal naming it.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			clihelp.SetExit(cmd.Context(), runFarmPair(cmd.Context(), cmd.OutOrStdout(), destination, pairSeams{}))
			return nil
		},
	}
	cmd.Flags().StringVar(&destination, sshFlag, "", "the farm machine's SSH destination as the farm user, such as ssh://"+lymdirs.FarmUserName+"@farm.lan:2222, written to "+keyName(gateslot.FarmSSHKey))
	return cmd
}

// pairSeams are what a pairing takes from outside; a zero field means production's.
type pairSeams struct {
	// dir is the directory the hub is resolved from.
	dir string
	// random is what a new token is read from.
	random io.Reader
	// startListener starts the hub's farm listener.
	startListener func(location *lymcwd.Location) error
	// startBound is how long a started listener may take to record itself.
	startBound time.Duration
}

// runFarmPair pairs the hub that contains the seam directory and records the pairing with the farm machine.
// It starts the farm once the farm machine trusts this machine's key, and returns the verb's exit code.
// A non-empty destination is written as the farm's SSH destination once ssh resolves it.
func runFarmPair(ctx context.Context, out io.Writer, destination string, seams pairSeams) int {
	if seams.random == nil {
		seams.random = rand.Reader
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
	hubName, found := fabricengine.ReadShortname(dirs.Board)
	if !found {
		return refuse("the hub has no short name; way forward: record one with `lym fabric shortname <shortname>` from the prime, then re-run the same command")
	}
	if err := checkHubOrigin(location); err != nil {
		return refuse("%v", err)
	}

	// A machine that has not joined, or may not send, is paired with no farm machine, whatever destination is named.
	if _, peer := choosePeerFarm(cfg); peer.Bar == farmcore.PeerNotJoined || peer.Bar == farmcore.PeerNotSending {
		return refuse("%s", peerCause(peer, cfg))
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
	if peer.Bar == farmcore.PeerChosen && peer.Destination == "" && asked == "" {
		return pairPeerWithoutLogin(ctx, out, location, cfg, peer, hubName, seams)
	}
	// The chosen peer's destination never replaces --ssh, and a start would choose again, so none is made while they differ.
	otherPeer := otherPeerLine(asked, peer)
	if otherPeer != "" {
		cfg.Farm.SSH = asked
	}
	if cfg.Farm.SSH == "" {
		return refuse("%s", peerCause(peer, cfg))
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

	if err := readyListener(location, seams); err != nil {
		return refuse("%v", err)
	}

	if err := writeFarmMachineSetup(stateDir, location.HubPath, target, cfg.Farm.SSH, packages); err != nil {
		return refuse("record the pairing with the farm machine: %v", err)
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
		setupLine = "Run `lym peer start` in the farm machine's distribution: " +
			"it prints each root step the farm machine lacks, the Windows script among them on WSL, and the command that runs it. " +
			"It refuses until `lym peer join` there has opted that machine in. " +
			"The two joined machines then link by themselves, and it serves every hub on this machine paired with that farm machine."
		startsOnce := "the farm machine answers over SSH"
		switch {
		case errors.Is(probeErr, errFarmKeyRefused):
			startsOnce = "the two machines are linked and the farm machine runs this one's tier runs, which authorizes this machine's key there"
		case errors.Is(probeErr, errFarmUnasked):
			startsOnce = "the two machines are linked"
		}
		farmStart = fmt.Sprintf("the farm's server is not started yet: %v; the hub's gate calls start it once %s", probeErr, startsOnce)
	case probeErr != nil:
		return refuse("recorded the pairing with the farm machine, but %v", probeErr)
	case len(lacking) > 0:
		setupLine = fmt.Sprintf("The farm machine at %s already trusts this machine's key, but lacks %s, which this hub's runs need: "+
			"%s.", cfg.Farm.SSH, strings.Join(lacking, ", "), farmInstallCommand())
	default:
		setupLine = fmt.Sprintf("The farm machine at %s already trusts this machine's key and holds this hub's packages, so this hub needs no setup step there.",
			cfg.Farm.SSH)
	}
	if probeErr == nil {
		notice := farmLackingNotice{SSH: cfg.Farm.SSH, Packages: lacking}
		// The notice reaches the operator through later gate calls, which a background pairing's output never does.
		if err := recordFarmLacking(farmLackingPath(location), notice); err != nil {
			logger.Warn("gate farm pair: gate calls cannot warn of the packages the farm machine lacks", "err", err)
		}
	}
	if probeErr == nil && peer.Bar == farmcore.PeerChosen && otherPeer == "" {
		starting, err := lock.AcquireWriteLock(filepath.Join(filepath.Dir(farmPaths(location).Lock), lymdirs.FarmStartLockName))
		if err != nil {
			return refuse("lock the farm's start: %v; way forward: re-run the same command", err)
		}
		defer starting.Release()
		farmStart, err = startFarmOverSSH(ctx, location, cfg)
		switch {
		case errors.Is(err, errFarmUnreachable):
			farmStart = fmt.Sprintf("the farm's server is not started yet: %v; the hub's gate calls start it once the farm machine answers over SSH", err)
		case err != nil:
			return refuse("recorded the pairing with the farm machine, but the farm's start failed: %v", err)
		}
		furtherPeers = startFurtherPeers(ctx, peer)
	}
	if peer.Bar != farmcore.PeerChosen {
		farmStart = "the farm's server is not started: " + peerCause(peer, cfg)
	}
	if otherPeer != "" {
		farmStart = otherPeer
	}
	lines := append([]string{setupLine, farmStart}, furtherPeers...)
	toolchainUnread := anchorToolchainLine(ctx, cfg, location)
	if toolchainUnread != "" {
		lines = append(lines, toolchainUnread)
	}
	if _, err := fmt.Fprintf(out, "%s\n\n", strings.Join(lines, "\n")); err != nil {
		return refuse("print the pairing's result: %v; way forward: re-run the same command", err)
	}
	return output.Ok(out, map[string]any{
		"hub": hubName, "ssh": cfg.Farm.SSH, "farm_trusts_key": trustsKey, "farm_lacks": lacking,
		"farm_start": farmStart, "further_peers": furtherPeers, "toolchain_unread": toolchainUnread,
	})
}

// startFurtherPeers starts the farm's server of each live farm-user peer after the chosen one.
// It returns a line for each.
// peer is the call's peer choice.
// A peer whose start fails gets a line naming it and the cause, never a failed pairing.
func startFurtherPeers(ctx context.Context, peer farmcore.PeerChoice) []string {
	var lines []string
	for _, further := range peer.Live[1:] {
		if further.Destination == "" {
			continue
		}
		line, err := startFarmServer(ctx, further)
		if err != nil {
			line = fmt.Sprintf("the server of the peer %s was not started: %v", further.Name, err)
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

// readyListener makes the hub's farm token when there is none and starts the hub's farm listener.
// Every error names its way forward.
func readyListener(location *lymcwd.Location, seams pairSeams) error {
	if _, err := ensureFarmToken(farmTokenPath(location), seams.random); err != nil {
		return err
	}
	if err := seams.startListener(location); err != nil {
		return fmt.Errorf("start the farm listener: %w; way forward: re-run the same command", err)
	}
	return nil
}

// pairPeerWithoutLogin pairs the hub with a chosen peer that takes no login as the farm user.
// It readies this machine's side alone, says who starts that peer's server and returns the verb's exit code.
func pairPeerWithoutLogin(ctx context.Context, out io.Writer, location *lymcwd.Location, cfg gateslot.Config, peer farmcore.PeerChoice,
	hubName string, seams pairSeams) int {
	refuse := func(format string, args ...any) int {
		return output.Err(out, "gate farm pair: "+fmt.Sprintf(format, args...))
	}
	if err := readyListener(location, seams); err != nil {
		return refuse("%v", err)
	}
	farmStart := fmt.Sprintf("no login here starts the farm's server on %s, and its farm connects by itself once the two machines are linked: "+
		"run `lym machine start` on it", peer.Name)
	lines := []string{farmStart}
	toolchainUnread := anchorToolchainLine(ctx, cfg, location)
	if toolchainUnread != "" {
		lines = append(lines, toolchainUnread)
	}
	if _, err := fmt.Fprintf(out, "%s\n\n", strings.Join(lines, "\n")); err != nil {
		return refuse("print the pairing's outcome: %v; way forward: re-run the same command", err)
	}
	return output.Ok(out, map[string]any{
		"hub": hubName, "peer": peer.Name,
		"farm_start": farmStart, "toolchain_unread": toolchainUnread,
	})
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

// writeMachineKey writes value to the gate key key in the machine layer of the gate config.
func writeMachineKey(dirs configengine.Dirs, key, value string) error {
	_, err := configengine.Set(dirs, gateslot.ConfigSpec(), configengine.LayerMachine, []yamlengine.KV{{Key: key, Value: value}})
	return err
}

// startFarmListener starts the farm listener of the hub of location as a detached process and returns once it is bound.
// Concurrent calls start one listener.
// It starts none when one is live with the hub's token and the hub's live peers.
// A listener live on another token or other peers is ended first when it records no active run.
// One with an active run is instead waited for until it has drained, so no run in flight is cut.
// It fails when the started listener cannot bind, exits or records nothing within bound.
func startFarmListener(location *lymcwd.Location, bound time.Duration) error {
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
// It starts none when one is live with the hub's token and the hub's live peers.
// A listener live on another token or other peers is ended first, or waited for while it records an active run.
// The started listener must be bound within bound.
func startFarmListenerUnderStartLock(location *lymcwd.Location, bound time.Duration) error {
	paths := farmPaths(location)
	cfg, err := gateslot.LoadConfig(configDirs(location, true))
	if err != nil {
		return err
	}
	_, peer := choosePeerFarm(cfg)
	record, live, err := readListener(paths)
	if err != nil {
		return err
	}
	if live {
		token, err := readFarmToken(farmTokenPath(location))
		if err != nil {
			return err
		}
		if record.TokenSHA256 == farmlisten.TokenDigest(token) && servesPeers(record, peer) {
			return nil
		}
		if record.ActiveRuns > 0 {
			if err := awaitListenerDrain(paths, record); err != nil {
				return fmt.Errorf("wait for the listener, pid %d, to drain: %w", record.PID, err)
			}
		} else if _, err := runproc.EndRole(fabriclayout.RunProcDir(location.HubPath), runproc.HubOwner, runproc.RoleFarmListener, os.Getpid()); err != nil {
			return fmt.Errorf("end the listener, pid %d: %w", record.PID, err)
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
// The listener starts its own drain on a changed token or other live peers, which bounds the wait.
// It reads the listener's lock on a wait that doubles while the lock stays held, and spawns nothing.
// A test wait in the environment replaces the wait's first period and its ceiling alike.
func awaitListenerDrain(paths farmlisten.Paths, record farmlisten.State) error {
	printLine(os.Stderr, fmt.Sprintf("gate farm: waiting for the farm listener, pid %d, to end its %d active runs before the new one starts", record.PID, record.ActiveRuns))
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
