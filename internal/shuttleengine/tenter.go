// tenter.go starts every session a runner launches inside tenter, which the lym binary runs as its `lym tenter` verb.
// It refuses a launch, a code run or a revival whose tent could write a path lym runs or trusts outside every tent.
// It refuses one whose tent could reach a tmux server's socket of the user's, or bind a socket in a directory lym guards.
// It refuses a launch, a code run or a revival whose tent could read lym's or gh's credentials.
// It refuses one whose tent could write the code store's objects, refs or logs, and a session's start in the prime.
// It refuses a session's start from a git checkout in a hub whose host git policy is missing or not approved.
// It also resolves the tenter lym's own programs run a worktree's code inside.
// Every start creates the hub directories a policy names read-only before tenter reads the policy.
// Every start in a hub carries a label naming the hub, and the strand of a session's pane or the worktree of a code run.
// The shuttle config's tenting switch turns the sessions' tenter and the code's tenter on alike.
// At shim it starts neither: a session then starts outside tenter with lym's git shim alone.

package shuttleengine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// TentingKey is the shuttle.yaml key that switches starting LLM sessions, and the code lym runs for them, inside tenter.
const TentingKey = "tenting"

// sessionStartRefused names what a refused check start stops for a session launch.
const sessionStartRefused = "no session starts under it"

// codeRunRefused names what a refused check start stops for code lym runs in a worktree.
const codeRunRefused = "lym runs no code of the worktree under it"

// CodeRunConfinement returns the tenter that code an LLM may have written runs inside when lym's own program starts it.
// Such code runs in the worktree at worktreeRoot, as a gate's tier commands do.
// dirs names the records worktree paired with it, and anchorPath is the anchor whose run directory root holds its runs.
// The tenting switch is read through the config layers under dirs.
// With it off or at shim the zero Confinement comes back, and the code runs outside tenter.
// So it does in tenting state n/a, on a kernel that cannot enforce tenter's file grants, whatever the switch says.
// With it on the code reads the policy every session of the hub reads, in the Bolt checkout dirs names,
// and a check start of tenter from worktreeRoot comes first.
// Resolved outside every tent, the check refuses a tent that could write a path lym guards or reach a guarded socket.
// Resolved inside a tent it checks neither, since the code reaches no more than the outer tent.
// accounts reads the account the code runs on, nil when no engine keeps accounts.
// Code started from a session runs on the account that session runs on, whatever account variables it inherits.
// agentname.StrandNameEnv names that session's strand, and the reed state under anchorPath gives that strand's guid.
// The account is the one the strand's shuttle run launched on, or else the one its opened session launched on.
// Code started outside every session, or from one shuttle neither ran nor opened, takes a fresh launch's account.
// The code gets that account's variables inside tenter, beside those the accounts' engine gives every start.
// Resolved inside a tent, the code gets neither the account's config directory nor its variables:
// the policy's account grant then names an empty directory.
// That empty directory lasts as long as this process's own run directory under lym's temp root, which it waits in.
// With it on and no tenter to run, or a check start tenter refuses, it fails with the way forward;
// the code then does not run, and never runs outside tenter in its place.
// A switch that cannot be read fails the same way, as does an account the policy needs that does not resolve.
// A start tenter lets go on without some layers is logged at Warn.
// Without tenter's namespaces layer, tenter starts the program in a process group of its own,
// so a timeout or cancel that kills the caller's shell leaves that group running.
func CodeRunConfinement(dirs configengine.Dirs, worktreeRoot, anchorPath string, accounts TentAccountReader) (tenting.Confinement, error) {
	cfg, err := loadTentingConfig(dirs)
	if err != nil {
		return tenting.Confinement{}, err
	}
	sessionOwner := ""
	if cfg.TentingState() == TentingOn {
		sessionOwner, err = lymtemp.Dir()
		if err != nil {
			return tenting.Confinement{}, fmt.Errorf("shuttle: create this process's run directory, whose life bounds the directories the start of the worktree's code makes under lym's temp root: %w, so %s; way forward: fix what the error names", err, codeRunRefused)
		}
	}
	account := codeRunTentAccount(accounts, runDirRoot(cfg, anchorPath), anchorPath, os.Getenv(agentname.StrandNameEnv))
	return codeRunConfinement(cfg, worktreeRoot, sessionOwner, accounts, account, tenterSeams{})
}

// AgentConfinement returns the Confinement an agent of a hub, or code lym runs for it, starts in under tenterPath.
// tenterPath is the lym binary, which runs tenter.
// The agent works in the worktree at worktreeRoot, and recordsRoot is the records worktree beside it.
// It reads the policy in the hub's Bolt checkout at boltDir, with this machine's paths as its placeholders' values.
// In a hub it first creates, when absent, the directories under Bolt's never-tracked tree that a policy names read-only:
// the scratch config, the gate's prebuilt binaries and the farm listener's directory.
// tenter refuses a start whose read-only path is missing, so no such start fails on a hub that has not made one yet.
// account answers the account the start runs on: the config directory it runs on and its real login file.
// It is called only when the policy declares either; nil names no account.
// A start inside a tent takes an empty file in the real login file's place.
// sessionOwner is the absolute path whose life bounds the empty directory a start inside a tent takes for the account's:
// the temp root's sweep removes that directory once the path is gone.
// home answers the user's home directory, which holds the hub's agent cache; nil takes the process's own.
// The start's label names the hub and the worktree's directory, which in a task worktree is named by the run's slug.
// It fails when a directory cannot be created, or the policy or a placeholder's value cannot be resolved.
func AgentConfinement(tenterPath, boltDir, worktreeRoot, recordsRoot, sessionOwner string, account func() (tenting.Account, error), home func() (string, error)) (tenting.Confinement, error) {
	if boltDir != "" {
		gatePool := gateslot.Pool{Dir: gateslot.Dir(boltDir)}
		hubDirs := []struct {
			path string
			perm fs.FileMode
		}{
			{configengine.ScratchDir(boltDir), 0o755},
			{gatePool.PrebuiltDir(), 0o755},
			// The farm listener keeps its token digest and socket here, private to the user.
			{filepath.Join(boltDir, lymdirs.DotLymDirName, lymdirs.FarmDirName), 0o700},
		}
		for _, dir := range hubDirs {
			if err := os.MkdirAll(dir.path, dir.perm); err != nil {
				return tenting.Confinement{}, fmt.Errorf("shuttle: create %s, which a policy names read-only: %w; way forward: make %s writable for this user", dir.path, err, boltDir)
			}
		}
	}
	confinement, err := tenting.ForAgent(tenterPath, boltDir, worktreeRoot, recordsRoot, sessionOwner, account, home)
	if err != nil {
		return tenting.Confinement{}, err
	}
	confinement.Label = tenting.StartLabel(boltDir, filepath.Base(worktreeRoot))
	return confinement, nil
}

// loadTentingConfig loads the shuttle config under dirs for a read of the tenting switch.
// A config that does not load is an error with the way forward.
func loadTentingConfig(dirs configengine.Dirs) (Config, error) {
	cfg, err := LoadConfig(dirs, ConfigSpec().Name)
	if err != nil {
		return Config{}, TentingUnreadable(err)
	}
	return cfg, nil
}

// TentingUnreadable returns the error saying the tenting switch cannot be read, wrapping err, the config load's failure.
// The switch may be on in the hub's default layer however an upper layer fails,
// so a caller that gets this error starts nothing it would start inside tenter.
// The error ends with the way forward, fixing the config file err names, unless err names its own.
func TentingUnreadable(err error) error {
	wayForward := ""
	// Some config errors name their own step, which a second one would compete with.
	if !strings.Contains(err.Error(), "way forward:") {
		wayForward = "; way forward: fix the config file the error names"
	}
	return fmt.Errorf("shuttle: read %s: %w%s", keyName(TentingKey), err, wayForward)
}

// codeRunConfinement resolves CodeRunConfinement's answer from cfg: its switch, Bolt checkout and records worktree.
// The code runs on the account account names, nil for none, with the variables reader's engine gives every start.
// Inside a tent the empty directory it takes for the account's lasts as long as sessionOwner.
// Its PATH holds no git shim directory.
// seams replace how tenter is found, the kernel checked and a start checked; a nil field keeps the real one.
func codeRunConfinement(cfg Config, worktreeRoot, sessionOwner string, reader TentAccountReader, account func() (TentAccount, error), seams tenterSeams) (tenting.Confinement, error) {
	if seams.state(cfg.Tenting) != TentingOn {
		return tenting.Confinement{}, nil
	}
	tenterPath := seams.look()
	if tenterPath == "" {
		return tenting.Confinement{}, fmt.Errorf("shuttle: %s is on but %s, so lym runs no code of the worktree; way forward: run lym from its installed binary on Linux, or turn %s off", keyName(TentingKey), tenting.Absence(), keyName(TentingKey))
	}
	if seams.insideTent() {
		account = withoutAccountVariables(account)
	}
	confinement, err := tentConfinement(tenterPath, cfg, worktreeRoot, sessionOwner, reader, account, codeRunPath(seams), seams.userHome)
	if err != nil {
		return tenting.Confinement{}, markOperatorStep(fmt.Errorf("shuttle: resolve the tenter a worktree's code runs in: %w", err))
	}
	guard, err := outsideTentGuards(cfg, worktreeRoot, tenterPath, seams)
	if err != nil {
		return tenting.Confinement{}, err
	}
	// Only a session refuses the prime: code lym runs there, such as a gate's tier commands, starts no session.
	guard.primeGitDir = ""
	report, err := checkStart(confinement, worktreeRoot, guard, seams, codeRunRefused)
	if err != nil {
		return tenting.Confinement{}, err
	}
	if report.NotEnforced != "" {
		logger.Warn("shuttle: a worktree's code runs under "+tenting.Program+", which does not enforce: "+report.NotEnforced, "worktree", worktreeRoot, "layers", report.NotEnforced)
	}
	return confinement, nil
}

// checkStart makes a check start of tenter under confinement from dir through seams' check, nil meaning the real one.
// The start probes guard's paths from inside, and its report names each of them it could write or redirect.
// It also probes lym's credential directory and everything under it for reading.
// It probes each token file an older lym left in lym's config directory, and gh's hosts file, the same way.
// Resolving the credential directory first moves those token files into it.
// With guard's socket check set, a second start then probes which sockets the start reaches through seams' reach.
// A start tenter refuses is an error matching tenting.ErrRefused that names the way forward its refusal calls for;
// stopped names what the refusal stops.
// A socket probe that fails inside tenter, the first start having passed, is an error matching it too.
// That error names no approval: its way forward is to fix what the wrapped tenter output names.
// A start whose tent could read a credential path is an error naming each such path and its way forward.
// So is one whose tent could write or redirect a guarded path, or reach a socket the socket check names.
// A guard's git write the tent could write names the shipped agent policy and its approval as the way forward,
// and a report of the error where the approved policy already is the shipped one.
// A guard that names a prime is refused whatever the probes find, naming the host shell or the switch off.
// A failed check start of such a guard names that way forward too, in place of the approval.
// A check its time limit ended is an error matching tenting.ErrCheckTimedOut;
// its way forward is a start once the machine is less busy.
// So is one whose tent could read the npm config of a Node install under the user's home.
// A readable credential is refused ahead of such a config.
// A check that cannot start tenter, or cannot resolve the credential paths or the user's home, is an error too.
func checkStart(confinement tenting.Confinement, dir string, guard tentGuard, seams tenterSeams, stopped string) (tenting.Check, error) {
	check := seams.check
	if check == nil {
		check = tenting.Confinement.Check
	}
	credentials, err := resolveTentCredentials()
	if err != nil {
		return tenting.Check{}, err
	}
	home, err := seams.userHome()
	if err != nil {
		return tenting.Check{}, fmt.Errorf("shuttle: find the user's home, whose Node installs' npm config no tent may read: %w; way forward: set HOME to the user's home directory", err)
	}
	nodeConfigs := tenting.NodeConfigFiles(home)
	report, err := check(confinement, dir, guard.paths, append(credentials.paths(), nodeConfigs...))
	// A start in the prime names the prime's way forward however the check ends, since that way clears it on every host.
	if err != nil && guard.primeGitDir != "" {
		return tenting.Check{}, fmt.Errorf("shuttle: %w; %s", err, primeRefusal(guard.primeGitDir, stopped))
	}
	if errors.Is(err, tenting.ErrRefused) {
		return tenting.Check{}, refusedStart(confinement, err, stopped)
	}
	if errors.Is(err, tenting.ErrCheckTimedOut) {
		return tenting.Check{}, fmt.Errorf("shuttle: check the tenter start: %w, so %s; way forward: start it again once the machine is less busy", err, stopped)
	}
	if err != nil {
		return tenting.Check{}, fmt.Errorf("shuttle: check the tenter start: %w; way forward: make the lym binary %s runnable", err, confinement.Tenter)
	}
	if guard.primeGitDir != "" {
		return tenting.Check{}, fmt.Errorf("shuttle: %s", primeRefusal(guard.primeGitDir, stopped))
	}
	var readableCredentials, readableNodeConfigs []string
	for _, path := range report.Readable {
		if slices.Contains(nodeConfigs, path) {
			readableNodeConfigs = append(readableNodeConfigs, path)
		} else {
			readableCredentials = append(readableCredentials, path)
		}
	}
	if len(readableCredentials) > 0 {
		return tenting.Check{}, credentials.refusal(confinement, readableCredentials, stopped)
	}
	if len(readableNodeConfigs) > 0 {
		return tenting.Check{}, nodeConfigRefusal(readableNodeConfigs, stopped)
	}
	writable := report.Writable
	gitWritable := slices.DeleteFunc(slices.Clone(writable), func(path string) bool { return !slices.Contains(guard.gitWrites, path) })
	if len(gitWritable) > 0 {
		return tenting.Check{}, fmt.Errorf("shuttle: the %s policy lets a start write %s, which only the host writes for a session inside %s, so %s; the shipped agent policy grants no such write, so the approved policy differs from it; way forward: %s; where the approved policy already is the shipped one, report this error with lym selfreport create from a host shell", tenting.Program, strings.Join(gitWritable, ", "), tenting.Program, stopped, confinement.OutdatedAgentPolicyWayForward())
	}
	if len(writable) > 0 {
		return tenting.Check{}, fmt.Errorf("shuttle: the %s policy lets a start write or redirect %s, or a file or directory beneath, which lym runs or trusts outside every tent, so %s; way forward: list each under read_only in %s, creating first any that does not exist, or narrow the grant that reaches it; a link in a directory the policy writes cannot be made read-only, so narrow the write grant over that directory, or replace the link with the file or directory it names and list that under read_only; then approve the policy with %s from your own terminal, outside tenter", tenting.Program, strings.Join(writable, ", "), stopped, confinement.GrantsFile(), confinement.ApproveLine())
	}
	if guard.sockets == nil {
		return report, nil
	}
	reached, err := seams.reachSockets(confinement, dir, *guard.sockets)
	if errors.Is(err, tenting.ErrRefused) {
		return tenting.Check{}, fmt.Errorf("shuttle: the socket probe inside %s failed: %w, so %s; way forward: fix what the tenter output above names, then start it again", tenting.Program, err, stopped)
	}
	if errors.Is(err, tenting.ErrCheckTimedOut) {
		return tenting.Check{}, fmt.Errorf("shuttle: check which sockets a start under %s reaches: %w, so %s; way forward: start it again once the machine is less busy", tenting.Program, err, stopped)
	}
	if err != nil {
		return tenting.Check{}, fmt.Errorf("shuttle: check which sockets a start under %s reaches: %w, so %s; way forward: fix what the error names, then start it again", tenting.Program, err, stopped)
	}
	if len(reached) > 0 {
		return tenting.Check{}, fmt.Errorf("shuttle: the %s policy lets a start connect to or bind a socket in %s, which reaches a tmux server or lym's guarded state outside every tent, so %s; way forward: narrow the grant in %s that reaches each, since a read-only grant does not stop a connect; then approve the policy with %s from your own terminal, outside tenter", tenting.Program, strings.Join(reached, ", "), stopped, confinement.GrantsFile(), confinement.ApproveLine())
	}
	return report, nil
}

// primeRefusal says why a session's start in the prime, whose git dir is gitDir, is refused, and the way forward.
// stopped names what the refusal stops.
func primeRefusal(gitDir, stopped string) string {
	return fmt.Sprintf("the git dir %s of this checkout is the code store's common dir, whose objects, refs and logs the %s policy's grant on a checkout's git dir writes, so %s; way forward: do the prime's work from a host shell, or turn %s off", gitDir, tenting.Program, stopped, keyName(TentingKey))
}

// nodeConfigRefusal answers the error that refuses a start whose tent can read each npm config file of readable.
// stopped names what the refusal stops.
// It carries the mark of a refusal that waits for the operator, who alone can clear it.
func nodeConfigRefusal(readable []string, stopped string) error {
	return shedengine.MarkRefusal(shedengine.RefusalOperatorApproval, fmt.Errorf("shuttle: the %s policy lets the tent read %s, and a Node install's npm config can hold a registry token, so %s; way forward: remove the file from a host shell, or turn %s off for the hub", tenting.Program, strings.Join(readable, ", "), stopped, keyName(TentingKey)))
}

// refusedStart returns the error of a check start tenter refused with err; stopped names what the refusal stops.
// The way forward depends on the refusal's text.
// For layers the grants file requires and the machine lacks, it names restoring them or turning tenting off.
// For a layer enforced at the approval and missing now, it names the same,
// and the approval for a copy that does not require every layer.
// Any other refusal names the approval, or fixing what tenter names.
// Every refusal carries the mark of one that waits for the operator, so the run it fails halts for the operator.
func refusedStart(confinement tenting.Confinement, err error, stopped string) error {
	required := tenting.LayerNames(tenting.RequiredLayerMissing(err.Error()))
	missing := tenting.MissingLayer(err.Error())
	turnOff := fmt.Sprintf("or turn %s off for the hub from a host shell", keyName(TentingKey))
	var wayForward string
	switch {
	case len(required) > 0:
		wayForward = fmt.Sprintf("restore %s on this machine, %s", strings.Join(required, ", "), turnOff)
	case missing != "":
		wayForward = fmt.Sprintf("restore %s on this machine, %s; for a copy that does not set required: true, you can instead review and approve it with %s from your own terminal, outside tenter, and it then starts; a copy that sets required: true, the shipped one included, does not start on a re-approval while the layer is missing", missing, turnOff, confinement.ApproveLine())
	default:
		wayForward = fmt.Sprintf("for a config not approved or a layer missing since its approval, review and approve it with %s from your own terminal, outside tenter; for any other refusal, fix what tenter names", confinement.ApproveLine())
	}
	return shedengine.MarkRefusal(shedengine.RefusalOperatorApproval, fmt.Errorf("shuttle: %w, so %s; way forward: %s", err, stopped, wayForward))
}

// markOperatorStep marks a confinement resolution error that only the operator clears,
// so the run it fails halts for the operator, and returns any other error unchanged.
func markOperatorStep(err error) error {
	if errors.Is(err, tenting.ErrNeedsOperator) {
		return shedengine.MarkRefusal(shedengine.RefusalOperatorApproval, err)
	}
	return err
}

// checkFunc makes a check start of tenter under a confinement from a directory.
// It probes guarded for writing and readGuarded for reading.
type checkFunc func(confinement tenting.Confinement, dir string, guarded, readGuarded []string) (tenting.Check, error)

// tenterSeams replaces how a runner finds the binary that runs tenter, checks a start in it and finds lym's own binary.
// It also replaces where the user's tmux sockets lie, the socket check and whether this process runs inside a tent.
// A nil field keeps the real one.
type tenterSeams struct {
	// find answers the path of the binary that runs tenter, "" for none.
	find func() string
	// check makes a check start of tenter under a confinement from a directory, probing the guarded paths.
	check checkFunc
	// lymBinary answers the path of the running lym binary, whose directory is lym's install directory.
	lymBinary func() string
	// tmuxSockets answers the user's tmux socket directories and the socket of the reed server whose key it is told;
	// an empty key answers no server socket.
	tmuxSockets func(socketKey string) ([]string, string)
	// reach makes a socket check of a start under a confinement from a directory.
	reach reachFunc
	// inside reports whether this process runs inside a tent.
	inside func() bool
	// path answers this process's PATH.
	path func() string
	// gitShimDir names the git shim directory of the lym binary at a path, whose script is in place.
	// The real one writes that script first for a start with the shim and no tenter.
	gitShimDir func(lymBinary string) (string, error)
	// kernel reports whether the kernel enforces tenter's file grants, which tenting state on needs.
	kernel func() bool
	// home answers the user's home directory, which holds the agent caches.
	home func() (string, error)
	// required makes a launch or revival that finds no lym binary at tenting on or shim an error instead of a warning.
	// The zero value keeps the warning and starts the session without tenter or the git shim.
	required bool
}

// tenterRequiredError is the refusal of a launch or revival that finds no lym binary to run it.
// Such a start must run inside tenter, or with the git shim.
// value is the switch's value, and what names what the refusal stops.
func tenterRequiredError(value TentingSwitch, what string) error {
	return fmt.Errorf("shuttle: %s is %s but %s, so %s; way forward: restart creel's daemon from a host shell once the running lym binary's path resolves, or turn %s off",
		keyName(TentingKey), value, tenting.Absence(), what, keyName(TentingKey))
}

// userHome answers the user's home directory through home, or the process's own while home is nil.
func (s tenterSeams) userHome() (string, error) {
	if s.home != nil {
		return s.home()
	}
	return os.UserHomeDir()
}

// look answers the path of the binary that runs tenter through find, or the running lym binary while find is nil;
// "" for none.
func (s tenterSeams) look() string {
	if s.find != nil {
		return s.find()
	}
	return tenting.Look()
}

// RevivalWrap returns the rewrite of a stored pane line that a resume or relaunch of the strand strandGUID replays.
// The line is of the worktree at worktreeRoot, whose panes start from paneDir, its anchor.
// dirs names the records worktree paired with it.
// accounts reads the account the revived session runs on, nil when no engine keeps accounts.
// That is the account the shuttle run of the strand launched on.
// The run is found among the run records of paneDir's run directory root.
// A strand of an opened session runs on the account that session launched on.
// A strand shuttle neither ran nor opened runs on the account a fresh launch takes now.
// Where the policy needs the account, a lookup that meets an unreadable record refuses.
// So does a run that names no account.
// A stored line lies where the session it starts can edit it, so a tenter wrap read from it is never trusted:
// a wrap it opens with is removed, and the line is wrapped again from the tenting switch and the hub's policy.
// filter drops from the line, once its wrap is removed, what the caller's current configuration no longer allows;
// a nil filter keeps the line.
// An empty line, or one that only exits the pane's shell, starts nothing and is replayed with no check start.
// The switch and the Bolt checkout holding the policy are read through the config layers under dirs at each call.
// While the switch is on, the whole line runs inside tenter, any steps after the session included;
// only a trailing exit of the pane's shell stays outside.
// A check start of tenter from paneDir comes first, and a start tenter lets go on without some layers is logged at Warn.
// Made outside every tent, it refuses a tent that could write a path lym guards or reach a guarded socket.
// The provider account's files a launch guards are not probed, since only the engine's launch names them.
// The shared account links the session's record names are put back first where its ended session ran inside tenter.
// While the switch is on, one that still does not name its target refuses the revival.
// The line runs without tenter and without the git shim, as a fresh launch's does, in four cases.
// They are the switch off, tenting state n/a, the switch on or at shim with no lym binary to run either,
// and a strand whose run record keeps its session outside tenter.
// At shim any other line runs outside tenter with lym's git shim first on its PATH.
// A line of the prime's checkout is the exception, and runs as with the switch off.
// A config that does not load, or a start tenter refuses, is an error with the way forward, and nothing is replayed.
// Made outside every tent from a git checkout in a hub, it is also refused for a host git policy missing or not approved.
// That error names the policy's directory and how the operator installs and approves it.
// The rewrite also answers whether the strand's pane must run in a scope of its own.
// That holds for a start inside tenter under a policy that now holds a `git_check` section, and for no other start.
// The revival also records in the strand's run record whether the session it starts runs inside tenter.
// A strand with no run record records it in its opened session's record, when it has one.
// A record that cannot be found is logged at Warn.
// A record that cannot be written is an error with the way forward when the session starts without tenter,
// so a stale tented mark never lets a tented sender's mail reach an unconfined session;
// when the session starts inside tenter it is logged at Warn and the revival goes on.
func RevivalWrap(dirs configengine.Dirs, worktreeRoot, paneDir string, filter func(line string) string, accounts TentAccountReader) func(strandGUID, line string) (string, bool, error) {
	return revivalWrapUnder(dirs, worktreeRoot, paneDir, filter, accounts, tenterSeams{})
}

// RevivalWrapRequiringTenter returns the rewrite of a stored pane line that RevivalWrap returns.
// A line that would run without tenter for want of a lym binary is an error instead, and nothing is replayed.
// The error names the way forward.
// With the switch off the line still runs without tenter.
func RevivalWrapRequiringTenter(dirs configengine.Dirs, worktreeRoot, paneDir string, filter func(line string) string, accounts TentAccountReader) func(strandGUID, line string) (string, bool, error) {
	return revivalWrapUnder(dirs, worktreeRoot, paneDir, filter, accounts, tenterSeams{required: true})
}

// revivalWrapUnder is the one body of RevivalWrap and RevivalWrapRequiringTenter, which differ only in seams.
func revivalWrapUnder(dirs configengine.Dirs, worktreeRoot, paneDir string, filter func(line string) string, accounts TentAccountReader, seams tenterSeams) func(strandGUID, line string) (string, bool, error) {
	return func(strandGUID, line string) (string, bool, error) {
		cfg, err := loadTentingConfig(dirs)
		if err != nil {
			return "", false, err
		}
		runRoot := runDirRoot(cfg, paneDir)
		account := revivalTentAccount(accounts, runRoot, paneDir, strandGUID)
		return reviveRecordingTented(shell.ForGOOS(), cfg, worktreeRoot, paneDir, line, filter, accounts, account, seams, runRoot, strandGUID)
	}
}

// reviveRecordingTented answers reviveLine's rewrite of line, and whether its pane must run in a scope of its own.
// It first puts back each shared account link the strand's ended session changed inside tenter.
// While the switch is on, a link that still does not name its target then refuses the revival.
// It records whether the session the line starts runs inside tenter.
// The record is the run record of the strand strandGUID, found among the run records under runRoot.
// A strand with none takes the record of the session opened for it.
// A line that starts no session, and a strand with neither record, record nothing.
// A record that cannot be written is an error with the way forward when the session starts without tenter.
// It is a warning when the session starts inside tenter.
// A run record that keeps its session outside tenter revives the line as the switch off does.
func reviveRecordingTented(sh shell.Shell, cfg Config, worktreeRoot, paneDir, line string, filter func(string) string, reader TentAccountReader, account func() (TentAccount, error), seams tenterSeams, runRoot, strandGUID string) (string, bool, error) {
	if strandKeptOutsideTenter(runRoot, strandGUID) {
		cfg.Tenting = TentingSwitchOff
	}
	sessionOwner := worktreeRoot
	on := seams.state(cfg.Tenting) == TentingOn
	if on {
		sessionOwner = strandSessionOwner(runRoot, paneDir, strandGUID, worktreeRoot)
	}
	// The repair reads the ended session's tenting, so it comes before this revival's record write.
	linkDir := strandLinkDir(runRoot, paneDir, strandGUID)
	if linkDir != "" {
		(&Runner{anchorPath: paneDir}).repairRecordedLinks(linkDir)
		if on && seams.look() != "" {
			record, _, err := sessionLinkRecord(linkDir)
			if err != nil {
				return "", false, fmt.Errorf("shuttle: read the account links of the revived session: %w; way forward: fix the record the error names, then revive the strand again", err)
			}
			if err := checkGuardedLinks(record.GuardedLinks, sessionStartRefused); err != nil {
				return "", false, err
			}
		}
	}
	revived, outcome, scopeRequired, err := reviveLine(sh, cfg, worktreeRoot, paneDir, sessionOwner, line, filter, reader, account, seams)
	if err != nil || outcome == revivalStartsNothing {
		return revived, scopeRequired, err
	}
	tented := outcome == revivalTented
	if linkDir != "" {
		if err := recordOpenedRevivalTented(linkDir, tented); err != nil {
			logger.Warn("shuttle: the record of the revived opened session could not take its tenting", "strand", strandGUID, "error", err)
		}
	}
	if err := recordRevivalTented(runRoot, strandGUID, tented); err != nil {
		if tented {
			logger.Warn("shuttle: the run record of the revived strand could not be marked tented", "strand", strandGUID, "error", err)
			return revived, scopeRequired, nil
		}
		return "", false, fmt.Errorf("shuttle: mark the run record of strand %s untented, so no mail of a tented sender reaches its unconfined session: %w; way forward: fix the run record the error names, or remove its run directory, and revive the strand again", strandGUID, err)
	}
	return revived, scopeRequired, nil
}

// strandKeptOutsideTenter reports whether the run record of the strand strandGUID keeps its session outside tenter.
// The record is found among the run records under runRoot.
// A strand with none, or whose lookup fails, is not kept outside.
// A failure other than a missing record is logged at Warn.
func strandKeptOutsideTenter(runRoot, strandGUID string) bool {
	rs, _, err := findRunByStrand(runRoot, strandGUID)
	if err != nil && !errors.Is(err, ErrNoRunRecord) {
		logger.Warn("shuttle: the run record of a strand could not be found, so its revival does not keep it outside tenter", "strand", strandGUID, "error", err)
	}
	return err == nil && rs.OutsideTenter
}

// recordOpenedRevivalTented sets Tented in the record of the session opened in dir.
// A directory with no such record records nothing and is no error.
func recordOpenedRevivalTented(dir string, tented bool) error {
	path := filepath.Join(dir, openRecordFileName)
	record, found, err := state.ReadJSON[openRecord](path, path+".lock")
	if err != nil || !found || record.Tented == tented {
		return err
	}
	record.Tented = tented
	return saveOpenRecord(dir, record)
}

// strandLinkDir answers the directory whose record holds the account links of the strand strandGUID's session.
// It is the strand's run directory, found among the run records under runRoot.
// With none, it is the directory of the session opened under anchorPath for the strand, and "" with neither.
// A lookup that fails is logged at Warn, and a failed run lookup still tries the opened sessions.
func strandLinkDir(runRoot, anchorPath, strandGUID string) string {
	_, dir, err := findRunByStrand(runRoot, strandGUID)
	if err == nil {
		return dir
	}
	if !errors.Is(err, ErrNoRunRecord) {
		logger.Warn("shuttle: the run record of a strand could not be found to check its account links", "strand", strandGUID, "error", err)
	}
	dir, err = findOpenSession(anchorPath, strandGUID)
	if err != nil && !errors.Is(err, ErrNoRunRecord) {
		logger.Warn("shuttle: the opened session of a strand could not be found to check its account links", "strand", strandGUID, "error", err)
	}
	return dir
}

// strandSessionOwner answers the path whose life bounds what the strand strandGUID's start makes in lym's temp root.
// It is the strand's run directory, found among the run records under runRoot.
// With none, it is the directory of the session opened under anchorPath for the strand.
// A strand shuttle neither ran nor opened takes worktreeRoot, and so does one whose lookup fails, logged at Warn.
func strandSessionOwner(runRoot, anchorPath, strandGUID, worktreeRoot string) string {
	_, runDir, err := findRunByStrand(runRoot, strandGUID)
	if err == nil {
		return runDir
	}
	if errors.Is(err, ErrNoRunRecord) {
		var openDir string
		openDir, err = findOpenSession(anchorPath, strandGUID)
		if err == nil {
			return openDir
		}
	}
	if !errors.Is(err, ErrNoRunRecord) {
		logger.Warn("shuttle: the record of the revived strand could not be found, so what its start makes under lym's temp root lasts as long as its worktree", "strand", strandGUID, "worktree", worktreeRoot, "error", err)
	}
	return worktreeRoot
}

// recordRevivalTented sets Tented in the run record of the strand strandGUID, found among the run records under runRoot.
// A strand with no run record records nothing and is no error.
// So is a lookup that fails, such as one that meets an unreadable record, which is logged at Warn:
// a strand whose own record cannot be read counts as untented.
func recordRevivalTented(runRoot, strandGUID string, tented bool) error {
	_, runDir, err := findRunByStrand(runRoot, strandGUID)
	if errors.Is(err, ErrNoRunRecord) {
		return nil
	}
	if err != nil {
		logger.Warn("shuttle: the run record of the revived strand could not be found to mark its tenting", "strand", strandGUID, "error", err)
		return nil
	}
	return updateRunState(runDir, func(rs RunState, found bool) (RunState, error) {
		if !found || rs.Tented == tented {
			return rs, errLeaveRunRecord
		}
		rs.Tented = tented
		return rs, nil
	})
}

// revivalOutcome tells what a revival's line starts.
type revivalOutcome int

const (
	// revivalStartsNothing is a line that starts no session.
	revivalStartsNothing revivalOutcome = iota
	// revivalUntented is a line whose session starts outside tenter.
	revivalUntented
	// revivalTented is a line whose session starts inside tenter.
	revivalTented
)

// reviveLine answers RevivalWrap's rewrite of line in sh's dialect, and what the rewritten line starts.
// It also answers whether the pane must run in a scope of its own.
// That holds for a start inside tenter under a policy that holds a `git_check` section.
// The start's label names the hub and the strand of the pane the line runs in.
// cfg holds the switch's value, the Bolt checkout that holds the policy and the records worktree.
// The session runs on the account account names, nil for none, with the variables reader's engine gives every start.
// What its start makes under lym's temp root lasts as long as sessionOwner.
// seams replace how tenter is found, the kernel checked and a start checked; a nil field keeps the real one.
// With seams.required set, a switch on that finds no tenter is an error and the line starts nothing.
// At shim the line runs outside tenter with lym's git shim first on its PATH, as reviveWithShim rewrites it.
func reviveLine(sh shell.Shell, cfg Config, worktreeRoot, paneDir, sessionOwner, line string, filter func(string) string, reader TentAccountReader, account func() (TentAccount, error), seams tenterSeams) (string, revivalOutcome, bool, error) {
	unwrapped, _ := tenting.Unwrap(line)
	// The filter reads the unwrapped line: inside a wrap the line is quoted, and an edit there can break the quoting.
	if filter != nil {
		unwrapped = filter(unwrapped)
	}
	if unwrapped == "" || unwrapped == sh.Exit() {
		return unwrapped, revivalStartsNothing, false, nil
	}
	switch seams.state(cfg.Tenting) {
	case TentingShim:
		return reviveWithShim(sh, cfg, worktreeRoot, unwrapped, seams)
	case TentingOn:
	default:
		return unwrapped, revivalUntented, false, nil
	}
	tenterPath := seams.look()
	if tenterPath == "" {
		if seams.required {
			return "", revivalStartsNothing, false, tenterRequiredError(TentingSwitchOn, "the session is not revived")
		}
		logger.Warn("shuttle: "+keyName(TentingKey)+" is on but "+tenting.Absence()+", so the revived session starts without tenter", "key", TentingKey, "program", tenting.Program)
		return unwrapped, revivalUntented, false, nil
	}
	path, err := revivalPath(seams, tenterPath)
	if err != nil {
		return "", revivalStartsNothing, false, fmt.Errorf("shuttle: resolve the tenter a revived session starts in: %w", err)
	}
	confinement, err := tentConfinement(tenterPath, cfg, worktreeRoot, sessionOwner, reader, account, path, seams.userHome)
	if err != nil {
		return "", revivalStartsNothing, false, markOperatorStep(fmt.Errorf("shuttle: resolve the tenter a revived session starts in: %w", err))
	}
	confinement.PaneStrand = true
	guard, err := outsideTentGuards(cfg, worktreeRoot, tenterPath, seams)
	if err != nil {
		return "", revivalStartsNothing, false, err
	}
	report, err := checkStart(confinement, paneDir, guard, seams, sessionStartRefused)
	if err != nil {
		return "", revivalStartsNothing, false, err
	}
	if err := checkHostGit(cfg, worktreeRoot, tenterPath, seams); err != nil {
		return "", revivalStartsNothing, false, err
	}
	if report.NotEnforced != "" {
		logger.Warn("shuttle: a revived session starts under "+tenting.Program+", which does not enforce: "+report.NotEnforced, "worktree", worktreeRoot, "layers", report.NotEnforced)
	}
	return lineInTenter(sh, confinement, unwrapped), revivalTented, confinement.GitCheck, nil
}

// RequireTenter makes a launch or relaunch of this runner an error when no tenter is found.
// Without it the runner logs a warning and starts the session without tenter.
// The error names the way forward, and applies only while tenting is on or at shim.
// It is for a runner whose caller must never run without what the switch asks for.
// It is set before the runner starts any session.
func (r *Runner) RequireTenter() {
	r.tenter.required = true
}

// prepareLaunch prepares engine's launch of spec in runDir and runs it inside tenter while tenting is on.
// At shim it runs the launch with lym's git shim first on its PATH instead.
// A spec that keeps the launch outside tenter runs it outside, with no git shim.
// The engine is told whether the launch runs inside tenter through spec.Confined.
// Where spec asks for it, the launch's lines mark the session's end.
func (r *Runner) prepareLaunch(engine Engine, runDir string, spec Spec) (Launch, error) {
	r.createGoCachesAhead()
	spec.Confined = r.specConfined(spec)
	launch, err := engine.Prepare(runDir, spec, r.cfg)
	if err != nil {
		return Launch{}, fmt.Errorf("shuttle: prepare run: %w", err)
	}
	launch, err = r.launchWithTenter(spec.Role, launch, engine, runDir, spec.Confined, spec.OutsideTenter)
	if err != nil {
		return Launch{}, err
	}
	return withSessionEnd(spec, runDir, launch), nil
}

// launchConfined reports whether a session launched now runs inside tenter, as launchWithTenter decides it:
// tenting is on, with the switch as the config's layers hold it now, and a tenter is found.
// A switch that cannot be read again counts as the value the runner loaded.
func (r *Runner) launchConfined() bool {
	return r.tentingSwitchOn(false) && r.tenter.look() != ""
}

// specConfined reports whether a launch of spec now runs inside tenter.
// It does when launchConfined holds and spec does not keep the launch outside.
func (r *Runner) specConfined(spec Spec) bool {
	return !spec.OutsideTenter && r.launchConfined()
}

// tentingSwitchOn reports whether tenting is on, with the switch as the config's layers hold it now.
// A switch that cannot be read again counts as the value the runner loaded, and logs a warning when logFailure is set.
func (r *Runner) tentingSwitchOn(logFailure bool) bool {
	return r.tentingStateNow(logFailure) == TentingOn
}

// tentingStateNow answers the tenting state, with the switch as the config's layers hold it now.
// A switch that cannot be read again counts as the value the runner loaded, and logs a warning when logFailure is set.
func (r *Runner) tentingStateNow(logFailure bool) TentingState {
	value, err := r.cfg.tentingNow()
	if err != nil {
		if logFailure {
			logger.Warn("shuttle: "+keyName(TentingKey)+" could not be read again, so the launch keeps the value the runner loaded", "error", err)
		}
		value = r.cfg.Tenting
	}
	return r.tenter.state(value)
}

// createGoCachesAhead makes the hub's agent cache while tenting is on, where the hub's tent policy declares it.
// It runs before an engine prepares a launch, so the cache exists before the engine lists its writable roots.
// Resolving the start's confinement makes it too and reports a failure, so a failure here is only logged.
func (r *Runner) createGoCachesAhead() {
	on, err := r.cfg.tentingNow()
	if err != nil {
		on = r.cfg.Tenting
	}
	if r.tenter.state(on) != TentingOn {
		return
	}
	if err := tenting.CreateAgentCache(r.cfg.BoltDir, r.tenter.userHome); err != nil {
		logger.Warn("shuttle: the hub's agent cache could not be made before the launch was prepared", "error", err)
	}
}

// launchWithTenter returns launch with its pane lines run inside tenter while tenting is on.
// role names the session in the notice of layers tenter does not enforce.
// The session reads the policy in the hub's Bolt checkout, with this machine's paths as its placeholders' values.
// It runs on the account engine's launch recorded in recordDir.
// It gets the variables engine gives every start inside tenter, and that account's own.
// A check start of tenter comes first.
// A start it refuses, such as one on a config not approved, is an error naming the way forward.
// In the prime that error names the host shell or the switch off instead.
// So is a start whose program could write or redirect a path lym runs or trusts outside every tent.
// So is one whose program could reach a guarded socket.
// That error names each such path or socket.
// So is one made outside every tent from a git checkout in a hub whose host git policy is missing or not approved.
// That error names the policy's directory and how the operator installs and approves it.
// No session starts then.
// A shared account link of the launch that does not name its shared entry is an error too.
// A start tenter lets go on without some layers is logged at Warn and noticed to the run's parent.
// The strand's status bar button then names the missing layers.
// A policy that holds a `git_check` section marks the launch ScopeRequired.
// tenter freezes and kills such a session through a child cgroup of the pane's scope.
// confined is the decision launchConfined made for this launch before its engine prepared it:
// the launch is wrapped exactly when it is set, so the wrap always matches the config directory the engine prepared.
// With confined unset and the switch at shim, the launch gets lym's git shim first on its PATH from launchWithShim.
// Set outside marks a launch its spec keeps outside tenter, which gets no shim and runs as with the switch off.
// With confined unset and the switch off, or in tenting state n/a, it returns launch unchanged.
// It makes no check start and logs no warning then.
// With confined unset and the switch on, no lym binary was found to run tenter.
// It then logs a warning and returns launch unchanged.
// On a runner RequireTenter set, it returns an error naming the way forward instead.
func (r *Runner) launchWithTenter(role string, launch Launch, engine Engine, recordDir string, confined, outside bool) (Launch, error) {
	if !confined {
		state := r.tentingStateNow(true)
		if state == TentingShim && !outside {
			return r.launchWithShim(launch)
		}
		if r.tenter.look() != "" || state != TentingOn {
			return launch, nil
		}
		if r.tenter.required {
			return Launch{}, tenterRequiredError(TentingSwitchOn, "no session starts")
		}
		logger.Warn("shuttle: "+keyName(TentingKey)+" is on but "+tenting.Absence()+", so the session starts without tenter", "key", TentingKey, "program", tenting.Program)
		return launch, nil
	}
	tenterPath := r.tenter.look()
	confinement, report, err := r.checkSessionStart(tenterPath, launch, engine, recordDir)
	if err != nil {
		return Launch{}, err
	}
	if report.NotEnforced != "" {
		r.noticeNotEnforced(role, report.NotEnforced)
		launch.Warning = tenting.Program + " lacks " + strings.Join(tenting.LayerNames(report.NotEnforced), ",")
	}
	launch = launchInTenter(shell.ForGOOS(), confinement, launch)
	launch.Tented = true
	launch.ScopeRequired = confinement.GitCheck
	return launch, nil
}

// checkSessionStart makes the check start of tenter at tenterPath for the session of launch.
// The session runs on the account engine's launch recorded in recordDir.
// A shared account link of launch that does not name its target refuses the start first, naming the way forward.
// It probes what tentGuards names, the engine's own paths of launch among them.
// The target of each shared link of launch is probed in place of the link.
// It answers the confinement and what the check reported.
// A path the session could write or redirect, or a socket it could reach, is an error, as is every error of checkStart.
// The former names each such path or socket, the grants file to change and the operator's approval.
func (r *Runner) checkSessionStart(tenterPath string, launch Launch, engine Engine, recordDir string) (tenting.Confinement, tenting.Check, error) {
	if err := checkGuardedLinks(launch.GuardedLinks, sessionStartRefused); err != nil {
		return tenting.Confinement{}, tenting.Check{}, err
	}
	guard, err := tentGuards(r.cfg, r.worktreeRoot, tenterPath, pathsBehindLinks(launch.GuardedPaths, launch.GuardedLinks), r.tenter)
	if err != nil {
		return tenting.Confinement{}, tenting.Check{}, err
	}
	return r.checkTenterStart(tenterPath, guard, engine, recordDir)
}

// checkTenterStart resolves the confinement a session started now runs in under the tenter at tenterPath.
// The session runs on the account engine's launch recorded in recordDir.
// What its start makes under lym's temp root lasts as long as recordDir.
// The temp root's sweep removes it once the run's record is gone.
// The confinement marks the session, so a lym verb it runs knows it runs inside the tent.
// Its label names the hub and the strand of the pane the session runs in.
// It then makes a check start of tenter under it from the pane's working directory, probing guard from inside.
// It answers the confinement and what the check reported.
// A start tenter refuses, such as one on a config not approved, is an error matching tenting.ErrRefused.
// That error names the way forward its refusal calls for, or in the prime the host shell or the switch off.
// A confinement that cannot be resolved, or a check that cannot start tenter, is an error too.
// So is every refusal of checkStart.
// So, outside every tent and from a git checkout in a hub, is a host git policy missing or not approved.
func (r *Runner) checkTenterStart(tenterPath string, guard tentGuard, engine Engine, recordDir string) (tenting.Confinement, tenting.Check, error) {
	reader := tentAccountReaderOf(engine)
	path, err := sessionPath(r.tenter, tenterPath)
	if err != nil {
		return tenting.Confinement{}, tenting.Check{}, fmt.Errorf("shuttle: resolve the tenter the session starts in: %w", err)
	}
	confinement, err := tentConfinement(tenterPath, r.cfg, r.worktreeRoot, recordDir, reader, launchedTentAccount(reader, recordDir), path, r.tenter.userHome)
	if err != nil {
		return tenting.Confinement{}, tenting.Check{}, markOperatorStep(fmt.Errorf("shuttle: resolve the tenter the session starts in: %w", err))
	}
	confinement.Session = true
	confinement.PaneStrand = true
	report, err := checkStart(confinement, r.paneCwd, guard, r.tenter, sessionStartRefused)
	if err != nil {
		return tenting.Confinement{}, tenting.Check{}, err
	}
	if err := checkHostGit(r.cfg, r.worktreeRoot, tenterPath, r.tenter); err != nil {
		return tenting.Confinement{}, tenting.Check{}, err
	}
	return confinement, report, nil
}

// noticeNotEnforced logs that role's session starts with layers tenter does not enforce, and notices it to the parent.
// A notice that fails to send is logged, and the session starts all the same.
func (r *Runner) noticeNotEnforced(role, layers string) {
	line := fmt.Sprintf("[tenter] the %q session starts under %s, which does not enforce: %s", role, tenting.Program, layers)
	logger.Warn("shuttle: "+line, "role", role, "layers", layers)
	if r.notifier == nil {
		return
	}
	if err := r.notifier(line); err != nil {
		logger.Warn("shuttle: the notice of layers tenter does not enforce failed to send", "role", role, "error", err)
	}
}

// launchInTenter returns launch with Cmd and ResumeCmd run inside confinement, in sh's dialect.
func launchInTenter(sh shell.Shell, confinement tenting.Confinement, launch Launch) Launch {
	launch.Cmd = lineInTenter(sh, confinement, launch.Cmd)
	launch.ResumeCmd = lineInTenter(sh, confinement, launch.ResumeCmd)
	return launch
}

// lineInTenter returns the pane line that runs line inside confinement.
// tenter starts from the pane's working directory,
// so the worktree that directory lies in is the confinement's start root.
// A line that ends by exiting the pane's shell keeps that exit outside tenter, so the pane's shell still exits after it.
// An empty line, or one that only exits the pane's shell, starts no session and is returned unchanged.
func lineInTenter(sh shell.Shell, confinement tenting.Confinement, line string) string {
	return wrapPaneLine(sh, line, func(body string) string { return confinement.Line(sh, body) })
}

// wrapPaneLine returns the pane line, in sh's dialect, that runs line through wrap.
// A line that ends by exiting the pane's shell keeps that exit outside the wrap.
// So the pane's shell still exits after it.
// An empty line, or one that only exits the pane's shell, starts no session and is returned unchanged.
func wrapPaneLine(sh shell.Shell, line string, wrap func(body string) string) string {
	if line == "" || line == sh.Exit() {
		return line
	}
	const probe = "x"
	exitTail := strings.TrimPrefix(sh.Chain(probe, sh.Exit()), probe)
	body, endsWithExit := strings.CutSuffix(line, exitTail)
	wrapped := wrap(body)
	if endsWithExit {
		return sh.Chain(wrapped, sh.Exit())
	}
	return wrapped
}
