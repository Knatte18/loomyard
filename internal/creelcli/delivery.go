// delivery.go implements creelengine's Delivery seam over the hub's worktrees, reed's persisted state and shuttle.

package creelcli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

// worktreeOps is the four calls made on one worktree's strand through a shuttle runner:
// the idle probe, send, command and interrupt.
type worktreeOps interface {
	// SessionIdle reports whether the strand with the guid can take typed input.
	SessionIdle(guid string) (shuttleengine.IdleProbe, error)
	// Send types text into the strand with the guid and confirms it landed.
	Send(guid, text string) error
	// RunCommand runs one command of creel's closed set in the session of the strand with the guid.
	RunCommand(guid string, command creelengine.Command) error
	// Interrupt sends the guarded interrupt to the strand with the guid.
	Interrupt(guid string) error
}

// serverListing is one listing of the hub's tmux server, which reads the liveness of any worktree's strands.
type serverListing interface {
	// SessionStrands reports the liveness of each strand of st.
	// st is the reed state of the worktree whose session is named session.
	SessionStrands(session string, st *reedengine.ReedState) []reedengine.StrandLiveness
}

// hubDelivery is creelengine.Delivery over one hub.
// It reads the worktrees git lists and each worktree's reed state.
// It takes one listing of the hub's tmux server per strand listing.
// It builds a shuttle runner per call.
type hubDelivery struct {
	hubPath string
	// wire builds the worktreeOps of a resolved worktree; a test replaces it with a stub.
	wire func(location *lymcwd.Location) (worktreeOps, error)
	// listServer lists the tmux server of the hub, reached through the resolved worktree.
	// A test wraps it to count its calls or to change the worktree before one.
	listServer func(location *lymcwd.Location) (serverListing, error)
	// skippedMu guards skipped, since the delivery workers list the strands concurrently.
	skippedMu sync.Mutex
	// skipped holds the worktree paths with a logged skip, until the path resolves again or the listing drops it.
	skipped map[string]bool
}

// newHubDelivery returns the Delivery of the hub at hubPath, building each worktree's shuttle engines with enginesFor.
// Each worktree's reed reaches what outside sets in place of the real thing.
func newHubDelivery(hubPath string, enginesFor func(shuttleengine.Config, configengine.Dirs) (shuttleengine.EngineSet, error), outside reedengine.Outside) *hubDelivery {
	return &hubDelivery{
		hubPath: hubPath,
		wire: func(location *lymcwd.Location) (worktreeOps, error) {
			return wireShuttle(location, enginesFor, outside)
		},
		listServer: func(location *lymcwd.Location) (serverListing, error) {
			reed, _, err := wireReed(location, outside)
			if err != nil {
				return nil, err
			}
			panes, err := reed.ListServerPanes()
			if err != nil {
				return nil, err
			}
			return panes, nil
		},
	}
}

// NewHubDelivery returns the Delivery of the hub at hubPath over every registered shuttle engine.
// It is the Delivery the creel daemon runs.
// It lists the strands reed's state holds in each worktree of the hub, live or not.
// Each worktree's reed reaches what outside sets in place of tmux, the process table and the user manager;
// a zero outside reaches the real ones.
func NewHubDelivery(hubPath string, outside reedengine.Outside) creelengine.Delivery {
	return newHubDelivery(hubPath, shuttleengines.New, outside)
}

// shuttleOps is a worktree's reed engine and the shuttle runner over it.
type shuttleOps struct {
	reed   *reedengine.Engine
	runner *shuttleengine.Runner
}

// wireReed builds the reed engine of the worktree at location from its reed config and geometry.
// It returns that geometry too.
// The engine reaches what outside sets in place of the real thing.
func wireReed(location *lymcwd.Location, outside reedengine.Outside) (*reedengine.Engine, reedengine.Geometry, error) {
	reedCfg, err := reedengine.LoadConfig(fabricengine.ConfigDirs(location), "reed")
	if err != nil {
		return nil, reedengine.Geometry{}, err
	}
	reedGeom, err := hubgeom.ReedGeometry(location)
	if err != nil {
		return nil, reedengine.Geometry{}, err
	}
	return reedengine.NewOver(reedCfg, reedGeom, shuttleengines.EnvScrub(), outside), reedGeom, nil
}

// wireShuttle builds the reed engine and shuttle runner of the worktree at location, from its configs and geometry.
// The reed engine reaches what outside sets in place of the real thing.
func wireShuttle(location *lymcwd.Location, enginesFor func(shuttleengine.Config, configengine.Dirs) (shuttleengine.EngineSet, error), outside reedengine.Outside) (shuttleOps, error) {
	configDirs := fabricengine.ConfigDirs(location)
	reed, reedGeom, err := wireReed(location, outside)
	if err != nil {
		return shuttleOps{}, err
	}
	shuttleCfg, err := shuttleengine.LoadConfig(configDirs, "shuttle")
	if err != nil {
		return shuttleOps{}, err
	}
	engines, err := enginesFor(shuttleCfg, configDirs)
	if err != nil {
		return shuttleOps{}, err
	}
	pauseGeom, err := hubgeom.PauseGeometry(location)
	if err != nil {
		return shuttleOps{}, err
	}
	runner := shuttleengine.NewRunner(reed, engines, reedGeom.AnchorPath, reedGeom.WorktreeRoot, shuttleCfg)
	// The pause record is the hub's, with no slug, so each send judges its target by the target's own strand name.
	runner.SetPause(pauserecord.Geometry{RecordPath: pauseGeom.RecordPath})
	return shuttleOps{reed: reed, runner: runner}, nil
}

func (o shuttleOps) SessionIdle(guid string) (shuttleengine.IdleProbe, error) {
	return o.runner.SessionIdle(guid)
}

func (o shuttleOps) Send(guid, text string) error { return o.runner.Send(guid, text) }

func (o shuttleOps) RunCommand(guid string, command creelengine.Command) error {
	return runSessionCommand(sessionCommandOps{Runner: o.runner, reed: o.reed}, guid, command)
}

// sessionCommandOps is the shuttle runner's session commands, with the RC mark set through the worktree's reed engine.
type sessionCommandOps struct {
	*shuttleengine.Runner
	reed *reedengine.Engine
}

// MarkRemoteControlOn sets the RC mark on the live pane of the strand guid.
func (o sessionCommandOps) MarkRemoteControlOn(guid string) error {
	return o.reed.MarkRemoteControlOn(guid)
}

func (o shuttleOps) Interrupt(guid string) error { return o.runner.InterruptRestoring(guid) }

// sessionCommands is the set of session commands a shuttle runner offers, one per command of creel's closed set.
type sessionCommands interface {
	ClearSession(guid string) error
	CompactSession(guid, focus string) error
	ReloadPlugins(guid string) error
	TypeColor(guid string, color segmentcolor.Color) error
	LoadSkills(guid string, skills []string) error
	TurnOnRemoteControl(guid, name string) (connected bool, err error)
	MarkRemoteControlOn(guid string) error
}

// runSessionCommand runs command through ops.
// compact takes its argument as the focus, color as the segment color, and load-skills as a space-separated skill list;
// remote-control takes it as the remote session's name.
// remote-control marks the strand's pane for the RC button only once the session records its connection.
// A command outside the closed set is refused.
func runSessionCommand(ops sessionCommands, guid string, command creelengine.Command) error {
	switch command.Name {
	case creelengine.CommandClear:
		return ops.ClearSession(guid)
	case creelengine.CommandCompact:
		return ops.CompactSession(guid, command.Argument)
	case creelengine.CommandReloadPlugins:
		return ops.ReloadPlugins(guid)
	case creelengine.CommandColor:
		return ops.TypeColor(guid, segmentcolor.Color(command.Argument))
	case creelengine.CommandLoadSkills:
		return ops.LoadSkills(guid, strings.Fields(command.Argument))
	case creelengine.CommandRemoteControl:
		return turnOnRemoteControl(ops, guid, command.Argument)
	default:
		return fmt.Errorf("creel: unknown command %q", command.Name)
	}
}

// turnOnRemoteControl types the remote-control command named name into the strand guid's session.
// It marks the strand's pane once the session records its remote control connecting.
// That holds also when the paste was not seen to land and the session connected anyway.
// The delivery error is still returned.
// A connection the provider refuses, such as by an organization's policy, leaves the pane unmarked and the RC button dim.
// A failed mark is logged and the command still succeeds, since it has landed and the mark is display only.
func turnOnRemoteControl(ops sessionCommands, guid, name string) error {
	connected, err := ops.TurnOnRemoteControl(guid, name)
	if connected {
		if markErr := ops.MarkRemoteControlOn(guid); markErr != nil {
			logger.Warn("creel: could not mark the pane of a session whose remote control connected", "strandGUID", guid, "err", markErr)
		}
		return err
	}
	if err != nil {
		return err
	}
	logger.Info("creel: the session recorded no remote-control connection after the command, so the RC button stays dim", "strandGUID", guid, "name", name)
	return nil
}

// errWorktreeGone marks a worktree that no longer resolves as a worktree, so the listing skips it instead of failing.
var errWorktreeGone = errors.New("creel: the worktree is gone")

// worktreeGoneMessage is the log line of a skipped worktree.
const worktreeGoneMessage = "creel: skipped a worktree that no longer resolves"

// Strands lists every strand reed persists in any worktree of the hub.
// It reads every strand's liveness from one listing of the hub's tmux server.
// The listing is taken at the first worktree that persists a strand.
// No server is listed when no worktree persists one.
// A worktree that no longer resolves as a worktree is skipped, and its strands get no delivery until it resolves again.
// That holds when the resolve fails as not a git repository.
// It also holds when the worktree's directory is gone and the reed state read or the server listing fails.
// Any other resolve failure fails the call.
// A state read or listing failure with the directory present fails it too, naming the worktree.
// So an unreadable strand is never mistaken for an absent one.
func (d *hubDelivery) Strands() ([]creelengine.Strand, error) {
	entries, err := fabricengine.List(d.primeWorktree())
	if err != nil {
		return nil, err
	}
	var listing serverListing
	listServerOnce := func(location *lymcwd.Location) (serverListing, error) {
		if listing != nil {
			return listing, nil
		}
		found, err := d.listServer(location)
		if err != nil {
			return nil, err
		}
		listing = found
		return listing, nil
	}
	var strands []creelengine.Strand
	listed := make(map[string]bool, len(entries))
	for _, entry := range entries {
		if entry.Prunable {
			continue
		}
		listed[entry.Path] = true
		found, err := d.worktreeStrands(entry, listServerOnce)
		if errors.Is(err, errWorktreeGone) {
			d.noteSkippedWorktree(entry.Path, err)
			continue
		}
		if err != nil {
			return nil, err
		}
		d.forgetSkippedWorktrees(func(path string) bool { return path == entry.Path })
		strands = append(strands, found...)
	}
	d.forgetSkippedWorktrees(func(path string) bool { return !listed[path] })
	return strands, nil
}

// noteSkippedWorktree logs the skip of the worktree at path.
// The first skip of a path logs at Info when the worktree was torn down.
// Otherwise it logs at Warn, so a cause that is no teardown shows.
// A repeated skip of the same path logs at Debug, since the delivery workers list the strands on every probe.
// A Warn line names the repair step when .git is a file, and names the cause when .git is a directory.
func (d *hubDelivery) noteSkippedWorktree(path string, cause error) {
	d.skippedMu.Lock()
	repeated := d.skipped[path]
	if d.skipped == nil {
		d.skipped = make(map[string]bool)
	}
	d.skipped[path] = true
	d.skippedMu.Unlock()

	switch {
	case repeated:
		logger.Debug(worktreeGoneMessage, "path", path, "cause", cause)
	case worktreeTornDown(path):
		logger.Info(worktreeGoneMessage, "path", path, "cause", cause)
	default:
		args := []any{"path", path, "cause", cause}
		if info, err := os.Lstat(filepath.Join(path, ".git")); err == nil {
			if info.IsDir() {
				args = append(args, "reason", ".git is a directory, not a worktree link")
			} else {
				args = append(args, "way_forward", "git worktree repair "+path+" from the hub's prime rewrites the link when the worktree's admin directory stands; otherwise the worktree needs re-creating")
			}
		}
		logger.Warn(worktreeGoneMessage, args...)
	}
}

// forgetSkippedWorktrees drops the remembered skip of each path that forgets selects.
// A later skip of such a path logs at its first level again.
func (d *hubDelivery) forgetSkippedWorktrees(forgets func(path string) bool) {
	d.skippedMu.Lock()
	defer d.skippedMu.Unlock()
	for path := range d.skipped {
		if forgets(path) {
			delete(d.skipped, path)
		}
	}
}

// worktreeTornDown reports whether the worktree at path was torn down.
// It was torn down when its directory is gone.
// It was also torn down when .git is a file whose gitdir line names a directory that is gone.
func worktreeTornDown(path string) bool {
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return true
	}
	gitPath := filepath.Join(path, ".git")
	if info, err := os.Stat(gitPath); err != nil || info.IsDir() {
		return false
	}
	content, err := os.ReadFile(gitPath)
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(content), "\n") {
		if target, found := strings.CutPrefix(strings.TrimSpace(line), "gitdir:"); found {
			gitDir := filepath.FromSlash(strings.TrimSpace(target))
			if !filepath.IsAbs(gitDir) {
				gitDir = filepath.Join(path, gitDir)
			}
			_, err := os.Stat(gitDir)
			return errors.Is(err, fs.ErrNotExist)
		}
	}
	return false
}

// worktreeStepError wraps the failure of step on the worktree at path, naming the worktree.
// It also wraps errWorktreeGone when the worktree's directory no longer exists:
// a teardown can land after a successful resolve.
func worktreeStepError(path, step string, cause error) error {
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: %s worktree %s: %w", errWorktreeGone, step, path, cause)
	}
	return fmt.Errorf("creel: %s worktree %s: %w", step, path, cause)
}

// primeWorktree is the hub's prime worktree directory, named for the repository the hub holds.
func (d *hubDelivery) primeWorktree() string {
	return filepath.Join(d.hubPath, strings.TrimSuffix(filepath.Base(d.hubPath), fabriclayout.HubSuffix))
}

// worktreeStrands reads the strands persisted in one worktree.
// It reads their liveness from the server listing listServer returns.
func (d *hubDelivery) worktreeStrands(entry fabriclayout.WorktreeEntry, listServer func(location *lymcwd.Location) (serverListing, error)) ([]creelengine.Strand, error) {
	location, err := lymcwd.ResolveWorktree(entry.Path)
	if errors.Is(err, lymcwd.ErrNotAGitRepo) {
		return nil, fmt.Errorf("%w: resolve worktree %s: %w", errWorktreeGone, entry.Path, err)
	}
	if err != nil {
		return nil, fmt.Errorf("creel: resolve worktree %s: %w", entry.Path, err)
	}
	reedState, err := reedengine.LoadState(filepath.Join(location.AnchorPath(), lymdirs.DotLymDirName))
	if err != nil {
		return nil, worktreeStepError(entry.Path, "read the reed state of", err)
	}
	if reedState == nil || len(reedState.Strands) == 0 {
		return nil, nil
	}
	listing, err := listServer(location)
	if err != nil {
		return nil, worktreeStepError(entry.Path, "list the tmux server through", err)
	}
	livenessByGUID := make(map[string]reedengine.StrandLiveness, len(reedState.Strands))
	for _, liveness := range listing.SessionStrands(reedengine.SessionName(location.WorktreePath()), reedState) {
		livenessByGUID[liveness.GUID] = liveness
	}
	var slug string
	if !entry.Main {
		slug = location.WorktreeName
	}
	strands := make([]creelengine.Strand, 0, len(reedState.Strands))
	for _, persisted := range reedState.Strands {
		liveness := livenessByGUID[persisted.GUID]
		strands = append(strands, creelengine.Strand{
			Name:       persisted.Name,
			GUID:       persisted.GUID,
			Worktree:   entry.Path,
			Slug:       slug,
			Live:       liveness.Live,
			PanePID:    liveness.PanePID,
			CreelHooks: persisted.CreelHooks,
		})
	}
	return strands, nil
}

// opsFor resolves the strand's worktree and wires it.
func (d *hubDelivery) opsFor(strand creelengine.Strand) (worktreeOps, error) {
	location, err := lymcwd.ResolveWorktree(strand.Worktree)
	if err != nil {
		return nil, fmt.Errorf("creel: resolve worktree %s: %w", strand.Worktree, err)
	}
	ops, err := d.wire(location)
	if err != nil {
		return nil, fmt.Errorf("creel: wire worktree %s: %w", strand.Worktree, err)
	}
	return ops, nil
}

// Idle reports whether the strand's agent can take typed input.
// For a pane that is not idle, it also reports the stall the probe found.
func (d *hubDelivery) Idle(strand creelengine.Strand) (creelengine.Idleness, error) {
	ops, err := d.opsFor(strand)
	if err != nil {
		return creelengine.Idleness{}, err
	}
	probe, err := ops.SessionIdle(strand.GUID)
	if err != nil {
		return creelengine.Idleness{}, err
	}
	idleness := creelengine.Idleness{NoTurn: probe.NoTurn, TurnEndedAt: probe.TurnEndedAt}
	if probe.Idle {
		idleness.Idle = true
		return idleness, nil
	}
	switch {
	case probe.TooShort:
		idleness.Stall = creelengine.StallTooShort
	case probe.Draft:
		idleness.Stall = creelengine.StallDraft
	case probe.NoInputBox:
		idleness.Stall = creelengine.StallNoInputBox
	}
	return idleness, nil
}

// Paused reports whether a pause covers the strand.
// A prime strand is covered by a hub entry only, a pair strand by a hub entry or its own.
func (d *hubDelivery) Paused(strand creelengine.Strand) (bool, error) {
	location, err := lymcwd.ResolveWorktree(strand.Worktree)
	if err != nil {
		return false, fmt.Errorf("creel: resolve worktree %s: %w", strand.Worktree, err)
	}
	geometry, err := hubgeom.PauseGeometry(location)
	if err != nil {
		return false, err
	}
	coverage, err := pauserecord.ReadCoverage(geometry.RecordPath, strand.Slug, time.Now())
	if err != nil {
		return false, fmt.Errorf("creel: read the pause record %s: %w", geometry.RecordPath, err)
	}
	return coverage.Covered, nil
}

// ClaimPause records the strand in the live pause entry that covers it, under the record lock.
// The prime's orch strand is recorded as the orch session, which its watcher finds owned,
// so the watcher sends no interrupt of its own and still posts the resume line;
// any other strand is recorded by name, guid and slug.
// The claim's StillLive re-reads the record and reports whether the owning entry is still live.
func (d *hubDelivery) ClaimPause(strand creelengine.Strand) (creelengine.PauseClaim, error) {
	location, err := lymcwd.ResolveWorktree(strand.Worktree)
	if err != nil {
		return creelengine.PauseClaim{}, fmt.Errorf("creel: resolve worktree %s: %w", strand.Worktree, err)
	}
	geometry, err := hubgeom.PauseGeometry(location)
	if err != nil {
		return creelengine.PauseClaim{}, err
	}
	session := pauserecord.Session{Strand: strand.Name, GUID: strand.GUID, Slug: strand.Slug}
	if parsed, parseErr := agentname.Parse(strand.Name); parseErr == nil && strand.Slug == "" && agentname.MatchesRole(parsed.Role, agentname.RoleOrch) {
		session = pauserecord.Session{GUID: strand.GUID, Orch: true}
	}
	entry, covered, err := pauserecord.ClaimSession(geometry.RecordPath, strand.Slug, session, time.Now())
	if err != nil {
		return creelengine.PauseClaim{}, fmt.Errorf("creel: claim %s into the pause record %s: %w", strand.Name, geometry.RecordPath, err)
	}
	if !covered {
		return creelengine.PauseClaim{}, nil
	}
	stillLive := func() (bool, error) {
		record, err := pauserecord.Read(geometry.RecordPath)
		if err != nil {
			return false, err
		}
		for _, live := range record.Live {
			if live.Scope == entry.Scope && live.PausedAt.Equal(entry.PausedAt) {
				return true, nil
			}
		}
		return false, nil
	}
	return creelengine.PauseClaim{Covered: true, StillLive: stillLive}, nil
}

// Send types one line into the strand's pane and confirms it landed.
func (d *hubDelivery) Send(strand creelengine.Strand, text string) error {
	ops, err := d.opsFor(strand)
	if err != nil {
		return err
	}
	return mapDeliveryError(ops.Send(strand.GUID, text))
}

// Command runs one command of creel's closed set in the strand's session and confirms it landed.
func (d *hubDelivery) Command(strand creelengine.Strand, command creelengine.Command) error {
	ops, err := d.opsFor(strand)
	if err != nil {
		return err
	}
	return mapDeliveryError(ops.RunCommand(strand.GUID, command))
}

// Interrupt sends the guarded interrupt to the strand's running turn.
func (d *hubDelivery) Interrupt(strand creelengine.Strand) error {
	ops, err := d.opsFor(strand)
	if err != nil {
		return err
	}
	return mapDeliveryError(ops.Interrupt(strand.GUID))
}

// mapDeliveryError maps shuttle's send and interrupt sentinels onto creel's, and passes any other error through.
// A send refused because a pause covers the session maps onto creelengine.ErrBusy,
// so the delivery worker requeues the inject and types it after the resume.
// A send that failed after the paste maps onto creelengine.ErrNotLanded instead.
// Its text sits in the operator's draft or among foreign text in the input box.
// Requeueing such an inject would type it again, whereas ErrBusy means nothing was typed.
// A command the provider took as a prompt passes through as a failed send:
// it never ran, so creel requeues it and types it again once the session is idle.
func mapDeliveryError(err error) error {
	switch {
	case errors.Is(err, shuttleengine.ErrSentTextInDraft), errors.Is(err, shuttleengine.ErrForeignBoxText):
		return creelengine.ErrNotLanded
	case errors.Is(err, shuttleengine.ErrSessionBusy), errors.Is(err, shuttleengine.ErrPaused):
		return creelengine.ErrBusy
	case errors.Is(err, shuttleengine.ErrSubmissionNotLanded):
		return creelengine.ErrNotLanded
	case errors.Is(err, shuttleengine.ErrNoRunningTurn):
		return creelengine.ErrNoRunningTurn
	case errors.Is(err, shuttleengine.ErrInterruptClearFailed):
		return fmt.Errorf("%w: %s", creelengine.ErrClearFailed, err)
	default:
		return err
	}
}
