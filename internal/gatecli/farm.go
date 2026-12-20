// farm.go implements `lym gate farm` and its `listen` and `replace-listener` leaves, the hub's side of the gate farm.
// It also holds the paths of the listener's files and token and the addresses a farm is told to dial.

package gatecli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/buildinfo"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/netstate"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/strandbroker"
	"github.com/Knatte18/lymnet/farmcaller"
	"github.com/Knatte18/lymnet/farmcore"
	"github.com/Knatte18/lymnet/farmlang"
	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/lymrelease"
)

// farmCmd builds the `lym gate farm` group.
func farmCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "farm",
		Short: "pair and serve the hub's gate farm",
		// ArbitraryArgs lets a mistyped subcommand reach GroupRunE, which names it.
		Args: cobra.ArbitraryArgs,
		RunE: clihelp.GroupRunE,
	}
	cmd.AddCommand(farmListenCmd())
	cmd.AddCommand(farmPairCmd())
	cmd.AddCommand(farmStartCmd())
	cmd.AddCommand(farmThrottleCmd())
	cmd.AddCommand(farmReplaceListenerCmd())
	return cmd
}

// farmReplaceListenerCmd builds `lym gate farm replace-listener`.
func farmReplaceListenerCmd() *cobra.Command {
	return &cobra.Command{
		Use:         farmlisten.ReplaceListenerVerb,
		Short:       "start the hub's farm listener on the installed lym",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceInternal},
		Long: `replace-listener brings the farm listener of the working directory's hub onto the installed lym.
It does nothing while the farm is off or unpaired, and starts a listener when none is live.
A live listener of another lym binary, listen address, token or SSH destination is ended and another started,
unless it records an active run: it is then left to drain, and the next gate call starts the new one.
A live listener that records a farm lacking only a release of this machine's own lym is replaced the same way,
so the farm connects again and is offered that release; with an active run it is left as it is.
It never waits on an active run.
It leaves the listener too when another start still holds the start lock after the time a start may take.
It prints under listener what it did: nothing, start, end-and-start or leave.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			clihelp.SetExit(cmd.Context(), runFarmReplaceListener(cmd.Context(), cmd.OutOrStdout()))
			return nil
		},
	}
}

// runFarmReplaceListener replaces the listener of the hub that contains the seam cwd, and returns the verb's exit code.
func runFarmReplaceListener(ctx context.Context, out io.Writer) int {
	refuse := func(format string, args ...any) int {
		return output.Err(out, "gate farm "+farmlisten.ReplaceListenerVerb+": "+fmt.Sprintf(format, args...))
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
	decision, err := replaceFarmListener(location, listenerStartBound)
	if err != nil {
		return refuse("%v; way forward: re-run the same command", err)
	}
	return output.Ok(out, map[string]any{"listener": replaceDecisionName(decision)})
}

// replaceFarmListener brings the farm listener of the hub of location onto the installed lym and config.
// It returns what it did, which farmcore.ReplaceListener decides.
// A started listener must be bound within bound.
// It refuses inside a tent.
func replaceFarmListener(location *lymcwd.Location, bound time.Duration) (farmcore.Replace, error) {
	if err := hubgeom.RefuseHubDaemonInTent("farm listener", farmStartFromHost); err != nil {
		return farmcore.ReplaceNothing, err
	}
	cfg, err := gateslot.LoadConfig(configDirs(location, true))
	if err != nil {
		return farmcore.ReplaceNothing, fmt.Errorf("read the hub's gate config: %w", err)
	}
	cfg, peer := choosePeerFarm(cfg)
	// Decided first without the start lock, which a start that waits on an active run holds as long as that run lasts.
	decision, err := decideListenerReplace(location, cfg, peer, selfexec.LymBinary)
	if err != nil || decision == farmcore.ReplaceNothing || decision == farmcore.ReplaceLeave {
		return decision, err
	}
	lockPath, err := farmListenerStartLockPath(location)
	if err != nil {
		return farmcore.ReplaceNothing, err
	}
	starting, locked, err := lock.AcquireWriteLockWithin(lockPath, bound)
	if err != nil {
		return farmcore.ReplaceNothing, fmt.Errorf("lock the farm listener's start: %w", err)
	}
	// A start that holds the lock past the bound is left to finish.
	if !locked {
		return farmcore.ReplaceLeave, nil
	}
	defer starting.Release()
	// Decided again under the lock, so no listener another start wrote meanwhile is ended on the earlier reading.
	decision, err = decideListenerReplace(location, cfg, peer, selfexec.LymBinary)
	if err != nil {
		return decision, err
	}
	switch decision {
	case farmcore.ReplaceNothing, farmcore.ReplaceLeave:
		return decision, nil
	case farmcore.ReplaceEndAndStart:
		if _, err := runproc.EndRole(fabriclayout.RunProcDir(location.HubPath), runproc.HubOwner, runproc.RoleFarmListener, os.Getpid()); err != nil {
			return decision, fmt.Errorf("end the farm listener: %w", err)
		}
	}
	if err := startFarmListenerUnderStartLock(location, bound); err != nil {
		return decision, fmt.Errorf("start the farm listener: %w", err)
	}
	return decision, nil
}

// decideListenerReplace returns the step the farm listener of the hub of location needs, as it records itself now.
// The step brings it onto the installed lym, the gate config cfg and the links of the hub's live peers in peer.
// It also has a farm that awaits a release of the installed lym connect again.
// A hub with no live peer leaves the listener's links as they are.
// lymBinary names the installed lym.
func decideListenerReplace(location *lymcwd.Location, cfg gateslot.Config, peer farmcore.PeerChoice,
	lymBinary func() (string, error)) (farmcore.Replace, error) {
	facts := farmcore.ReplaceFacts{FarmOn: cfg.Farm.Enabled && cfg.Farm.Listen != ""}
	if facts.FarmOn {
		lym, err := lymBinary()
		if err != nil {
			return farmcore.ReplaceNothing, err
		}
		// Hashed before the record is read, so the record is read right before it is acted on.
		if facts.InstalledBinary, err = lymrelease.FileSHA256(lym); err != nil {
			return farmcore.ReplaceNothing, fmt.Errorf("hash the installed lym: %w", err)
		}
		record, live, err := readListener(farmPaths(location))
		if err != nil {
			return farmcore.ReplaceNothing, fmt.Errorf("read the farm listener's state: %w", err)
		}
		if live {
			token, err := readFarmToken(farmTokenPath(location))
			if err != nil {
				return farmcore.ReplaceNothing, err
			}
			facts.Live, facts.RecordedBinary, facts.ActiveRuns = true, record.BinarySHA256, record.ActiveRuns
			facts.ServesConfig = record.Address == cfg.Farm.Listen && record.TokenSHA256 == farmlisten.TokenDigest(token) &&
				servesLinks(record, cfg, peer)
			facts.AwaitsOwnRelease = slices.ContainsFunc(record.HeldFarms(), func(farm farmlisten.Farm) bool { return farm.AwaitsOwnRelease })
		}
	}
	return farmcore.ReplaceListener(facts), nil
}

// replaceDecisionName returns the word `lym gate farm replace-listener` prints for decision.
func replaceDecisionName(decision farmcore.Replace) string {
	switch decision {
	case farmcore.ReplaceNothing:
		return "nothing"
	case farmcore.ReplaceStart:
		return "start"
	case farmcore.ReplaceEndAndStart:
		return "end-and-start"
	case farmcore.ReplaceLeave:
		return "leave"
	}
	panic(fmt.Sprintf("gate farm: replace decision %d has no name", decision))
}

// runningBinaryDigest returns the SHA-256 in hex of the file the running program names.
func runningBinaryDigest() (string, error) {
	executable, err := os.Executable()
	if err != nil {
		return "", err
	}
	return lymrelease.FileSHA256(executable)
}

// farmReleaseMachine returns this machine's facts for installing a release a farm offers.
func farmReleaseMachine() (*lymrelease.Machine, error) {
	dirs, err := netstate.ReleaseDirs()
	if err != nil {
		return nil, err
	}
	lym, err := selfexec.LymBinary()
	if err != nil {
		return nil, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	machine := &lymrelease.Machine{
		Dirs: dirs, Lym: lym, Home: home,
		Production: buildinfo.IsProduction(),
		ProbeBound: farmwire.UpdateProbeBound,
		TempDir:    lymtemp.Dir,
	}
	machine.Probe = func(ctx context.Context, binary string) (string, error) {
		return lymrelease.RunProbe(ctx, binary, machine.ProbeBound)
	}
	return machine, nil
}

// farmListenerProgram is the program name the farm listener signs its hub events with.
const farmListenerProgram = "FARM"

// farmReleaseRecorder returns the listener's record of a refused release in the event record of the hub of location.
func farmReleaseRecorder(location *lymcwd.Location) func(what string) {
	boardDir := fabriclayout.BoardDir(location.HubPath)
	return func(what string) {
		actor := hubevents.ActorLym
		if shortname, found := fabricengine.ReadShortname(boardDir); found {
			if name, err := agentname.FormatProgram(shortname, farmListenerProgram); err == nil {
				actor = name
			}
		}
		// A failed append is logged where it is made, and fails nothing.
		_ = boardengine.RecordEvents(boardDir, hubevents.Draft{Actor: actor, Kind: hubevents.KindReleaseRefused, What: what})
	}
}

// farmListenCmd builds `lym gate farm listen`.
func farmListenCmd() *cobra.Command {
	var candidates []string
	cmd := &cobra.Command{
		Use:         "listen",
		Short:       "serve the hub's farm on the paired address until interrupted",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceInternal, clihelp.WaitingProcessAnnotation: clihelp.AnnotationEnabled},
		Long: `listen answers on the address ` + keyName(gateslot.FarmListenKey) + ` holds and holds one farm that proves it holds the hub's token.
It refuses a second farm while that one is connected.
A connection that fails the proof is closed and told nothing.
A wildcard address answers on every interface, and the farm is told to dial each address of this machine.
Any other address answers there alone, and it is the one address the farm is told to dial.
It holds one farm for each live peer of the hub, the chosen peer's first.
A gate call weighs the farm of every connected live peer for its runs.
A peer is live when it logs in as the farm user, or when it serves as its own user and ` + keyName(gateslot.FarmPeersKey) + ` names it.
A peer that serves as its own user dials the listener itself, and the listener keeps no session to it.
Under ` + keyName(gateslot.FarmTransportKey) + ` ssh it keeps an SSH session to each live peer that logs in as the farm user, at the destination its record names in place of ` + keyName(gateslot.FarmSSHKey) + `,
and it first asks that machine, with the word port, for the loopback port it pins for the hub's origin.
The session's reverse forward takes that port on the farm machine's loopback to the listener,
and the farm is told to dial that loopback port alone, so this machine takes no inbound connection.
It drains once the hub's live peers change, or the destination of a session that carries one's connection.
A session that ends is followed by another, after a wait that doubles while none holds its forward.
It relays gate calls' runs over a unix socket in the hub.
It runs until SIGINT or SIGTERM, or until it drains: a replaced lym, a changed farm config, a changed token,
or a toolchain in the hub's anchor worktree that resolves to another version than the one it provisions.
` + "`lym gate status`" + ` shows the listener and that farm.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			clihelp.SetExit(cmd.Context(), runFarmListen(cmd.Context(), cmd.OutOrStdout(), candidates))
			return nil
		},
	}
	cmd.Flags().StringArrayVar(&candidates, "candidate", nil, "address the farm is told to dial, in place of this machine's own; repeatable")
	// A flag name that cobra does not know is the only error, and the line above registers it.
	if err := cmd.Flags().MarkHidden("candidate"); err != nil {
		panic(err)
	}
	return cmd
}

// runFarmListen serves the farm of the hub that contains the seam cwd, and returns the verb's exit code.
// A farm is told to dial candidates, or this machine's own addresses when candidates is empty.
func runFarmListen(ctx context.Context, out io.Writer, candidates []string) int {
	// The listener tells a tented caller by a network namespace other than its own, so it never serves from a tent.
	if err := hubgeom.RefuseHubDaemonInTent("farm listener", farmStartFromHost); err != nil {
		return output.Err(out, fmt.Sprintf("gate farm listen: %v", err))
	}
	cwd, err := lymcwd.CwdFrom(ctx)
	if err != nil {
		return output.Err(out, fmt.Sprintf("gate farm listen: cannot read the working directory: %v; way forward: re-run the same command", err))
	}
	location, inHub, err := resolveHub(cwd)
	if err != nil {
		return output.Err(out, fmt.Sprintf("gate farm listen: %v; way forward: re-run the same command", err))
	}
	facts := farmcore.ListenFacts{InHub: inHub}
	var dirs configengine.Dirs
	var cfg gateslot.Config
	var emptyFile string
	var peer farmcore.PeerChoice
	var token []byte
	var unreadable *fs.PathError
	if inHub {
		dirs = configDirs(location, true)
		if cfg, err = gateslot.LoadConfig(dirs); err != nil {
			return output.Err(out, fmt.Sprintf("gate farm listen: cannot read the hub's gate config: %v; way forward: take the step it names, then re-run the same command", err))
		}
		cfg, peer = choosePeerFarm(cfg)
		emptyFile, facts.ConfigEmpty = emptyGateConfigFile(dirs)
		facts.FarmEnabled, facts.ListenSet = cfg.Farm.Enabled, cfg.Farm.Listen != ""
		facts.ForwardUnset = cfg.Farm.OverSSH() && cfg.Farm.SSH == "" && len(peer.Live) == 0
		token, err = readFarmToken(farmTokenPath(location))
		switch {
		case errors.As(err, &unreadable):
			facts.Token = farmcore.TokenUnreadable
		case err != nil:
			facts.Token = farmcore.TokenInvalid
		}
	}
	unpaired := "; way forward: run `lym gate farm pair` from the prime, which writes both " + keyName(gateslot.FarmListenKey) + " and the hub's farm token"
	switch farmcore.ListenRefusal(facts) {
	case farmcore.ListenServes:
	case farmcore.ListenOutsideHub:
		return output.Err(out, fmt.Sprintf("gate farm listen: no hub contains %s; way forward: run it from a directory inside the hub's worktrees", cwd))
	case farmcore.ListenConfigEmpty:
		return output.Err(out, fmt.Sprintf("gate farm listen: %s is empty, as while it is being written; way forward: re-run the same command, and when it stays empty write a key or a comment line into it", emptyFile))
	case farmcore.ListenFarmOff:
		return output.Err(out, fmt.Sprintf("gate farm listen: %s is false; way forward: run `lym config gate --set %s=true` from the prime%s", keyName(gateslot.FarmEnabledKey), gateslot.FarmEnabledKey, roleClause))
	case farmcore.ListenUnpaired:
		return output.Err(out, "gate farm listen: "+keyName(gateslot.FarmListenKey)+" is empty"+unpaired)
	case farmcore.ListenForwardUnset:
		return output.Err(out, fmt.Sprintf("gate farm listen: %s is %s, and %s is empty with no live peer, so no SSH session can carry the farm's connection; "+
			"way forward: run `lym gate farm pair --%s ssh://%s@<farm machine>:2222` from the prime, or `lym config gate --layer machine --set %s=%s` for a farm that dials this machine",
			keyName(gateslot.FarmTransportKey), gateslot.FarmTransportSSH, keyName(gateslot.FarmSSHKey),
			sshFlag, lymdirs.FarmUserName, gateslot.FarmTransportKey, gateslot.FarmTransportDirect))
	case farmcore.ListenTokenUnreadable:
		return output.Err(out, fmt.Sprintf("gate farm listen: cannot read the hub's farm token: %v%s", unreadable, unpaired))
	case farmcore.ListenTokenInvalid:
		return output.Err(out, fmt.Sprintf("gate farm listen: %v", err))
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	binary := selfexec.New()
	// Hashed beside the watch, ahead of the slow toolchain reads, so both see the same file.
	binaryDigest, err := runningBinaryDigest()
	if err != nil {
		logger.Warn("gate farm listen: cannot hash this lym, so a replacing start takes the listener for another binary's", "err", err)
	}
	tokenPath := farmTokenPath(location)
	boundDigest := farmlisten.TokenDigest(token)
	language := farmLanguage(cfg)
	languages := gateslot.FarmFacts(cfg.Languages)
	toolchain, toolchainRoot := farmwire.Toolchain{Language: language}, ""
	if language == "" {
		logger.Info("gate farm listen: the hub's scoper names no farm language, so the farm runs none of its tiers", "scoper", cfg.Scoper)
	} else if own, root, err := farmcaller.CallerToolchain(ctx, languages, language, location.AnchorPath()); err != nil {
		logger.Warn("gate farm listen: the farm's runs use the farm's own toolchain, since this machine's is unknown",
			"cause", farmcaller.UnreadToolchainCause(languages, language, "the hub's anchor worktree "+location.AnchorPath(), buildCommandLine(cfg.Build, location.AnchorRel, location.AnchorRel), err))
	} else {
		toolchain, toolchainRoot = own, root
	}
	// A config or token that cannot be read, such as one being written, keeps what was last read.
	// So does an anchor toolchain that cannot be read, and one read less than anchorToolchainRecheck ago.
	latest, latestDigest, anchor, anchorRead := cfg, boundDigest, farmwire.Toolchain{}, time.Now()
	boundLinks := configuredLinks(cfg, peer)
	draining := func() (bool, string) {
		var chosen farmcore.PeerChoice
		latest, chosen = choosePeerFarm(rereadListenerConfig(dirs, latest))
		if current, err := readFarmToken(tokenPath); err != nil {
			logger.Debug("gate farm listen: cannot read the farm token again", "err", err)
		} else {
			latestDigest = farmlisten.TokenDigest(current)
		}
		if language != "" && time.Since(anchorRead) >= anchorToolchainRecheck {
			anchorRead = time.Now()
			if current, _, err := farmcaller.CallerToolchain(farmcaller.ProbeContext(ctx), languages, language, location.AnchorPath()); err != nil {
				logger.Debug("gate farm listen: cannot read the anchor worktree's toolchain again", "err", err)
			} else {
				anchor = current
			}
		}
		return listenerDrainCause(binary.Replaced(), latest, cfg.Farm.Listen, boundLinks, configuredLinks(latest, chosen), boundDigest, latestDigest, toolchain, anchor)
	}
	farmBinary, err := selfexec.LymBinary()
	if err != nil {
		logger.Warn("gate farm listen: the farm's build is not compared with this lym's, since this lym binary's path does not resolve", "err", err)
	}
	release, err := farmReleaseMachine()
	if err != nil {
		logger.Warn("gate farm listen: no offered release is installed, since a path of this machine's install does not resolve", "err", err)
	}
	// With no live peer the listener names none, and so holds any farm.
	var peers []string
	var forwards []farmlisten.Forward
	for _, link := range boundLinks {
		peers = append(peers, link.Peer)
		if link.Destination != "" {
			forwards = append(forwards, peerForward(location, link.Peer, link.Destination, cfg.Farm.Listen))
		}
	}
	provision := farmcaller.Provision{
		Toolchain: toolchain, Root: toolchainRoot, Packages: cfg.Farm.Packages,
		Extras: farmExtraToolchains(ctx, languages, cfg.Farm.Toolchains, language, location.AnchorPath()),
	}
	machine, err := machinename.Name()
	if err != nil {
		logger.Warn("gate farm listen: this machine's name is not read, so a farm is told none", "err", err)
	}
	err = farmlisten.Run(ctx, farmlisten.Options{
		Addr:            cfg.Farm.Listen,
		Token:           token,
		Peers:           peers,
		Forwards:        forwards,
		Toolchain:       toolchain,
		ExtraToolchains: provision.ExtraToolchains(),
		Channels:        []farmlisten.Channel{farmcaller.ProvisionChannel(provision, languages)},
		Machine:         machine,
		AddrKey:         keyName(gateslot.FarmListenKey),
		Candidates: func() []string {
			if len(candidates) > 0 {
				return candidates
			}
			own, err := farmCandidates(cfg.Farm, machinename.Hostname, upInterfaceAddrs)
			if err != nil {
				logger.Warn("gate farm listen: cannot list this machine's addresses, so the farm keeps its own list", "err", err)
			}
			return own
		},
		Paths:      farmPaths(location),
		Binaries:   farmServerBinDir(location),
		FarmBinary: farmBinary,
		Register: func() error {
			return runproc.Register(fabriclayout.RunProcDir(location.HubPath), runproc.HubOwner, runproc.SelfRecord(runproc.RoleFarmListener))
		},
		Timing:     farmwire.DefaultTiming(),
		Draining:   draining,
		DrainFiles: append(gateslot.ConfigFiles(dirs), tokenPath),
		DrainWait:  farmlisten.TestWait(),
		// The listener runs outside every tent, so its reading of the process table is the host's.
		PeerWorktree: strandbroker.Placer{HubPath: location.HubPath, ParentPID: proc.ParentPID}.Worktree,
		BinarySHA256: binaryDigest,
		Release:      release,
		RecordEvent:  farmReleaseRecorder(location),
		Deploys:      farmDeploys(location, cfg, peer.Live),
	})
	switch {
	case errors.Is(err, farmlisten.ErrRunning):
		return output.Err(out, fmt.Sprintf("gate farm listen: %v; way forward: leave that listener running, which `lym gate status` shows", err))
	case err != nil:
		return output.Err(out, fmt.Sprintf("gate farm listen: %v", err))
	}
	return output.Ok(out, map[string]any{"address": cfg.Farm.Listen})
}

// farmExtraToolchains returns this machine's toolchain of each language of names, as it resolves in the directory dir.
// Each is a farm language of languages.
// The hub's own language own is left out.
// So is a language whose toolchain this machine cannot read, such as one with no program on PATH, with a warning.
func farmExtraToolchains(ctx context.Context, languages farmlang.Table, names []string, own farmwire.Language, dir string) []farmcaller.ExtraToolchain {
	var extras []farmcaller.ExtraToolchain
	for _, name := range names {
		language := farmwire.Language(name)
		if language == own {
			continue
		}
		toolchain, root, err := farmcaller.CallerToolchain(ctx, languages, language, dir)
		if err != nil {
			logger.Warn("gate farm listen: the farm's runs get no toolchain of a language the gate config names, since this machine's is unknown",
				"language", language, "cause", farmcaller.UnreadToolchainCause(languages, language, dir, "", err))
			continue
		}
		extras = append(extras, farmcaller.ExtraToolchain{Toolchain: toolchain, Root: root})
	}
	return extras
}

// emptyGateConfigFile returns the first gate config file under dirs that is empty or whitespace-only.
// ok is false when every file that can be read holds content.
func emptyGateConfigFile(dirs configengine.Dirs) (file string, ok bool) {
	for _, file := range gateslot.ConfigFiles(dirs) {
		if data, err := os.ReadFile(file); err == nil && strings.TrimSpace(string(data)) == "" {
			return file, true
		}
	}
	return "", false
}

// rereadListenerConfig returns the gate config under dirs as it reads now, or last when it cannot be read.
// An empty or whitespace-only config file counts as unreadable:
// it is what a file being rewritten in place shows,
// and the load would fill it from the template, which turns the farm off and drains the listener.
// The files are checked again after the load, which narrows the window of a file truncated between check and load.
// A writer that replaces a file whole through a rename leaves no such window;
// one that truncates in place, such as an editor's save, can still land inside it.
func rereadListenerConfig(dirs configengine.Dirs, last gateslot.Config) gateslot.Config {
	keep := func(file string) gateslot.Config {
		logger.Debug("gate farm listen: a gate config file is empty, so the listener keeps the config it last read", "file", file)
		return last
	}
	if file, empty := emptyGateConfigFile(dirs); empty {
		return keep(file)
	}
	current, err := gateslot.LoadConfig(dirs)
	if err != nil {
		logger.Debug("gate farm listen: cannot read the gate config again", "err", err)
		return last
	}
	if file, empty := emptyGateConfigFile(dirs); empty {
		return keep(file)
	}
	return current
}

// anchorToolchainRecheck is the least time between a listener's reads of the anchor worktree's toolchain.
// Each read starts the toolchain's programs.
const anchorToolchainRecheck = time.Minute

// listenerDrainCause reports whether a running farm listener must drain, and the cause its state record names.
// replaced says its binary changed on disk.
// cfg is the gate config as it reads now, and bound is the address the listener serves.
// boundLinks are the links of the peers whose farms the listener holds, and links those of the hub's live peers now.
// The digests are of the token it serves and of the one on disk now.
// provisioned is the toolchain the listener provisions, and anchor the one the hub's anchor worktree resolves to now.
// An anchor toolchain of no language is one not read yet, which drains nothing.
func listenerDrainCause(replaced bool, cfg gateslot.Config, bound string, boundLinks, links []farmcore.PeerLink, boundTokenDigest, tokenDigest string,
	provisioned, anchor farmwire.Toolchain) (bool, string) {
	drain := farmcore.ListenerDrain(farmcore.DrainFacts{
		Replaced: replaced, FarmEnabled: cfg.Farm.Enabled, Listen: cfg.Farm.Listen, Bound: bound,
		Links: links, BoundLinks: boundLinks,
		BoundTokenDigest: boundTokenDigest, TokenDigest: tokenDigest,
		Provisioned: farmcore.Toolchain{Language: string(provisioned.Language), Version: provisioned.Version},
		Anchor:      farmcore.Toolchain{Language: string(anchor.Language), Version: anchor.Version},
	})
	switch drain {
	case farmcore.DrainNone:
		return false, ""
	case farmcore.DrainReplaced:
		return true, "the lym binary was replaced"
	case farmcore.DrainFarmOff:
		return true, keyName(gateslot.FarmEnabledKey) + " is false"
	case farmcore.DrainListenMoved:
		return true, keyName(gateslot.FarmListenKey) + " is no longer " + bound
	case farmcore.DrainPeerMoved:
		return true, fmt.Sprintf("the hub's live peers are now %s, not the ones whose farms the listener holds, %s", linkNames(links), linkNames(boundLinks))
	case farmcore.DrainForwardMoved:
		return true, fmt.Sprintf("%s, %s or a live peer's destination now names another SSH session to carry a farm's connection than the one the listener keeps",
			keyName(gateslot.FarmTransportKey), keyName(gateslot.FarmSSHKey))
	case farmcore.DrainTokenChanged:
		return true, "the farm token in " + filepath.Join(lymdirs.DotLymDirName, lymdirs.FarmDirName, lymdirs.FarmTokenFileName) + " changed"
	case farmcore.DrainToolchainUnread:
		return true, fmt.Sprintf("the hub's anchor worktree now resolves its %s toolchain to %s, which the listener did not read as it started",
			anchor.Language, anchor.Version)
	case farmcore.DrainToolchainMoved:
		return true, fmt.Sprintf("the hub's anchor worktree now resolves its %s toolchain to %s, not to the %q the listener provisions",
			anchor.Language, anchor.Version, provisioned.Version)
	}
	panic(fmt.Sprintf("gate farm listen: drain %d has no cause", drain))
}

// linkNames returns the peer names of links in order, or "none" for no link.
func linkNames(links []farmcore.PeerLink) string {
	if len(links) == 0 {
		return "none"
	}
	names := make([]string, len(links))
	for i, link := range links {
		names[i] = link.Peer
	}
	return strings.Join(names, ", ")
}

// configuredLinks returns the link of each of peer's live peers under cfg, in the choice's order.
// Only the SSH transport gives a peer that logs in as the farm user a destination,
// and a peer that serves as its own user has none, since it dials the listener itself.
func configuredLinks(cfg gateslot.Config, peer farmcore.PeerChoice) []farmcore.PeerLink {
	var links []farmcore.PeerLink
	for _, live := range peer.Live {
		link := farmcore.PeerLink{Peer: live.Name}
		if cfg.Farm.OverSSH() {
			link.Destination = live.Destination
		}
		links = append(links, link)
	}
	return links
}

// recordedLinks returns the links the listener that wrote record keeps: its first peer's, then each further peer's.
// A listener that holds any farm names no peer and keeps none.
func recordedLinks(record farmlisten.State) []farmcore.PeerLink {
	if record.Peer == "" {
		return nil
	}
	links := []farmcore.PeerLink{{Peer: record.Peer, Destination: forwardDestinationOf(record.Forward)}}
	for _, other := range record.Others {
		links = append(links, farmcore.PeerLink{Peer: other.Peer, Destination: forwardDestinationOf(other.Forward)})
	}
	return links
}

// forwardDestinationOf returns the SSH destination of forward, "" for a link that keeps none.
func forwardDestinationOf(forward *farmlisten.ForwardState) string {
	if forward == nil {
		return ""
	}
	return forward.Destination
}

// servesLinks reports whether the listener that wrote record keeps the links cfg and peer name.
// A hub with no live peer is served by any listener.
func servesLinks(record farmlisten.State, cfg gateslot.Config, peer farmcore.PeerChoice) bool {
	return len(peer.Live) == 0 || slices.Equal(recordedLinks(record), configuredLinks(cfg, peer))
}

// farmCandidates returns the addresses a farm may dial this machine's listener at, which serves farm's listen address.
// A listener bound to one host answers only there, so its address is the one candidate.
// A listener on the wildcard host is reached at the host name and at every non-loopback address addrs lists.
// Under the SSH transport these are the addresses a farm dials until the listener's forward holds a pinned port.
func farmCandidates(farm gateslot.FarmConfig, hostname func() (string, error), addrs func() ([]net.Addr, error)) ([]string, error) {
	host, port, err := net.SplitHostPort(farm.Listen)
	if err != nil {
		return nil, fmt.Errorf("read the port of %s: %w", farm.Listen, err)
	}
	if !bindsEveryInterface(host) {
		return []string{farm.Listen}, nil
	}
	name, err := hostname()
	if err != nil {
		return nil, fmt.Errorf("read the host name: %w", err)
	}
	all, err := addrs()
	if err != nil {
		return nil, fmt.Errorf("list the interface addresses: %w", err)
	}
	candidates := []string{net.JoinHostPort(name, port)}
	for _, address := range all {
		if network, ok := address.(*net.IPNet); ok && !network.IP.IsLoopback() {
			candidates = append(candidates, net.JoinHostPort(network.IP.String(), port))
		}
	}
	return candidates, nil
}

// bindsEveryInterface reports whether a listener bound to host answers on every interface.
func bindsEveryInterface(host string) bool {
	return host == "" || net.ParseIP(host).IsUnspecified()
}

// upInterfaceAddrs returns the addresses of this machine's interfaces that are up.
func upInterfaceAddrs() ([]net.Addr, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var all []net.Addr
	for _, networkInterface := range interfaces {
		if networkInterface.Flags&net.FlagUp == 0 {
			continue
		}
		addresses, err := networkInterface.Addrs()
		if err != nil {
			return nil, err
		}
		all = append(all, addresses...)
	}
	return all, nil
}

// farmPaths returns the farm listener's files in the hub of location.
func farmPaths(location *lymcwd.Location) farmlisten.Paths {
	return farmlisten.NewPaths(fabriclayout.HubScratchDir(location.HubPath))
}

// farmTokenPath returns the file that holds the farm token of the hub of location.
func farmTokenPath(location *lymcwd.Location) string {
	return filepath.Join(fabriclayout.HubScratchDir(location.HubPath), lymdirs.FarmDirName, lymdirs.FarmTokenFileName)
}

// farmServerBinDir returns the directory of location's hub that keeps farm server binaries, each under its SHA-256.
func farmServerBinDir(location *lymcwd.Location) string {
	return filepath.Join(fabriclayout.HubScratchDir(location.HubPath), lymdirs.FarmDirName, lymdirs.FarmServerBinDirName)
}

// farmFetchRoot returns the directory of location's hub that keeps the dependencies fetched for its farm.
func farmFetchRoot(location *lymcwd.Location) string {
	return filepath.Join(fabriclayout.HubScratchDir(location.HubPath), lymdirs.FarmDirName, lymdirs.FarmFetchRootName)
}

// farmStatus returns the farm object of `lym gate status` from the listener's state record.
// It says whether the farm is up, and why not with the way forward.
// A farm that is up adds its slot count, the runs that hold them and the count of queued requests.
// A listener that is not live holds no farm and shows no refused one.
func farmStatus(location *lymcwd.Location) (map[string]any, error) {
	record, live, err := readListener(farmPaths(location))
	if err != nil {
		return nil, err
	}
	return farmStatusOf(record, live), nil
}

// farmPool returns the slot count of farm: the pool of queue, the farm's last queue report.
// A farm with no report, or one of an earlier build that reports no pool, has the slots its Hello named.
func farmPool(farm farmlisten.Farm, queue *farmwire.QueueReport) int {
	if queue != nil && queue.Pool > 0 {
		return queue.Pool
	}
	return farm.Slots
}

// heldFarmsStatus returns the status objects of farms, whose slots are farmPool of queue.
func heldFarmsStatus(farms []farmlisten.Farm, queue *farmwire.QueueReport) []map[string]any {
	var described []map[string]any
	for _, farm := range farms {
		described = append(described, map[string]any{"machine": farm.Machine, "slots": farmPool(farm, queue), "build_id": farm.BuildID})
	}
	return described
}

// farmStatusOf returns the farm object of `lym gate status` for the state record of a listener.
// live says whether that listener is running and bound.
// A live listener that keeps an SSH forward adds it, with whether it holds and why its last session ended.
// A listener of more than one peer adds others, the state of each further peer's farm.
func farmStatusOf(record farmlisten.State, live bool) map[string]any {
	farms := []map[string]any{}
	if live {
		farms = append(farms, heldFarmsStatus(record.Farms, record.Queue)...)
		for _, link := range record.Others {
			farms = append(farms, heldFarmsStatus(link.Farms, link.Queue)...)
		}
	}
	status := map[string]any{"address": record.Address, "live": live, "farms": farms}
	if live && record.Forward != nil {
		status["forward"] = forwardStatus(*record.Forward)
	}
	var others []map[string]any
	for _, link := range record.Others {
		reason := record.For(link.Peer).DownReason(live)
		other := map[string]any{"peer": link.Peer, "up": reason == ""}
		if reason != "" {
			other["reason"] = reason
		}
		if live && link.Forward != nil {
			other["forward"] = forwardStatus(*link.Forward)
		}
		others = append(others, other)
	}
	if others != nil {
		status["others"] = others
	}
	if record.BindCause != "" {
		status["bind_cause"] = record.BindCause
	}
	if record.SocketCause != "" {
		status["socket_cause"] = record.SocketCause
	}
	if live && record.Refused != nil {
		status["refused"] = map[string]any{
			"machine":     record.Refused.Machine,
			"at":          record.Refused.At.Format(time.RFC3339),
			"way_forward": "stop the farm server on that machine, or end the connected one",
		}
	}
	reason := record.DownReason(live)
	status["up"] = reason == ""
	if reason != "" {
		status["reason"] = reason
		return status
	}
	farm := record.Farms[0]
	holders := []map[string]any{}
	queued := 0
	if record.Queue != nil {
		for _, holder := range record.Queue.Holders {
			holders = append(holders, map[string]any{
				"host":             farm.Machine,
				"worktree":         holder.Worktree,
				"tier":             holder.Tier,
				"started":          holder.Since.Format(time.RFC3339),
				"expected_seconds": holder.ExpectedSeconds,
			})
		}
		queued = len(record.Queue.Queued)
		if record.Queue.Hold != "" {
			status["hold"] = record.Queue.Hold
		}
		if record.Queue.RAMRootMB > 0 {
			status["ram_root"] = map[string]any{"size_mb": record.Queue.RAMRootMB, "free_mb": record.Queue.RAMRootFreeMB}
		}
	}
	status["slots"], status["holders"], status["queue"] = farmPool(farm, record.Queue), holders, queued
	return status
}

// forwardStatus returns the object `lym gate status` shows for an SSH forward.
func forwardStatus(forward farmlisten.ForwardState) map[string]any {
	status := map[string]any{"destination": forward.Destination, "up": forward.Up}
	if forward.Cause != "" {
		status["cause"] = forward.Cause
	}
	return status
}

// liveListener reports whether the listener that wrote record in paths is running and bound.
func liveListener(paths farmlisten.Paths, record farmlisten.State) (bool, error) {
	if record.BindCause != "" || !proc.IsRunning(record.PID) {
		return false, nil
	}
	return farmlisten.Held(paths)
}
