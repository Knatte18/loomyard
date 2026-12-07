//go:build linux

// survey_linux_test.go walks the steps of a hub's life over one hub and records what each step did.
// The walk inside a closed area runs under strace.
// It leaves the trace, the step times and each step's output in a raw directory, which the study's table builder reads.
// The same steps also run over a hub with no area and no trace, to check the rig alone.
// The study is docs/research/area-outside-needs-survey.md.

package areacli_test

import (
	"bufio"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/loomyard/docs/research/platform/area-outside-needs-survey/areatrace"
	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/shuttleengine/claudeengine"
	"github.com/Knatte18/loomyard/internal/slackengine"
	"github.com/Knatte18/loomyard/internal/testkit/farmkit"
	"github.com/Knatte18/loomyard/internal/testkit/llmkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	// surveyStepWait bounds one step's wait on a process, a pane or a socket; a traced process runs several times slower.
	surveyStepWait = 3 * time.Minute
	// surveyRunWait bounds the wait on the whole darn run.
	surveyRunWait = 12 * time.Minute
	// surveySlug is the slug of the fixture task the walk runs.
	surveySlug = "survey-hello"
	// surveyRawDir is the directory under the repository root that takes each walk's raw directory.
	surveyRawDir = ".scratch/area-survey"
	// surveyStubOutput opens the name of the file a stand-in agent session writes its commands' results to.
	surveyStubOutput = "survey-stub-"
	// printModeError is what Claude Code prints when it takes its standard input for no terminal.
	printModeError = "Input must be provided"
)

// surveySummary is the change description the stand-in writer leaves.
const surveySummary = "# Add a hello file\n\nAdds hello.txt, which holds one greeting line.\n\n" +
	"## Merge danger\n\n**Door:** two-way\n**Blast radius:** docs\n"

// surveyWalk is one walk over a hub: its rig, where its records go and how its panes are reached.
type surveyWalk struct {
	rig *areaRig
	// inArea reports whether the hub runs in a closed area, traced by strace.
	inArea bool
	// raw is the directory that takes the walk's records.
	raw string
	// base is the directory that holds the rig user's home, temp directories and binaries.
	base string
	// socket is the socket of the hub's tmux server.
	socket string
	// session is the tmux session of the prime worktree.
	session string
	// branch is the branch the fixture task lands on.
	branch string
	steps  *os.File
	// terminals stand in for the operator's terminals outside the area.
	terminals *hostTerminals
	panes     int
	// path is the PATH of the rig's user.
	// tmux gives a pane it starts for a client that client's PATH, so each pane command sets this one first.
	path string
	// trace receives the end of the strace that follows the area's processes.
	trace chan error
	// agent is the socket that stands for the user's ssh agent.
	agent string
	// shell is the pane of the prime's session that runs a shell, empty until a step has found it.
	shell string
	// before is the commit the landing branch named in the hub's bare origin when the walk began.
	before string
	// untraced reports that the area's start under strace failed, so the walk goes on with no trace.
	untraced bool
}

// target is the pane the walk types into and reads.
// It is the prime's shell pane, or the session's active pane before one is known.
func (w *surveyWalk) target() string {
	if w.shell != "" {
		return w.shell
	}
	return "=" + w.session + ":"
}

// findShellPane sets the walk's shell pane to the pane of the prime's session that runs a shell, and answers the panes.
// A session with no such pane gets one split off, as an operator's own split makes one.
func (w *surveyWalk) findShellPane() string {
	listing := ""
	for range 2 {
		listing, _ = w.tmux("list-panes", "-s", "-t", "="+w.session, "-F", "#{pane_id} #{pane_current_command} #{pane_title}")
		for _, line := range strings.Split(listing, "\n") {
			fields := strings.Fields(line)
			if len(fields) >= 2 && (fields[1] == "bash" || fields[1] == "sh" || fields[1] == "zsh") {
				w.shell = fields[0]
				return listing
			}
		}
		_, _ = w.tmux("split-window", "-d", "-t", "="+w.session+":")
		time.Sleep(2 * time.Second)
	}
	return listing
}

// snapshot records every pane of the hub's server with its screen, and every session events file under the hub.
// It tells what a step that did not end was waiting on.
func (w *surveyWalk) snapshot(t *testing.T, name string) {
	t.Helper()
	listing, _ := w.tmux("list-panes", "-a", "-F", "#{pane_id} #{session_name}:#{window_index}.#{pane_index} #{pane_current_command} #{pane_start_command}")
	text := listing + "\n"
	for _, line := range strings.Split(listing, "\n") {
		if fields := strings.Fields(line); len(fields) > 0 {
			screen, _ := w.tmux("capture-pane", "-p", "-J", "-S", "-60", "-t", fields[0])
			text += "== pane " + line + "\n" + screen + "\n"
		}
	}
	_ = filepath.WalkDir(w.rig.hub.Path, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || (entry.Name() != "events.jsonl" && entry.Name() != "settings.json") {
			return nil
		}
		if data, err := os.ReadFile(path); err == nil {
			text += "== " + path + "\n" + tail(string(data), 3000) + "\n"
		}
		return nil
	})
	w.save(t, name, text)
}

// newSurveyWalk builds the rig of a walk and shapes its user's home the way an operator's is.
// It skips the test on a host that lacks what the walk needs.
func newSurveyWalk(t *testing.T, inArea bool) *surveyWalk {
	t.Helper()
	claude := llmkit.Claude(t, "LYM_REED_CLAUDE")
	kind := "shakedown"
	if inArea {
		kind = "walk"
		if abi, err := areaengine.LandlockABI(); areaengine.CheckKernel(abi, err) != nil {
			t.Skipf("an area needs Landlock ABI 9, and this kernel answers ABI %d (%v)", abi, err)
		}
		if out, err := exec.Command("busctl", "--user", "status").CombinedOutput(); err != nil {
			t.Skipf("an area needs the user bus, which busctl --user cannot reach: %v: %.200s", err, out)
		}
		if _, err := exec.LookPath("strace"); err != nil {
			t.Skip("strace is not on PATH")
		}
	}
	realHome := os.Getenv("HOME")
	rig := newAreaRig(t)
	prime := rig.hub.PrimeWorktree()
	base := filepath.Dir(filepath.Dir(rig.lym))
	packageDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	raw := filepath.Join(packageDir, "..", "..", filepath.FromSlash(surveyRawDir), kind+"-"+time.Now().UTC().Format("20060102T150405Z"))
	mkdirAll(t, filepath.Join(raw, "trace"))
	steps, err := os.Create(filepath.Join(raw, "steps.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = steps.Close() })
	branch, err := gitexec.Run([]string{"rev-parse", "--abbrev-ref", "HEAD"}, prime)
	if err != nil {
		t.Fatal(err)
	}
	w := &surveyWalk{
		rig: rig, inArea: inArea, raw: raw, base: base, session: reedengine.SessionName(prime),
		branch: strings.TrimSpace(branch), steps: steps, trace: make(chan error, 1),
		socket: filepath.Join(base, "m", fmt.Sprintf("tmux-%d", os.Getuid()), rig.key),
	}
	if inArea {
		w.socket = rig.socket()
	}

	// The dot files stand for the operator's, and each rc file says so when a shell reads it.
	for _, name := range []string{".bashrc", ".profile", ".bash_profile"} {
		writeFile(t, filepath.Join(rig.home, name), "export SURVEY_RC=\"$SURVEY_RC "+name+"\"\necho survey-read-"+name+"\n")
	}
	writeFile(t, filepath.Join(rig.home, ".ssh", "known_hosts"), "github.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl\n")
	writeFile(t, filepath.Join(rig.home, ".ssh", "config"), "Host *\n\tServerAliveInterval 60\n")
	// Claude Code is installed in the user's home as its installer places it: a versioned binary behind a link.
	resolved, err := filepath.EvalSymlinks(claude)
	if err != nil {
		t.Fatal(err)
	}
	installed := filepath.Join(rig.home, ".local", "share", "claude", "versions", filepath.Base(resolved))
	copyBinary(t, resolved, installed)
	mkdirAll(t, filepath.Join(rig.home, ".local", "bin"))
	if err := os.Symlink(installed, filepath.Join(rig.home, ".local", "bin", "claude")); err != nil {
		t.Fatal(err)
	}
	// A konsole of the test's own takes the place of the desktop's, so no window opens on the desktop.
	fakeBin := filepath.Join(base, "fakebin")
	writeFile(t, filepath.Join(fakeBin, "konsole"), "#!/bin/sh\necho \"$(date +%s.%N) konsole $*\" >> '"+filepath.Join(raw, "konsole.log")+"'\n")
	if err := os.Chmod(filepath.Join(fakeBin, "konsole"), 0o700); err != nil {
		t.Fatal(err)
	}
	stub := filepath.Join(filepath.Dir(rig.lym), "stub-claude")
	writeFile(t, stub, surveyStubScript(w.branch))
	if err := os.Chmod(stub, 0o700); err != nil {
		t.Fatal(err)
	}
	// No directory of the real user's home stays on PATH, so a bare lym or claude is the rig's.
	path := []string{fakeBin, filepath.Dir(rig.lym), filepath.Join(rig.home, ".local", "bin")}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if realHome == "" || (dir != realHome && !strings.HasPrefix(dir, realHome+string(filepath.Separator))) {
			path = append(path, dir)
		}
	}
	w.path = strings.Join(path, string(os.PathListSeparator))
	// The agent socket is the test's own, and the walk's ssh command takes its key from the rig's home alone.
	// Together they keep the real user's keys out, with an area and without one.
	agent := filepath.Join(base, "agent.sock")
	listen(t, agent)
	w.agent = agent
	rig.env = append(rig.env,
		"PATH="+w.path,
		"LYM_SHUTTLE_CLAUDE="+stub,
		"HTTPS_PROXY=http://"+startRecordingProxy(t, filepath.Join(raw, "proxy.log")),
		farmlisten.TestWaitEnv+"=1s",
		areaengine.SSHAgentSocketEnv+"="+agent,
	)

	// Account 1 is the default account and account 2 a second one, neither with a login a session can use yet.
	// The home of a hub in an area holds a placeholder login that no session of the area reads.
	hostSetup := filepath.Join(rig.home, ".claude")
	mkdirAll(t, hostSetup)
	if inArea {
		writeFile(t, filepath.Join(hostSetup, ".credentials.json"), "{}")
	}
	for _, number := range []string{"1", "2"} {
		rig.mustRun(t, prime, "claude", "account", "register", number)
	}
	first := filepath.Join(rig.home, ".claude-account1")
	if err := os.RemoveAll(first); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(hostSetup, first); err != nil {
		t.Fatal(err)
	}

	w.terminals = newHostTerminals(t, rig, filepath.Join(base, "host.sock"))
	writeFile(t, filepath.Join(raw, "paths.tsv"), strings.Join([]string{
		"HUB\t" + rig.hub.Path, "AREAROOT\t" + rig.areaRoot, "HOME\t" + rig.home, "BASE\t" + base,
		"CODEBARE\t" + rig.hub.CodeBare, "RECORDSBARE\t" + rig.hub.RecordsBare, "REALHOME\t" + realHome,
	}, "\n")+"\n")
	t.Cleanup(func() { w.end(t) })
	return w
}

// surveyStubScript is the shell script that stands in for the claude binary of every agent session.
// A launch that names no session is the operator's own, and the script becomes the real claude of the user's home.
// For a session it records a session start and draws an idle input box.
// It then takes its first argument and every line typed into it as one turn each, and ends each with a new box.
// A turn that points at the darn writer's prompt first runs the commands a writer runs.
// It commits one file and writes the change description.
// It lints its comments from where its branch left parentBranch.
// It writes each command's output and exit code to a file under the session's temp directory.
func surveyStubScript(parentBranch string) string {
	const backtick = "`"
	return `#!/bin/sh
case " $* " in *" --session-id "*) ;; *) exec "$HOME/.local/bin/claude" "$@" ;; esac
events=
first=
case $1 in -*) ;; *) first=$1 ;; esac
while [ $# -gt 0 ]; do
  if [ "$1" = --settings ]; then
    events=$(grep -o "[^']*events\.jsonl" "$2" | head -1)
    printf '%s\n' '` + claudeengine.SessionStartupPayloadFixture + `' >> "$events"
  fi
  shift
done
box() { printf '%s\n' '` + claudeengine.IdleInputBoxFixture + `'; }
box
out="${TMPDIR:-/tmp}/` + surveyStubOutput + `$$.out"
echo "session in $(pwd)" >> "$out"
run() {
  echo "\$ $*" >> "$out"
  "$@" >> "$out" 2>&1
  echo "exit $?" >> "$out"
}
write_change() {
  description=$(grep -o 'Write the change description to ` + backtick + `[^` + backtick + `]*` + backtick + `' "$1" | head -1 | cut -d'` + backtick + `' -f2)
  cd "${description%/_lym/landing/summary.md}" || echo "no worktree for $description" >> "$out"
  run lym board list
  run lym loom peers
  run lym creel post --parent "the stand-in writer has started"
  run git status --short
  echo hello > hello.txt
  run git add hello.txt
  run git -c user.name=stub -c user.email=stub@example.invalid commit -m "Add a hello file"
  run lym loom lint-comments --base "$(git merge-base HEAD '` + parentBranch + `' 2>> "$out")"
  run lym gate test --gate darn-write
  mkdir -p "$(dirname "$description")"
  printf '%s' '` + surveySummary + `' > "$description"
  run lym loom validate-description
}
turn() {
  echo "turn: $1" >> "$out"
  prompt=$(printf '%s' "$1" | grep -o '[^ "]*prompt\.md' | head -1)
  if [ -n "$prompt" ] && grep -q 'Write the change description to' "$prompt"; then
    write_change "$prompt"
  fi
  box
  sleep 1
  if [ -n "$events" ]; then
    printf '%s\n' '{"hook_event_name":"Stop","last_assistant_message":"done"}' >> "$events"
  fi
}
if [ -n "$first" ]; then
  turn "$first"
fi
while IFS= read -r line; do
  turn "$line"
done
sleep 3600
`
}

// startRecordingProxy runs an HTTP proxy on a loopback port.
// The proxy records the host and port of each request and refuses it.
// It answers the proxy's address, and the proxy ends with the test.
func startRecordingProxy(t *testing.T, logPath string) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
			line, _ := bufio.NewReader(conn).ReadString('\n')
			if log, err := os.OpenFile(logPath, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600); err == nil {
				fmt.Fprintf(log, "%.6f\t%s\n", unixSeconds(time.Now()), strings.TrimSpace(line))
				_ = log.Close()
			}
			_, _ = conn.Write([]byte("HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\n\r\n"))
			_ = conn.Close()
		}
	}()
	return listener.Addr().String()
}

// unixSeconds is at as Unix seconds with a fraction, the form strace stamps its lines with.
func unixSeconds(at time.Time) float64 {
	return float64(at.UnixNano()) / float64(time.Second)
}

// step runs one step of the walk as a subtest and records its times, its outcome and its note.
// A step that fails or aborts leaves the walk going.
func (w *surveyWalk) step(t *testing.T, name string, run func(t *testing.T) (ok bool, note string)) {
	t.Helper()
	start := time.Now()
	outcome, note := "aborted", ""
	t.Run(name, func(t *testing.T) {
		var ok bool
		ok, note = run(t)
		outcome = "failed"
		if ok {
			outcome = "ok"
		}
		t.Logf("step %s: %s: %s", name, outcome, note)
	})
	note = strings.Join(strings.Fields(note), " ")
	fmt.Fprintf(w.steps, "%s\t%.6f\t%.6f\t%s\t%.600s\n", name, unixSeconds(start), unixSeconds(time.Now()), outcome, note)
}

// save writes text as the record called name of the walk.
func (w *surveyWalk) save(t *testing.T, name, text string) {
	t.Helper()
	writeFile(t, filepath.Join(w.raw, name+".txt"), text)
}

// host runs the rig's lym with args in dir from outside the area, and answers its output and exit code.
// The code is -1 when lym did not end within wait.
func (w *surveyWalk) host(dir string, wait time.Duration, args ...string) (string, int) {
	output, code, err := lymbin.RunWithEnv(w.rig.lym, dir, w.rig.env, wait, args...)
	if err != nil {
		return output + "\n" + err.Error(), -1
	}
	return output, code
}

// tmux runs tmux against the hub's server and answers its output.
func (w *surveyWalk) tmux(args ...string) (string, error) {
	out, err := exec.Command(w.rig.tmux, append([]string{"-S", w.socket}, args...)...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// pane runs the shell command in a new session of the hub's server, in the prime worktree.
// It answers the command's output and exit code, and the code -1 when the command did not end within wait.
func (w *surveyWalk) pane(t *testing.T, command string, wait time.Duration) (string, int) {
	t.Helper()
	w.panes++
	stem := filepath.Join(w.rig.hub.Path, "probe", "survey"+strconv.Itoa(w.panes))
	writeFile(t, stem+".sh", "export PATH='"+w.path+"' "+areaengine.SSHAgentSocketEnv+"='"+w.agent+"'\n( "+command+" ) > '"+stem+".out' 2>&1\necho $? > '"+stem+".tmp'\nmv '"+stem+".tmp' '"+stem+".status'\n")
	if out, err := w.tmux("new-session", "-d", "-s", "survey"+strconv.Itoa(w.panes), "-c", w.rig.hub.PrimeWorktree(), "sh '"+stem+".sh'"); err != nil {
		return "tmux new-session: " + err.Error() + ": " + out, -1
	}
	status := ""
	ended := waitUntil(wait, func() bool {
		data, err := os.ReadFile(stem + ".status")
		status = strings.TrimSpace(string(data))
		return err == nil
	})
	output, _ := os.ReadFile(stem + ".out")
	code, err := strconv.Atoi(status)
	if !ended || err != nil {
		return strings.TrimSpace(string(output)), -1
	}
	return strings.TrimSpace(string(output)), code
}

// waitUntil reports whether done held within wait, looking ten times a second.
func waitUntil(wait time.Duration, done func() bool) bool {
	deadline := time.Now().Add(wait)
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for !done() {
		if time.Now().After(deadline) {
			return false
		}
		<-tick.C
	}
	return true
}

// typeLine types text and Enter into the active pane of the prime's session, as an attached operator does.
func (w *surveyWalk) typeLine(text string) error {
	target := w.target()
	if out, err := w.tmux("send-keys", "-t", target, "-l", text); err != nil {
		return fmt.Errorf("type %q: %w: %s", text, err, out)
	}
	if out, err := w.tmux("send-keys", "-t", target, "Enter"); err != nil {
		return fmt.Errorf("type Enter: %w: %s", err, out)
	}
	return nil
}

// screen answers the text of the active pane of the prime's session, with its scrollback.
func (w *surveyWalk) screen() string {
	out, err := w.tmux("capture-pane", "-p", "-J", "-S", "-300", "-t", w.target())
	if err != nil {
		return "capture-pane: " + err.Error() + ": " + out
	}
	return out
}

// screenShows waits until the prime's screen holds needle, and answers the screen and whether it did within wait.
func (w *surveyWalk) screenShows(needle string, wait time.Duration) (string, bool) {
	text := ""
	shown := waitUntil(wait, func() bool {
		text = w.screen()
		return strings.Contains(text, needle)
	})
	return text, shown
}

// tracePrefix is the strace command line a host command of a walk inside an area runs under, as shell words.
// It is empty for a walk with no area.
func (w *surveyWalk) tracePrefix(name string) string {
	if !w.inArea || w.untraced {
		return ""
	}
	words := ""
	for _, word := range areatrace.StraceArgv(filepath.Join(w.raw, "trace", name)) {
		words += "'" + word + "' "
	}
	return words
}

// tail answers the last lines of text that fit in limit bytes, on one line.
func tail(text string, limit int) string {
	text = strings.TrimSpace(text)
	if len(text) > limit {
		text = text[len(text)-limit:]
	}
	return text
}

// end stops the hub and every process the walk left, and waits for the trace to end.
func (w *surveyWalk) end(t *testing.T) {
	t.Helper()
	prime := w.rig.hub.PrimeWorktree()
	if w.inArea {
		w.host(prime, lymTimeout, "area", "stop")
		select {
		case <-w.trace:
		case <-time.After(30 * time.Second):
		}
	} else {
		w.host(prime, lymTimeout, "reed", "down")
	}
	_, _ = runproc.EndRole(fabriclayout.RunProcDir(w.rig.hub.Path), runproc.HubOwner, string(runproc.RoleFarmListener), os.Getpid())
	_, _ = w.tmux("kill-server")
	for _, part := range []string{w.base, w.rig.hub.Path} {
		for _, pid := range running(t, part) {
			_ = unix.Kill(pid, unix.SIGKILL)
		}
	}
}

// startArea turns the hub's area on and starts it under strace, which then follows every process of the area.
// The hub's origins are bare repositories outside the hub, where a real hub's are on the network,
// so the area file grants them.
func (w *surveyWalk) startArea(t *testing.T) (bool, string) {
	t.Helper()
	rig, prime := w.rig, w.rig.hub.PrimeWorktree()
	rig.mustRun(t, prime, "area", "init")
	file := rig.areaFile(t)
	file.Write = []string{rig.hub.CodeBare, rig.hub.RecordsBare}
	rig.writeAreaFile(t, file)
	rig.enableArea(t)
	// The walk's stand-in programs reach the area through these variables, which no default grant keeps.
	rig.addHubGrant(t, "survey-stand-ins", map[string]any{"kind": areaengine.GrantKindEnvKeep, "names": []string{"LYM_REED_CLAUDE", "LYM_SHUTTLE_CLAUDE"}})
	output, err := os.Create(filepath.Join(w.raw, "area-start.txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	// strace works outside the hub, since a start refuses while a process works under the hub outside its area.
	argv := append(areatrace.StraceArgv(filepath.Join(w.raw, "trace", "t")), "env", "-C", prime, rig.lym, "area", "start")
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = w.base
	cmd.Env = append(os.Environ(), rig.env...)
	cmd.Stdout, cmd.Stderr = output, output
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { w.trace <- cmd.Wait() }()
	answered := waitUntil(surveyStepWait, func() bool {
		data, _ := os.ReadFile(output.Name())
		return strings.Contains(string(data), `"ok":`)
	})
	said, _ := os.ReadFile(output.Name())
	started := answered && strings.Contains(string(said), `"ok":true`)
	note := tail(string(said), 400)
	if !started {
		// A start that fails under strace is made again with no trace, so the walk still records its steps.
		w.host(prime, lymTimeout, "area", "stop")
		_ = cmd.Process.Kill()
		w.untraced = true
		again, code := w.host(prime, surveyStepWait, "area", "start")
		started = code == 0
		note = "the traced start failed: " + note + "; started again with no trace: " + tail(again, 300)
	}
	shown, _ := w.host(prime, lymTimeout, "area", "show")
	w.save(t, "area-show", shown)
	return started, note
}

// attach attaches a terminal outside the area to the prime's session, and answers whether a client appeared.
// The client stays attached for the steps that type into the session.
func (w *surveyWalk) attach(t *testing.T) (bool, string) {
	t.Helper()
	clients, traced := "", "traced"
	attachWith := func(prefix string) bool {
		w.terminals.run(t, w.rig.hub.PrimeWorktree(), "unset TMUX; "+prefix+"'"+w.rig.lym+"' reed attach")
		return waitUntil(90*time.Second, func() bool {
			clients, _ = w.tmux("list-clients", "-F", "#{client_name} #{client_pid}")
			return clients != ""
		})
	}
	attached := attachWith(w.tracePrefix("attach"))
	if !attached && w.tracePrefix("attach") != "" {
		// An attach that fails under strace is made again with no trace.
		traced = "the traced attach got no client, so this one runs with no trace"
		attached = attachWith("")
	}
	screen := w.screen()
	w.save(t, "attach-screen", screen)
	panes := w.findShellPane()
	return attached, traced + "; clients: " + clients + "; panes: " + panes + "; shell pane: " + w.shell + "; screen: " + tail(screen, 300)
}

// paneShell types into the prime's shell and records what the shell is, which rc files it read and what its PATH finds.
func (w *surveyWalk) paneShell(t *testing.T) (bool, string) {
	t.Helper()
	for _, line := range []string{
		`echo survey-shell flags=$- shell=$0 rc="${SURVEY_RC:-none}"`,
		"type claude lym git go tmux ssh strace",
		"bash -i -c 'echo survey-nested rc=\"${SURVEY_RC:-none}\"'",
		"tty; test -t 0 && echo survey-stdin-is-a-terminal",
		"echo survey-shell-end",
	} {
		if err := w.typeLine(line); err != nil {
			return false, err.Error()
		}
	}
	screen, shown := w.screenShows("\nsurvey-shell-end", 90*time.Second)
	w.save(t, "pane-shell-screen", screen)
	environment, _ := w.pane(t, "env | sort", surveyStepWait)
	w.save(t, "pane-env", environment)
	denied := strings.Contains(strings.ToLower(screen), "permission denied")
	return shown && !denied, tail(screen, 500)
}

// claudeLogin types `lym claude login B` into the prime's shell, as the operator did, and records what Claude shows.
// It completes no login: it interrupts Claude once the screen is recorded.
func (w *surveyWalk) claudeLogin(t *testing.T) (bool, string) {
	t.Helper()
	if err := w.typeLine("lym claude login B"); err != nil {
		return false, err.Error()
	}
	wait := 40 * time.Second
	if w.inArea {
		wait = 90 * time.Second
	}
	screen, printMode := w.screenShows(printModeError, wait)
	w.save(t, "claude-login-screen", screen)
	for range 2 {
		_, _ = w.tmux("send-keys", "-t", w.target(), "C-c")
		time.Sleep(time.Second)
	}
	_ = w.typeLine("echo survey-login-end")
	after, _ := w.screenShows("\nsurvey-login-end", time.Minute)
	w.save(t, "claude-login-after", after)
	_, _ = w.tmux("detach-client", "-s", "="+w.session)
	lowered := strings.ToLower(screen)
	failed := printMode || strings.Contains(lowered, "permission denied") || strings.Contains(lowered, "not found")
	return !failed, tail(screen, 500)
}

// seedLogin gives the default Claude account a placeholder login where the hub's sessions read it.
// That is the step a completed login would have made.
func (w *surveyWalk) seedLogin(t *testing.T) (bool, string) {
	t.Helper()
	dir := filepath.Join(w.rig.home, ".claude")
	if w.inArea {
		dir = filepath.Join(areaengine.HubAreaDir(w.rig.hub.Path), "claude")
	}
	writeFile(t, filepath.Join(dir, ".credentials.json"), "{}")
	writeFile(t, filepath.Join(dir, ".claude.json"), `{"hasCompletedOnboarding":true}`)
	return true, "wrote a placeholder login to " + dir
}

// beamStart runs `lym beam start` in the prime from a shell outside the area.
func (w *surveyWalk) beamStart(t *testing.T, record string) (bool, string) {
	t.Helper()
	output, code := w.host(w.rig.hub.PrimeWorktree(), surveyStepWait, "beam", "start")
	w.save(t, record, output)
	w.snapshot(t, record+"-panes")
	return code == 0, fmt.Sprintf("exit %d: %s", code, tail(output, 500))
}

// gitNetwork runs git against the hub's origin, against GitHub over HTTPS and ssh against GitHub, from a pane.
func (w *surveyWalk) gitNetwork(t *testing.T) (bool, string) {
	t.Helper()
	// ssh finds ~/.ssh through the password database, not $HOME, so the command names each file of the rig's home.
	// It reads no config file: a closed area denies the home's, and ssh exits on a named config it cannot open.
	output, _ := w.pane(t, "git fetch origin; echo fetch=$?; "+
		"GIT_TERMINAL_PROMPT=0 git ls-remote https://github.com/git/git.git HEAD; echo https=$?; "+
		`ssh -F /dev/null -o IdentitiesOnly=yes -o IdentityFile="$HOME/.ssh/id_ed25519" `+
		`-o UserKnownHostsFile="$HOME/.ssh/known_hosts" `+
		"-o BatchMode=yes -o ConnectTimeout=15 -T git@github.com; echo ssh=$?", surveyStepWait)
	w.save(t, "git-network", output)
	return strings.Contains(output, "fetch=0") && strings.Contains(output, "https=0"), tail(output, 500)
}

// darnRun files the fixture task and runs it through the darn recipe from a pane, with the stand-in as its writer.
// The task takes no review round, opens no window and seeds no IDE, and a halt is handed back with no further agent.
func (w *surveyWalk) darnRun(t *testing.T) (bool, string) {
	t.Helper()
	settings, _ := w.pane(t, "lym config shed --set tackler_max_spawns=0; echo tackler=$?; "+
		"lym config shed --set arbiter_max_spawns=0; echo arbiter=$?", surveyStepWait)
	entry, err := json.Marshal(map[string]any{
		"slug": surveySlug, "title": "Add a hello file", "kind": "task", "labels": []string{"enhancement"},
		"body": "Add hello.txt, which holds one greeting line.", "recipe": "darn", "status": nil, "profile": "speed",
		"run_settings": map[string]any{"batten": map[string]any{"open_window": false, "seed_ide": false}},
	})
	if err != nil {
		t.Fatal(err)
	}
	entryFile := filepath.Join(w.rig.hub.Path, "probe", "survey-task.json")
	writeFile(t, entryFile, string(entry))
	filed, code := w.pane(t, "lym board upsert \"$(cat '"+entryFile+"')\" && "+
		`lym board set-status '{"slug":"`+surveySlug+`","status":null}'`, surveyStepWait)
	w.save(t, "darn-run-board", settings+"\n"+filed)
	if code != 0 {
		return false, "board upsert: " + tail(filed, 500)
	}
	output, code := w.pane(t, "lym batten run "+surveySlug+" --child-driver go", surveyStepWait)
	w.save(t, "darn-run", output)
	// The first pass yields while the task's own run goes on, and the hub's dobby drives the passes after it.
	statusFile := filepath.Join(w.rig.hub.Path, surveySlug, "_lym", "shed", surveySlug, "status.json")
	state, landed := "", false
	waitUntil(surveyRunWait, func() bool {
		landed = w.originTip() != w.before
		var status struct {
			State string `json:"state"`
		}
		if data, err := os.ReadFile(statusFile); err == nil && json.Unmarshal(data, &status) == nil {
			state = status.State
		}
		return landed || state == "blocked" || state == "failed" || state == "cancelled"
	})
	if status, err := os.ReadFile(statusFile); err == nil {
		w.save(t, "darn-run-status", string(status))
	}
	w.collectStubOutputs(t)
	w.snapshot(t, "darn-run-panes")
	return landed, fmt.Sprintf("first pass exit %d: %s; the run's last state: %q; landed on origin: %v", code, tail(output, 300), state, landed)
}

// collectStubOutputs copies what the stand-in agent sessions wrote into the walk's records.
func (w *surveyWalk) collectStubOutputs(t *testing.T) {
	t.Helper()
	var collected []string
	_ = filepath.WalkDir(filepath.Join(w.base, "t"), func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasPrefix(entry.Name(), surveyStubOutput) {
			return nil
		}
		if data, err := os.ReadFile(path); err == nil {
			collected = append(collected, "== "+path+"\n"+string(data))
		}
		return nil
	})
	w.save(t, "stub-sessions", strings.Join(collected, "\n"))
}

// landingPush waits for the task's landing to reach the hub's bare origin, which the run's pusher brings there.
func (w *surveyWalk) landingPush(t *testing.T, before string) (bool, string) {
	t.Helper()
	tip := before
	moved := waitUntil(90*time.Second, func() bool {
		tip = w.originTip()
		return tip != before
	})
	subject, _ := gitexec.Run([]string{"log", "-1", "--format=%s", "refs/heads/" + w.branch}, w.rig.hub.CodeBare)
	return moved, fmt.Sprintf("origin %s went from %s to %s: %s", w.branch, before, tip, strings.TrimSpace(subject))
}

// originTip is the commit the landing branch names in the hub's bare origin.
func (w *surveyWalk) originTip() string {
	tip, _ := gitexec.Run([]string{"rev-parse", "refs/heads/" + w.branch}, w.rig.hub.CodeBare)
	return strings.TrimSpace(tip)
}

// windowExit asks the area's supervisor for a terminal window of the prime, which the test's konsole records.
func (w *surveyWalk) windowExit(t *testing.T) (bool, string) {
	t.Helper()
	answer := w.rig.probes(t, "window", filepath.Base(w.rig.hub.PrimeWorktree()))
	opened, _ := os.ReadFile(filepath.Join(w.raw, "konsole.log"))
	return answer == probeOK, "probe: " + answer + "; konsole: " + tail(string(opened), 300)
}

// slack gives the user a Slack login Slack would reject and drives the relay's verbs from a pane.
// The relay's requests go to the recording proxy, so none reaches Slack.
func (w *surveyWalk) slack(t *testing.T) (bool, string) {
	t.Helper()
	rig, hub := w.rig, w.rig.hub.Path
	login := slackengine.Credentials{BotToken: "xoxb-area-survey", AppToken: "xapp-area-survey", AppID: "A1"}
	if err := slackengine.WriteCredentials(filepath.Join(rig.configDir, "lym", slackengine.TokenFileName), login); err != nil {
		t.Fatal(err)
	}
	if w.inArea {
		setup := filepath.Join(rig.areaStateDir(), lymdirs.SlackDirName, slackengine.SetupFileName)
		if err := slackengine.WriteSetup(setup, slackengine.Setup{OperatorID: "U1"}); err != nil {
			t.Fatal(err)
		}
	}
	forwarding := filepath.Join(fabriclayout.HubScratchDir(hub), lymdirs.SlackDirName, slackengine.ForwardingFileName)
	if _, err := slackengine.WriteForwarding(forwarding, hubforge.TestShortname+":orch", true, time.Now()); err != nil {
		t.Fatal(err)
	}
	output, _ := w.pane(t, "lym slack start; echo start=$?; sleep 5; lym slack status; echo status=$?; "+
		"lym slack away; echo away=$?; lym slack back; echo back=$?; sleep 2; lym slack stop; echo stop=$?", surveyStepWait)
	w.save(t, "slack", output)
	asked, _ := os.ReadFile(filepath.Join(w.raw, "proxy.log"))
	return strings.Contains(output, "start=0"), tail(output, 300) + "; proxy: " + tail(string(asked), 200)
}

// farmGate turns the hub's farm on, starts a farm server on this machine and sends a gate call to it from a pane.
// The first call starts the hub's listener, which the server then dials.
// The second call is the one that may run on the farm.
func (w *surveyWalk) farmGate(t *testing.T) (bool, string) {
	t.Helper()
	hub := w.rig.hub.Path
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := strconv.Itoa(probe.Addr().(*net.TCPAddr).Port)
	_ = probe.Close()
	configured, _ := w.pane(t, "lym config gate --set farm.enabled=true; echo enabled=$?; "+
		"lym config gate --layer machine --set farm.listen=0.0.0.0:"+port+"; echo listen=$?; "+
		`lym config gate --set 'tiers.tier0={command: "true", timeout_min: 5, counter: go-json}'; echo tier=$?`, surveyStepWait)
	paths := farmlisten.NewPaths(fabriclayout.HubScratchDir(hub))
	writeFile(t, filepath.Join(fabriclayout.HubScratchDir(hub), lymdirs.FarmDirName, lymdirs.FarmTokenFileName), hex.EncodeToString(farmkit.Token))
	const call = "lym gate test --wait --host farm --tier 0"
	first, _ := w.pane(t, call, surveyStepWait)

	// The hub takes a farm only of the build installed beside its own lym.
	binary := filepath.Join(filepath.Dir(w.rig.lym), "lymfarm")
	copyBinary(t, lymbin.BuildFarm(t), binary)
	var dirs []string
	for _, pattern := range []string{"fr-", "tc-", "cc-"} {
		dir, err := lymtemp.MkdirTemp(pattern)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(dir) })
		if dir, err = filepath.EvalSymlinks(dir); err != nil {
			t.Fatal(err)
		}
		dirs = append(dirs, dir)
	}
	serverLog, err := os.Create(filepath.Join(w.raw, "farm-server.txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer serverLog.Close()
	argv := []string{binary, "serve", "-test-root", dirs[0], "-test-backoff", "1s", farmwire.TestToolchainsFlag, dirs[1], farmwire.TestCachesFlag, dirs[2]}
	lymbin.StartFarm(t, append(argv, farmkit.ProbeFlags(t)...), farmkit.Pairing(t, farmkit.Token, filepath.Dir(binary), "127.0.0.1:"+port), serverLog)
	connected := waitUntil(time.Minute, func() bool {
		state, found, err := farmlisten.ReadState(paths)
		return err == nil && found && len(state.Farms) == 1
	})
	second, code := w.pane(t, call, surveyStepWait)
	last := "no run record"
	if records, err := gateslot.ReadRunRecords(gateslot.RunLogDir(gateslot.Dir(fabriclayout.BoltDir(hub)))); err == nil && len(records) > 0 {
		encoded, _ := json.Marshal(records[len(records)-1])
		last = string(encoded)
	}
	w.save(t, "farm-gate", strings.Join([]string{configured, "== first call", first, "== second call", second, "== last run record", last}, "\n"))
	onFarm := code == 0 && strings.Contains(second, "host farm:")
	return onFarm, fmt.Sprintf("listener socket of %d bytes; farm connected %v; exit %d: %s", len(paths.Socket), connected, code, tail(second, 300))
}

// runSurvey walks every step once, in the order an operator meets them, and records each one.
func runSurvey(t *testing.T, inArea bool) {
	w := newSurveyWalk(t, inArea)
	prime := w.rig.hub.PrimeWorktree()
	w.before = w.originTip()
	before := w.before
	if inArea {
		w.step(t, "area-start", w.startArea)
	} else {
		w.step(t, "area-start", func(t *testing.T) (bool, string) {
			output, code := w.host(prime, lymTimeout, "reed", "up")
			return code == 0, tail(output, 300)
		})
	}
	w.step(t, "beam-start-before-login", func(t *testing.T) (bool, string) { return w.beamStart(t, "beam-start-before-login") })
	w.step(t, "attach", w.attach)
	w.step(t, "pane-shell", w.paneShell)
	w.step(t, "claude-login", w.claudeLogin)
	w.step(t, "seed-login", w.seedLogin)
	w.step(t, "beam-start", func(t *testing.T) (bool, string) { return w.beamStart(t, "beam-start") })
	w.step(t, "git-network", w.gitNetwork)
	w.step(t, "darn-run", w.darnRun)
	w.step(t, "landing-push", func(t *testing.T) (bool, string) { return w.landingPush(t, before) })
	if inArea {
		w.step(t, "window-exit", w.windowExit)
	}
	w.step(t, "slack", w.slack)
	w.step(t, "farm-gate", w.farmGate)
	w.step(t, "stop", func(t *testing.T) (bool, string) {
		w.collectStubOutputs(t)
		if inArea {
			if log, err := os.ReadFile(filepath.Join(w.rig.areaStateDir(), "supervisor.log")); err == nil {
				w.save(t, "supervisor-log", string(log))
			}
			output, code := w.host(prime, lymTimeout, "area", "stop")
			return code == 0, tail(output, 300)
		}
		output, code := w.host(prime, lymTimeout, "reed", "down")
		return code == 0, tail(output, 300)
	})
	t.Logf("the walk's records are in %s", w.raw)
}

// TestAreaSurveyWalk walks a hub's life inside a closed area under strace, and leaves the raw records of the study.
// It runs serially: it times its steps for the trace, and it starts scopes on the desktop session's user bus.
func TestAreaSurveyWalk(t *testing.T) {
	tiergate.Require(t, 3)
	runSurvey(t, true)
}

// TestAreaSurveyShakedown runs the walk's steps over a hub with no area and no trace, which checks the rig alone.
// It runs serially, as the walk it checks does.
func TestAreaSurveyShakedown(t *testing.T) {
	tiergate.Require(t, 3)
	runSurvey(t, false)
}
