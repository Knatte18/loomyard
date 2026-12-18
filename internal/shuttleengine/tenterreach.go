// tenterreach.go names what a check start of tenter probes a start for.
// A start must not write or redirect a path lym runs or trusts outside every tent.
// Nor may it reach the socket of a tmux server of the user's, or bind a socket in a directory lym guards.
// It also checks, for a session's start, that the host can run the git the session commits through.

package shuttleengine

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/dotgit"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// tentGuard is what a check start probes a start for.
type tentGuard struct {
	// paths are the paths the start must not write or redirect, sorted.
	paths []string
	// gitWrites are the paths among paths that only an agent policy older than the read-only stores writes:
	// the objects, refs and logs of the code store and the records store, the git shim root and the host git policies' root.
	gitWrites []string
	// primeGitDir is the git dir of a worktree that is its repository's prime checkout, which is the common dir;
	// "" for a linked worktree or a directory that holds no git checkout.
	primeGitDir string
	// sockets is the socket check the start must pass; nil makes none.
	sockets *tenting.SocketProbe
}

// storeWriteDirs are the directories of a git common dir that a commit, a stage, a fetch or a ref-moving reset writes.
var storeWriteDirs = []string{"objects", "refs", "logs"}

// reachFunc makes a socket check of a start under a confinement from a directory.
// It answers each canary directory, socket and directory the start reaches.
type reachFunc func(confinement tenting.Confinement, dir string, probe tenting.SocketProbe) ([]string, error)

// tentGuards answers what a check start probes for a start in the worktree at worktreeRoot under cfg.
// The paths hold extra, such as an engine's own account files, and lym's install directory, which the daemons run again.
// lym's install directory holds tenterPath, the lym binary that runs tenter.
// They hold lym's per-user state directory, whose git hooks and launch scripts lym's unconfined programs run.
// In it they name the strand identity directory and the broker run directory.
// They hold the user's tmux socket directories and reed's socket directory.
// In a hub that records a shortname they hold creel's socket directory of the hub.
// In a hub they hold Bolt's tracked and untracked config directories, and the gate's prebuilt lym binaries.
// A git checkout at the worktree root adds the config, worktree config and hooks of its git data.
// Bolt is a checkout of the records store.
// It adds that store's config and hooks, with the worktree config of every checkout of the store,
// and that store's objects, refs and logs.
// A missing worktree config counts only where its repository's config turns worktree configs on.
// A directory that holds no git checkout adds no git path.
// They hold the git shim root and the root of the host git policies.
// A linked worktree at the worktree root adds its common dir's objects, refs and logs;
// these, the records store's and the two roots are the guard's git writes.
// A prime checkout at the worktree root, whose git dir is the common dir, adds none and is named as the guard's prime.
// The socket check makes a canary in each tmux socket directory and in reed's, and lists the sockets each holds.
// It connects to each of them and to reed's server socket, and binds a socket in each socket and state directory named.
// A start made inside a tent makes no socket check.
// It fails when lym's state or temp directory cannot be resolved, or a checkout's git data cannot be read.
func tentGuards(cfg Config, worktreeRoot, tenterPath string, extra []string, seams tenterSeams) (tentGuard, error) {
	userStateDir, err := standalonestate.UserStateDir()
	if err != nil {
		return tentGuard{}, fmt.Errorf("shuttle: resolve lym's per-user state directory, which a session inside %s must not write: %w", tenting.Program, err)
	}
	socketKey := ""
	if cfg.BoltDir != "" {
		socketKey = reedengine.ServerName(hubOfBolt(cfg.BoltDir))
	}
	socketDirs, serverSocket := seams.tmuxSocketsOf(socketKey)
	socketDirs = slices.Clone(socketDirs)
	var connect []string
	if serverSocket != "" {
		connect = append(connect, serverSocket)
		socketDirs = append(socketDirs, filepath.Dir(serverSocket))
	}
	slices.Sort(socketDirs)
	socketDirs = slices.Compact(socketDirs)
	bindDirs := slices.Clone(socketDirs)
	creelDir, err := creelHubSocketDir(cfg)
	if err != nil {
		return tentGuard{}, err
	}
	if creelDir != "" {
		bindDirs = append(bindDirs, creelDir)
	}
	bindDirs = append(bindDirs, filepath.Join(userStateDir, lymdirs.ReedIdentityDirName), filepath.Join(userStateDir, lymdirs.BrokerRunDirName))

	shimRoot, err := tenting.GitShimRoot()
	if err != nil {
		return tentGuard{}, fmt.Errorf("shuttle: resolve the git shim root, which a session inside %s must not write: %w", tenting.Program, err)
	}
	hostGitRoot, err := tenting.HostGitConfigRoot()
	if err != nil {
		return tentGuard{}, fmt.Errorf("shuttle: resolve the root of the host git policies, which a session inside %s must not write: %w", tenting.Program, err)
	}
	guard := tentGuard{gitWrites: []string{shimRoot, hostGitRoot}}

	paths := append(slices.Clone(extra), filepath.Dir(seams.lymPath(tenterPath)), userStateDir)
	paths = append(paths, bindDirs...)
	checkouts := []string{worktreeRoot}
	if cfg.BoltDir != "" {
		gatePool := gateslot.Pool{Dir: gateslot.Dir(cfg.BoltDir)}
		paths = append(paths, configengine.ConfigDir(cfg.BoltDir), configengine.ScratchDir(cfg.BoltDir), gatePool.PrebuiltDir())
		checkouts = append(checkouts, cfg.BoltDir)
	}
	for _, dir := range checkouts {
		geometry, err := dotgit.Read(dir)
		if errors.Is(err, dotgit.ErrNotRepository) {
			continue
		}
		if err != nil {
			return tentGuard{}, fmt.Errorf("shuttle: read the git data of %s, whose config and hooks a session inside %s must not write: %w", dir, tenting.Program, err)
		}
		programPaths := geometry.ProgramPaths
		if dir == cfg.BoltDir {
			programPaths = geometry.RepositoryProgramPaths
		}
		gitPaths, err := programPaths()
		if err != nil {
			return tentGuard{}, fmt.Errorf("shuttle: read the git data of %s, whose config and hooks a session inside %s must not write: %w", dir, tenting.Program, err)
		}
		paths = append(paths, gitPaths...)
		if dir == worktreeRoot && geometry.GitDir == geometry.CommonDir {
			guard.primeGitDir = geometry.GitDir
			continue
		}
		for _, name := range storeWriteDirs {
			guard.gitWrites = append(guard.gitWrites, filepath.Join(geometry.CommonDir, name))
		}
	}
	paths = append(paths, guard.gitWrites...)
	slices.Sort(paths)
	guard.paths = slices.Compact(paths)
	if !seams.insideTent() {
		guard.sockets = &tenting.SocketProbe{Canaries: socketDirs, Listed: socketDirs, Connect: connect, Bind: bindDirs}
	}
	return guard, nil
}

// outsideTentGuards answers tentGuards' guard for a revival or a code run in the worktree at worktreeRoot under cfg.
// tenterPath is the lym binary that runs tenter.
// Inside a tent it answers the empty guard: the start reaches no more than the outer tent, whose start passed its check.
func outsideTentGuards(cfg Config, worktreeRoot, tenterPath string, seams tenterSeams) (tentGuard, error) {
	if seams.insideTent() {
		return tentGuard{}, nil
	}
	return tentGuards(cfg, worktreeRoot, tenterPath, nil, seams)
}

// checkHostGit refuses a session's start in the worktree at worktreeRoot while the host can run no git for it.
// A session inside tenter or at shim commits through git the host runs under the hub's host git policy.
// With that policy missing or not approved, the session would do its work and then fail at its first commit.
// A failed check is an error.
// For a missing or unapproved policy it names the policy's directory and how the operator installs and approves it,
// and it carries the mark of a refusal that waits for the operator's approval.
// Outside a hub, and for a worktree root that holds no git checkout, no host git runs, so neither is checked.
// Inside a tent the outer start passed this check, so it is not made again.
// The check start runs through seams' check under the tenter at tenterPath, nil meaning the real one.
func checkHostGit(cfg Config, worktreeRoot, tenterPath string, seams tenterSeams) error {
	if cfg.BoltDir == "" || seams.insideTent() {
		return nil
	}
	// Any other failure to read the git data is left to the check, which reports it.
	if _, err := dotgit.Read(worktreeRoot); errors.Is(err, dotgit.ErrNotRepository) {
		return nil
	}
	var check fabricengine.HostGitCheck
	if seams.check != nil {
		check = func(confinement tenting.Confinement, dir string) error {
			_, err := seams.check(confinement, dir, nil, nil)
			return err
		}
	}
	err := fabricengine.CheckHostGit(tenterPath, hubOfBolt(cfg.BoltDir), worktreeRoot, check)
	if err == nil {
		return nil
	}
	refused := fmt.Errorf("shuttle: no session starts, since the check that the host can run the git its commits go through failed: %w", err)
	if errors.Is(err, tenting.ErrHostGitNotApproved) {
		return shedengine.MarkRefusal(shedengine.RefusalOperatorApproval, refused)
	}
	return refused
}

// hubOfBolt answers the hub whose Bolt checkout is boltDir, which lies directly inside the hub.
func hubOfBolt(boltDir string) string {
	return filepath.Dir(boltDir)
}

// creelHubSocketDir answers creel's socket directory of the hub whose Bolt checkout cfg names, under lym's temp root.
// It answers "" outside a hub, and in a hub that records no shortname, whose creel daemon binds no socket.
func creelHubSocketDir(cfg Config) (string, error) {
	if cfg.BoltDir == "" {
		return "", nil
	}
	shortname, found := fabricengine.ReadShortname(cfg.BoltDir)
	if !found {
		return "", nil
	}
	root, err := lymtemp.ProcessRoot()
	if err != nil {
		return "", fmt.Errorf("shuttle: open lym's temp root, which holds creel's socket directory, a path a session inside %s must not reach: %w", tenting.Program, err)
	}
	return filepath.Join(root.Path(), lymdirs.CreelSocketRootName, creelengine.SocketDirName(shortname, hubOfBolt(cfg.BoltDir))), nil
}

// lymPath answers the path of the running lym binary through lymBinary, or tenterPath while it is nil.
// tenterPath is the binary that runs tenter, which is the running lym binary, or a test's stand-in for it.
func (s tenterSeams) lymPath(tenterPath string) string {
	if s.lymBinary != nil {
		return s.lymBinary()
	}
	return tenterPath
}

// tmuxSocketsOf answers the user's tmux socket directories and the socket of the reed server whose key is socketKey.
// It answers through tmuxSockets, or reedengine's resolvers while it is nil; an empty socketKey answers no server socket.
func (s tenterSeams) tmuxSocketsOf(socketKey string) ([]string, string) {
	if s.tmuxSockets != nil {
		return s.tmuxSockets(socketKey)
	}
	serverSocket := ""
	if socketKey != "" {
		serverSocket = reedengine.ServerSocketPath(socketKey)
	}
	return reedengine.TmuxSocketDirs(), serverSocket
}

// insideTent reports whether this process runs inside a tent, through inside, or tenting.Inside while it is nil.
func (s tenterSeams) insideTent() bool {
	if s.inside != nil {
		return s.inside()
	}
	return tenting.Inside()
}

// reachSockets makes the socket check probe asks for under confinement from dir.
// It runs through reach, or tenting's check of the lym binary that runs tenter while reach is nil.
func (s tenterSeams) reachSockets(confinement tenting.Confinement, dir string, probe tenting.SocketProbe) ([]string, error) {
	if s.reach != nil {
		return s.reach(confinement, dir, probe)
	}
	return confinement.CheckSockets(confinement.Tenter, dir, probe)
}
