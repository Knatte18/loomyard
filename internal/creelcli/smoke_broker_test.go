// smoke_broker_test.go proves on real servers that a tented caller reaches the host only through creel's strand broker.
// It holds the one tented flow and its rig: one hub and its sandbox, one tenter approval and one daemon.
// A shell strand of a task pair stands in for the caller.
// Every tented command is typed into its pane as one line that sets the tent mark and an empty tmux directory,
// so the command sees no tmux server.
// Creel's daemon is the built binary's own child, and the host runners it spawns launch a stub provider under tenter.

package creelcli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/orchroute"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine/claudeengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/strandbroker"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/accountkit"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/permkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/websterengine"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

const (
	// brokerHelperEnv names the request the test binary runs as an in-pane broker client, before any test starts.
	brokerHelperEnv = "LYM_TEST_BROKER_HELPER"
	// brokerKeepWarmCap is the keep-warm cap a broker hub starts with, the default of every tented call.
	// It is short so a test whose tented call waits out the cap stays fast.
	// Under a load that slowed the flow by over a third, a brokered start's host runner registered 0.2 s after the call.
	// The built binary is stamped with it as its keep-warm floor, since an unstamped build refuses a cap this short.
	brokerKeepWarmCap = 3 * time.Second
	// brokerLoadedCap is the keep-warm cap of a role whose tented calls must end on the host's answer, never at a cap.
	// The cap also bounds each broker answer and a gated run's join,
	// and a brokered commit that takes a fifth of a second on an idle machine passes 5 s under a loaded test run.
	brokerLoadedCap = 30 * time.Second
	// brokerCallWindow bounds a tented call that waits out a keep-warm cap more than once over, and the tent's own start.
	brokerCallWindow = 3*brokerLoadedCap + 30*time.Second
	// brokerPairSlug is the task pair every tented caller lives in.
	brokerPairSlug = "tented"
	// brokerCallerRole is the role of the caller strand, whose keep-warm cap the flow switches per step.
	brokerCallerRole = "caller"
	// brokerShellCommand is the command of every shell strand the test adds.
	// It replaces the pane's login shell with another shell, so the pane reads live to reed and still takes typed lines.
	brokerShellCommand = "exec sh"
	// brokerOutsideTempRoot is a directory no test temp root covers.
	// It holds the broker hub's home, state directory and approval store.
	brokerOutsideTempRoot = "/var/tmp"
	// brokerGrantsFileName is the file name of tenter's policy in a config directory.
	brokerGrantsFileName = "grants.yaml"
)

// brokerStubScript stands in for the claude binary a host runner launches:
// it records a session start, draws the idle input box and never exits.
const brokerStubScript = `#!/bin/sh
record_session_start() {
  while [ $# -gt 0 ]; do
    if [ "$1" = --settings ]; then
      printf '%s\n' '` + claudeengine.SessionStartupPayloadFixture + `' >> "$(grep -o "[^']*events\.jsonl" "$2" | head -1)"
    fi
    shift
  done
}
record_session_start "$@"
printf '%s\n' '` + claudeengine.IdleInputBoxFixture + `'
sleep 3600
`

// brokerHub is a hub with a task pair, creel's daemon as a built binary,
// and a shell strand in the pair as the tented caller.
type brokerHub struct {
	*smokeHub
	lym      string
	tmux     string
	pair     *lymcwd.Location
	pairReed *reedengine.Engine
	// quiet is the TMUX_TMPDIR a tented command sees: a directory holding no tmux server.
	quiet string
	// stubDir holds the stub provider's script, which the fitted policy lets a tent execute.
	stubDir    string
	orchName   string
	orchGUID   string
	callerName string
	callerGUID string
	// otherReeds holds the reed engine of each further pair a strand was added to, by slug.
	otherReeds map[string]*reedengine.Engine
	// approvalStore is the directory in which the built binary keeps tenter's approvals.
	approvalStore string
}

// newBrokerHub builds the hub and its pair, with tenting on and a stub provider.
// It adds the pair's parent orch and the caller strand.
// The built daemon is not started: the first steps need none answering.
func newBrokerHub(t *testing.T) *brokerHub {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the strand broker and tenter run on Linux alone")
	}
	// The account home and the state directory are read by the test, the daemon, its runners and every pane.
	// They are set before the hermetic server starts, so its panes inherit them.
	// Both lie outside lym's temp root, where the agent policy grants a tent write access:
	// the policy's events file under the home,
	// and the broker's run directories under the state directory, must stay out of its reach.
	outside, err := os.MkdirTemp(brokerOutsideTempRoot, "lym-broker-")
	if err != nil {
		t.Skipf("no directory outside lym's temp root to hold the home, the state directory and the approval store: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(outside) })
	// Tenter keeps its approvals under the password database's home, which no environment variable moves:
	// a variable would let a tented process point tenter at an approval store it writes.
	// A linker stamp on tenter's test overrides moves the store of this test's binary alone.
	// The stamped store is a directory no tent may write.
	approvalStore := filepath.Join(outside, "approvals")
	stamp := "-X github.com/Knatte18/tenter/cli.approvalStoreForTests=" + approvalStore +
		" -X github.com/Knatte18/tenter/internal/approval.StoreForTests=" + approvalStore +
		" -X " + claudeengine.KeepWarmFloorStamp + "=" + brokerKeepWarmCap.String()
	// The build runs before HOME moves.
	// Under the new home go would fill a module cache whose read-only directories the removal of outside cannot delete.
	lym := lymbin.BuildWithLDFlags(t, stamp)
	home, stateHome := filepath.Join(outside, "home"), filepath.Join(outside, "state")
	for _, dir := range []string{home, stateHome} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatalf("Mkdir(%s) = %v", dir, err)
		}
	}
	if err := accountkit.SeedLoggedInAccount(home); err != nil {
		t.Fatalf("SeedLoggedInAccount() = %v", err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", stateHome)
	smoke := newSmokeHub(t)
	hubforge.AddPair(t, smoke.hub, brokerPairSlug)
	pair, err := lymcwd.ResolveWorktree(smoke.hub.PairCodeWorktree(brokerPairSlug))
	if err != nil {
		t.Fatalf("ResolveWorktree(%s) = %v", brokerPairSlug, err)
	}
	tmuxPath, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux is not on PATH")
	}
	hub := &brokerHub{smokeHub: smoke, lym: lym, tmux: tmuxPath, pair: pair, quiet: t.TempDir(), approvalStore: approvalStore}

	// The stub lies outside lym's temp root, which a tent may not execute from, and the fitted policy lets it execute there.
	hub.stubDir = filepath.Join(outside, "bin")
	if err := os.Mkdir(hub.stubDir, 0o755); err != nil {
		t.Fatalf("Mkdir(%s) = %v", hub.stubDir, err)
	}
	stub := filepath.Join(hub.stubDir, "stub-claude.sh")
	if err := os.WriteFile(stub, []byte(brokerStubScript), 0o755); err != nil {
		t.Fatalf("WriteFile(%s) = %v", stub, err)
	}
	hub.setConfig(t, shuttleengine.ConfigSpec(), "tenting", "true", "startup_timeout_s", "20")
	hub.setConfig(t, claudeengine.ConfigSpec(), "binary", stub, "keep_warm_cap", brokerKeepWarmCap.String())

	geometry, err := hubgeom.ReedGeometry(pair)
	if err != nil {
		t.Fatalf("ReedGeometry(pair) = %v", err)
	}
	reedConfig, err := reedengine.LoadConfig(fabricengine.ConfigDirs(pair), "reed")
	if err != nil {
		t.Fatalf("LoadConfig(reed) = %v", err)
	}
	hub.pairReed = reedengine.New(reedConfig, geometry, shuttleengines.EnvScrub())
	if _, err := hub.pairReed.Up(); err != nil {
		t.Fatalf("pair reed Up() = %v", err)
	}
	t.Cleanup(func() { hub.pairReed.Down() })
	// A host runner outlives the strand it holds, and the package's end fails on a process left running.
	t.Cleanup(func() {
		records, err := runproc.List(fabriclayout.RunProcDir(hub.hub.Path), brokerPairSlug)
		if err != nil {
			return
		}
		for _, record := range records {
			_ = proc.KillPID(record.PID)
		}
	})

	primeLocation, err := lymcwd.ResolveWorktree(smoke.cwd)
	if err != nil {
		t.Fatalf("ResolveWorktree(prime) = %v", err)
	}
	hub.orchName, hub.orchGUID = smoke.addStrand(t, "orch", brokerShellCommand)
	if err := orchengine.SaveState(orchroute.Paths(primeLocation), orchengine.State{Phase: orchengine.PhaseIdle, Strand: hub.orchGUID}); err != nil {
		t.Fatalf("SaveState(prime orch) = %v", err)
	}
	hub.callerName, hub.callerGUID = hub.addPairStrand(t, brokerCallerRole)
	hub.approveTenter(t)
	return hub
}

// setConfig sets key and value pairs of one config module in the hub's default layer.
func (h *brokerHub) setConfig(t *testing.T, spec configengine.Spec, pairs ...string) {
	t.Helper()
	var kvs []yamlengine.KV
	for i := 0; i < len(pairs); i += 2 {
		kvs = append(kvs, yamlengine.KV{Key: pairs[i], Value: pairs[i+1]})
	}
	if _, err := configengine.Set(fabricengine.ConfigDirs(h.pair), spec, configengine.LayerDefault, kvs); err != nil {
		t.Fatalf("Set(%v) = %v", pairs, err)
	}
}

// callerCap sets the keep-warm cap of the caller's role, which bounds each broker answer and join of its tented calls.
// The flow gives the caller brokerKeepWarmCap only for a call that must end at its cap, and brokerLoadedCap otherwise,
// so a host answer slowed by load still ends its call.
// A tented call reads its cap as it starts, so the cap changes only while no call of the caller runs.
func (h *brokerHub) callerCap(t *testing.T, capWait time.Duration) {
	t.Helper()
	h.setConfig(t, claudeengine.ConfigSpec(), "keep_warm_cap_roles."+brokerCallerRole, capWait.String())
}

// addPairStrand adds a shell strand under role to the pair's reed session, as `lym reed add` would.
func (h *brokerHub) addPairStrand(t *testing.T, role string) (name, guid string) {
	t.Helper()
	strand, err := h.pairReed.AddStrand(reedengine.AddSpec{Role: role, Cmd: brokerShellCommand, Display: render.Display{Anchor: render.AnchorOwnWindow}})
	if err != nil {
		t.Fatalf("AddStrand(pair, %s) = %v", role, err)
	}
	return strand.Name, strand.GUID
}

// approveTenter approves the pair's tenter policy from a pane outside every tent.
// That pane gives tenter its controlling terminal.
// It runs the command tenting.Confinement.ApproveLine names and answers its prompt.
func (h *brokerHub) approveTenter(t *testing.T) {
	t.Helper()
	policy := h.fittedAgentPolicy(t)
	confinement := tenting.Confinement{ConfigDir: tenting.ConfigDirOf(fabriclayout.BoltDir(h.hub.Path))}
	if err := os.MkdirAll(confinement.ConfigDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%s) = %v", confinement.ConfigDir, err)
	}
	if err := os.WriteFile(filepath.Join(confinement.ConfigDir, brokerGrantsFileName), []byte(policy), 0o644); err != nil {
		t.Fatalf("write the hub's tenter policy = %v", err)
	}
	_, guid := h.addStrand(t, "approver", brokerShellCommand)
	pane := h.paneOf(t, h.reed, guid)
	codePath := filepath.Join(t.TempDir(), "approve.code")
	// The line is the one ApproveLine names, run from a pane, the controlling terminal tenter's approval needs.
	// The policy's home-relative paths resolve under the home the test seeded, whatever home the pane's shell inherited.
	h.typeLine(t, pane, fmt.Sprintf("HOME=%s %s=%s %s tenter approve; echo $? > %s", shellQuote(os.Getenv("HOME")), tenting.ConfigDirEnv, shellQuote(confinement.ConfigDir), shellQuote(h.lym), shellQuote(codePath)))
	capture, ok := h.awaitPane(t, guid, "Type yes to approve")
	if !ok {
		t.Fatalf("tenter approve asked no confirmation; pane:\n%s", capture)
	}
	// The policy sets required: true, so tenter refuses every start on a machine that lacks a layer.
	if strings.Contains(capture, ": missing: ") {
		h.typeLine(t, pane, "no")
		t.Skipf("this machine lacks a layer tenter needs, so no start under the policy goes on; pane:\n%s", capture)
	}
	h.typeLine(t, pane, "yes")
	if code, ok := awaitFile(codePath, smokePaneWindow); !ok || strings.TrimSpace(code) != "0" {
		t.Fatalf("tenter approve exit = %q (written %v); pane:\n%s", code, ok, h.lastPane(t, guid))
	}
	// A stamp that names no variable of tenter's builds without an error and leaves the approval in the account's own store.
	if _, err := os.Stat(h.approvalStore); err != nil {
		t.Fatalf("tenter approve wrote no approval into the test's store %s = %v", h.approvalStore, err)
	}
}

// fittedAgentPolicy returns lym's agent policy fitted to this hub, as an operator fits it before approving it.
// The hub and the hermetic tmux server lie inside lym's temp root, which the shipped policy lets a tent write,
// so the fitted policy lets it read that root alone.
// The shipped private /tmp connects to every socket beneath it, the tmux server's under that root included,
// so the fitted private /tmp connects to none; the creel and farm sockets keep the connect of their own grants.
// The shared settings and plugins, which the session's confined config directory links to, are created under `~/.claude`,
// and the account's login is given an OAuth object for the session's stand-in login to stand for.
func (h *brokerHub) fittedAgentPolicy(t *testing.T) string {
	t.Helper()
	shipped, err := os.ReadFile(filepath.Join("..", "tenting", "agentpolicy", brokerGrantsFileName))
	if err != nil {
		t.Fatalf("read lym's agent policy = %v", err)
	}
	const writableTempRoot = "    path: \"${lym_temp}\"\n    access: [read, write]\n"
	const readableTempRoot = "    path: \"${lym_temp}\"\n    access: [read]\n"
	const readOnlySection = "\nread_only:\n"
	const connectingPrivateTmp = "  tmp: {access: [read, write, exec, connect], size: 8GiB}\n"
	const privateTmp = "  tmp: {access: [read, write, exec], size: 8GiB}\n"
	policy := string(shipped)
	if !strings.Contains(policy, writableTempRoot) || !strings.Contains(policy, readOnlySection) || !strings.Contains(policy, connectingPrivateTmp) {
		t.Fatalf("lym's agent policy no longer holds the lym_temp grant, the read_only section or the private /tmp this test fits")
	}
	policy = strings.Replace(policy, connectingPrivateTmp, privateTmp, 1)
	stubGrant := "  stub-provider:\n    kind: path\n    path: " + h.stubDir + "\n    access: [read, exec]\n"
	policy = strings.Replace(policy, readOnlySection, stubGrant+readOnlySection, 1)
	shared := filepath.Join(os.Getenv("HOME"), ".claude")
	if err := os.MkdirAll(filepath.Join(shared, "plugins"), 0o755); err != nil {
		t.Fatalf("create the shared plugins directory = %v", err)
	}
	if err := os.WriteFile(filepath.Join(shared, "settings.json"), []byte("{}"), 0o644); err != nil {
		t.Fatalf("create the shared settings = %v", err)
	}
	login := filepath.Join(os.Getenv("HOME"), accountkit.AccountDirName, accountkit.CredentialsFileName)
	if err := os.WriteFile(login, []byte(`{"claudeAiOauth": {"accessToken": "fixture", "refreshToken": "fixture"}}`), 0o600); err != nil {
		t.Fatalf("write the account's login = %v", err)
	}
	return strings.Replace(policy, writableTempRoot, readableTempRoot, 1)
}

// startBuiltDaemon starts creel's daemon as the built binary's child from the hub directory.
// Its stderr is appended to the daemon log, as a detached start's is.
// The test's cleanup ends it.
func (h *brokerHub) startBuiltDaemon(t *testing.T) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(h.geometry.DaemonLogPath), 0o755); err != nil {
		t.Fatalf("create the daemon log's directory = %v", err)
	}
	log, err := os.OpenFile(h.geometry.DaemonLogPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		t.Fatalf("open the daemon log = %v", err)
	}
	// The started daemon holds its own copy of the descriptor.
	defer log.Close()
	cmd := execkit.Command(h.lym, "creel", "daemon", "--hub-path", h.hub.Path)
	cmd.Dir = h.hub.Path
	cmd.Env = os.Environ()
	cmd.Stderr = log
	proc.Detach(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start the creel daemon = %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	if _, ok := awaitCondition(smokePaneWindow, func() bool {
		_, err := os.Stat(h.geometry.SocketPath)
		return err == nil
	}); !ok {
		t.Fatalf("the creel daemon bound no socket at %s", h.geometry.SocketPath)
	}
}

// paneOf returns the pane id the engine's status reports for guid.
func (h *brokerHub) paneOf(t *testing.T, engine *reedengine.Engine, guid string) string {
	t.Helper()
	status, err := engine.Status()
	if err != nil {
		t.Fatalf("Status() = %v", err)
	}
	for _, strand := range status.Strands {
		if strand.GUID == guid {
			return strand.PaneID
		}
	}
	t.Fatalf("the engine lists no strand %s", guid)
	return ""
}

// paneAlive reports whether the hermetic reed server has a pane with this id.
func (h *brokerHub) paneAlive(t *testing.T, pane string) bool {
	t.Helper()
	out, err := execkit.Command(h.tmux, "-L", h.reed.Socket(), "list-panes", "-a", "-F", "#{pane_id}").Output()
	if err != nil {
		t.Fatalf("list-panes = %v", err)
	}
	return slices.Contains(strings.Fields(string(out)), pane)
}

// typeLine types line into the pane and submits it, as a person at the pane would.
func (h *brokerHub) typeLine(t *testing.T, pane, line string) {
	t.Helper()
	for _, args := range [][]string{{"send-keys", "-t", pane, "-l", line}, {"send-keys", "-t", pane, "Enter"}} {
		if out, err := execkit.Command(h.tmux, append([]string{"-L", h.reed.Socket()}, args...)...).CombinedOutput(); err != nil {
			panes, _ := execkit.Command(h.tmux, "-L", h.reed.Socket(), "list-panes", "-a", "-F", "#{pane_id} #{pane_pid} #{session_name}").CombinedOutput()
			t.Fatalf("tmux %v = %v: %s\nthe server's panes:\n%s", args, err, out, panes)
		}
	}
}

// tentedCall is one tented command running in a pane, whose output and exit status land in files.
type tentedCall struct {
	argv     []string
	outPath  string
	codePath string
}

// startTented types one line into the pane that runs argv with the tent mark set and an empty tmux directory,
// so the command runs in the pane's process tree and sees no tmux server.
// Leading NAME=value words of argv set further environment values for the command alone.
func (h *brokerHub) startTented(t *testing.T, pane string, argv ...string) *tentedCall {
	t.Helper()
	dir := t.TempDir()
	call := &tentedCall{argv: argv, outPath: filepath.Join(dir, "out"), codePath: filepath.Join(dir, "code")}
	words := []string{"env", "LYM_TENTED=1", "TMUX_TMPDIR=" + h.quiet, "HOME=" + os.Getenv("HOME"), "XDG_STATE_HOME=" + os.Getenv("XDG_STATE_HOME")}
	for _, word := range argv {
		words = append(words, shellQuote(word))
	}
	h.typeLine(t, pane, fmt.Sprintf("%s > %s 2>&1; echo $? > %s", strings.Join(words, " "), shellQuote(call.outPath), shellQuote(call.codePath)))
	return call
}

// wait returns the call's exit status and output once the pane wrote them, and fails the test after brokerCallWindow.
func (c *tentedCall) wait(t *testing.T) (int, string) {
	t.Helper()
	text, ok := awaitFile(c.codePath, brokerCallWindow)
	if !ok {
		t.Fatalf("tented %v did not end within %s", c.argv, brokerCallWindow)
	}
	var code int
	if _, err := fmt.Sscanf(strings.TrimSpace(text), "%d", &code); err != nil {
		t.Fatalf("tented %v wrote the exit status %q", c.argv, text)
	}
	out, err := os.ReadFile(c.outPath)
	if err != nil {
		t.Fatalf("read the output of tented %v = %v", c.argv, err)
	}
	return code, string(out)
}

// tented runs argv in the pane as startTented does and waits for its end.
func (h *brokerHub) tented(t *testing.T, pane string, argv ...string) (int, string) {
	t.Helper()
	return h.startTented(t, pane, argv...).wait(t)
}

// helper runs one in-pane broker request through the test binary, which TestMain turns into a broker client.
func (h *brokerHub) helper(t *testing.T, pane, request string, extraEnv ...string) (int, string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("Executable() = %v", err)
	}
	argv := append(append([]string{}, extraEnv...), brokerHelperEnv+"="+request, self)
	return h.tented(t, pane, argv...)
}

// list returns the broker's listing as the pane's strand sees it.
func (h *brokerHub) list(t *testing.T, pane string, extraEnv ...string) shuttleengine.BrokerListing {
	t.Helper()
	code, out := h.helper(t, pane, "list", extraEnv...)
	if code != 0 {
		t.Fatalf("helper list = %d: %s", code, out)
	}
	var listing shuttleengine.BrokerListing
	if err := json.Unmarshal([]byte(out), &listing); err != nil {
		t.Fatalf("decode the listing %q = %v", out, err)
	}
	return listing
}

// runOf returns the listed run whose output files hold outputFile.
func runOf(listing shuttleengine.BrokerListing, outputFile string) (shuttleengine.BrokeredRun, bool) {
	for _, run := range listing.Runs {
		if slices.Contains(run.OutputFiles, outputFile) {
			return run, true
		}
	}
	return shuttleengine.BrokeredRun{}, false
}

// brokerRunRoot returns the directory that holds the broker's run directories.
func brokerRunRoot(t *testing.T) string {
	t.Helper()
	dir, err := strandbroker.RunDir("x")
	if err != nil {
		t.Fatalf("RunDir() = %v", err)
	}
	return filepath.Dir(dir)
}

// brokerRunDirs lists the broker run directories under the per-user state directory.
func brokerRunDirs(t *testing.T) []string {
	t.Helper()
	root := brokerRunRoot(t)
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatalf("ReadDir(%s) = %v", root, err)
	}
	var dirs []string
	for _, entry := range entries {
		dirs = append(dirs, entry.Name())
	}
	return dirs
}

// copyRunRecord copies the run record of the shuttle run directory runDir into a directory of the test's own.
// It returns that directory, which holds the record of a launch that ran inside tenter.
func (h *brokerHub) copyRunRecord(t *testing.T, runDir string) string {
	t.Helper()
	if runDir == "" {
		t.Fatalf("the worker's listing names no run directory")
	}
	// The record's file name is shuttle's own, which it does not export.
	const runRecordFileName = "run.json"
	record, err := os.ReadFile(filepath.Join(runDir, runRecordFileName))
	if err != nil {
		t.Fatalf("read the worker's run record = %v", err)
	}
	copied := t.TempDir()
	if err := os.WriteFile(filepath.Join(copied, runRecordFileName), record, 0o644); err != nil {
		t.Fatalf("copy the worker's run record = %v", err)
	}
	return copied
}

// logPairState logs the pair's reed.json strands and the server's panes under label, for a failure report.
func (h *brokerHub) logPairState(t *testing.T, label string) {
	t.Helper()
	state, err := reedengine.LoadState(filepath.Join(h.pair.AnchorPath(), lymdirs.DotLymDirName))
	if err != nil || state == nil {
		t.Logf("%s: LoadState = %v, %v", label, state, err)
		return
	}
	for _, strand := range state.Strands {
		t.Logf("%s: strand %s %s pane %q held %v", label, strand.GUID, strand.Name, strand.PaneID, strand.Held)
	}
	panes, _ := execkit.Command(h.tmux, "-L", h.reed.Socket(), "list-panes", "-a", "-F", "#{pane_id} #{pane_pid} #{session_name}").CombinedOutput()
	t.Logf("%s: panes:\n%s", label, panes)
}

// launchScript returns the text of the launch script reed wrote for the strand, or the empty text when it wrote none.
func (h *brokerHub) launchScript(t *testing.T, guid string) string {
	t.Helper()
	userStateDir, err := standalonestate.UserStateDir()
	if err != nil {
		t.Fatalf("UserStateDir() = %v", err)
	}
	scripts, err := filepath.Glob(filepath.Join(userStateDir, lymdirs.ReedLaunchDirName, "*", guid+".sh"))
	if err != nil {
		t.Fatalf("Glob() = %v", err)
	}
	var text strings.Builder
	for _, script := range scripts {
		text.WriteString(readOrNote(script))
	}
	return text.String()
}

// brokerRunFiles renders every file of every broker run directory, for a failure message.
func (h *brokerHub) brokerRunFiles(t *testing.T) string {
	t.Helper()
	root := brokerRunRoot(t)
	var rendered strings.Builder
	for _, id := range brokerRunDirs(t) {
		files, _ := os.ReadDir(filepath.Join(root, id))
		for _, file := range files {
			// The long refusals of a start are broken at their separators so no line is cut short in a report.
			text := strings.NewReplacer("; ", ";\n", ", ", ",\n").Replace(readOrNote(filepath.Join(root, id, file.Name())))
			fmt.Fprintf(&rendered, "%s/%s: %s\n", id, file.Name(), text)
		}
	}
	return rendered.String()
}

// editReed rewrites the strands record of the worktree at anchor, as a task that edits `reed.json` does.
func editReed(t *testing.T, anchor string, edit func(state *reedengine.ReedState)) {
	t.Helper()
	dotLym := filepath.Join(anchor, lymdirs.DotLymDirName)
	state, err := reedengine.LoadState(dotLym)
	if err != nil || state == nil {
		t.Fatalf("LoadState(%s) = %v, %v", dotLym, state, err)
	}
	edit(state)
	if err := reedengine.SaveState(dotLym, state); err != nil {
		t.Fatalf("SaveState(%s) = %v", dotLym, err)
	}
}

// strandIn returns the strand of state with this guid.
func strandIn(t *testing.T, state *reedengine.ReedState, guid string) *reedengine.Strand {
	t.Helper()
	for i := range state.Strands {
		if state.Strands[i].GUID == guid {
			return &state.Strands[i]
		}
	}
	t.Fatalf("reed.json holds no strand %s", guid)
	return nil
}

// readOrNote returns the text of the file at path, or the read error, for a failure message.
func readOrNote(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return err.Error()
	}
	return string(data)
}

// shellQuote quotes s as one word of a POSIX shell line.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// awaitCondition polls check until it holds or the window passes.
// The files and panes it watches have no event to wait on, so it polls on a tick under a real-time deadline.
func awaitCondition(window time.Duration, check func() bool) (time.Duration, bool) {
	start := time.Now()
	for {
		if check() {
			return time.Since(start), true
		}
		if time.Since(start) > window {
			return time.Since(start), false
		}
		time.Sleep(smokePollTick)
	}
}

// awaitFile polls until the file holds a complete line and returns its text.
func awaitFile(path string, window time.Duration) (string, bool) {
	var text string
	_, ok := awaitCondition(window, func() bool {
		data, err := os.ReadFile(path)
		text = string(data)
		return err == nil && strings.HasSuffix(text, "\n")
	})
	return text, ok
}

// brokerRunnerPIDs returns the pids of the live broker runners registered under the pair's slug.
func (h *brokerHub) brokerRunnerPIDs(t *testing.T) []int {
	t.Helper()
	records, err := runproc.List(fabriclayout.RunProcDir(h.hub.Path), brokerPairSlug)
	if err != nil {
		t.Fatalf("runproc.List() = %v", err)
	}
	var pids []int
	for _, record := range records {
		if record.Role == runproc.RoleBrokerRunner {
			pids = append(pids, record.PID)
		}
	}
	return pids
}

// TestSmokeTentedCallerReachesTheHostOnlyThroughTheBroker holds the tented split end to end.
// It is one flow over one hub, one tenter approval and creel's one built daemon.
// A shell strand of a task pair runs tented lym verbs and an in-pane broker client against the daemon:
// a run is started, joined by its output files, found ended by a join of its id when its runner dies,
// and a gated kind's failure is read from the recorded result.
// The caller's strand relaunches a child it started, and another strand's pane and records stay out of its reach.
// A tented post --parent reads no reed, and reed's list, status and remove answer through the broker.
// The flow goes on to a merge task's steps and Master's report-head reset on the host.
// It goes on to a tented session's git through the shim, each subtest from the branches the one before left.
// It ends with a tented strand driving a second hub, which the first lists as its sandbox, through `lym sandbox`.
// It sets HOME and XDG_STATE_HOME, so neither it nor its subtests run in parallel.
func TestSmokeTentedCallerReachesTheHostOnlyThroughTheBroker(t *testing.T) {
	tiergate.Require(t, 2)
	hub := newBrokerHub(t)
	hub.approveHostGitPolicy(t)
	hub.loadedCapFor(t, brokerWriterRole, websterengine.MerriamStrandRole, agentname.RoleDriver)
	caller := hub.paneOf(t, hub.pairReed, hub.callerGUID)
	// The broker refuses an output file outside the target worktree.
	outputDir := filepath.Join(hub.pair.WorktreePath(), "broker-out")
	firstOutput := filepath.Join(outputDir, "first.txt")
	runVerb := func(output string) []string {
		return []string{hub.lym, "shuttle", "run", "--role", "worker", "--prompt", "write the file", "--output-file", output}
	}

	// 1. No daemon answers, so the tented start fails after its cap naming the dobby.
	code, out := hub.tented(t, caller, runVerb(firstOutput)...)
	if code == 0 || !strings.Contains(out, "dobby") {
		t.Fatalf("tented shuttle run with no daemon = %d, %s; want a failure naming the dobby", code, out)
	}

	// 2. With the daemon up, the tented start runs through the broker.
	hub.startBuiltDaemon(t)
	call := hub.startTented(t, caller, runVerb(firstOutput)...)
	if _, ok := awaitCondition(smokePaneWindow, func() bool { return len(hub.brokerRunnerPIDs(t)) == 1 }); !ok {
		t.Fatalf("the pair's runproc directory holds no broker-runner record; the call so far:\n%s\ndaemon log:\n%s", readOrNote(call.outPath), readOrNote(hub.geometry.DaemonLogPath))
	}
	var childName, childGUID string
	if _, ok := awaitCondition(smokePaneWindow, func() bool {
		status, err := hub.pairReed.Status()
		if err != nil {
			return false
		}
		for _, strand := range status.Strands {
			if strand.GUID != hub.callerGUID && strings.Contains(strand.Name, "worker") && strand.Live {
				childName, childGUID = strand.Name, strand.GUID
				return true
			}
		}
		return false
	}); !ok {
		t.Fatalf("the host's reed lists no live worker strand; broker runs:\n%s", hub.brokerRunFiles(t))
	}
	identities, err := reedengine.ScanStrandIdentities(hub.pairReed.Socket())
	if err != nil {
		t.Fatalf("ScanStrandIdentities() = %v", err)
	}
	for _, identity := range identities {
		if identity.GUID == childGUID && identity.Starter != hub.callerName {
			t.Errorf("the worker's starter = %q; want the caller %q", identity.Starter, hub.callerName)
		}
	}
	// A brokered start names no parent strand, as a start in process with no parent records none.
	pairState, err := reedengine.LoadState(filepath.Join(hub.pair.AnchorPath(), lymdirs.DotLymDirName))
	if err != nil || pairState == nil {
		t.Fatalf("LoadState(pair) = %v, %v", pairState, err)
	}
	if parent := strandIn(t, pairState, childGUID).Parent; parent != "" {
		t.Errorf("the worker's reed parent = %q; want none", parent)
	}

	// 3. The run never finishes: the call exits at the cap naming the run, and a second start joins it.
	code, out = call.wait(t)
	if code == 0 || !strings.Contains(out, "lym shuttle join") {
		t.Fatalf("tented shuttle run past its cap = %d, %s; want a failure naming lym shuttle join", code, out)
	}
	joinCode, joinOut := hub.tented(t, caller, runVerb(firstOutput)...)
	hub.callerCap(t, brokerLoadedCap)
	listing := hub.list(t, caller)
	run, found := runOf(listing, firstOutput)
	if !found || run.Result != nil {
		t.Fatalf("the listing's run for %s = %+v (found %v); want a running run", firstOutput, run, found)
	}
	// Step 9 needs a run record of a tented launch, and the worker's own directory goes with the worker.
	var tentedRunDir string
	for _, strand := range listing.Strands {
		if strand.GUID == childGUID {
			tentedRunDir = hub.copyRunRecord(t, strand.RunDir)
		}
	}
	if joinCode == 0 || !strings.Contains(joinOut, run.ID) {
		t.Fatalf("a second tented shuttle run = %d, %s; want it to join run %s and exit at its cap naming it", joinCode, joinOut, run.ID)
	}
	if dirs := brokerRunDirs(t); len(dirs) != 1 {
		t.Errorf("broker run directories = %v; want exactly one for the output file", dirs)
	}

	// 4. The runner dies before it records a result, so a join finds the run ended.
	for _, pid := range hub.brokerRunnerPIDs(t) {
		if err := proc.KillPID(pid); err != nil {
			t.Fatalf("KillPID(%d) = %v", pid, err)
		}
	}
	if _, ok := awaitCondition(smokePaneWindow, func() bool { return len(hub.brokerRunnerPIDs(t)) == 0 }); !ok {
		t.Fatalf("the killed broker runner is still registered")
	}
	code, out = hub.tented(t, caller, hub.lym, "shuttle", "join", run.ID)
	if code == 0 || !strings.Contains(out, "ended with no recorded result") || !strings.Contains(out, "start it again") {
		t.Fatalf("tented shuttle join of a dead run = %d, %s; want it ended with no result and the way forward of starting it again", code, out)
	}

	// 5. A tented loom step is the broker's gated kind: the host runner records the arm's refusal as a failed result.
	before := brokerRunDirs(t)
	code, out = hub.tented(t, caller, hub.lym, "loom", "step", "--until-stop")
	if code != 1 || !strings.Contains(out, `"ok":false`) {
		t.Errorf("tented loom step = %d, %s; want the failed envelope and exit 1", code, out)
	}
	added := slices.DeleteFunc(brokerRunDirs(t), func(id string) bool { return slices.Contains(before, id) })
	if len(added) != 1 {
		t.Errorf("tented loom step added the broker runs %v; want one", added)
	} else {
		dir := filepath.Join(brokerRunRoot(t), added[0])
		request, _, requestErr := strandbroker.ReadRunRequest(dir)
		// The call's join gives up at its cap, which the host runner may outlast, so the result is awaited here.
		var result strandbroker.RunResult
		var resultErr error
		awaitCondition(smokePaneWindow, func() bool {
			var found bool
			result, found, resultErr = strandbroker.ReadRunResult(dir)
			return found || resultErr != nil
		})
		if requestErr != nil || resultErr != nil || request.Kind != strandbroker.KindLoomStep || result.Outcome != "failed" {
			t.Errorf("the step's broker run holds kind %q (%v) and outcome %q (%v); want %q and failed", request.Kind, requestErr, result.Outcome, resultErr, strandbroker.KindLoomStep)
		}
	}

	// 6. The child's stored command is edited and its process ended, and the replay opens with the tenter wrap.
	editReed(t, hub.pair.AnchorPath(), func(state *reedengine.ReedState) {
		child := strandIn(t, state, childGUID)
		child.Cmd, child.ResumeCmd = "echo tampered", "echo tampered"
	})
	if err := hub.pairReed.EndStrandProcess(childGUID); err != nil {
		t.Fatalf("EndStrandProcess(%s) = %v", childGUID, err)
	}
	if code, out = hub.helper(t, caller, "replay "+childName); code != 0 {
		t.Fatalf("helper replay %s = %d: %s", childName, code, out)
	}
	// The pane sources the launch script of the strand, so the script holds the line the replay started.
	var launchLine string
	if _, ok := awaitCondition(smokePaneWindow, func() bool {
		launchLine = hub.launchScript(t, childGUID)
		return strings.Contains(launchLine, "tampered")
	}); !ok {
		t.Fatalf("the replay wrote no launch line for the edited command; the script holds:\n%s", launchLine)
	}
	if !strings.Contains(launchLine, "tenter run") {
		t.Errorf("the replayed launch line = %q; want the stored command wrapped in tenter", launchLine)
	}

	// 7. A prime strand that copies the caller's name and record is placed by its own identity record.
	intruderName, intruderGUID := hub.addStrand(t, "intruder", brokerShellCommand)
	intruder := hub.paneOf(t, hub.reed, intruderGUID)
	editReed(t, hub.cwd, func(state *reedengine.ReedState) { strandIn(t, state, intruderGUID).Name = hub.callerName })
	spoof := "LYM_STRAND_NAME=" + hub.callerName
	// A strand of the prime has no task slug, so the broker refuses it whatever name it claims.
	if code, out = hub.helper(t, intruder, "list", spoof); code == 0 || strings.Contains(out, childGUID) {
		t.Errorf("the spoofing strand %s listed = %d, %s; want a refusal that names none of the caller's strands", intruderName, code, out)
	}
	if code, out = hub.helper(t, intruder, "end "+childName, spoof); code == 0 {
		t.Errorf("the spoofing strand ended the caller's child: %s", out)
	}
	editReed(t, hub.pair.AnchorPath(), func(state *reedengine.ReedState) { strandIn(t, state, childGUID).PaneID = intruder })
	if code, out = hub.helper(t, caller, "end "+childName); code != 0 {
		t.Errorf("helper end %s = %d: %s", childName, code, out)
	}
	if !hub.paneAlive(t, intruder) {
		t.Errorf("the caller's end of its child killed the pane %s that its edited reed.json named", intruder)
	}
	if !hub.paneAlive(t, caller) {
		t.Fatalf("the caller's own pane %s is gone after it ended its child", caller)
	}

	// 8. A rewritten strand GUID leaves the caller's own scope, and a cleared sibling pane is never reaped.
	_, rewrittenGUID := hub.addPairStrand(t, "rewritten")
	siblingName, siblingGUID := hub.addPairStrand(t, "sibling")
	siblingPane := hub.paneOf(t, hub.pairReed, siblingGUID)
	editReed(t, hub.pair.AnchorPath(), func(state *reedengine.ReedState) { strandIn(t, state, rewrittenGUID).GUID = intruderGUID })
	hub.logPairState(t, "before the resume")
	if _, err := hub.pairReed.Resume(); err != nil {
		t.Logf("pair reed Resume() = %v", err)
	}
	hub.logPairState(t, "after the resume")
	if !hub.paneAlive(t, caller) {
		t.Fatalf("the caller's pane %s is gone after a reed resume over a rewritten strand GUID", caller)
	}
	if listing := hub.list(t, caller); !slices.ContainsFunc(listing.Strands, func(s shuttleengine.BrokeredStrand) bool { return s.Name == hub.callerName }) {
		t.Errorf("after the GUID rewrite the caller's listing = %+v; want the caller's own strand", listing.Strands)
	}
	editReed(t, hub.pair.AnchorPath(), func(state *reedengine.ReedState) {
		for i := range state.Strands {
			if state.Strands[i].GUID == intruderGUID {
				state.Strands[i].GUID = rewrittenGUID
			}
		}
		strandIn(t, state, siblingGUID).PaneID = ""
	})
	if _, err := hub.pairReed.Resume(); err != nil {
		t.Logf("pair reed Resume() = %v", err)
	}
	resumed, err := reedengine.LoadState(filepath.Join(hub.pair.AnchorPath(), lymdirs.DotLymDirName))
	if err != nil || resumed == nil {
		t.Fatalf("LoadState(pair) = %v, %v", resumed, err)
	}
	if pane := strandIn(t, resumed, siblingGUID).PaneID; pane != siblingPane {
		t.Errorf("after the resume the sibling %s is bound to pane %q; want %q again", siblingName, pane, siblingPane)
	}

	// 9. A tented post --parent reaches the parent orch with no tmux directory the client could read.
	// Creel carries no mail from a tented sender to an untented strand, so the orch's state names the run of a tented launch.
	if tentedRunDir == "" {
		t.Fatalf("the listing of the worker's run named no strand %s", childGUID)
	}
	primeLocation, err := lymcwd.ResolveWorktree(hub.cwd)
	if err != nil {
		t.Fatalf("ResolveWorktree(prime) = %v", err)
	}
	if err := orchengine.SaveState(orchroute.Paths(primeLocation), orchengine.State{Phase: orchengine.PhaseIdle, Strand: hub.orchGUID, RunDir: tentedRunDir}); err != nil {
		t.Fatalf("SaveState(prime orch) = %v", err)
	}
	unreadable := filepath.Join(t.TempDir(), "unreadable")
	if err := os.Mkdir(unreadable, 0o700); err != nil {
		t.Fatalf("Mkdir(%s) = %v", unreadable, err)
	}
	permkit.Chmod(t, unreadable, 0)
	readable := hub.quiet
	hub.quiet = unreadable
	code, out = hub.tented(t, caller, hub.lym, "creel", "post", "--parent", "which schema?")
	hub.quiet = readable
	if code != 0 || !strings.Contains(out, hub.orchName) {
		t.Errorf("tented creel post --parent = %d, %s; want exit 0 with receiver %s", code, out, hub.orchName)
	}

	// 10. A fresh tented start from the caller's pane makes a child the caller started, which the reed verbs list and remove.
	secondOutput := filepath.Join(outputDir, "second.txt")
	hub.callerCap(t, brokerKeepWarmCap)
	code, out = hub.tented(t, caller, runVerb(secondOutput)...)
	hub.callerCap(t, brokerLoadedCap)
	if code == 0 || !strings.Contains(out, "lym shuttle join") {
		t.Fatalf("second tented shuttle run = %d, %s; want it to exit at its cap naming lym shuttle join", code, out)
	}
	// The call's cap also bounds the join that waits for the strand, which the host runner may outlast,
	// so the listing is polled.
	var secondGUID string
	if _, ok := awaitCondition(smokePaneWindow, func() bool {
		for _, strand := range hub.list(t, caller).Strands {
			if strand.Starter == hub.callerName && strand.GUID != childGUID && strand.Live {
				secondGUID = strand.GUID
			}
		}
		return secondGUID != ""
	}); !ok {
		t.Fatalf("the caller's listing holds no live child of the second start")
	}
	if !hub.paneAlive(t, siblingPane) {
		t.Errorf("the pane of the sibling %s, whose paneId was cleared, was reaped", siblingName)
	}
	for _, verb := range []string{"list", "status"} {
		if code, out = hub.tented(t, caller, hub.lym, "reed", verb); code != 0 || !strings.Contains(out, secondGUID) {
			t.Errorf("tented reed %s = %d, %s; want exit 0 listing %s", verb, code, out, secondGUID)
		}
	}
	if code, out = hub.tented(t, caller, hub.lym, "reed", "remove", secondGUID); code != 0 || !strings.Contains(out, secondGUID) {
		t.Errorf("tented reed remove %s = %d, %s; want exit 0 naming it", secondGUID, code, out)
	}
	status, err := hub.pairReed.Status()
	if err != nil {
		t.Fatalf("Status() = %v", err)
	}
	if slices.ContainsFunc(status.Strands, func(s reedengine.StrandStatus) bool { return s.GUID == secondGUID }) {
		t.Errorf("the host's reed still lists the removed strand %s", secondGUID)
	}
	if code, out = hub.tented(t, caller, hub.lym, "reed", "attach"); code == 0 || !strings.Contains(out, "host shell") {
		t.Errorf("tented reed attach = %d, %s; want a refusal naming the host shell", code, out)
	}

	t.Run("AMergeTaskAndMastersResetRunTheirStepsOnTheHost", func(t *testing.T) {
		checkGatedKindsRunOnTheHost(t, hub)
	})
	t.Run("GitReachesTheHostThroughTheShim", func(t *testing.T) {
		checkGitReachesTheHostThroughTheShim(t, hub)
	})
	t.Run("ASandboxHubIsDrivenThroughTheBroker", func(t *testing.T) {
		checkSandboxIsDrivenThroughTheBroker(t, hub)
	})
}

// runBrokerHelper sends one broker request from the process's cwd and prints the answer as JSON.
// It is the in-pane client for the requests no lym verb exposes as such:
// `list`, `end <strand>` and `replay <strand>`.
// It returns 0 on an answer and 1 on an error, printed.
func runBrokerHelper(request string) int {
	words := strings.Fields(request)
	fail := func(err error) int {
		fmt.Println("error:", err)
		return 1
	}
	cwd, err := os.Getwd()
	if err != nil {
		return fail(err)
	}
	location, err := lymcwd.Resolve(cwd)
	if err != nil {
		return fail(err)
	}
	broker, err := BrokerDial(location)()
	if err != nil {
		return fail(err)
	}
	var answer any
	switch {
	case len(words) == 1 && words[0] == "list":
		answer, err = broker.List()
	case len(words) == 2 && words[0] == "end":
		err = broker.End(words[1])
		answer = map[string]string{"ended": words[1]}
	case len(words) == 2 && words[0] == "replay":
		answer, err = broker.Relaunch(string(strandbroker.RelaunchReplay), words[1])
	default:
		err = fmt.Errorf("unknown helper request %q", request)
	}
	if err != nil {
		return fail(err)
	}
	encoded, err := json.Marshal(answer)
	if err != nil {
		return fail(err)
	}
	fmt.Println(string(encoded))
	return 0
}
