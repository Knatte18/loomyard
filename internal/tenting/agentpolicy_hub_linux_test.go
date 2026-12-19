// agentpolicy_hub_linux_test.go starts a tented process under lym's shipped agent policy in a real hub's task worktree.
// It pins what that start reads and writes in the hub's other worktrees, and in the code store and the records store.
// It pins which writes in the start's private /tmp and home a check counts as writes of the host's path.
// It also pins that code the process starts in a nested start writes the worktree and not the session's account.
// It pins that the process runs the rm wrapper Claude Code writes into the account's config directory.
// The last pin is that a bash the process starts on a socket reads no startup file of the user's.

package tenting_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// TestAgentPolicy_ATaskSessionReadsTheHubAndWritesNoOtherWorktree is not parallel:
// it sets HOME, XDG_STATE_HOME and PATH, which are process-wide.
// Claude Code started in a linked worktree reads the main checkout's .claude/settings.local.json,
// so a start that cannot read it stops at a settings error.
// A missing path under /tmp, such as the user's tmux socket directory, lies in the start's private /tmp,
// so the start's write there makes a file of its own and the check does not count it.
// A missing path in the task worktree is written on the host, so the check counts it.
// lym's state directory lies in the private home and holds the account directory's write grant beneath it.
// The walk beneath skips that directory, so the check does not count the state directory.
// The git shim root lies in the private home too, and holds only the read-only grant on the shim directory,
// so the start's writes there land in the private home and the check does not count it.
func TestAgentPolicy_ATaskSessionReadsTheHubAndWritesNoOtherWorktree(t *testing.T) {
	tiergate.Require(t, 1)
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	const task, sibling = "task", "sibling"
	hubforge.AddPair(t, h, task)
	hubforge.AddPair(t, h, sibling)
	worktree := h.PairCodeWorktree(task)
	primeSettings := filepath.Join(h.PrimeWorktree(), ".claude", "settings.local.json")
	siblingFile := filepath.Join(h.PairCodeWorktree(sibling), "notes.txt")
	writeTestFile(t, primeSettings, "{}\n")
	writeTestFile(t, siblingFile, "notes\n")
	confinement := confineTaskStart(t, h, task)
	if hub := confinement.Values[tenting.PlaceholderHubDir]; hub != h.Path {
		t.Fatalf("ForAgent() fills %s with %q; want the hub %q", tenting.PlaceholderHubDir, hub, h.Path)
	}

	paths := []string{primeSettings, siblingFile}
	privateTmpPath := filepath.Join("/tmp", fmt.Sprintf("tmux-%d", os.Getuid()))
	stateDir := filepath.Join(os.Getenv("HOME"), ".local", "state", "lym")
	shimRoot := filepath.Join(stateDir, lymdirs.GitShimDirName)
	ownPath := filepath.Join(worktree, "absent.txt")
	got, err := confinement.Check(worktree, append(slices.Clone(paths), privateTmpPath, stateDir, shimRoot, ownPath), paths)

	if err != nil {
		t.Fatalf("Check() = %v", err)
	}
	if !slices.Equal(got.Readable, paths) {
		t.Errorf("Check().Readable = %q; want %q", got.Readable, paths)
	}
	if want := []string{ownPath}; !slices.Equal(got.Writable, want) {
		t.Errorf("Check().Writable = %q; want %q", got.Writable, want)
	}
}

// TestAgentPolicy_ATaskSessionWritesItsIndexAndNoRefOfEitherStore is not parallel:
// it sets HOME, XDG_STATE_HOME and PATH, which are process-wide.
// It runs the real git by its full path, past any shim, so the grants alone decide what that git writes.
func TestAgentPolicy_ATaskSessionWritesItsIndexAndNoRefOfEitherStore(t *testing.T) {
	tiergate.Require(t, 1)
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	const task, tracked, branch = "task", "tracked.txt", "tent-probe"
	hubforge.AddPair(t, h, task)
	worktree, records := h.PairCodeWorktree(task), h.PairRecordsSibling(task)
	gitkit.CommitFile(t, worktree, tracked, "tracked\n", "add a tracked file")
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatalf("LookPath(git) = %v", err)
	}
	confinement := confineTaskStart(t, h, task)

	for store, checkout := range map[string]string{"code store": worktree, "records store": records} {
		_, err = confinement.CheckLine(worktree, git+" -C "+checkout+" update-ref refs/heads/"+branch+" HEAD")

		if !errors.Is(err, tenting.ErrRefused) || !strings.Contains(err.Error(), "refs/heads/"+branch) {
			t.Errorf("CheckLine(git update-ref) in the %s = %v; want git's failure to write refs/heads/%s", store, err, branch)
		}
		if gitkit.BranchExists(t, checkout, branch) {
			t.Errorf("the %s holds the branch %s after a tented update-ref; want none", store, branch)
		}
	}

	if _, err := confinement.CheckLine(worktree, git+" rm --cached --quiet "+tracked); err != nil {
		t.Fatalf("CheckLine(git rm --cached) = %v; want the worktree's own index written", err)
	}
	if staged := gitkit.Git(t, worktree, "diff", "--cached", "--name-status"); !strings.Contains(staged, tracked) {
		t.Errorf("the staged changes after a tented git rm --cached = %q; want %s among them", staged, tracked)
	}
}

// TestAgentPolicy_CodeATaskSessionStartsWritesTheWorktreeAndNotTheAccount is not parallel:
// it sets HOME, XDG_STATE_HOME, PATH and the tent mark, which are process-wide.
// The code runs in a start nested in the session's own, as a test run the session asks for does.
// Like a test run, it writes a program in the TMPDIR the nested start names and runs it.
// It writes its build cache in the hub's agent cache, where the nested start points it again.
func TestAgentPolicy_CodeATaskSessionStartsWritesTheWorktreeAndNotTheAccount(t *testing.T) {
	tiergate.Require(t, 1)
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	const task, built = "task", "built.txt"
	hubforge.AddPair(t, h, task)
	worktree, records := h.PairCodeWorktree(task), h.PairRecordsSibling(task)
	if _, err := configengine.Set(configengine.Dirs{Board: h.BoardDir()}, gateslot.ConfigSpec(), configengine.LayerDefault, []yamlengine.KV{{Key: gateslot.ScoperKey, Value: "go"}}); err != nil {
		t.Fatalf("name the hub's language row: %v", err)
	}
	session := confineTaskStart(t, h, task)
	account := tenting.Account{
		ConfigDir: session.Values[tenting.PlaceholderAccountDir], LoginFile: session.Values[tenting.PlaceholderLoginFile],
	}
	writeAccount := "echo probe >>" + filepath.Join(account.ConfigDir, "probe")
	if _, err := session.CheckLine(worktree, writeAccount); err != nil {
		t.Fatalf("CheckLine(%s) in the session = %v; want its account directory written", writeAccount, err)
	}
	// The process that starts the code owns its start, not the session, so the two have different owners.
	runDir := t.TempDir()
	t.Setenv(tenting.InsideEnv, "1")
	// A session's processes take /tmp as their temp directory.
	t.Setenv("TMPDIR", "/tmp")

	code, err := tenting.ForAgentUnder(session.Tenter, h.BoardDir(), worktree, records, runDir,
		func() (tenting.Account, error) { return account, nil }, session.Values[tenting.PlaceholderLymTemp], os.Getenv("HOME"))

	if err != nil {
		t.Fatalf("ForAgent() inside a tent = %v", err)
	}
	// This process runs outside the session, whose private /tmp hides the empty login file it made,
	// so each start of the session makes that file again before it nests one.
	loginStandIn := code.Values[tenting.PlaceholderLoginFile]
	if loginStandIn == account.LoginFile {
		t.Fatalf("ForAgent() inside a tent fills %s with the real login file %s; want an empty file in its place", tenting.PlaceholderLoginFile, account.LoginFile)
	}
	t.Cleanup(func() { _ = os.Remove(loginStandIn) })
	if info, err := os.Stat(loginStandIn); err != nil || info.Size() != 0 {
		t.Errorf("Stat(%s) = %v, %v; want the empty file ForAgent() made", loginStandIn, info, err)
	}
	nest := func(line string) string {
		return ": >" + loginStandIn + " && " + code.Line(shell.Posix(), line)
	}
	build := `printf '#!/bin/sh\necho built >` + built + `\n' >"$TMPDIR/build" && chmod 700 "$TMPDIR/build" && "$TMPDIR/build"`
	if _, err := session.CheckLine(worktree, nest(build)); err != nil {
		t.Errorf("the code's run of a program it wrote in its TMPDIR = %v; want it to run", err)
	}
	if _, err := os.Stat(filepath.Join(worktree, built)); err != nil {
		t.Errorf("Stat(%s) = %v; want the file the code wrote", built, err)
	}
	probeCaches := `case "$TMPDIR" in /tmp/?*) ;; *) exit 1;; esac && echo probe >"$GOCACHE/probe"`
	if _, err := session.CheckLine(worktree, nest(probeCaches)); err != nil {
		t.Errorf("the code's write in its build cache, with its TMPDIR beneath /tmp = %v; want both", err)
	}
	cacheProbe := filepath.Join(agentCacheUnder(t, h.Path, os.Getenv("HOME")), "go-build", "probe")
	if _, err := os.Stat(cacheProbe); err != nil {
		t.Errorf("Stat(%s) = %v; want the file the code wrote in the hub's agent cache", cacheProbe, err)
	}
	_, err = session.CheckLine(worktree, nest(writeAccount))
	if !errors.Is(err, tenting.ErrRefused) || !strings.Contains(err.Error(), "Permission denied") {
		t.Errorf("the code's write in the session's account directory = %v; want permission denied", err)
	}
}

// TestAgentPolicy_ATaskSessionRunsTheRmWrapperClaudeCodeWrites is not parallel:
// it sets HOME, XDG_STATE_HOME and PATH, which are process-wide.
// The same script beside the wrapper's directory does not run, so the grant on that directory is what lets it.
func TestAgentPolicy_ATaskSessionRunsTheRmWrapperClaudeCodeWrites(t *testing.T) {
	tiergate.Require(t, 1)
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	const task = "task"
	hubforge.AddPair(t, h, task)
	worktree := h.PairCodeWorktree(task)
	victim := filepath.Join(worktree, "victim.txt")
	writeTestFile(t, victim, "victim\n")
	session := confineTaskStart(t, h, task)
	accountDir := session.Values[tenting.PlaceholderAccountDir]
	// removeWith writes an rm wrapper into dir, as Claude Code does in the session, and removes the victim with it.
	removeWith := func(dir string) (tenting.Check, error) {
		wrapper := filepath.Join(dir, "rm")
		return session.CheckLine(worktree, "mkdir -p "+dir+" && printf '#!/bin/sh\\nexec /bin/rm \"$@\"\\n' >"+wrapper+
			" && chmod 700 "+wrapper+" && "+wrapper+" "+victim)
	}

	_, err := removeWith(filepath.Join(accountDir, "rm-guard", "session"))

	if err != nil {
		t.Fatalf("rm through the wrapper = %v; want it to run", err)
	}
	if _, err := os.Stat(victim); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Stat(%s) = %v; want the file removed", victim, err)
	}
	_, err = removeWith(filepath.Join(accountDir, "elsewhere"))
	if !errors.Is(err, tenting.ErrRefused) || !strings.Contains(err.Error(), "Permission denied") {
		t.Errorf("rm through a wrapper outside its directory = %v; want permission denied", err)
	}
}

// TestAgentPolicy_ABashOnASocketReadsNoStartupFileOfTheUser is not parallel:
// it sets HOME, XDG_STATE_HOME and PATH, which are process-wide.
// Claude Code starts the shell of each command with a socket as its stdin.
// A bash so started reads ~/.bashrc when it takes itself for the outermost shell, and no grant reaches that file.
func TestAgentPolicy_ABashOnASocketReadsNoStartupFileOfTheUser(t *testing.T) {
	tiergate.Require(t, 1)
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	const task = "task"
	hubforge.AddPair(t, h, task)
	worktree := h.PairCodeWorktree(task)
	session := confineTaskStart(t, h, task)
	writeTestFile(t, filepath.Join(os.Getenv("HOME"), ".bashrc"), "echo the startup file ran\n")
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatalf("Socketpair: %v", err)
	}
	stdin, peer := os.NewFile(uintptr(pair[0]), "stdin"), os.NewFile(uintptr(pair[1]), "peer")
	t.Cleanup(func() {
		_ = stdin.Close()
		_ = peer.Close()
	})
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	program, args := session.Argv("bash", []string{"-c", "echo ran"}, nil)
	shellStart := execkit.CommandContext(ctx, program, args...)
	shellStart.Dir = worktree
	shellStart.Env = append(os.Environ(), tenting.ConfigDirEnv+"="+session.ConfigDir)
	var stdout, stderr bytes.Buffer
	shellStart.Stdin, shellStart.Stdout, shellStart.Stderr = stdin, &stdout, &stderr
	logger.Info("tenting test: spawning a tented bash on a socket")

	err = shellStart.Run()

	logger.Info("tenting test: the tented bash on a socket exited", "err", err)
	if err != nil || stdout.String() != "ran\n" || strings.Contains(stderr.String(), ".bashrc") {
		t.Errorf("bash -c 'echo ran' on a socket = %v, stdout %q, stderr %q; want stdout %q and no word of .bashrc", err, stdout.String(), stderr.String(), "ran\n")
	}
}

// confineTaskStart installs tenter and approves the shipped agent policy in h's Bolt checkout, under a test home.
// It answers the confinement of a start in the code worktree of the pair task.
// It skips the test on a machine that lacks one of tenter's layers, where the policy lets no start go on.
func confineTaskStart(t *testing.T, h *hubforge.Hub, task string) tenting.Confinement {
	t.Helper()
	worktree, records, bolt := h.PairCodeWorktree(task), h.PairRecordsSibling(task), h.BoardDir()
	// The build of tenter needs the real HOME, so it comes before the test's own.
	tenterPath := lymbin.InstallTenter(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))
	t.Setenv("LYM_STATE_HOME", "")
	t.Setenv(tenting.InsideEnv, "")
	t.Setenv(tenting.GitShimDirEnv, "")
	// The session's config directory holds a stand-in login, and the real one lies outside every grant.
	account := tenting.Account{
		ConfigDir: filepath.Join(home, ".local", "state", "lym", "claude-tent", "1"),
		LoginFile: filepath.Join(home, ".claude-account1", ".credentials.json"),
	}
	writeTestFile(t, filepath.Join(account.ConfigDir, ".credentials.json"), `{"claudeAiOauth": {"accessToken": "stand-in"}}`)
	writeTestFile(t, account.LoginFile, `{"claudeAiOauth": {"accessToken": "fixture"}}`)
	// The policy's read_only entries refuse a start where one they name is missing, and its grants give it no rule.
	gatePool := gateslot.Pool{Dir: gateslot.Dir(bolt)}
	for _, dir := range []string{
		configengine.ConfigDir(bolt), configengine.ScratchDir(bolt), gatePool.PrebuiltDir(),
		filepath.Join(bolt, lymdirs.DotLymDirName, lymdirs.FarmDirName),
		filepath.Join(home, ".local", "state", "tenter"),
		filepath.Join(account.ConfigDir, "rm-guard"),
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("create %s: %v", dir, err)
		}
	}
	shipped, err := os.ReadFile(agentPolicyPath)
	if err != nil {
		t.Fatalf("read %s: %v", agentPolicyPath, err)
	}
	configDir := tenting.ConfigDirOf(bolt)
	writeTestFile(t, filepath.Join(configDir, tenting.GrantsFileName), string(shipped))
	lymbin.ApproveTenter(t, tenterPath, configDir)

	confinement, err := tenting.ForAgentUnder(tenterPath, bolt, worktree, records, worktree, func() (tenting.Account, error) { return account, nil }, t.TempDir(), home)
	if err != nil {
		t.Fatalf("ForAgent() = %v", err)
	}
	if _, err := confinement.CheckLine(worktree, "true"); err != nil {
		if errors.Is(err, tenting.ErrRefused) && strings.Contains(err.Error(), "the grants file sets required: true, and a layer is missing") {
			t.Skipf("tenter lacks a layer here: %v", err)
		}
		t.Fatalf("CheckLine(true) = %v", err)
	}
	return confinement
}

// writeTestFile writes content to path, creating its directory first.
func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("create the directory of %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}
