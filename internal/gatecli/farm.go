// farm.go implements `lym gate farm` and its `listen` and `replace-listener` leaves, the hub's side of the gate farm.
// It also holds the paths of the listener's files and token.

package gatecli

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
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
		Short: "serve and throttle the hub's gate farm",
		// Arbitrary arguments are accepted, so that a mistyped subcommand is reported by name.
		Args: cobra.ArbitraryArgs,
		RunE: clihelp.GroupRunE,
	}
	cmd.AddCommand(farmListenCmd())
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
		Long: `Can be used to move the hub's farm onto a newly installed lym without cutting off a run in progress.
It acts on the farm listener of the working directory's hub.
It does nothing while the farm is off or unpaired, and starts a listener when none is live.
A live listener of another lym binary, token or list of live peers is ended and another started,
unless it records an active run: it is then left to drain, and the next gate call starts the new one.
One whose farm lacks only a release of this machine's own lym is replaced the same way,
so the farm is offered it on reconnecting; with an active run it is left as it is.
It also leaves it when another start holds the start lock longer than a start may take.
It prints under listener what it did: nothing, start, end-and-start or leave.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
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

// listenerReplace is what a replacing start of the farm listener does.
type listenerReplace int

// The decisions of a replacing start.
const (
	// replaceNothing starts and ends nothing, since the farm is off.
	replaceNothing listenerReplace = iota
	// replaceStart is an ordinary start, which starts a listener only when none is live.
	replaceStart
	// replaceEndAndStart ends the live listener and starts another.
	replaceEndAndStart
	// replaceLeave leaves the live listener as it is and starts none.
	replaceLeave
)

// replaceFarmListener brings the farm listener of the hub of location onto the installed lym and config.
// It returns what it did.
// A started listener must be bound within bound.
func replaceFarmListener(location *lymcwd.Location, bound time.Duration) (listenerReplace, error) {
	cfg, err := gateslot.LoadConfig(configDirs(location, true))
	if err != nil {
		return replaceNothing, fmt.Errorf("read the hub's gate config: %w", err)
	}
	peer := choosePeerFarm()
	// Decided first without the start lock, which a start that waits on an active run holds as long as that run lasts.
	decision, err := decideListenerReplace(location, cfg, peer, selfexec.LymBinary)
	if err != nil || decision == replaceNothing || decision == replaceLeave {
		return decision, err
	}
	lockPath, err := farmListenerStartLockPath(location)
	if err != nil {
		return replaceNothing, err
	}
	starting, locked, err := lock.AcquireWriteLockWithin(lockPath, bound)
	if err != nil {
		return replaceNothing, fmt.Errorf("lock the farm listener's start: %w", err)
	}
	// A start that holds the lock past the bound is left to finish.
	if !locked {
		return replaceLeave, nil
	}
	// The start may wait for a listener's active runs, which last as long as their tests do.
	starting.MarkLasting()
	defer starting.Release()
	// Decided again under the lock, so no listener another start wrote meanwhile is ended on the earlier reading.
	decision, err = decideListenerReplace(location, cfg, peer, selfexec.LymBinary)
	if err != nil {
		return decision, err
	}
	switch decision {
	case replaceNothing, replaceLeave:
		return decision, nil
	case replaceEndAndStart:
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
// The step brings it onto the installed lym, the gate config cfg and the hub's live peers in peer.
// It also has a farm that awaits a release of the installed lym connect again.
// A listener with an active run is left instead, so no run in flight is cut.
// A hub with no live peer leaves the listener's peers as they are.
// lymBinary names the installed lym.
func decideListenerReplace(location *lymcwd.Location, cfg gateslot.Config, peer farmcore.PeerChoice,
	lymBinary func() (string, error)) (listenerReplace, error) {
	if !cfg.Farm.Enabled || !FarmPaired(location) {
		return replaceNothing, nil
	}
	lym, err := lymBinary()
	if err != nil {
		return replaceNothing, err
	}
	// Hashed before the record is read, so the record is read right before it is acted on.
	installed, err := lymrelease.FileSHA256(lym)
	if err != nil {
		return replaceNothing, fmt.Errorf("hash the installed lym: %w", err)
	}
	record, live, err := readListener(farmPaths(location))
	if err != nil {
		return replaceNothing, fmt.Errorf("read the farm listener's state: %w", err)
	}
	if !live {
		return replaceStart, nil
	}
	token, err := readFarmToken(farmTokenPath(location))
	if err != nil {
		return replaceNothing, err
	}
	servesConfig := record.TokenSHA256 == farmlisten.TokenDigest(token) && servesPeers(record, peer)
	awaitsOwnRelease := slices.ContainsFunc(record.HeldFarms(), func(farm farmlisten.Farm) bool { return farm.AwaitsOwnRelease })
	switch {
	case servesConfig && record.BinarySHA256 == installed && !awaitsOwnRelease:
		return replaceStart, nil
	case record.ActiveRuns > 0:
		return replaceLeave, nil
	}
	return replaceEndAndStart, nil
}

// replaceDecisionName returns the word `lym gate farm replace-listener` prints for decision.
func replaceDecisionName(decision listenerReplace) string {
	switch decision {
	case replaceNothing:
		return "nothing"
	case replaceStart:
		return "start"
	case replaceEndAndStart:
		return "end-and-start"
	case replaceLeave:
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

// farmReleaseRecorder returns a function that records a refused release of the listener,
// described by what, in the event record of the hub of location.
func farmReleaseRecorder(location *lymcwd.Location) func(what string) {
	boardDir := fabriclayout.BoardDir(location.HubPath)
	return func(what string) {
		actor := hubevents.ActorLym
		if shortname, found := fabricengine.ReadShortname(boardDir); found {
			if name, err := agentname.FormatProgram(shortname, farmListenerProgram); err == nil {
				actor = name
			}
		}
		// A failed append is only logged.
		_ = boardengine.RecordEvents(boardDir, hubevents.Draft{Actor: actor, Kind: hubevents.KindReleaseRefused, What: what})
	}
}

// farmListenCmd builds `lym gate farm listen`.
func farmListenCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "listen",
		Short:       "serve the hub's farms on its unix socket until interrupted",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceInternal, clihelp.WaitingProcessAnnotation: clihelp.AnnotationEnabled},
		Long: `Can be used to let gate calls run their tiers on other machines, the hub's farms.
It answers on a unix socket in the hub's farm directory, opening no TCP port.
This machine's peer service connects a farm there.
Each farm must prove that it holds the hub's token, and a connection that fails the proof is closed and told nothing.
It makes the token when the hub holds none.
It holds one farm for each live peer of the hub, the chosen peer's first, and refuses a second of the same peer.
A gate call weighs the farm of every connected live peer for its runs.
Every linked peer that runs tier runs for this machine is live, in the order of their machine names.
It drains once the hub's live peers change.
It runs until SIGINT or SIGTERM, or until it drains: a replaced lym, a changed farm config, a changed token,
or a toolchain of one of the hub's languages that resolves to another version in its anchor worktree than the one it provisions.
` + "`lym gate status`" + ` shows the listener and that farm.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			clihelp.SetExit(cmd.Context(), runFarmListen(cmd.Context(), cmd.OutOrStdout()))
			return nil
		},
	}
}

// runFarmListen serves the farms of the hub that contains the seam cwd, and returns the verb's exit code.
func runFarmListen(ctx context.Context, out io.Writer) int {
	cwd, err := lymcwd.CwdFrom(ctx)
	if err != nil {
		return output.Err(out, fmt.Sprintf("gate farm listen: cannot read the working directory: %v; way forward: re-run the same command", err))
	}
	location, inHub, err := resolveHub(cwd)
	if err != nil {
		return output.Err(out, fmt.Sprintf("gate farm listen: %v; way forward: re-run the same command", err))
	}

	if !inHub {
		return output.Err(out, fmt.Sprintf("gate farm listen: no hub contains %s; way forward: run it from a directory inside the hub's worktrees", cwd))
	}
	dirs := configDirs(location, true)
	cfg, err := gateslot.LoadConfig(dirs)
	if err != nil {
		return output.Err(out, fmt.Sprintf("gate farm listen: cannot read the hub's gate config: %v; way forward: take the step it names, then re-run the same command", err))
	}
	peer := choosePeerFarm()
	token, refusal := listenerToken(dirs, cfg, farmTokenPath(location))
	if refusal != "" {
		return output.Err(out, refusal)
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
	languages := gateslot.FarmFacts(cfg.Languages)
	provision := anchorProvision(ctx, cfg, languages, location)
	provisioned := append([]farmwire.Toolchain{provision.Toolchain}, provision.ExtraToolchains()...)
	// A config or token that cannot be read, such as one being written, keeps what was last read.
	// So does an anchor toolchain that cannot be read, and one read less than anchorToolchainRecheck ago.
	latest, latestDigest, anchorRead := cfg, boundDigest, time.Now()
	var anchors []farmwire.Toolchain
	// With no live peer the listener names none, and so holds any farm.
	boundPeers := livePeerNames(peer)
	draining := func() (bool, string) {
		latest = rereadListenerConfig(dirs, latest)
		chosen := choosePeerFarm()
		if current, err := readFarmToken(tokenPath); err != nil {
			logger.Debug("gate farm listen: cannot read the farm token again", "err", err)
		} else {
			latestDigest = farmlisten.TokenDigest(current)
		}
		if time.Since(anchorRead) >= anchorToolchainRecheck {
			anchorRead = time.Now()
			anchors = rereadAnchorToolchains(farmcaller.ProbeContext(ctx), languages, latest.FarmLanguages(), location.AnchorPath(), anchors)
		}
		return listenerDrainCause(binary.Replaced(), latest, boundPeers, livePeerNames(chosen), boundDigest, latestDigest, provisioned, anchors)
	}
	farmBinary, err := selfexec.LymBinary()
	if err != nil {
		logger.Warn("gate farm listen: the farm's build is not compared with this lym's, since this lym binary's path does not resolve", "err", err)
	}
	release, err := farmReleaseMachine()
	if err != nil {
		logger.Warn("gate farm listen: no offered release is installed, since a path of this machine's install does not resolve", "err", err)
	}
	machine, err := machinename.Name()
	if err != nil {
		logger.Warn("gate farm listen: this machine's name is not read, so a farm is told none", "err", err)
	}
	paths := farmPaths(location)
	err = farmlisten.Run(ctx, farmlisten.Options{
		Token:           token,
		Peers:           boundPeers,
		Toolchain:       provision.Toolchain,
		ExtraToolchains: provision.ExtraToolchains(),
		Channels:        []farmlisten.Channel{farmcaller.ProvisionChannel(provision, languages)},
		Machine:         machine,
		Paths:           paths,
		FarmBinary:      farmBinary,
		Register: func() error {
			return runproc.Register(fabriclayout.RunProcDir(location.HubPath), runproc.HubOwner, runproc.SelfRecord(runproc.RoleFarmListener))
		},
		Listening:    signalFarmListener,
		Timing:       farmwire.DefaultTiming(),
		Draining:     draining,
		DrainFiles:   append(gateslot.ConfigFiles(dirs), tokenPath),
		DrainWait:    farmlisten.TestWait(),
		BinarySHA256: binaryDigest,
		Release:      release,
		RecordEvent:  farmReleaseRecorder(location),
	})
	switch {
	case errors.Is(err, farmlisten.ErrRunning):
		return output.Err(out, fmt.Sprintf("gate farm listen: %v; way forward: leave that listener running, which `lym gate status` shows", err))
	case err != nil:
		return output.Err(out, fmt.Sprintf("gate farm listen: %v", err))
	}
	return output.Ok(out, map[string]any{"socket": string(paths.Farms)})
}

// listenerToken returns the token a listener serves under the config cfg, read from dirs,
// or the text that refuses to serve.
// The token stands in hex in the file at tokenPath, which is written when it is missing and the listener may serve.
// Exactly one of token and refusal is set.
func listenerToken(dirs configengine.Dirs, cfg gateslot.Config, tokenPath string) (token []byte, refusal string) {
	// A config being written reads as the template, whose farm is off, so an empty file is refused first.
	if emptyFile, empty := emptyGateConfigFile(dirs); empty {
		return nil, fmt.Sprintf("gate farm listen: %s is empty, as while it is being written; way forward: re-run the same command, and when it stays empty write a key or a comment line into it", emptyFile)
	}
	if !cfg.Farm.Enabled {
		return nil, fmt.Sprintf("gate farm listen: %s is false; way forward: run `lym config gate --set %s=true` from the prime%s", keyName(gateslot.FarmEnabledKey), gateslot.FarmEnabledKey, roleClause)
	}
	// A farm that is off, or a config being written, makes no token.
	token, err := ensureFarmToken(tokenPath, rand.Reader)
	switch {
	case errors.Is(err, errInvalidFarmToken):
		return nil, fmt.Sprintf("gate farm listen: %v", err)
	case err != nil:
		return nil, fmt.Sprintf("gate farm listen: cannot read or make the hub's farm token: %v; way forward: fix what the error names, then re-run the same command", err)
	}
	return token, ""
}

// anchorProvision returns what the runs of the hub under cfg need on a farm.
// Its toolchains are this machine's of each farm language of the hub, as the anchor worktree of location resolves them.
// languages holds the facts of each.
// A language whose toolchain this machine cannot read is left out with a warning,
// and the first language is then named with no version.
// Such a toolchain is one with no program on PATH, for one, or one of a version no farm keeps.
func anchorProvision(ctx context.Context, cfg gateslot.Config, languages farmlang.Table, location *lymcwd.Location) farmcaller.Provision {
	provision := farmcaller.Provision{Packages: cfg.Farm.Packages}
	needed := cfg.FarmLanguages()
	if len(needed) == 0 {
		logger.Info("gate farm listen: no language row of the hub names a farm language, so the farm runs none of its tiers", "rows", cfg.HubLanguages())
	}
	for i, language := range needed {
		toolchain, root, err := keepableToolchain(ctx, languages, language, location.AnchorPath())
		if err != nil {
			build := farmLanguageBuildLine(cfg, language, location.AnchorRel, location.AnchorRel)
			cause := farmcaller.UnreadToolchainCause(languages, language, "the hub's anchor worktree "+location.AnchorPath(), build, err)
			var unkept unkeptVersionError
			if errors.As(err, &unkept) {
				cause = unkept.Error()
			}
			logger.Warn("gate farm listen: the farm is sent no toolchain of a language of the hub, since this machine's is unknown",
				"language", language, "cause", cause)
			toolchain = farmwire.Toolchain{Language: language}
		}
		switch {
		case i == 0:
			provision.Toolchain, provision.Root = toolchain, root
		case err == nil:
			provision.Extras = append(provision.Extras, farmcaller.ExtraToolchain{Toolchain: toolchain, Root: root})
		}
	}
	return provision
}

// rereadAnchorToolchains returns this machine's toolchain of each language of needed, as dir resolves it now.
// languages holds the facts of each.
// A language whose toolchain cannot be read keeps its one in last, and is left out when last has none.
func rereadAnchorToolchains(ctx context.Context, languages farmlang.Table, needed []farmwire.Language, dir string, last []farmwire.Toolchain) []farmwire.Toolchain {
	var current []farmwire.Toolchain
	for _, language := range needed {
		toolchain, _, err := keepableToolchain(ctx, languages, language, dir)
		if err != nil {
			logger.Debug("gate farm listen: cannot read the anchor worktree's toolchain again", "language", language, "err", err)
			if toolchain = toolchainOf(last, language); toolchain.Language == "" {
				continue
			}
		}
		current = append(current, toolchain)
	}
	return current
}

// unkeptVersionError is the read of a toolchain whose version no farm keeps.
// It holds the cause and its way forward.
type unkeptVersionError string

// Error implements error.
func (e unkeptVersionError) Error() string { return string(e) }

// keepableToolchain returns this machine's toolchain of language as it resolves in the directory dir,
// and the root of its distribution.
// languages holds the facts of the language.
// A version of a form no farm keeps is an error.
func keepableToolchain(ctx context.Context, languages farmlang.Table, language farmwire.Language, dir string) (farmwire.Toolchain, string, error) {
	toolchain, root, err := farmcaller.CallerToolchain(ctx, languages, language, dir)
	if err != nil {
		return farmwire.Toolchain{}, "", err
	}
	if cause := farmcaller.UnkeptVersionCause(languages, toolchain, "the hub's anchor worktree "+dir); cause != "" {
		return farmwire.Toolchain{}, "", unkeptVersionError(cause)
	}
	return toolchain, root, nil
}

// toolchainOf returns the toolchain of toolchains that is of language, the zero Toolchain when none is.
func toolchainOf(toolchains []farmwire.Toolchain, language farmwire.Language) farmwire.Toolchain {
	if at := slices.IndexFunc(toolchains, func(toolchain farmwire.Toolchain) bool { return toolchain.Language == language }); at >= 0 {
		return toolchains[at]
	}
	return farmwire.Toolchain{}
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
// and read as a config it takes the template's values, which turn the farm off and drain the listener.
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
	// Checked again, for a file truncated between the first check and the load.
	// A writer that truncates in place, such as an editor's save, can still slip between the two checks;
	// one that replaces a file whole through a rename cannot.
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
// cfg is the gate config as it reads now.
// boundPeers are the peers whose farms the listener holds, and peers the hub's live peers now.
// The digests are of the token it serves and of the one on disk now.
// provisioned are the toolchains the listener provisions, and anchors those the hub's anchor worktree resolves to now.
// The cause names the first language whose two differ.
// A language with none among anchors is one not read yet, which drains nothing.
func listenerDrainCause(replaced bool, cfg gateslot.Config, boundPeers, peers []string, boundTokenDigest, tokenDigest string,
	provisioned, anchors []farmwire.Toolchain) (bool, string) {
	var held, anchor farmwire.Toolchain
	moved := func(now farmwire.Toolchain) bool { return !slices.Contains(provisioned, now) }
	if at := slices.IndexFunc(anchors, moved); at >= 0 {
		held, anchor = toolchainOf(provisioned, anchors[at].Language), anchors[at]
	}
	switch {
	case replaced:
		return true, "the lym binary was replaced"
	case !cfg.Farm.Enabled:
		return true, keyName(gateslot.FarmEnabledKey) + " is false"
	case len(peers) > 0 && !slices.Equal(peers, boundPeers):
		return true, fmt.Sprintf("the hub's live peers are now %s, not the ones whose farms the listener holds, %s", namesOrNone(peers), namesOrNone(boundPeers))
	case tokenDigest != boundTokenDigest:
		return true, "the farm token in " + filepath.Join(lymdirs.DotLymDirName, lymdirs.FarmDirName, lymdirs.FarmTokenFileName) + " changed"
	case anchor.Language == "" || anchor.Language == held.Language && anchor.Version == held.Version:
		return false, ""
	case held.Version == "":
		return true, fmt.Sprintf("the hub's anchor worktree now resolves its %s toolchain to %s, which the listener did not read as it started",
			anchor.Language, anchor.Version)
	}
	return true, fmt.Sprintf("the hub's anchor worktree now resolves its %s toolchain to %s, not to the %q the listener provisions",
		anchor.Language, anchor.Version, held.Version)
}

// namesOrNone returns names joined in order, or "none" for no name.
func namesOrNone(names []string) string {
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, ", ")
}

// livePeerNames returns the name of each of peer's live peers, in the choice's order.
func livePeerNames(peer farmcore.PeerChoice) []string {
	var names []string
	for _, live := range peer.Live {
		names = append(names, live.Name)
	}
	return names
}

// recordedPeers returns the peers whose farms the listener that wrote record holds, its first peer ahead of the others.
// A listener that holds any farm names none.
func recordedPeers(record farmlisten.State) []string {
	if record.Peer == "" {
		return nil
	}
	names := []string{record.Peer}
	for _, other := range record.Others {
		names = append(names, other.Peer)
	}
	return names
}

// servesPeers reports whether the listener that wrote record holds the farms of peer's live peers.
// A hub with no live peer is served by any listener.
func servesPeers(record farmlisten.State, peer farmcore.PeerChoice) bool {
	return len(peer.Live) == 0 || slices.Equal(recordedPeers(record), livePeerNames(peer))
}

// farmPaths returns the farm listener's files in the hub of location.
func farmPaths(location *lymcwd.Location) farmlisten.Paths {
	return farmlisten.NewPaths(fabriclayout.HubScratchDir(location.HubPath))
}

// farmTokenPath returns the file that holds the farm token of the hub of location.
func farmTokenPath(location *lymcwd.Location) string {
	return filepath.Join(fabriclayout.HubScratchDir(location.HubPath), lymdirs.FarmDirName, lymdirs.FarmTokenFileName)
}

// FarmToken returns the farm token of the hub of location in hex, "" while the hub holds none.
func FarmToken(location *lymcwd.Location) string {
	token, err := readFarmToken(farmTokenPath(location))
	if err != nil {
		return ""
	}
	return hex.EncodeToString(token)
}

// FarmPaired reports whether the hub of location holds a farm token.
func FarmPaired(location *lymcwd.Location) bool {
	return FarmToken(location) != ""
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
// A farm with no report, or one of an earlier build that reports no pool, has the slots it named as it connected.
func farmPool(farm farmlisten.Farm, queue *farmwire.QueueReport) int {
	if queue != nil && queue.Pool > 0 {
		return queue.Pool
	}
	return farm.Slots
}

// heldFarmsStatus returns the status objects of farms.
// queue is the farms' last queue report, nil for none, and the pool it reports is the slot count of each.
// With no report, or one of an earlier build that reports no pool, each has the slots it named as it connected.
func heldFarmsStatus(farms []farmlisten.Farm, queue *farmwire.QueueReport) []map[string]any {
	var described []map[string]any
	for _, farm := range farms {
		described = append(described, map[string]any{"machine": farm.Machine, "slots": farmPool(farm, queue), "build_id": farm.BuildID})
	}
	return described
}

// farmStatusOf returns the farm object of `lym gate status` for the state record of a listener.
// live says whether that listener is running and bound.
// A listener of more than one peer adds others, the state of each further peer's farm.
// A farm that takes no lease of some language rows adds row_refusals to the object or to that peer's entry.
// It holds the cause of each such row, by row.
// A farm that one run has to itself, or that one waits to have, adds alone in the same place.
func farmStatusOf(record farmlisten.State, live bool) map[string]any {
	farms := []map[string]any{}
	if live {
		farms = append(farms, heldFarmsStatus(record.Farms, record.Queue)...)
		for _, link := range record.Others {
			farms = append(farms, heldFarmsStatus(link.Farms, link.Queue)...)
		}
	}
	status := map[string]any{"live": live, "farms": farms}
	var others []map[string]any
	for _, link := range record.Others {
		reason := record.For(link.Peer).DownReason(live)
		other := map[string]any{"peer": link.Peer, "up": reason == ""}
		if reason != "" {
			other["reason"] = reason
		}
		if live && link.Queue != nil && len(link.Queue.RowRefusals) > 0 {
			other["row_refusals"] = link.Queue.RowRefusals
		}
		if live && link.Queue != nil && link.Queue.Alone != nil {
			other["alone"] = aloneStatus(*link.Queue.Alone)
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
	if live && record.Queue != nil && len(record.Queue.RowRefusals) > 0 {
		status["row_refusals"] = record.Queue.RowRefusals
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
		if record.Queue.Alone != nil {
			status["alone"] = aloneStatus(*record.Queue.Alone)
		}
		if record.Queue.RAMRootMB > 0 {
			ram := map[string]any{"size_mb": record.Queue.RAMRootMB, "free_mb": record.Queue.RAMRootFreeMB}
			if record.Queue.RAMRootBoundMB > 0 {
				ram["bound_mb"] = record.Queue.RAMRootBoundMB
			}
			status["ram_root"] = ram
		}
		if disk := record.Queue.DiskRoot; disk != nil {
			status["disk_root"] = map[string]any{
				"size_mb": disk.SizeMB, "free_mb": disk.FreeMB, "bound_mb": disk.BoundMB, "held_mb": disk.HeldMB,
			}
		}
	}
	status["slots"], status["holders"], status["queue"] = farmPool(farm, record.Queue), holders, queued
	return status
}

// aloneStatus returns the status object of run, which has a farm to itself or waits to.
// It names whose the run is, and since when it runs or waits.
// The expected duration is left out when its sender named none, and the expected end also while the run waits.
func aloneStatus(run farmwire.AloneRun) map[string]any {
	status := map[string]any{
		"peer": run.Peer, "hub": run.Hub, "tier": run.Tier, "waiting": run.Waiting, "since": run.Since.Format(time.RFC3339),
	}
	if run.ExpectedSeconds > 0 {
		status["expected_seconds"] = run.ExpectedSeconds
		if !run.Waiting {
			status["expected_end"] = run.Since.Add(time.Duration(run.ExpectedSeconds) * time.Second).Format(time.RFC3339)
		}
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
