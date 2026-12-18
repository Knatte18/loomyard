// smoke_helpers_test.go holds the fixtures and subprocess helpers shared by the integration-tier and tmux-tier smoke files:
// the hub-template copy helper, a real wired hub, the runner of the built cmd/lym binary, and the run seeds.
// It also holds the bad-reed-config fixture and a run planted Stuck at Record-Seed.
// It spawns git and runs lym, and holds no test function, so it names no tier.

package loomcli

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubreconcile"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine/claudeengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/accountkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// runLoomCLINoFatal runs exe with args in dir as a real subprocess, bounded by timeout.
// It returns the combined stdout+stderr and the exit code, and it never calls a *testing.T method,
// so it is safe on a non-test goroutine, where t.Fatalf is unsafe.
// A caller on the test's own goroutine that wants fail-fast behaviour checks the returned err itself.
func runLoomCLINoFatal(exe, dir string, timeout time.Duration, args ...string) (stdout string, exitCode int, err error) {
	return lymbin.Run(exe, dir, timeout, args...)
}

// skipBoardPush sets the environment that keeps a verb's detached board sync from pushing.
// Without it the push would outlive the test and race TempDir's removal of the bare remote.
var skipBoardPush = []string{"BOARD_SKIP_PUSH=1"}

// skipWalkPush sets the environment for a verb that reconciles an unstamped hub.
// It skips the fabric push as well as the board sync's push.
// The reconcile commit fires a detached push that outlives the test.
// That push would race TempDir's removal of the bare remote, so a test asserts the commit, never the push.
var skipWalkPush = append([]string{"FABRIC_SKIP_PUSH=1"}, skipBoardPush...)

// runLoomCLIWithEnvNoFatal runs exe with args in dir as a real subprocess, bounded by timeout.
// It never calls a *testing.T method.
// It appends extraEnv to the subprocess's inherited environment alone.
// A parallel test can thus set a variable such as FABRIC_SKIP_PUSH for one invocation without t.Setenv.
func runLoomCLIWithEnvNoFatal(exe, dir string, extraEnv []string, timeout time.Duration, args ...string) (stdout string, exitCode int, err error) {
	return lymbin.RunWithEnv(exe, dir, extraEnv, timeout, args...)
}

// loggedInAccountEnv returns HOME and XDG_STATE_HOME entries for a fresh home that holds Claude account 1 with a login.
// The empty state directory's account registry seeds itself from that home on its first read,
// so a launch on auto runs on account 1 whatever accounts the machine running the test registers.
// The login is a credentials file alone, which serves a launch of a stub provider.
func loggedInAccountEnv(t *testing.T) []string {
	t.Helper()
	home := t.TempDir()
	if err := accountkit.SeedLoggedInAccount(home); err != nil {
		t.Fatalf("seed the logged-in account: %v", err)
	}
	return []string{"HOME=" + home, "XDG_STATE_HOME=" + t.TempDir()}
}

// wiredPairSlug is the pair every providerless hub holds.
const wiredPairSlug = "loom-smoke-task"

// providerlessPairsRegistration returns the template of a real fabric hub that holds one pair for each of slugs.
// The hub carries every module's config template, with the providerless overrides every smoke fixture seeds,
// and the reed config reedConfig returns.
// AddPair writes and commits each pair's origin record, so a copy's first "loom start" call needs no --parent flag.
// The pairs are added serially while the template is built, so a copy's tests never add a pair concurrently.
func providerlessPairsRegistration(key string, reedConfig func(testing.TB) string, slugs ...string) *hubforge.Registration {
	return &hubforge.Registration{
		Key:  key,
		Base: hubforge.Shape{Anchor: "."},
		Build: func(tb testing.TB, h *hubforge.Hub) {
			seedPushedBoltConfig(tb, h, map[string]string{
				"claude":  claudeConfigWithBinary(providerlessBinary),
				"motif":   fastDeadlineMotifConfig(),
				"reed":    reedConfig(tb),
				"shuttle": providerlessShuttleConfig(),
				"webster": websterengine.ConfigTemplate(),
			})
			for _, slug := range slugs {
				hubforge.AddPair(tb, h, slug)
			}
		},
	}
}

// verbsStubClaudeEnv names the variable a stub-provider hub's claude config reads its binary path from.
// A test sets it to its own stub script, so the template holds no test's path.
const verbsStubClaudeEnv = "LYM_SHUTTLE_CLAUDE"

// verbsStubProviderRegistration returns the template of a real fabric hub that holds the pair slug.
// The hub carries reed's and webster's shipped config, a claude config whose binary comes from verbsStubClaudeEnv,
// and the modules extraConfig returns, which may replace the first two.
// A test that launches the stub provider sets verbsStubClaudeEnv to its script.
func verbsStubProviderRegistration(key, slug string, extraConfig func(testing.TB) map[string]string) *hubforge.Registration {
	return &hubforge.Registration{
		Key:  key,
		Base: hubforge.Shape{Anchor: "."},
		Build: func(tb testing.TB, h *hubforge.Hub) {
			configs := map[string]string{
				"claude":  claudeConfigWithBinary("${env:" + verbsStubClaudeEnv + ":-}"),
				"reed":    reedengine.ConfigTemplate(),
				"webster": websterengine.ConfigTemplate(),
			}
			for module, content := range extraConfig(tb) {
				configs[module] = content
			}
			seedPushedBoltConfig(tb, h, configs)
			hubforge.AddPair(tb, h, slug)
		},
	}
}

// seedPushedBoltConfig writes each module's config into h's Bolt checkout, the default layer every pair stacks,
// then pushes the commit, since a hub template's build requires the board to sit at its branch's tip in the bare.
func seedPushedBoltConfig(tb testing.TB, h *hubforge.Hub, configByModule map[string]string) {
	tb.Helper()
	hubforge.SeedBoltConfig(tb, h, configByModule)
	gitkit.Git(tb, h.BoardDir(), "push", "--quiet", "origin", "HEAD")
}

// recordsPathspecStatus returns dir's `git status --porcelain` output scoped to relPath.
// It is empty when relPath is fully committed and unchanged.
func recordsPathspecStatus(t *testing.T, dir, relPath string) string {
	t.Helper()
	out, err := exec.Command("git", "-C", dir, "status", "--porcelain", "--", relPath).Output()
	if err != nil {
		t.Fatalf("git -C %s status --porcelain -- %s: %v", dir, relPath, err)
	}
	return strings.TrimSpace(string(out))
}

// newWiredPairFixture copies the providerless hub, a real fabric hub with every module's config and worktree pairs.
// It returns the pair wiredPairSlug, the one every test in this suite needs before it can bootstrap loom.
func newWiredPairFixture(t *testing.T) (h *hubforge.Hub, loc *lymcwd.Location, worktree, slug string) {
	t.Helper()

	h = copyHubTemplate(t, providerlessHubRegistration)
	worktree = h.PairCodeWorktree(wiredPairSlug)

	var err error
	loc, err = lymcwd.Resolve(worktree)
	if err != nil {
		t.Fatalf("lymcwd.Resolve(%s): %v", worktree, err)
	}
	return h, loc, worktree, wiredPairSlug
}

// providerlessShuttleConfig returns shuttle's shipped config template, with a shorter startup window and no start retry.
// The shortened window lets a launch failure from providerlessBinary surface within a test's own patience.
// The fixtures launch once: a died start would otherwise be launched again after a wait.
//
// No test here is about what a provider does.
// They cover bootstrap and driver mechanics: locks, handshakes, strands and the status file.
// Without a provider to launch, no test spawns a real provider subprocess.
func providerlessShuttleConfig() string {
	cfg := shuttleengine.ConfigTemplate()
	const retriesValue = "start_retries: 1"
	if !strings.Contains(cfg, retriesValue) {
		panic("shuttle config template drift: " + retriesValue + " not found")
	}
	cfg = strings.Replace(cfg, "startup_timeout_s: 90", "startup_timeout_s: 2", 1)
	return strings.Replace(cfg, "start_retries: 1", "start_retries: 0", 1)
}

// providerlessBinary is a provider path that cannot exist, which keeps a fixture from starting a real session.
const providerlessBinary = "/nonexistent/lym-smoke-has-no-provider"

// claudeConfigWithBinary returns claude.yaml's shipped template with its claude.binary value set to binary.
// A fixture seeding this config then launches that executable rather than the real claude on PATH.
// The account_letters line is left out: the fixture seeds a worktree's own file, which may not set the hub's letters.
// It panics when the template no longer holds a line it rewrites, so drift fails loudly.
func claudeConfigWithBinary(binary string) string {
	const binaryValue = "binary: ${env:" + verbsStubClaudeEnv + ":-}"
	template := claudeengine.ConfigTemplate()
	if !strings.Contains(template, binaryValue) {
		panic("claude config template drift: " + binaryValue + " not found")
	}
	var lines []string
	droppedLetters := false
	for _, line := range strings.Split(strings.Replace(template, binaryValue, "binary: "+binary, 1), "\n") {
		if strings.HasPrefix(line, "account_letters:") {
			droppedLetters = true
			continue
		}
		lines = append(lines, line)
	}
	if !droppedLetters {
		panic("claude config template drift: no account_letters: line found")
	}
	return strings.Join(lines, "\n")
}

// fastDeadlineMotifConfig returns motif's shipped config template with the discussion deadline cut to one minute.
// The deadline override must be applied together with the provider override, and neither is sufficient alone.
// Removing the provider stops a real session from starting but not the wait:
// a launch that fails still leaves reed holding the pane, so shuttle's wait loop polls until the SPEC's own deadline.
// The discussion deadline comes from motif.discussion.timeout_min, which ships at 480 minutes.
// That default is set high so an autonomous agent exploring a codebase is never cut off.
// In a fixture with no agent at all, the wait would be an eight-hour block on a thirty-second test.
func fastDeadlineMotifConfig() string {
	return strings.Replace(loomengine.MotifConfigTemplate(), "  timeout_min: 480", "  timeout_min: 1", 1)
}

// smokeStatusRel is the status file's relative path for the self run.
func smokeStatusRel(loc *lymcwd.Location) string {
	return shedrun.StatusRel(loc, shedrun.SelfRunID)
}

// recordsHeadChangedFiles returns the paths HEAD's own commit changed, relative to dir's repository root.
func recordsHeadChangedFiles(t *testing.T, dir string) []string {
	t.Helper()
	out, err := exec.Command("git", "-C", dir, "diff-tree", "--no-commit-id", "--name-only", "-r", "HEAD").Output()
	if err != nil {
		t.Fatalf("git -C %s diff-tree HEAD: %v", dir, err)
	}
	var files []string
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			files = append(files, l)
		}
	}
	return files
}

// seedGoDriverRun writes loc's self-run seed.json for the go driver.
// Its Params agree byte-for-byte with what the bootstrap writes on its next run against loc.
//
// The run verbs refuse a run-id that has no seed, before they run their own bootstrap or status-file checks.
// Fixtures that drive one of them against a deliberately absent status file therefore need this seed first.
// It is the state a seed written by "lym shed seed" before any bootstrap leaves.
func seedGoDriverRun(t *testing.T, loc *lymcwd.Location) {
	t.Helper()
	recorded, found, err := fabricengine.ReadOrigin(loc)
	if err != nil || !found {
		t.Fatalf("ReadOrigin before seeding the go driver run: found=%v err=%v", found, err)
	}
	seed := shedrun.Seed{
		Recipe: shedrun.RecipeTapestry,
		Driver: shedrun.DriverGo,
		Params: map[string]string{"parent": recorded.ParentBranch},
	}
	if err := shedrun.WriteSeed(loc, shedrun.SelfRunID, seed); err != nil {
		t.Fatalf("WriteSeed(go driver): %v", err)
	}
	// The tackler and the arbiter are turned off.
	// A go-driven halt, such as a failing Preflight, hands back with no agent spawned,
	// and a tmux-tier smoke run reaches no LLM.
	localPath := configengine.LocalFile(loc.AnchorPath(), "shed")
	if err := os.MkdirAll(filepath.Dir(localPath), 0o755); err != nil {
		t.Fatalf("create the shed local layer directory: %v", err)
	}
	if err := os.WriteFile(localPath, []byte("tackler_max_spawns: 0\narbiter_max_spawns: 0\n"), 0o644); err != nil {
		t.Fatalf("write the shed local layer: %v", err)
	}
}

// seedAndCommitStatus seeds loc's status file through the production Seed function and commits it on the records side.
// It is the seed-then-commit sequence that "lym loom start" runs,
// so a standalone-driver test gets a valid seeded pair without a live tmux server.
func seedAndCommitStatus(t *testing.T, loc *lymcwd.Location, slug string) {
	t.Helper()
	if err := loomshed.Seed(shedrun.StatusFile(loc, shedrun.SelfRunID), shedrun.StatusLock(loc, shedrun.SelfRunID), slug, "main"); err != nil {
		t.Fatalf("loomshed.Seed: %v", err)
	}
	rec := fabricengine.NewMutations("")
	if _, _, err := fabricengine.CommitRecordsPaths(rec, fabricengine.RecordsWorktree(loc), loc.AnchorRel, []string{smokeStatusRel(loc)}, "smoke: seed status", fabricengine.EnvSyncOptions()); err != nil {
		t.Fatalf("commit seed: %v", err)
	}
}

// seedLLMDriver writes loc's self-run seed.json with driver=llm directly to disk, uncommitted.
// It drives the production primitive directly rather than through a CLI subprocess.
//
// The written Params must agree byte-for-byte with what the first "lym loom start" against loc writes.
// WriteSeed refuses a disagreeing existing seed rather than accepting the later write.
// params.parent is the origin record's parent branch, so the origin record must already be committed.
func seedLLMDriver(t *testing.T, loc *lymcwd.Location) {
	t.Helper()
	recorded, found, err := fabricengine.ReadOrigin(loc)
	if err != nil || !found {
		t.Fatalf("ReadOrigin before seeding the llm driver: found=%v err=%v", found, err)
	}
	seed := shedrun.Seed{
		Recipe: shedrun.RecipeTapestry,
		Driver: shedrun.DriverLLM,
		Params: map[string]string{"parent": recorded.ParentBranch},
	}
	if err := shedrun.WriteSeed(loc, shedrun.SelfRunID, seed); err != nil {
		t.Fatalf("WriteSeed(llm driver): %v", err)
	}
}

// lymVerbTimeout is a time limit for one lym verb run as a subprocess.
const lymVerbTimeout = 60 * time.Second

// runLymVerb runs the built lym at exe in worktree with args, failing the test only when the process cannot be run.
func runLymVerb(t *testing.T, exe, worktree string, args ...string) (string, int) {
	t.Helper()
	out, code, err := runLoomCLIWithEnvNoFatal(exe, worktree, skipWalkPush, lymVerbTimeout, args...)
	if err != nil {
		t.Fatalf("lym %s: %v; output: %s", strings.Join(args, " "), err, out)
	}
	return out, code
}

// seedGoRun writes loc's self-run seed for recipe and the go driver, with the parent branch the origin record holds.
// It returns that parent branch.
func seedGoRun(t *testing.T, loc *lymcwd.Location, recipe string) string {
	t.Helper()
	recorded, found, err := fabricengine.ReadOrigin(loc)
	if err != nil || !found {
		t.Fatalf("ReadOrigin before seeding the %s run: found=%v err=%v", recipe, found, err)
	}
	seed := shedrun.Seed{Recipe: recipe, Driver: shedrun.DriverGo, Params: map[string]string{loomshed.SeedParentParam: recorded.ParentBranch}}
	if err := shedrun.WriteSeed(loc, shedrun.SelfRunID, seed); err != nil {
		t.Fatalf("WriteSeed(%s): %v", recipe, err)
	}
	return recorded.ParentBranch
}

// plantStuckAtRecordSeed seeds loc's status file for slug and leaves it blocked at Record-Seed.
// The row leaves a run so when its record is missing and its entry holds no stored record.
func plantStuckAtRecordSeed(t *testing.T, loc *lymcwd.Location, slug, parent string) {
	t.Helper()
	statusPath, lockPath := shedrun.StatusFile(loc, shedrun.SelfRunID), shedrun.StatusLock(loc, shedrun.SelfRunID)
	if err := loomshed.Seed(statusPath, lockPath, slug, parent); err != nil {
		t.Fatalf("loomshed.Seed: %v", err)
	}
	err := state.UpdateJSON(statusPath, lockPath, func(st shedengine.Status, _ bool) (shedengine.Status, error) {
		st.State = shedengine.StateBlocked
		st.CurrentProducer = loomshed.NameRecordSeed
		st.Error = "the decision record is missing and the board entry holds no stored decision record, so there is no record to seed"
		return st, nil
	})
	if err != nil {
		t.Fatalf("leave the run blocked at Record-Seed: %v", err)
	}
}

// badReedUpSlug is the pair the bad-reed-config template holds.
const badReedUpSlug = wiredPairSlug

// badReedUpRegistration is the template of a hub whose reed config carries an invalid mouse value, so reed Up fails.
// Its config is otherwise the providerless config every smoke fixture seeds, and it holds the pair badReedUpSlug.
var badReedUpRegistration = providerlessPairsRegistration("loomcli-bad-reed-up", func(tb testing.TB) string {
	var lines []string
	replaced := false
	for _, line := range strings.Split(reedengine.ConfigTemplate(), "\n") {
		if strings.HasPrefix(line, "mouse:") {
			line = "mouse: not-a-mouse-value"
			replaced = true
		}
		lines = append(lines, line)
	}
	if !replaced {
		tb.Fatalf("reed config template drift: no mouse: line found")
	}
	return strings.Join(lines, "\n")
}, badReedUpSlug)

// newBadReedUpFixture copies the bad-reed-config template, whose reed config makes reed Up fail.
// It seeds the copy's pair with seed and returns the resolved location and the worktree path.
// A verb run against it reconciles the hub, which spawns a detached board sync.
func newBadReedUpFixture(t *testing.T, seed func(*testing.T, *lymcwd.Location)) (*lymcwd.Location, string) {
	t.Helper()
	h := copyHubTemplate(t, badReedUpRegistration)
	worktree := h.PairCodeWorktree(badReedUpSlug)
	loc, err := lymcwd.Resolve(worktree)
	if err != nil {
		t.Fatalf("lymcwd.Resolve(%s): %v", worktree, err)
	}
	seed(t, loc)
	return loc, worktree
}

// copyHubTemplate returns a copy of the hub registration's template, owned by t.
// A verb run against the copy can leave a process under it, such as a detached `lym loom pusher` or `lym board sync`,
// so the copy also registers the cleanup that ends every such process before the copy is removed.
// Every hub copy in this package's tests goes through it.
func copyHubTemplate(t *testing.T, registration *hubforge.Registration) *hubforge.Hub {
	t.Helper()
	hub := hubforge.CopyRegistered(t, registration)
	waitForFixtureProcessesToExit(t, fixtureProcessPatience)
	return hub
}

// fixtureProcessPatience is how long a fixture's cleanup waits for its temp dirs' processes to exit on their own.
const fixtureProcessPatience = 10 * time.Second

// fixtureProcessPoll is the interval at which a fixture's cleanup rescans for the processes under its temp dirs.
const fixtureProcessPoll = 20 * time.Millisecond

// pusherVerb is the command line of the pusher verb with no flags, which every pusher's argv holds after the binary.
var pusherVerb = fabriclayout.PusherCommand(fabriclayout.PusherFlags{})

// isPusherCommand reports whether argv holds the pusher verb's words side by side.
func isPusherCommand(argv []string) bool {
	for i := 0; i+len(pusherVerb) <= len(argv); i++ {
		if slices.Equal(argv[i:i+len(pusherVerb)], pusherVerb) {
			return true
		}
	}
	return false
}

// waitForFixtureProcessesToExit registers a cleanup that ends every process whose cwd is under the test's temp dirs.
// A push into a bare repository leaves a git process there for a moment,
// and a verb's detached `lym board sync` runs on after the verb returns.
// Either would otherwise write into a directory the temp-dir removal is deleting.
// Either could also outlive the package's run, whose end fails on every process left running.
// A `lym loom pusher` a verb started is killed at once, unlogged:
// it waits out its push interval, longer than any patience, so waiting for it only delays the test.
// A pusher first killed once the patience is spent restarts it.
// The cleanup waits up to patience for the others to exit, then kills and logs each one still running.
// A process that appears after a kill is killed and logged in turn, a further patience later.
// The cleanup fails the test when the only processes left after that patience are ones it already killed.
// It is registered after the fixture, so it runs before the fixture's removal.
func waitForFixtureProcessesToExit(t *testing.T, patience time.Duration) {
	t.Helper()
	root, err := filepath.EvalSymlinks(filepath.Dir(t.TempDir()))
	if err != nil {
		t.Fatalf("resolve the test's temp root: %v", err)
	}
	t.Cleanup(func() {
		killed := map[int]bool{}
		// The polls wait on a ticker's channel, so the test binary's count of sleeping goroutines sees none.
		poll := time.NewTicker(fixtureProcessPoll)
		defer poll.Stop()
		for deadline := time.Now().Add(patience); ; <-poll.C {
			left := processesUnder(root)
			if len(left) == 0 {
				return
			}
			for _, pid := range left {
				if argv, ok := testmain.ProcArgv(pid); ok && !killed[pid] && isPusherCommand(argv) {
					_ = proc.KillPID(pid)
					killed[pid] = true
					// A pusher first seen at the deadline still gets a full patience to vanish before the check below.
					// Only a kill past the deadline renews it, so pushers that keep appearing never hold the cleanup open.
					if !time.Now().Before(deadline) {
						deadline = time.Now().Add(patience)
					}
				}
			}
			if time.Now().Before(deadline) {
				continue
			}
			killedAnother := false
			for _, pid := range left {
				if killed[pid] {
					continue
				}
				argv, _ := testmain.ProcArgv(pid)
				t.Logf("fixture process %d under %s still runs after %s; killing it: %q", pid, root, patience, argv)
				_ = proc.KillPID(pid)
				killed[pid] = true
				killedAnother = true
			}
			if !killedAnother {
				t.Errorf("fixture processes %v under %s still run %s after they were killed", left, root, patience)
				return
			}
			deadline = time.Now().Add(patience)
		}
	})
}

// processesUnder returns the pids of the live processes other than this one whose cwd is under root.
func processesUnder(root string) []int {
	var pids []int
	for _, pid := range testmain.Pids() {
		if cwd, ok := testmain.ProcCwd(pid); ok && pid != os.Getpid() && strings.HasPrefix(cwd, root+string(filepath.Separator)) {
			pids = append(pids, pid)
		}
	}
	return pids
}

// hubStampPath returns the hub's build stamp file.
func hubStampPath(loc *lymcwd.Location) string {
	return hubreconcile.Geometry{BoardDir: fabriclayout.BoardDir(loc.HubPath)}.StampPath()
}

// boardLensesDefault returns the path of the lenses repo default in loc's hub board.
func boardLensesDefault(loc *lymcwd.Location) string {
	return configengine.ConfigFile(fabriclayout.BoardDir(loc.HubPath), "lenses")
}

// deleteBoardLensesDefault commits the deletion of the lenses repo default in loc's hub board.
// This is the state that a hub reconcile after a binary change reseeds.
func deleteBoardLensesDefault(t *testing.T, loc *lymcwd.Location) {
	t.Helper()
	board := fabriclayout.BoardDir(loc.HubPath)
	gitkit.Git(t, board, "rm", "-q", "--", filepath.ToSlash(configengine.ConfigFileRel("lenses")))
	gitkit.Git(t, board, "commit", "-q", "-m", "fixture: delete lenses default")
}

// findWatchdogPIDs returns the pids of the live reed watchdog daemons.
// It matches a daemon whose argv carries a "--hub-path" argument equal to hubPath.
// A bootstrap spawns one such daemon per hub,
// and the cleanup finds it with the find-then-proc.KillPID pattern used for driver pids.
// Unlike a driver, the daemon's working directory does not identify it,
// so its --hub-path value keeps the scan to this fixture's own daemon rather than a sibling's.
// Linux only; returns nil on any other GOOS.
func findWatchdogPIDs(hubPath string) []int {
	if runtime.GOOS != "linux" {
		return nil
	}
	var pids []int
	for _, pid := range testmain.Pids() {
		argv, ok := testmain.ProcArgv(pid)
		if !ok || !testmain.IsWatchdog(argv) {
			continue
		}
		for i, arg := range argv {
			if arg == "--hub-path" && i+1 < len(argv) && argv[i+1] == hubPath {
				pids = append(pids, pid)
				break
			}
		}
	}
	return pids
}

// findDriverPIDs returns the pids of the live processes whose working directory is worktree.
// It finds the detached "lym loom drive" process a bootstrap spawns; it runs in the worktree and its argv is fixed.
// A lone "drive" argv element is not a sufficient discriminator, so the adjacent "loom" is required.
// Linux only; returns nil on any other GOOS.
// A process whose parent also matches is dropped.
// Between fork and exec, the driver's own child, such as a git call, still carries the driver's argv and cwd,
// so it is not a second driver.
func findDriverPIDs(worktree string) []int {
	if runtime.GOOS != "linux" {
		return nil
	}
	parents := map[int]int{}
	for _, pid := range testmain.Pids() {
		cwd, ok := testmain.ProcCwd(pid)
		if !ok || cwd != worktree {
			continue
		}
		argv, ok := testmain.ProcArgv(pid)
		if !ok {
			continue
		}
		for i := 0; i+1 < len(argv); i++ {
			if argv[i] == "loom" && argv[i+1] == "drive" {
				// A parent that cannot be read answers 0, which no matching process has as its pid.
				parents[pid], _ = testmain.ProcPPID(pid)
				break
			}
		}
	}
	var pids []int
	for pid, ppid := range parents {
		if _, parentMatches := parents[ppid]; !parentMatches {
			pids = append(pids, pid)
		}
	}
	return pids
}
