// supervisor.go holds the supervisor's verb handling, its boot step and the daily refresh of the creel times.
// It also holds the supervisor's handle on the launcher.
// The launcher is the one process every area process descends from.

package areaengine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Knatte18/tenter/tenter"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
)

// The lym commands the supervisor has the launcher run.
const (
	areaCommand        = "area"
	execCommand        = "exec"
	bootSessionCommand = "boot-session"
	supervisorFlag     = "--supervisor"
	beamCommand        = "beam"
	startCommand       = "start"
	allFlag            = "--all"
)

// beamStartWayForward is the way past a beam start the supervisor refuses.
const beamStartWayForward = "way forward: run `lym beam start [slug] [--all]` from a host shell or a pane of the hub's server"

// tmuxSocketDirPrefix opens the name of the directory under the area root that holds the hub's tmux socket.
// The name ends with the user's id, as tmux names it.
const tmuxSocketDirPrefix = "tmux-"

// The timing of the supervisor's work.
const (
	// refreshEvery is how long the creel directories' times stand before the supervisor sets them again.
	// It is far below the age at which a temp cleanup removes a directory.
	refreshEvery = 24 * time.Hour
	// refreshCheckEvery is how often the supervisor asks whether a refresh is due.
	refreshCheckEvery = time.Hour
	// launcherCallTimeout bounds one request to the launcher and its answer, a request that waits for its process included.
	launcherCallTimeout = 2 * time.Minute
)

// worktreeWayForward is the way past a worktree the supervisor refuses to boot a session for.
const worktreeWayForward = "way forward: run it from a worktree directly under the hub root"

// SuperviseConfig carries what `lym area supervise` resolves before it runs the supervisor.
type SuperviseConfig struct {
	// HubRoot is the hub's canonical root directory.
	HubRoot string
	// HubKey is the key the hub's area is named by.
	HubKey string
	// StateDir is the area state directory, which holds the supervisor record and its socket.
	StateDir string
	// AreaRoot is the area's temp root, under which the hub's tmux socket sits.
	AreaRoot string
	// Rules is lym's whole grant list for the area, which the launcher and every attach client restrict themselves to.
	Rules []tenter.Rule
	// Env is the area's environment, which the launcher and every process it starts hold.
	Env []string
	// Tmux is the absolute path of the tmux binary, taken from the area file or from PATH and never from hub config.
	Tmux string
	// LymBinary is the path of the lym binary the supervisor runs as the launcher and the launcher runs for a session.
	LymBinary string
	// CreelRoot is the directory under the host temp root that holds one creel socket directory per hub.
	CreelRoot string
	// HubCreelDir is the hub's own creel socket directory under CreelRoot.
	HubCreelDir string
	// Now is the clock the daily refresh reads.
	Now func() time.Time
	// RelayArgv is the command that runs the hub's Slack relay outside the area, without the flag naming the prime.
	RelayArgv []string
	// RelayStatus answers the encoded status of the hub's relay and of the machine's presence, holding no token.
	RelayStatus func() (string, error)
	// SetPresence stores presence as the machine's, and reports whether the stored value changed.
	SetPresence func(presence string) (bool, error)
	// RelayConfigured fails when the machine or the hub lacks what the relay needs, naming the way forward.
	RelayConfigured func() error
	// OpenWindow opens a host terminal window titled title, attached to the worktree named name, and its placement child.
	// It starts them without waiting on them, since the supervisor's reaping collects them.
	OpenWindow func(name, title string) error
	// Hibernate hibernates the machine, and returns once the hibernate is queued.
	Hibernate func() error
}

// supervisor is the state of one running supervisor.
type supervisor struct {
	cfg      SuperviseConfig
	launcher *Launcher
	// launcherPID is the launcher's process id.
	launcherPID int
	// bootMu serialises boots, so two callers never start the server twice.
	bootMu sync.Mutex
	// recordMu serialises the reads and rewrites of the supervisor record.
	recordMu sync.Mutex
	// childWaits is held for reading while the supervisor runs a child it waits on itself.
	// It is held for writing while the supervisor reaps, so the reaping never takes such a child's exit status.
	childWaits sync.RWMutex
	// refreshMu guards lastRefresh.
	refreshMu   sync.Mutex
	lastRefresh time.Time
	// serving ends when the supervisor stops serving, which ends every wait a verb holds open.
	serving context.Context
	// attachMu guards attachments.
	attachMu sync.Mutex
	// attachments holds the attach clients by process id.
	attachments map[int]*attachment
	// relayMu guards relay, and serialises the starts and stops of it.
	relayMu sync.Mutex
	// relay is the Slack relay the supervisor started, nil when it holds none.
	relay *relayChild
	// beamStartsMu guards beamStarts, and serialises the starts of a beam start.
	beamStartsMu sync.Mutex
	// beamStarts holds the latest beam start by worktree name.
	beamStarts map[string]startedProcess
	// beamStartRuns counts the beam starts this supervisor has begun, and numbers each one's output file.
	beamStartRuns uint64
}

// relayChild is the Slack relay the supervisor runs as its child.
type relayChild struct {
	pid int
	// pidfd names the process for its signals and for the question whether it has exited.
	pidfd int
}

// handle answers one request the supervisor serves, and refuses a verb it does not know.
func (s *supervisor) handle(peer Peer, req Request) Answer {
	switch req.Verb {
	case VerbBoot:
		return s.boot(peer, req)
	case VerbAttachScope:
		return s.attachScope(peer, req)
	case VerbCapMemory:
		return s.capMemory(peer, req)
	case VerbKillScope:
		return s.killScope(peer, req)
	case VerbSlackRelay:
		return s.slackRelay(peer, req)
	case VerbWindow:
		return s.window(peer, req)
	case VerbHibernate:
		return s.hibernate(peer, req)
	case VerbDeploy:
		return s.recordDeploy(peer, req)
	case VerbBeamStart:
		return s.beamStart(peer, req)
	default:
		return refusal(fmt.Sprintf("area: this supervisor does not serve the verb %q; %s, so the supervisor runs the installed binary",
			req.Verb, restartWayForward))
	}
}

// boot brings up the area's tmux server when none answers, and a worktree's session when the request names one.
// It starts nothing for a server that answers, and starts no process itself: the launcher starts them all.
// A worktree must have the hub root as its canonical parent.
// A caller inside the area can so only restart the server and boot a session of a worktree directly under the hub root.
// A refusal names the way forward.
func (s *supervisor) boot(_ Peer, req Request) Answer {
	var worktree, relative string
	if req.Worktree != "" {
		var err error
		worktree, relative, err = worktreeUnderHub(s.cfg.HubRoot, req.Worktree)
		if err != nil {
			return refusal(err.Error())
		}
	}
	s.bootMu.Lock()
	defer s.bootMu.Unlock()
	if err := s.ensureServer(); err != nil {
		return refusal(err.Error())
	}
	if worktree == "" {
		return Answer{OK: true}
	}
	_, err := s.launcher.Start(StartRequest{
		Argv: []string{s.cfg.LymBinary, areaCommand, bootSessionCommand, worktree},
		Dir:  relative,
		Wait: true,
	})
	if err != nil {
		return refusal(err.Error())
	}
	return Answer{OK: true}
}

// beamStart has the launcher start `lym beam start` in the worktree req names, with no wait on it, and answers its pid.
// The worktree's canonical parent must be the hub root.
// The start's standard output goes to an output file of its own.
// The answer carries that file's path under the hub root, for a caller to read once the pid has ended.
// The launcher is held only for the start, so a long bring-up holds back no other request.
// A refusal names the way forward.
func (s *supervisor) beamStart(_ Peer, req Request) Answer {
	_, name, err := worktreeUnderHub(s.cfg.HubRoot, req.Worktree)
	if err != nil {
		return refusal(err.Error())
	}
	argv, err := beamStartArgv(s.cfg.LymBinary, req)
	if err != nil {
		return refusal(err.Error())
	}
	s.beamStartsMu.Lock()
	defer s.beamStartsMu.Unlock()
	if last, ok := s.beamStarts[name]; ok && last.isRunning() {
		return refusal(fmt.Sprintf("area: a beam start is already running in the worktree %s; "+
			"way forward: wait for the running `lym beam start` to end, then run it again", name))
	}
	s.beamStartRuns++
	// The output file lies under the hub root, so it always has a relative form.
	output, _ := filepath.Rel(s.cfg.HubRoot, BeamStartOutput(s.cfg.HubRoot, name, s.beamStartRuns))
	pid, err := s.launcher.Start(StartRequest{Argv: argv, Dir: name, Output: output})
	if err != nil {
		return refusal(err.Error())
	}
	if s.beamStarts == nil {
		s.beamStarts = map[string]startedProcess{}
	}
	started, _ := proc.StartTime(pid)
	s.beamStarts[name] = startedProcess{pid: pid, started: started}
	return Answer{OK: true, PID: pid, Output: output}
}

// startedProcess names a process by its pid and start time, so a recycled pid is no match.
type startedProcess struct {
	pid     int
	started string
}

// isRunning reports whether the process is still running, with the start time it was recorded with.
func (p startedProcess) isRunning() bool {
	if !proc.IsRunning(p.pid) {
		return false
	}
	now, ok := proc.StartTime(p.pid)
	return ok && now == p.started
}

// beamStartArgv answers the command line of the beam start req asks for, with lymBinary as its program.
// The start names the slug req names, or every beam this machine owns for the action BeamStartAll.
// With neither it starts the beam of the worktree it runs in.
// It refuses any other action, a slug together with an action, and a slug that would read as a flag.
func beamStartArgv(lymBinary string, req Request) ([]string, error) {
	argv := []string{lymBinary, beamCommand, startCommand}
	switch {
	case req.Action == BeamStartAll && req.Argument == "":
		return append(argv, allFlag), nil
	case req.Action != "":
		return nil, fmt.Errorf("area: a beam start takes no action but %q, and that one with no slug, not %q with the slug %q; %s",
			BeamStartAll, req.Action, req.Argument, beamStartWayForward)
	case strings.HasPrefix(req.Argument, "-"):
		return nil, fmt.Errorf("area: the beam slug %q opens with a dash; %s", req.Argument, beamStartWayForward)
	case req.Argument != "":
		return append(argv, req.Argument), nil
	}
	return argv, nil
}

// ensureServer has the launcher start the tmux server unless one answers on the hub's socket under the area root.
// The server's socket lands under the area root because the area's environment sets TMUX_TMPDIR to it.
// The server starts with no config file, stays up with no session, and copies no variable into a session.
func (s *supervisor) ensureServer() error {
	if s.serverAnswers() {
		return nil
	}
	_, err := s.launcher.Start(StartRequest{
		Argv: []string{
			s.cfg.Tmux, "-f", os.DevNull, "-L", s.cfg.HubKey, "start-server",
			";", "set-option", "-g", "exit-empty", "off",
			";", "set-option", "-g", "update-environment", "",
		},
		Dir:  ".",
		Wait: true,
	})
	if err != nil {
		return fmt.Errorf("area: start the tmux server: %w", err)
	}
	return nil
}

// serverAnswers reports whether a tmux server accepts a connection on the hub's socket under the area root.
func (s *supervisor) serverAnswers() bool {
	conn, err := s.dialServer()
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// dialServer connects to the hub's tmux socket under the area root.
func (s *supervisor) dialServer() (*net.UnixConn, error) {
	return DialBeneath(s.cfg.AreaRoot, filepath.Join(tmuxSocketDirName(), s.cfg.HubKey))
}

// tmuxSocketDirName is the name of the directory under the area root that holds the hub's tmux socket.
func tmuxSocketDirName() string {
	return fmt.Sprintf("%s%d", tmuxSocketDirPrefix, os.Getuid())
}

// runOwnChild calls run, which may start a process and wait on it, while the supervisor reaps nothing.
func (s *supervisor) runOwnChild(run func()) {
	s.childWaits.RLock()
	defer s.childWaits.RUnlock()
	run()
}

// worktreeUnderHub resolves worktree and answers its canonical path and its name under the hub root.
// It refuses a path that is not absolute, that does not resolve, or whose canonical parent is not hubRoot.
func worktreeUnderHub(hubRoot, worktree string) (canonical, name string, err error) {
	if !filepath.IsAbs(worktree) {
		return "", "", fmt.Errorf("area: the worktree %q is not an absolute path; %s", worktree, worktreeWayForward)
	}
	canonical, err = filepath.EvalSymlinks(worktree)
	if err != nil {
		return "", "", fmt.Errorf("area: the worktree %s does not resolve: %w; %s", worktree, err, worktreeWayForward)
	}
	if filepath.Dir(canonical) != hubRoot {
		return "", "", fmt.Errorf("area: the worktree %s resolves to %s, whose parent is not the hub root %s; %s",
			worktree, canonical, hubRoot, worktreeWayForward)
	}
	return canonical, filepath.Base(canonical), nil
}

// refreshTimes sets the access and modification times of the creel root and the hub's creel directory to now.
// It does so once refreshEvery has passed since the last refresh.
// Neither directory is then old enough for a temp cleanup to remove it.
// A refresh that fails is tried again on the next call.
func (s *supervisor) refreshTimes(now time.Time) error {
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()
	if now.Sub(s.lastRefresh) < refreshEvery {
		return nil
	}
	var failures []error
	for _, dir := range []string{s.cfg.CreelRoot, s.cfg.HubCreelDir} {
		if err := os.Chtimes(dir, now, now); err != nil {
			failures = append(failures, err)
		}
	}
	if err := errors.Join(failures...); err != nil {
		return fmt.Errorf("area: refresh the times of the creel directories: %w", err)
	}
	s.lastRefresh = now
	return nil
}

// Launcher is the supervisor's handle on the launcher process, which starts every process of the area.
// Its requests and answers share one connection, so Start serialises them.
type Launcher struct {
	conn    *net.UnixConn
	decoder *json.Decoder
	mu      sync.Mutex
	exited  atomic.Bool
}

// newLauncher returns the handle on a launcher reached over conn.
func newLauncher(conn *net.UnixConn) *Launcher {
	return &Launcher{conn: conn, decoder: json.NewDecoder(conn)}
}

// Start asks the launcher to start the process req describes and answers its pid.
// A request that waits answers once the process has exited, and fails with the process's output when it failed.
// It fails when the launcher has exited, or gave no answer within launcherCallTimeout, naming the way forward.
func (l *Launcher) Start(req StartRequest) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.exited.Load() {
		return 0, fmt.Errorf("area: the launcher has exited; %s", restartWayForward)
	}
	if err := l.conn.SetDeadline(time.Now().Add(launcherCallTimeout)); err != nil {
		return 0, l.fail(err)
	}
	if err := json.NewEncoder(l.conn).Encode(req); err != nil {
		return 0, l.fail(err)
	}
	var answer StartAnswer
	if err := l.decoder.Decode(&answer); err != nil {
		return 0, l.fail(err)
	}
	if answer.Error != "" {
		return 0, fmt.Errorf("area: the launcher could not run %s: %s", req.Argv[0], answer.Error)
	}
	return answer.PID, nil
}

// fail marks the launcher unusable and returns the error.
// An answer that is late or lost leaves the stream out of step, so no later request is safe.
func (l *Launcher) fail(err error) error {
	l.markExited()
	return fmt.Errorf("area: the launcher gave no answer: %w; %s", err, restartWayForward)
}

// markExited makes every later Start refuse and ends a Start that waits on the launcher.
func (l *Launcher) markExited() {
	if l.exited.Swap(true) {
		return
	}
	logger.Info("area: the launcher is no longer reachable")
	_ = l.conn.Close()
}
