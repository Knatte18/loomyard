// smoke_test.go is the shared rig of this package's tests and holds no test function.
// It holds hub starts, binary discovery, tmux process and pane probes, teardown helpers and the fake strand operations.

package reedcli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

// tmuxBinaryPath returns the tmux binary path from the environment or resolved via PATH.
// It skips the calling test when the binary is absent.
// A -tags=tmux run then never hard-fails on a machine without the tool.
func tmuxBinaryPath(t *testing.T) string {
	t.Helper()
	if path := os.Getenv("LYM_REED_TMUX"); path != "" {
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	binName := "tmux"
	if _, err := os.Stat(`C:\Windows\System32\cmd.exe`); err == nil {
		binName = "tmux.exe"
	}
	if path, err := exec.LookPath(binName); err == nil {
		return path
	}
	altName := "tmux"
	if binName == "tmux" {
		altName = "tmux.exe"
	}
	if path, err := exec.LookPath(altName); err == nil {
		return path
	}
	t.Skipf("tmux not found in PATH or LYM_REED_TMUX; checked: %s, %s", binName, altName)
	return ""
}

// pwshBinaryPath returns the PowerShell 7 binary path, from the LYM_REED_PWSH override or the default install path.
// It skips the calling test immediately when the binary is absent.
// Call it only where runtime.GOOS == "windows": pwsh serves process probes that are Windows-only,
// and on Linux those probes read /proc and need no pwsh,
// so a Linux test must not be skipped for the lack of it.
func pwshBinaryPath(t *testing.T) string {
	t.Helper()
	path := tmuxkit.PwshPath()
	if _, err := os.Stat(path); err != nil {
		t.Skipf("pwsh not found at %s (set LYM_REED_PWSH to override): %v", path, err)
	}
	return path
}

// newRigHub copies a fresh hub fixture and registers no tmux server.
func newRigHub(t *testing.T) *hubforge.Hub {
	t.Helper()
	return hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
}

// newRigHubAndServer copies a fresh hub fixture and registers the kill of its tmux server before any reed boot.
// It skips the calling test when tmux is absent.
func newRigHubAndServer(t *testing.T) *hubforge.Hub {
	t.Helper()
	h := newRigHub(t)
	tmuxkit.KillOnCleanup(t, tmuxBinaryPath(t), reedengine.ServerName(h.Path))
	return h
}

// statusStrand returns the tracked strand with the given guid from a `status` JSON envelope.
// It also reports whether the strand was found.
func statusStrand(t *testing.T, statusJSON []byte, guid string) (map[string]any, bool) {
	t.Helper()
	var result map[string]any
	if err := json.Unmarshal(statusJSON, &result); err != nil {
		t.Fatalf("parse status result: %v", err)
	}
	strands, _ := result["strands"].([]any)
	for _, s := range strands {
		strand, _ := s.(map[string]any)
		if strand["guid"] == guid {
			return strand, true
		}
	}
	return nil, false
}

// waitServerGone blocks until the tmux server on socket or its session is gone, and fails the test after a timeout.
// tmux's kill-server is asynchronous: it returns before the socket is released.
// A test that simulates a crash must wait for the server to die before it exercises recovery, or it races the teardown.
// The deadline is sized for a saturated CPU, where concurrent suites starve short fixed waits.
func waitServerGone(t *testing.T, tmuxPath, socket, session string) {
	t.Helper()
	const timeout = 30 * time.Second
	deadline := time.Now().Add(timeout)
	for {
		if err := execkit.Command(tmuxPath, "-L", socket, "has-session", "-t", session).Run(); err != nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("tmux server still up %s after kill-server (socket %s)", timeout, socket)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// listPaneLines returns the list-panes rows of every window of the session as
// "<pane_id> <pane_dead> <pane_top> <pane_height>" strings.
func listPaneLines(t *testing.T, tmuxPath, socket, session string) []string {
	t.Helper()
	out, err := execkit.Command(tmuxPath, "-L", socket, "list-panes", "-s", "-t", session,
		"-F", "#{pane_id} #{pane_dead} #{pane_top} #{pane_height}").Output()
	if err != nil {
		t.Fatalf("list-panes: %v", err)
	}
	var lines []string
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	return lines
}

// socketAndSession returns the socket and session names that `status` reports.
// It also registers a cleanup that kills the tmux server on that socket.
func socketAndSession(t *testing.T) (socket, session string) {
	t.Helper()
	return socketAndSessionIn(t, "")
}

// executeReedIn runs the reed command tree on args with cwd as its working directory.
// An empty cwd runs on the process working directory.
func executeReedIn(cwd string, out io.Writer, args []string) int {
	if cwd == "" {
		return clihelp.Execute(Command(), out, args)
	}
	return clihelp.ExecuteIn(Command(), cwd, out, args)
}

// socketAndSessionIn returns the socket and session names that `status` reports, run from cwd.
// It also registers a cleanup that kills the tmux server on that socket.
func socketAndSessionIn(t *testing.T, cwd string) (socket, session string) {
	t.Helper()
	var out bytes.Buffer
	if code := executeReedIn(cwd, &out, []string{"status"}); code != 0 {
		t.Fatalf("status = %d; want 0, output: %s", code, out.String())
	}
	var result map[string]any
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatalf("parse status result: %v", err)
	}
	socket, _ = result["socket"].(string)
	session, _ = result["session"].(string)
	if socket == "" || session == "" {
		t.Fatalf("status result missing socket/session: %v", result)
	}
	// Only a registration of the hub's key before the first boot makes the server hermetic;
	// this call covers a test that did not register the key.
	tmuxkit.KillOnCleanup(t, tmuxBinaryPath(t), socket)
	return socket, session
}

// smokeReapLaunchCmd returns the OS-appropriate long-running command line for a reap assertion.
// On Windows it is a long-lived pwsh host; on POSIX it is `sleep 300`.
// The command is typed into the pane's shell, so #{pane_pid} is that shell (bash on POSIX), not the command.
// It must run, so that the reap has a real child of that shell to find and track;
// otherwise the reap passes trivially, since tmux kills only the idle shell.
func smokeReapLaunchCmd() string {
	if runtime.GOOS == "windows" {
		return "pwsh -NoExit -Command Write-Host ready"
	}
	return "sleep 300"
}

// smokeMarkerLaunchCmd returns the OS-appropriate command line that prints marker into the pane and then stays alive,
// so a later capture or attach can find it.
// The command leaves one long-lived process on either OS.
func smokeMarkerLaunchCmd(marker string) string {
	if runtime.GOOS == "windows" {
		return fmt.Sprintf("pwsh -NoExit -Command Write-Host %s", marker)
	}
	return fmt.Sprintf("bash -c 'echo %s; exec sleep 300'", marker)
}

// harnessShellBinaryPath returns the interactive shell that an attach harness session runs in.
// It is pwsh on Windows, and on POSIX it is bash, taken from the LYM_REED_SHELL override or a PATH lookup.
// It skips the calling test when bash is absent.
// It hosts the nested attach handover, so it must be a real interactive shell.
func harnessShellBinaryPath(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		return pwshBinaryPath(t)
	}
	if override := os.Getenv("LYM_REED_SHELL"); override != "" {
		return override
	}
	path, err := exec.LookPath("bash")
	if err != nil {
		t.Skipf("no bash found on PATH for the harness pane shell (set LYM_REED_SHELL to override): %v", err)
	}
	return path
}

// smokeAttachInvokeLine returns the OS-appropriate line that the harness pane types to run lymExe's attach handover.
// The line first unsets TMUX_SESSION, because tmux refuses to nest a client into a session it runs inside;
// then it echoes the exit code.
// It uses pwsh syntax on Windows and POSIX syntax elsewhere.
func smokeAttachInvokeLine(lymExe string) string {
	if runtime.GOOS == "windows" {
		return fmt.Sprintf(`$env:TMUX_SESSION=$null; & '%s' reed attach; Write-Host ATTACH-EXIT:$LASTEXITCODE`, lymExe)
	}
	return fmt.Sprintf(`unset TMUX_SESSION; '%s' reed attach; echo ATTACH-EXIT:$?`, lymExe)
}

// smokeInvokeLine returns the OS-appropriate line that runs bin with args, typed literally into the pane's own shell.
// On Windows it uses pwsh's call operator, `& 'bin' 'arg' ...`.
// On POSIX it invokes directly, `'bin' 'arg' ...`.
// A leading `&` is bash's background-job operator, so it is a syntax error there.
func smokeInvokeLine(bin string, args ...string) string {
	quoted := make([]string, 0, len(args)+1)
	quoted = append(quoted, "'"+bin+"'")
	for _, a := range args {
		quoted = append(quoted, "'"+a+"'")
	}
	if runtime.GOOS == "windows" {
		return "& " + strings.Join(quoted, " ")
	}
	return strings.Join(quoted, " ")
}

// addStrand runs `add` with the given extra flags and returns the new guid.
func addStrand(t *testing.T, cmdStr string, extra ...string) string {
	t.Helper()
	return addStrandIn(t, "", cmdStr, extra...)
}

// addStrandIn runs `add` with the given extra flags and cwd as its working directory, and returns the new guid.
// An empty cwd leaves the run on the process working directory.
func addStrandIn(t *testing.T, cwd, cmdStr string, extra ...string) string {
	t.Helper()
	var out bytes.Buffer
	args := append([]string{"add", "--cmd", cmdStr}, extra...)
	if code := executeReedIn(cwd, &out, args); code != 0 {
		t.Fatalf("add %v = %d; want 0, output: %s", extra, code, out.String())
	}
	var result map[string]any
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatalf("parse add result: %v", err)
	}
	guid, _ := result["guid"].(string)
	if guid == "" {
		t.Fatalf("add result missing guid: %v", result)
	}
	return guid
}

// serverPID returns the OS pid of the tmux server that holds session on socket.
func serverPID(t *testing.T, tmuxPath, socket, session string) int {
	t.Helper()
	out, err := execkit.Command(tmuxPath, "-L", socket, "display-message", "-p", "-t", session, "#{pid}").Output()
	if err != nil {
		t.Fatalf("display-message #{pid}: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatalf("parse server pid %q: %v", out, err)
	}
	return pid
}

// processGone reports whether pid no longer names a running process.
func processGone(pid int) bool {
	if runtime.GOOS != "windows" {
		return !posixProcessAlive(pid)
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		return true
	}
	done := make(chan struct{})
	go func() {
		_, _ = proc.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-time.After(100 * time.Millisecond):
		return false
	}
}

// paneProcessTree returns the OS pids of the session's pane child processes and their full descendant subtrees.
func paneProcessTree(t *testing.T, tmuxPath, socket, session string) []int {
	t.Helper()
	out, err := execkit.Command(tmuxPath, "-L", socket, "list-panes", "-s", "-t", session, "-F", "#{pane_pid}").Output()
	if err != nil {
		t.Fatalf("list-panes #{pane_pid}: %v", err)
	}
	var roots []int
	for _, field := range strings.Fields(string(out)) {
		pid, err := strconv.Atoi(field)
		if err != nil {
			t.Fatalf("parse pane pid %q: %v", field, err)
		}
		roots = append(roots, pid)
	}
	pids, err := processClosure(t, roots)
	if err != nil {
		t.Fatalf("compute pane process tree: %v", err)
	}
	return pids
}

// panePaneSubtree returns the OS pids of a single pane's child process and its full descendant subtree.
func panePaneSubtree(t *testing.T, tmuxPath, socket, session, paneID string) []int {
	t.Helper()
	pids, err := processClosure(t, []int{paneRootPID(t, tmuxPath, socket, session, paneID)})
	if err != nil {
		t.Fatalf("compute pane subtree: %v", err)
	}
	return pids
}

// processClosure returns roots and all their descendants.
// It skips the calling test on a Windows machine without PowerShell 7.
func processClosure(t *testing.T, roots []int) ([]int, error) {
	t.Helper()
	if len(roots) == 0 {
		return nil, nil
	}
	if runtime.GOOS != "windows" {
		return linuxDescendantClosure(roots), nil
	}
	literals := make([]string, len(roots))
	for i, pid := range roots {
		literals[i] = strconv.Itoa(pid)
	}
	script := fmt.Sprintf(`$roots=@(%s)
$all=Get-CimInstance Win32_Process | Select-Object ProcessId,ParentProcessId
$acc=New-Object System.Collections.Generic.HashSet[int]
foreach($r in $roots){[void]$acc.Add([int]$r)}
$changed=$true
while($changed){$changed=$false;foreach($p in $all){if($acc.Contains([int]$p.ParentProcessId) -and -not $acc.Contains([int]$p.ProcessId)){[void]$acc.Add([int]$p.ProcessId);$changed=$true}}}
$acc`, strings.Join(literals, ","))
	out, err := execkit.Command(pwshBinaryPath(t), "-NoProfile", "-NonInteractive", "-Command", script).Output()
	if err != nil {
		return nil, fmt.Errorf("list the processes: %w", err)
	}
	var pids []int
	for _, field := range strings.Fields(string(out)) {
		pid, err := strconv.Atoi(field)
		if err != nil {
			return nil, fmt.Errorf("parse process id: %w", err)
		}
		pids = append(pids, pid)
	}
	return pids, nil
}

// tmuxSocketPids returns the OS pids of every tmux process whose command line names the given -L socket.
func tmuxSocketPids(t *testing.T, tmuxPath, socket string) []int {
	t.Helper()
	if runtime.GOOS != "windows" {
		return linuxTmuxSocketPids(tmuxPath, socket)
	}
	pwshPath := pwshBinaryPath(t)
	script := fmt.Sprintf(
		`(Get-CimInstance Win32_Process -Filter "Name='psmux.exe'" | Where-Object { $_.CommandLine -match [regex]::Escape('-L %s') }).ProcessId`,
		socket)
	out, err := execkit.Command(pwshPath, "-NoProfile", "-NonInteractive", "-Command", script).Output()
	if err != nil {
		return nil
	}
	var pids []int
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if p, perr := strconv.Atoi(strings.TrimSpace(l)); perr == nil && p > 0 {
			pids = append(pids, p)
		}
	}
	return pids
}

// reapHarnessServer tears down the test's private harness tmux server and waits for its process subtree to exit.
// A watchdog daemon an attach spawned in the subtree is killed rather than waited for.
// It detaches into its own session and exits only on its own production idle schedule.
func reapHarnessServer(t *testing.T, tmuxPath, socket string) {
	t.Helper()
	servers := tmuxSocketPids(t, tmuxPath, socket)
	subtree, err := processClosure(t, servers)
	if err != nil {
		subtree = servers
	}
	_ = execkit.Command(tmuxPath, "-L", socket, "kill-server").Run()
	deadline := time.Now().Add(20 * time.Second)
	for _, pid := range subtree {
		if argv, ok := testmain.ProcArgv(pid); runtime.GOOS != "windows" && ok && testmain.IsWatchdog(argv) {
			if p, err := os.FindProcess(pid); err == nil {
				_ = p.Kill()
			}
			continue
		}
		for !processGone(pid) {
			if time.Now().After(deadline) {
				if p, err := os.FindProcess(pid); err == nil {
					_ = p.Kill()
				}
				time.Sleep(500 * time.Millisecond)
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
}

// capturePane returns the rendered content of the target pane on socket.
func capturePane(t *testing.T, tmuxPath, socket, target string) string {
	t.Helper()
	out, err := execkit.Command(tmuxPath, "-L", socket, "capture-pane", "-p", "-t", target).Output()
	if err != nil {
		t.Fatalf("capture-pane -t %s: %v", target, err)
	}
	return string(out)
}

// sendKeysLine types text literally into the target pane and submits it with Enter.
func sendKeysLine(t *testing.T, tmuxPath, socket, target, text string) {
	t.Helper()
	if err := execkit.Command(tmuxPath, "-L", socket, "send-keys", "-t", target, "-l", text).Run(); err != nil {
		t.Fatalf("send-keys -l %q: %v", text, err)
	}
	if err := execkit.Command(tmuxPath, "-L", socket, "send-keys", "-t", target, "Enter").Run(); err != nil {
		t.Fatalf("send-keys Enter: %v", err)
	}
}

// pollPaneContains blocks until the target pane contains want, and fails the test if timeout elapses first.
func pollPaneContains(t *testing.T, tmuxPath, socket, target, want string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	last := ""
	for {
		last = capturePane(t, tmuxPath, socket, target)
		if strings.Contains(last, want) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("pane %s never showed %q within %s; last capture:\n%s", target, want, timeout, last)
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// paneEventuallyContains reports whether the target pane comes to contain want.
func paneEventuallyContains(t *testing.T, tmuxPath, socket, target, want string, timeout time.Duration) bool {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if strings.Contains(capturePane(t, tmuxPath, socket, target), want) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(1 * time.Second)
	}
}

// materializeSibling clones h's code bare origin into a second worktree under the hub directory h.Path.
// The clone sits directly under h.Path, not under the hub's parent,
// so it resolves to the same hub as the prime worktree and shares its per-hub tmux socket.
// The clone is a plain repo rather than a hub, and it carries a seeded reed config.
func materializeSibling(t *testing.T, h *hubforge.Hub, name string) string {
	t.Helper()
	sibling := filepath.Join(h.Path, name)
	gitkit.MustRun(t, h.Path, "git", "clone", h.CodeBare, sibling)
	gitkit.MustRun(t, sibling, "git", "config", "user.email", "test@test.com")
	gitkit.MustRun(t, sibling, "git", "config", "user.name", "Test")
	gitkit.CommitFile(t, sibling, configengine.ConfigFileRel("reed"), reedengine.ConfigTemplate(), "seed config")
	return sibling
}

// sessionAlive reports whether the named session currently exists on the socket.
func sessionAlive(tmuxPath, socket, session string) bool {
	return execkit.Command(tmuxPath, "-L", socket, "has-session", "-t", session).Run() == nil
}

// waitSessionUp blocks until the named session is up on the socket, and fails the test after a timeout.
func waitSessionUp(t *testing.T, tmuxPath, socket, session string) {
	t.Helper()
	const timeout = 60 * time.Second
	deadline := time.Now().Add(timeout)
	for {
		if sessionAlive(tmuxPath, socket, session) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("session %s never came up on socket %s within %s", session, socket, timeout)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// paneLiveOnSession reports whether paneID is live on the session.
func paneLiveOnSession(lines []string, paneID string) bool {
	for _, l := range lines {
		fields := strings.Fields(l)
		if len(fields) >= 2 && fields[0] == paneID && fields[1] == "0" {
			return true
		}
	}
	return false
}

// paneRootPID returns a pane's root process id on the socket.
func paneRootPID(t *testing.T, tmuxPath, socket, session, paneID string) int {
	t.Helper()
	out, err := execkit.Command(tmuxPath, "-L", socket, "list-panes", "-s", "-t", session,
		"-F", "#{pane_id} #{pane_pid}").Output()
	if err != nil {
		t.Fatalf("list-panes #{pane_id} #{pane_pid}: %v", err)
	}
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		fields := strings.Fields(strings.TrimSpace(l))
		if len(fields) == 2 && fields[0] == paneID {
			pid, perr := strconv.Atoi(fields[1])
			if perr != nil {
				t.Fatalf("parse pane pid %q: %v", fields[1], perr)
			}
			return pid
		}
	}
	t.Fatalf("pane %s not found in list-panes output %q", paneID, out)
	return 0
}

// paneIDForStrandIn runs `status` with cwd as the working directory and returns the pane id of the tracked strand guid.
func paneIDForStrandIn(t *testing.T, cwd, guid string) string {
	t.Helper()
	var out bytes.Buffer
	if code := clihelp.ExecuteIn(Command(), cwd, &out, []string{"status"}); code != 0 {
		t.Fatalf("status = %d; want 0, output: %s", code, out.String())
	}
	strand, ok := statusStrand(t, out.Bytes(), guid)
	if !ok {
		t.Fatalf("status missing strand %s: %s", guid, out.String())
	}
	paneID, _ := strand["paneId"].(string)
	if paneID == "" {
		t.Fatalf("strand %s has no pane: %s", guid, out.String())
	}
	return paneID
}

// paneCurrentPath returns a pane's own current working directory.
func paneCurrentPath(t *testing.T, tmuxPath, socket, paneID string) string {
	t.Helper()
	out, err := execkit.Command(tmuxPath, "-L", socket, "display-message", "-p", "-t", paneID, "#{pane_current_path}").Output()
	if err != nil {
		t.Fatalf("display-message #{pane_current_path} for %s: %v", paneID, err)
	}
	return strings.TrimSpace(string(out))
}

// harnessOnlyPaneID returns the sole pane id of a freshly-booted harness session.
func harnessOnlyPaneID(t *testing.T, tmuxPath, socket, session string) string {
	t.Helper()
	out, err := execkit.Command(tmuxPath, "-L", socket, "list-panes", "-s", "-t", session, "-F", "#{pane_id}").Output()
	if err != nil {
		t.Fatalf("list-panes #{pane_id}: %v", err)
	}
	lines := strings.Fields(strings.TrimSpace(string(out)))
	if len(lines) != 1 {
		t.Fatalf("harness session %s has %d panes; want exactly 1 (output: %q)", session, len(lines), out)
	}
	return lines[0]
}

// serverProcCountForSession counts the server processes backing a session on the socket.
func serverProcCountForSession(t *testing.T, tmuxPath, socket, session string) int {
	t.Helper()
	if runtime.GOOS != "windows" {
		if execkit.Command(tmuxPath, "-L", socket, "has-session", "-t", session).Run() != nil {
			return 0
		}
		return len(linuxTmuxSocketPids(tmuxPath, socket))
	}
	pwshPath := pwshBinaryPath(t)
	needle := fmt.Sprintf("-s %s -L %s", session, socket)
	script := fmt.Sprintf(
		`(Get-CimInstance Win32_Process -Filter "Name='psmux.exe'" | Where-Object { $_.CommandLine -match [regex]::Escape('%s') }).ProcessId`,
		needle)
	out, err := execkit.Command(pwshPath, "-NoProfile", "-NonInteractive", "-Command", script).Output()
	if err != nil {
		return -1
	}
	count := 0
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if p, perr := strconv.Atoi(strings.TrimSpace(l)); perr == nil && p > 0 {
			count++
		}
	}
	return count
}

// waitServerProcCountForSession blocks until want server processes back the session, and fails the test after a timeout.
func waitServerProcCountForSession(t *testing.T, tmuxPath, socket, session string, want int) {
	t.Helper()
	const timeout = 60 * time.Second
	deadline := time.Now().Add(timeout)
	for {
		if got := serverProcCountForSession(t, tmuxPath, socket, session); got == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("session %s backing-server count never reached %d within %s (got %d)", session, want, timeout, serverProcCountForSession(t, tmuxPath, socket, session))
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// assertSiblingStaysLive fails the test if the sibling loses its session, pane, server pid, or agent process within dur.
func assertSiblingStaysLive(t *testing.T, tmuxPath, socket, session, paneID string, wantServerPID, agentPID int, dur time.Duration) {
	t.Helper()
	deadline := time.Now().Add(dur)
	for {
		if !sessionAlive(tmuxPath, socket, session) {
			t.Fatalf("sibling session %s died after down in the other worktree — down killed the shared-socket server set", session)
		}
		if lines := listPaneLines(t, tmuxPath, socket, session); !paneLiveOnSession(lines, paneID) {
			t.Fatalf("sibling pane %s not live after down in the other worktree; panes=%v", paneID, lines)
		}
		if pid := serverPID(t, tmuxPath, socket, session); pid != wantServerPID {
			t.Fatalf("sibling backing-server pid changed to %d (was %d) after down in the other worktree — its server was killed or restarted", pid, wantServerPID)
		}
		if processGone(agentPID) {
			t.Fatalf("sibling agent process %d (pane %s root) died after down in the other worktree", agentPID, paneID)
		}
		if time.Now().After(deadline) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// waitSocketFreeOfTmux blocks until no tmux process names the socket, and fails the test after a timeout.
func waitSocketFreeOfTmux(t *testing.T, tmuxPath, socket string) {
	t.Helper()
	const timeout = 30 * time.Second
	deadline := time.Now().Add(timeout)
	for {
		if pids := tmuxSocketPids(t, tmuxPath, socket); len(pids) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("tmux still on socket %s after %s: pids=%v", socket, timeout, tmuxSocketPids(t, tmuxPath, socket))
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// selvagePaneID reads the persisted SelvagePaneID for worktree, and fails the test if it is empty.
// The status output carries no Selvage field, so the id comes from reed.json.
func selvagePaneID(t *testing.T, worktree string) string {
	t.Helper()
	st, err := reedengine.LoadState(filepath.Join(worktree, ".lym"))
	if err != nil || st == nil || st.SelvagePaneID == "" {
		t.Fatalf("LoadState(%s) = (%+v, %v), want a persisted SelvagePaneID", worktree, st, err)
	}
	return st.SelvagePaneID
}

// envelopeError returns the "error" field of a one-line JSON output envelope.
// It returns the message reed produced, not its JSON-escaped rendering, so an assertion compares the real text.
func envelopeError(t *testing.T, envelope []byte) string {
	t.Helper()
	var result map[string]any
	if err := json.Unmarshal(envelope, &result); err != nil {
		t.Fatalf("parse output envelope %s: %v", envelope, err)
	}
	message, _ := result["error"].(string)
	if message == "" {
		t.Fatalf("output envelope %s carries no error message", envelope)
	}
	return message
}

// mustRunReed runs one reed verb in worktree and fails the calling test unless it exits zero.
// It returns the verb's output.
func mustRunReed(t *testing.T, worktree string, args ...string) []byte {
	t.Helper()
	var out bytes.Buffer
	if code := clihelp.ExecuteIn(Command(), worktree, &out, args); code != 0 {
		t.Fatalf("%v = %d; want 0, output: %s", args, code, out.String())
	}
	return out.Bytes()
}

// splitForeignPane splits a pane into session by hand, as an operator does, and returns its pane id.
// reed tracks no such pane.
func splitForeignPane(t *testing.T, tmuxPath, socket, session string) string {
	t.Helper()
	out, err := execkit.Command(tmuxPath, "-L", socket, "split-window", "-t", session, "-P", "-F", "#{pane_id}").Output()
	if err != nil {
		t.Fatalf("foreign split-window: %v", err)
	}
	return strings.TrimSpace(string(out))
}

// pollProcessGone blocks until pid is gone, and fails the test if timeout elapses first.
// kill-pane terminates a pane's process asynchronously.
// A caller that asserts the process is gone must poll rather than sample once right after the killing verb returns.
func pollProcessGone(t *testing.T, pid int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if processGone(pid) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("pid %d still running %s after the pane that held it was reaped", pid, timeout)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// runReedCLINoFatal runs the built lym binary with args in dir and returns its combined stdout+stderr.
// A failing exit status of the command does not fail the test.
// The cold-attach scenario needs the exit status and the multiplexer's own error text.
// The terminal-handover tail writes to the OS process's stdio, not to a writer the test controls;
// an in-process capture cannot see that output.
func runReedCLINoFatal(t *testing.T, exe, dir string, timeout time.Duration, args ...string) string {
	t.Helper()
	out, _, err := lymbin.Run(exe, dir, timeout, args...)
	if err != nil {
		t.Fatalf("lym %v: %v", args, err)
	}
	return out
}

// waitForCondition blocks until cond reports true, and fails the test if timeout elapses first.
func waitForCondition(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("condition not met within %s", timeout)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// stopWatchedSession cancels ws and waits for every goroutine it started to return.
// A goroutine still reading the session writes under the worktree,
// so a test that returns without this wait can race its temp directory's removal.
func stopWatchedSession(t *testing.T, ws watchedSession) {
	t.Helper()
	ws.cancel()
	stopped := make(chan struct{})
	go func() {
		ws.running.Wait()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(30 * time.Second):
		t.Error("the watched session's goroutines did not return within 30s of its cancel")
	}
}

// fakeStrandOps records the calls the down and remove verbs make, in order.
type fakeStrandOps struct {
	calls     *[]string
	removed   reedengine.Removed
	removeErr error
	markErrs  map[bool]error
	down      reedengine.DownResult
	downErr   error
	downCalls int
}

// Down counts the call and returns the preset result and error.
func (f *fakeStrandOps) Down() (reedengine.DownResult, error) {
	f.downCalls++
	return f.down, f.downErr
}

// ResolveStrandGUID records the call and returns "guid-" followed by name.
func (f *fakeStrandOps) ResolveStrandGUID(name string) (string, error) {
	*f.calls = append(*f.calls, "resolve "+name)
	return "guid-" + name, nil
}

// MarkRetiring records the call and returns the error preset for that retiring value.
func (f *fakeStrandOps) MarkRetiring(guid string, retiring bool) error {
	*f.calls = append(*f.calls, fmt.Sprintf("mark %s %v", guid, retiring))
	return f.markErrs[retiring]
}

// RemoveStrand records the call and returns the preset result and error.
func (f *fakeStrandOps) RemoveStrand(guid string, recursive bool, _ string) (reedengine.Removed, error) {
	*f.calls = append(*f.calls, "remove "+guid)
	return f.removed, f.removeErr
}

// Status returns an empty result without recording the call.
func (f *fakeStrandOps) Status() (reedengine.StatusResult, error) {
	return reedengine.StatusResult{}, nil
}

// linuxDescendantClosure expands roots to roots-plus-their-transitive-descendants.
// It degrades to the bare roots if the process table cannot be read.
func linuxDescendantClosure(roots []int) []int {
	if len(roots) == 0 {
		return nil
	}
	pidToPPID := make(map[int]int)
	for _, pid := range testmain.Pids() {
		if ppid, ok := testmain.ProcPPID(pid); ok {
			pidToPPID[pid] = ppid
		}
	}
	if len(pidToPPID) == 0 {
		return roots
	}
	accepted := make(map[int]bool, len(roots))
	for _, r := range roots {
		accepted[r] = true
	}
	maxPasses := len(pidToPPID) + 1
	for pass := 0; pass < maxPasses; pass++ {
		changed := false
		for pid, ppid := range pidToPPID {
			if accepted[pid] {
				continue
			}
			if accepted[ppid] {
				accepted[pid] = true
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	out := make([]int, 0, len(accepted))
	for pid := range accepted {
		out = append(out, pid)
	}
	return out
}

// linuxArgvHasBinary reports whether argv contains binary's base name as one of its elements.
func linuxArgvHasBinary(argv []string, binary string) bool {
	want := filepath.Base(binary)
	for _, a := range argv {
		if filepath.Base(a) == want {
			return true
		}
	}
	return false
}

// linuxArgvHasFlagValue reports whether argv contains flag immediately followed by an element equal to value.
func linuxArgvHasFlagValue(argv []string, flag, value string) bool {
	for i, a := range argv {
		if a == flag && i+1 < len(argv) && argv[i+1] == value {
			return true
		}
	}
	return false
}

// linuxTmuxSocketPids returns the pids of every process whose argv names binary and a "-L socket" pair.
func linuxTmuxSocketPids(binary, socket string) []int {
	var out []int
	for _, pid := range testmain.Pids() {
		argv, ok := testmain.ProcArgv(pid)
		if !ok {
			continue
		}
		if linuxArgvHasBinary(argv, binary) && linuxArgvHasFlagValue(argv, "-L", socket) {
			out = append(out, pid)
		}
	}
	return out
}
