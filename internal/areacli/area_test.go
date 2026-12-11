//go:build linux

// area_test.go boots a real area over a hub with a built lym and drives it from panes inside it and from outside.

package areacli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/tenter/tenter"
	"golang.org/x/sys/unix"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/slackengine"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// areaWait bounds the flow's waits that no shared helper bounds, such as the probe's wait on a parent.
const areaWait = 90 * time.Second

// otherShortname is the shortname of the second hub, which runs outside every area.
const otherShortname = "oth"

// gitIdentity is the user section of the rig user's `~/.gitconfig`.
// An area drops the test's own git configuration variable, so git inside it commits under this identity.
const gitIdentity = "[user]\n\tname = Test\n\temail = test@test.com\n"

// secretNames are host variables no process of an area may carry as the flow sets them.
// The flow's SSH_AUTH_SOCK names no socket, so the area takes no agent from it.
// LYM_UNLISTED is a LYM_ variable no grant keeps.
var secretNames = []string{"GH_TOKEN", "GITHUB_TOKEN", "DBUS_SESSION_BUS_ADDRESS", "XDG_RUNTIME_DIR", "SSH_AUTH_SOCK", "ANTHROPIC_API_KEY", "LYM_UNLISTED"}

// pathGrant is a path grant as `lym area show` prints it.
type pathGrant struct {
	Path   string   `json:"path"`
	Access []string `json:"access"`
}

// areaRig is a hub with an area, a second hub outside every area, and what a test needs to look into both.
type areaRig struct {
	*areaHub
	other    *areaHub
	key      string
	tmux     string
	areaRoot string
	probe    string
	panes    int
	detached int
}

// newAreaRig builds both hubs under one user, with the lym binary installed at a path the flow can replace.
func newAreaRig(t *testing.T) *areaRig {
	t.Helper()
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux is not on PATH")
	}
	// The directory is short, since every socket of the flow lies below it.
	base, err := lymtemp.MkdirTemp("a")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	h := newAreaHub(t, base)
	// A host-shell write that commits to the hub starts the board's background pusher, which outlives the verb.
	// An area start refuses while that lym process runs outside the area.
	h.env = append(h.env, "FABRIC_SKIP_PUSH=1")
	writeFile(t, filepath.Join(h.home, ".gitconfig"), gitIdentity)
	installed := filepath.Join(base, "bin", "lym")
	copyBinary(t, h.lym, installed)
	h.lym = installed
	second := *h
	second.hub = hubforge.NewHub(t, ".")
	if err := fabricengine.WriteShortname(fabriclayout.BoltDir(second.hub.Path), otherShortname); err != nil {
		t.Fatal(err)
	}
	rig := &areaRig{
		areaHub:  h,
		other:    &second,
		key:      areaengine.HubKey(h.hub.Path),
		tmux:     tmux,
		areaRoot: lymtemp.AreaRootPath(filepath.Join(base, "t"), os.Getuid(), h.hub.Path),
		probe:    filepath.Join(h.hub.Path, "probe", "probe"),
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	copyBinary(t, self, rig.probe)
	return rig
}

// copyBinary writes an executable copy of from at to, replacing what is there by a rename.
func copyBinary(t *testing.T, from, to string) {
	t.Helper()
	source, err := os.Open(from)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	mkdirAll(t, filepath.Dir(to))
	target, err := os.OpenFile(to+".new", os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	_, copyErr := io.Copy(target, source)
	if err := target.Close(); err != nil || copyErr != nil {
		t.Fatal(copyErr, err)
	}
	if err := os.Rename(to+".new", to); err != nil {
		t.Fatal(err)
	}
}

// socket is the socket of the area's tmux server.
func (r *areaRig) socket() string {
	return filepath.Join(r.areaRoot, fmt.Sprintf("tmux-%d", os.Getuid()), r.key)
}

// userStateDir is lym's state directory of the rig's user.
func (r *areaRig) userStateDir() string { return filepath.Join(r.stateDir, "lym") }

// areaStateDir is the area's state directory.
func (r *areaRig) areaStateDir() string { return areaengine.StateDir(r.userStateDir(), r.key) }

// tmuxRun runs tmux against the area's server.
func (r *areaRig) tmuxRun(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command(r.tmux, append([]string{"-S", r.socket()}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("tmux %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// pane runs the shell command in a new session of the area's server, in the prime worktree.
// It answers the command's output and exit code.
func (r *areaRig) pane(t *testing.T, command string) (string, int) {
	t.Helper()
	r.panes++
	stem := filepath.Join(r.hub.Path, "probe", "pane"+strconv.Itoa(r.panes))
	writeFile(t, stem+".sh", "( "+command+" ) > '"+stem+".out' 2>&1\necho $? > '"+stem+".tmp'\nmv '"+stem+".tmp' '"+stem+".status'\n")
	r.tmuxRun(t, "new-session", "-d", "-s", "probe"+strconv.Itoa(r.panes), "-c", r.hub.PrimeWorktree(), "sh '"+stem+".sh'")
	var status []byte
	eventually(t, "the pane command "+command, func() bool {
		var err error
		status, err = os.ReadFile(stem + ".status")
		return err == nil
	})
	output, err := os.ReadFile(stem + ".out")
	if err != nil {
		t.Fatal(err)
	}
	code, err := strconv.Atoi(strings.TrimSpace(string(status)))
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(output)), code
}

// detachFromPane starts the shell command from a pane in a session of its own, so it outlives the pane.
// The pane ends only once the command has left the pane's session:
// a process still in it when the pane's shell exits takes the hangup and dies.
func (r *areaRig) detachFromPane(t *testing.T, command string) {
	t.Helper()
	r.detached++
	stem := filepath.Join(r.hub.Path, "probe", "detached"+strconv.Itoa(r.detached))
	writeFile(t, stem+".sh", "touch '"+stem+".left'\nexec "+command+"\n")
	r.pane(t, "setsid sh '"+stem+".sh' > /dev/null 2>&1 & while [ ! -e '"+stem+".left' ]; do sleep 0.05; done")
}

// probes runs the probe in a pane and answers what it printed.
func (r *areaRig) probes(t *testing.T, args ...string) string {
	t.Helper()
	command := probeEnv + "=1 '" + r.probe + "'"
	for _, arg := range args {
		command += " '" + arg + "'"
	}
	output, _ := r.pane(t, command)
	return output
}

// wantProbe fails the test unless the probe answers want.
func (r *areaRig) wantProbe(t *testing.T, want string, args ...string) {
	t.Helper()
	if got := r.probes(t, args...); got != want {
		t.Errorf("the pane's probe %v answered %q; want %q", args, got, want)
	}
}

// isUnder reports whether path is dir or lies below it.
func isUnder(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, strings.TrimSuffix(dir, "/")+"/")
}

// supervisorPID is the pid the area's supervisor recorded.
func (r *areaRig) supervisorPID(t *testing.T) int {
	t.Helper()
	record, found, err := areaengine.ReadRecord(r.areaStateDir())
	if err != nil || !found {
		t.Fatalf("ReadRecord = %v, %v; want the supervisor's record", found, err)
	}
	return record.PID
}

// socketOf is the creel socket the machine record or the area registry names for hubPath.
func (r *areaRig) socketOf(t *testing.T, hubPath string) string {
	t.Helper()
	records, err := hubregistry.Open(r.userStateDir())
	if err != nil {
		t.Fatal(err)
	}
	hubs, err := records.Live()
	if err != nil {
		t.Fatal(err)
	}
	for _, hub := range hubs {
		if hub.HubPath == hubPath && hub.SocketPath != "" {
			return hub.SocketPath
		}
	}
	t.Fatalf("no record names a creel socket of %s", hubPath)
	return ""
}

// commandLine is the command line of pid with its arguments joined by spaces, empty for a process that is gone.
func commandLine(pid int) string {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(strings.ReplaceAll(string(data), "\x00", " "))
}

// running answers the pids of the live processes whose command line holds every part.
func running(t *testing.T, parts ...string) []int {
	t.Helper()
	stats, err := proc.ListStats()
	if err != nil {
		t.Fatal(err)
	}
	var found []int
	for _, entry := range stats {
		line := commandLine(entry.PID)
		if !entry.Zombie && !slices.ContainsFunc(parts, func(part string) bool { return !strings.Contains(line, part) }) {
			found = append(found, entry.PID)
		}
	}
	return found
}

// one waits until exactly one live process matches parts, and answers it.
func one(t *testing.T, parts ...string) int {
	t.Helper()
	var found []int
	eventually(t, fmt.Sprintf("one process matching %v", parts), func() bool {
		found = running(t, parts...)
		return len(found) == 1
	})
	return found[0]
}

// descendants answers the live processes below pid.
func descendants(t *testing.T, pid int) []int {
	t.Helper()
	stats, err := proc.ListStats()
	if err != nil {
		t.Fatal(err)
	}
	found := []int{pid}
	for i := 0; i < len(found); i++ {
		for _, entry := range stats {
			if entry.PPID == found[i] && !entry.Zombie {
				found = append(found, entry.PID)
			}
		}
	}
	return found[1:]
}

// field reads the value of a line of a proc status file.
func field(t *testing.T, path, name string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		if value, found := strings.CutPrefix(line, name+":"); found {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

// unifiedCgroup is the cgroup v2 path of the process pid.
func unifiedCgroup(t *testing.T, pid string) string {
	t.Helper()
	data, err := os.ReadFile("/proc/" + pid + "/cgroup")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		if cgroup, found := strings.CutPrefix(line, "0::"); found {
			return cgroup
		}
	}
	t.Fatalf("process %s has no cgroup v2 line: %s", pid, data)
	return ""
}

// listen binds a unix socket of the test at path.
func listen(t *testing.T, path string) {
	t.Helper()
	listener, err := net.Listen("unix", path)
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
			_ = conn.Close()
		}
	}()
}

// strandName reads the name of the added strand from the answer of a `lym reed add`.
// The answer is the output's last line, since a pane's output also holds the verb's log lines.
func strandName(t *testing.T, output string, code int) string {
	t.Helper()
	var answer struct {
		Name string `json:"name"`
	}
	lines := strings.Split(strings.TrimSpace(output), "\n")
	if code != 0 || json.Unmarshal([]byte(lines[len(lines)-1]), &answer) != nil || answer.Name == "" {
		t.Fatalf("lym reed add exited %d: %s", code, output)
	}
	return answer.Name
}

// startDetached runs lym with args in dir outside every area as a process of its own, ended when the test ends.
func (r *areaRig) startDetached(t *testing.T, binary, dir string, args ...string) int {
	t.Helper()
	cmd := exec.Command(binary, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), r.env...)
	proc.Detach(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	proc.Reap(cmd)
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	return cmd.Process.Pid
}

// hostTerminals is a tmux server outside every area, whose panes stand in for the operator's terminals.
type hostTerminals struct {
	rig    *areaRig
	socket string
	opened int
}

// newHostTerminals returns the operator's terminals, whose shells hold secrets of the host.
// Their server ends with the test.
func newHostTerminals(t *testing.T, rig *areaRig, socket string) *hostTerminals {
	t.Helper()
	t.Cleanup(func() { _ = exec.Command(rig.tmux, "-S", socket, "kill-server").Run() })
	return &hostTerminals{rig: rig, socket: socket}
}

// run runs the shell command on a new terminal in dir, and answers the file that takes its exit code.
// The terminal's text is written to the file of the same name ending in `.out` once the command has ended.
func (h *hostTerminals) run(t *testing.T, dir, command string) (status string) {
	t.Helper()
	h.opened++
	name := "host" + strconv.Itoa(h.opened)
	stem := filepath.Join(filepath.Dir(h.socket), name)
	writeFile(t, stem+".sh", command+"\ncode=$?\n'"+h.rig.tmux+"' -S '"+h.socket+"' capture-pane -p -J -t '"+name+"' > '"+stem+".out'\n"+
		"echo $code > '"+stem+".tmp'\nmv '"+stem+".tmp' '"+stem+".status'\n")
	cmd := exec.Command(h.rig.tmux, "-S", h.socket, "new-session", "-d", "-x", "400", "-y", "50", "-s", name, "-c", dir, "sh '"+stem+".sh'")
	cmd.Env = append(append(os.Environ(), h.rig.env...), "GH_TOKEN=secret", "SSH_AUTH_SOCK=/secret")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("open a terminal: %v: %s", err, out)
	}
	return stem + ".status"
}

// ended waits for the command of status to end, and answers its exit code and its terminal's text.
func ended(t *testing.T, status string) (int, string) {
	t.Helper()
	var data []byte
	eventually(t, "the terminal's command to end", func() bool {
		var err error
		data, err = os.ReadFile(status)
		return err == nil
	})
	code, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile(strings.TrimSuffix(status, ".status") + ".out")
	if err != nil {
		t.Fatal(err)
	}
	return code, string(text)
}

// attached waits for the one client of the area's server, and answers its pid and name.
func (r *areaRig) attached(t *testing.T) (int, string) {
	t.Helper()
	var fields []string
	eventually(t, "one client of the area's server", func() bool {
		out, err := exec.Command(r.tmux, "-S", r.socket(), "list-clients", "-F", "#{client_pid} #{client_name}").Output()
		fields = strings.Fields(string(out))
		return err == nil && len(fields) == 2
	})
	pid, err := strconv.Atoi(fields[0])
	if err != nil {
		t.Fatal(err)
	}
	return pid, fields[1]
}

// detachInto replaces the area's one client with the shell script body, and answers the pid of the script's shell.
// The script holds the client's terminal until the file it answers as release exists.
func (r *areaRig) detachInto(t *testing.T, name, body string) (pid int, release string) {
	t.Helper()
	_, client := r.attached(t)
	stem := filepath.Join(r.hub.Path, "probe", name)
	writeFile(t, stem+".sh", body+"\necho $$ > '"+stem+".pid.tmp'\nmv '"+stem+".pid.tmp' '"+stem+".pid'\n"+
		"while [ ! -e '"+stem+".go' ]; do sleep 0.1; done\n")
	r.tmuxRun(t, "detach-client", "-t", client, "-E", "sh '"+stem+".sh'")
	eventually(t, "the detach command to start", func() bool {
		data, err := os.ReadFile(stem + ".pid")
		pid, _ = strconv.Atoi(strings.TrimSpace(string(data)))
		return err == nil && pid > 0
	})
	return pid, stem + ".go"
}

// emptyScope fails the test unless no process sits in the scope unit.
func emptyScope(t *testing.T, unit string) {
	t.Helper()
	if members, err := areaengine.HostProc().ScopeMembers(unit); err != nil || len(members) != 0 {
		t.Errorf("the scope %s holds %v, %v; want no process", unit, members, err)
	}
}

// refusedByDaemon fails the test unless every line of answers is a creel daemon's refusal of a caller of another area.
func refusedByDaemon(t *testing.T, caller, answers string, lines int) {
	t.Helper()
	got := strings.Split(strings.TrimSpace(answers), "\n")
	if len(got) != lines {
		t.Errorf("%s got %d answers, want %d: %s", caller, len(got), lines, answers)
	}
	for _, line := range got {
		if !strings.Contains(line, "only deliver and confirm") {
			t.Errorf("%s was answered %s; want the refusal of every verb but deliver and confirm", caller, line)
		}
	}
}

// deploySource holds the commits of a bare repository a deploy takes from.
type deploySource struct {
	// deployed and pending are commits of the branch main, pending the later one.
	deployed, pending string
	// offBranch is a commit of the branch side alone.
	offBranch string
}

// newDeploySource builds the bare repository bare with the branches main and side, from a working clone at work.
func newDeploySource(t *testing.T, bare, work string) deploySource {
	t.Helper()
	git := func(dir string, args ...string) string {
		t.Helper()
		out, err := gitexec.Run(args, dir)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(out)
	}
	commit := func(file, subject string) string {
		writeFile(t, filepath.Join(work, file), subject+"\n")
		git(work, "add", file)
		git(work, "commit", "--quiet", "-m", subject)
		return git(work, "rev-parse", "HEAD")
	}
	mkdirAll(t, bare)
	mkdirAll(t, work)
	git(bare, "init", "--bare", "--quiet", "--initial-branch=main")
	git(work, "init", "--quiet", "--initial-branch=main")
	git(work, "remote", "add", "origin", bare)
	var source deploySource
	source.deployed = commit("base.txt", "base")
	git(work, "push", "--quiet", "origin", "HEAD:refs/heads/main")
	source.pending = commit("change.txt", "pending change")
	git(work, "push", "--quiet", "origin", "HEAD:refs/heads/main")
	git(work, "checkout", "--quiet", "-b", "side", source.deployed)
	source.offBranch = commit("side.txt", "off branch")
	git(work, "push", "--quiet", "origin", "HEAD:refs/heads/side")
	return source
}

// hostDeploy runs `lym area deploy` with args from a host shell in the prime, answering stdin to its question.
// Git reads the global config at gitconfig, and two variables are set that name paths under the hub:
// one whose whole value is such a path, and one path list with such an element between two host elements.
func (r *areaRig) hostDeploy(t *testing.T, gitconfig, stdin string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), lymTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, r.lym, append([]string{"area", "deploy"}, args...)...)
	cmd.Dir = r.hub.PrimeWorktree()
	cmd.Env = append(append(os.Environ(), r.env...), "GIT_CONFIG_GLOBAL="+gitconfig, "AREA_PROBE_VAR="+filepath.Join(r.hub.Path, "x"),
		"AREA_PROBE_LIST=/usr/bin"+string(os.PathListSeparator)+filepath.Join(r.hub.Path, "x", "bin")+string(os.PathListSeparator)+"/usr/local/bin")
	cmd.Stdin = strings.NewReader(stdin)
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	var exit *exec.ExitError
	if err := cmd.Run(); err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	return out.String(), errs.String(), cmd.ProcessState.ExitCode()
}

// The subtests run in sequence over one area, and each leaves it started for the next.
func TestArea(t *testing.T) {
	tiergate.Require(t, 2)
	if err := tenter.CheckKernel(tenter.LandlockABI()); err != nil {
		t.Skipf("an area needs a kernel tenter can confine with: %v", err)
	}
	if out, err := exec.Command("busctl", "--user", "status").CombinedOutput(); err != nil {
		t.Skipf("an area needs the user bus, which busctl --user cannot reach: %v: %.200s", err, out)
	}
	rig := newAreaRig(t)
	hub, prime := rig.hub.Path, rig.hub.PrimeWorktree()
	base := filepath.Dir(filepath.Dir(rig.lym))
	otherPrime := rig.other.hub.PrimeWorktree()
	added := filepath.Join(base, "added.sock")
	listen(t, added)
	rig.mustRun(t, prime, "area", "init")
	file := rig.areaFile(t)
	file.Connect = []string{added}
	// The hub's origins are bare repositories outside the hub, where a real hub reaches its origin over the network,
	// so the area is granted them for the board's fetch and push.
	file.Write = []string{rig.hub.CodeBare, rig.hub.RecordsBare}
	rig.writeAreaFile(t, file)
	rig.enableArea(t)
	// A grant of the hub's own, beside the defaults, and the user's ssh files the defaults name.
	// The grant list lives outside the hub, so a host shell writes it through lym.
	granted, ungranted := filepath.Join(base, "granted"), filepath.Join(base, "ungranted")
	writeFile(t, granted, "granted\n")
	writeFile(t, ungranted, "ungranted\n")
	rig.mustRun(t, prime, "config", areaengine.ConfigModule,
		"--set", areaengine.GrantsKey+".rig-granted.kind="+areaengine.GrantKindPath,
		"--set", areaengine.GrantsKey+".rig-granted.path="+granted,
		"--set", areaengine.GrantsKey+".rig-granted.access=[read]")
	sshConfig, publicKey := filepath.Join(rig.home, ".ssh", "config"), filepath.Join(rig.home, ".ssh", "id_rig.pub")
	writeFile(t, sshConfig, "Host origin\n")
	writeFile(t, publicKey, "ssh-ed25519 public\n")
	t.Cleanup(func() {
		rig.run(t, prime, "area", "stop")
		rig.other.run(t, otherPrime, "reed", "down")
		for _, pid := range running(t, "creel daemon", rig.other.hub.Path) {
			_ = unix.Kill(pid, unix.SIGKILL)
		}
	})

	booted := false
	t.Run("StartBootsAServerInsideTheDomain", func(t *testing.T) {
		withSecrets := *rig.areaHub
		withSecrets.env = slices.Clone(rig.env)
		for _, name := range []string{"GH_TOKEN", "GITHUB_TOKEN", "SSH_AUTH_SOCK", "ANTHROPIC_API_KEY", "LYM_UNLISTED"} {
			withSecrets.env = append(withSecrets.env, name+"=secret")
		}
		// The start holds a descriptor open for write on a file outside the area's grants, one an exec does not close.
		carried := filepath.Join(rig.home, "carried")
		carriedFile, err := os.OpenFile(carried, os.O_WRONLY|os.O_CREATE, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer carriedFile.Close()
		startCtx, cancelStart := context.WithTimeout(context.Background(), lymTimeout)
		defer cancelStart()
		start := exec.CommandContext(startCtx, rig.lym, "area", "start")
		start.Dir = prime
		start.Env = append(os.Environ(), withSecrets.env...)
		// The descriptor lands above the one a start hands its supervisor.
		start.ExtraFiles = []*os.File{nil, nil, carriedFile}
		// The record holds no id yet, so the one a later step reads is the start's own write.
		record, err := os.ReadFile(filepath.Join(rig.configDir, "lym", "machine.json"))
		if (err != nil && !os.IsNotExist(err)) || strings.Contains(string(record), `"id"`) {
			t.Fatalf("the machine record before the start is %s, %v; want it to hold no id", record, err)
		}
		if output, err := start.CombinedOutput(); err != nil {
			t.Fatalf("lym area start: %v: %s", err, output)
		}
		client, err := areaengine.Dial(rig.areaStateDir())
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		answer, err := client.Call(areaengine.Request{Verb: areaengine.VerbBoot, Worktree: prime, Timeout: areaWait})
		if err != nil || !answer.OK {
			t.Fatalf("boot of the prime = %+v, %v", answer, err)
		}
		booted = true
		creelSocket := rig.socketOf(t, hub)
		for _, dir := range []string{filepath.Dir(filepath.Dir(creelSocket)), filepath.Dir(creelSocket)} {
			if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 {
				t.Errorf("the creel directory %s: %v, %v; want mode 0700", dir, info, err)
			}
		}

		rig.wantProbe(t, "EACCES", "write", filepath.Join(rig.home, "probe"))
		panePID, _ := rig.pane(t, "echo $$; sleep 600 > /dev/null 2>&1 &")
		rig.tmuxRun(t, "new-session", "-d", "-s", "idle", "-c", prime, "sleep 600")
		idle, err := strconv.Atoi(rig.tmuxRun(t, "display-message", "-p", "-t", "idle", "#{pane_pid}"))
		if err != nil {
			t.Fatalf("pane pid after %q: %v", panePID, err)
		}
		if filters := field(t, fmt.Sprintf("/proc/%d/status", idle), "Seccomp_filters"); filters == "" || filters == "0" {
			t.Errorf("the pane holds %q seccomp filters; want at least 1", filters)
		}
		tasks, err := filepath.Glob(fmt.Sprintf("/proc/%d/task/*/status", idle))
		if err != nil || len(tasks) == 0 {
			t.Fatalf("threads of the pane: %v, %v", tasks, err)
		}
		for _, task := range tasks {
			if got := field(t, task, "NoNewPrivs"); got != "1" {
				t.Errorf("%s has NoNewPrivs %q; want 1", task, got)
			}
		}
		rig.refuses(t, []string{"area", "exec", "--supervisor", "1"}, "socket")
		// The start ran with the rig's XDG_STATE_HOME, which is the host's state base the area hands on.
		idleEnviron, err := os.ReadFile(fmt.Sprintf("/proc/%d/environ", idle))
		if want := "LYM_STATE_HOME=" + rig.stateDir; err != nil || !slices.Contains(strings.Split(string(idleEnviron), "\x00"), want) {
			t.Errorf("the pane's environment, read with error %v, lacks %q", err, want)
		}

		supervisor := rig.supervisorPID(t)
		resolvedCarried, err := filepath.EvalSymlinks(carried)
		if err != nil {
			t.Fatal(err)
		}
		// The supervisor runs outside the area and is never restricted,
		// so its holding the file proves the descriptor reached the area's boundary.
		supervisorDescriptors, err := filepath.Glob(fmt.Sprintf("/proc/%d/fd/*", supervisor))
		if err != nil {
			t.Fatal(err)
		}
		reachedSupervisor := false
		for _, descriptor := range supervisorDescriptors {
			if target, err := os.Readlink(descriptor); err == nil && target == resolvedCarried {
				reachedSupervisor = true
			}
		}
		if !reachedSupervisor {
			t.Errorf("the supervisor %d holds no descriptor on %s; the carried file never reached the start chain", supervisor, resolvedCarried)
		}
		for _, pid := range append(descendants(t, supervisor), idle) {
			environ, err := os.ReadFile(fmt.Sprintf("/proc/%d/environ", pid))
			if err != nil {
				continue
			}
			for _, entry := range strings.Split(string(environ), "\x00") {
				name, _, _ := strings.Cut(entry, "=")
				if slices.Contains(secretNames, name) {
					t.Errorf("the process %d (%s) carries %s", pid, commandLine(pid), name)
				}
			}
			if _, inside, err := areaengine.HostProc().Area(pid); err != nil || !inside {
				continue
			}
			descriptors, err := filepath.Glob(fmt.Sprintf("/proc/%d/fd/*", pid))
			if err != nil {
				t.Fatal(err)
			}
			for _, descriptor := range descriptors {
				target, err := os.Readlink(descriptor)
				if errors.Is(err, os.ErrNotExist) {
					continue
				}
				if err != nil {
					t.Errorf("link of %s: %v", descriptor, err)
					continue
				}
				if target == resolvedCarried {
					t.Errorf("the process %d (%s) inside the area holds %s open for write as %s", pid, commandLine(pid), resolvedCarried, descriptor)
				}
			}
		}
		held, _ := rig.pane(t, "env")
		for _, name := range []string{"TMPDIR=", "GOTMPDIR=", "TMUX_TMPDIR=", "GOCACHE=", "GOMODCACHE=", "GIT_CONFIG_COUNT=", "GIT_CONFIG_VALUE_1="} {
			if !strings.Contains("\n"+held, "\n"+name) {
				t.Errorf("the pane holds no %s", name)
			}
		}
	})
	// Every later step runs in the area this step starts and boots.
	// After a start or boot that failed, each would only wait out its bound.
	if !booted {
		return
	}

	t.Run("APaneStartsFromTheAreasShellAndTakesTheGrantList", func(t *testing.T) {
		primeSession := ""
		for _, line := range strings.Split(rig.tmuxRun(t, "list-sessions", "-F", "#{@lym_prime_session} #{session_name}"), "\n") {
			if mark, name, _ := strings.Cut(line, " "); mark == "1" {
				primeSession = name
			}
		}
		if primeSession == "" {
			t.Fatal("the area's server holds no prime session")
		}
		// A new window takes the session's own shell line, as every pane an operator opens does.
		shellPane := rig.tmuxRun(t, "new-window", "-d", "-P", "-F", "#{pane_id}", "-t", "="+primeSession+":")
		said := filepath.Join(hub, "probe", "shell-said")
		rig.tmuxRun(t, "send-keys", "-t", shellPane, `echo "$HISTFILE|$PS1" > '`+said+`'`, "Enter")
		var answer []byte
		eventually(t, "the area shell's answer", func() bool {
			var err error
			answer, err = os.ReadFile(said)
			return err == nil && strings.HasSuffix(string(answer), "\n")
		})
		wantHistory := filepath.Join(areaengine.HubAreaDir(hub), "shell", "history")
		if got := strings.TrimSpace(string(answer)); !strings.HasPrefix(got, wantHistory+"|(area) ") {
			t.Errorf("the area shell answered %q; want its history under the hub's area directory and the area's prompt", got)
		}
		if screen := rig.tmuxRun(t, "capture-pane", "-p", "-t", shellPane); strings.Contains(screen, "Permission denied") {
			t.Errorf("the area shell's pane shows a denial:\n%s", screen)
		}
		rig.tmuxRun(t, "kill-pane", "-t", shellPane)

		for _, path := range []string{granted, sshConfig, publicKey} {
			if output, code := rig.pane(t, "cat '"+path+"'"); code != 0 {
				t.Errorf("the pane reads %s as %d, %s; want the file", path, code, output)
			}
		}
		if output, code := rig.pane(t, "cat '"+ungranted+"'"); code == 0 || !strings.Contains(output, "Permission denied") {
			t.Errorf("the pane reads %s as %d, %s; want it denied", ungranted, code, output)
		}
		if output, code := rig.pane(t, "printf '' > /dev/tty"); code != 0 {
			t.Errorf("the pane writes its terminal /dev/tty as %d, %s; want it written", code, output)
		}
		if record, err := os.ReadFile(filepath.Join(rig.configDir, "lym", "machine.json")); err != nil || !strings.Contains(string(record), `"id"`) {
			t.Errorf("the machine record after the start is %s, %v; want it to hold the machine id", record, err)
		}
		execRows := rig.areaFile(t).Exec
		// This reads the server's own environment.
		// A pane takes the PATH of the tmux client that opens it, which here is the test's.
		path := strings.TrimPrefix(rig.tmuxRun(t, "show-environment", "-g", "PATH"), "PATH=")
		for _, dir := range filepath.SplitList(path) {
			if !slices.ContainsFunc(execRows, func(row string) bool { return isUnder(dir, row) || isUnder(row, dir) }) {
				t.Errorf("the pane's PATH %s holds %s, which no execute row of %v covers or holds", path, dir, execRows)
			}
		}
	})

	t.Run("APaneReachesOnlyTheGrantedSockets", func(t *testing.T) {
		bus := filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "bus")
		link := filepath.Join(hub, "probe", "bus")
		if err := os.Symlink(bus, link); err != nil {
			t.Fatal(err)
		}
		agent := filepath.Join(base, "agent.sock")
		listen(t, agent)
		rig.other.mustRun(t, otherPrime, "reed", "up")
		otherTmux := filepath.Join(base, "m", fmt.Sprintf("tmux-%d", os.Getuid()), areaengine.HubKey(rig.other.hub.Path))
		for _, socket := range []string{bus, link, "/run/dbus/system_bus_socket", agent, otherTmux} {
			rig.wantProbe(t, "EACCES", "connect", socket)
		}
		datagram := filepath.Join(base, "dgram.sock")
		packets, err := net.ListenPacket("unixgram", datagram)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = packets.Close() })
		rig.wantProbe(t, "EACCES", "datagram", datagram)
		abstract := "@areacli-" + rig.key
		listen(t, abstract)
		rig.wantProbe(t, "EPERM", "connect", abstract)

		supervisorSocket := areaengine.SupervisorSocket(rig.areaStateDir())
		rig.pane(t, "'"+rig.lym+"' creel log")
		for _, socket := range []string{rig.socket(), rig.socketOf(t, hub), supervisorSocket, added} {
			rig.wantProbe(t, probeOK, "connect", socket)
		}
		rig.wantProbe(t, "EACCES", "unlink", supervisorSocket)
		// A bind on the existing socket's path answers EADDRINUSE before Landlock judges it,
		// so the refused bind is one of a new socket beside it.
		rig.wantProbe(t, "EACCES", "bind", filepath.Join(filepath.Dir(supervisorSocket), "replacement.sock"))
		rig.wantProbe(t, probeOK, "connect", supervisorSocket)

		wrong := filepath.Join(hub, "x", "wt")
		writeFile(t, filepath.Join(wrong, ".git"), "gitdir: elsewhere\n")
		client, err := areaengine.Dial(rig.areaStateDir())
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		answer, err := client.Call(areaengine.Request{Verb: areaengine.VerbBoot, Worktree: wrong, Timeout: areaWait})
		if err != nil || answer.OK || !strings.Contains(answer.Refusal, "parent is not the hub root") {
			t.Errorf("boot of %s = %+v, %v; want a refusal naming the rule", wrong, answer, err)
		}

		var shown struct {
			PathGrants    []pathGrant     `json:"path_grants"`
			Contract      tenter.Contract `json:"contract"`
			KernelRefusal string          `json:"kernel_refusal"`
		}
		output := rig.mustRun(t, prime, "area", "show")
		if err := json.Unmarshal([]byte(output), &shown); err != nil {
			t.Fatalf("decode %s: %v", output, err)
		}
		if !slices.Contains(shown.Contract.Outside.Connect, added) {
			t.Errorf("lym area show lists the connect grants %v; want one of %s", shown.Contract.Outside.Connect, added)
		}
		if !slices.Contains(shown.Contract.Inside.Read, granted) {
			t.Errorf("lym area show lists the read grants %v; want one of %s", shown.Contract.Inside.Read, granted)
		}
		if !slices.ContainsFunc(shown.PathGrants, func(grant pathGrant) bool {
			return grant.Path == granted && slices.Equal(grant.Access, []string{"read"})
		}) {
			t.Errorf("lym area show lists the path grants %+v; want a read grant of %s", shown.PathGrants, granted)
		}
		if shown.KernelRefusal != "" {
			t.Errorf("lym area show names the kernel refusal %q; want none on a kernel that confines", shown.KernelRefusal)
		}
	})

	t.Run("APaneWritesOnlyTheGrantedDirectories", func(t *testing.T) {
		temp := filepath.Join(base, "t")
		otherAreaRoot := lymtemp.AreaRootPath(temp, os.Getuid(), rig.other.hub.Path)
		mkdirAll(t, otherAreaRoot)
		rig.other.mustRun(t, otherPrime, "creel", "log")
		denied := []string{
			rig.home, temp, otherAreaRoot, filepath.Dir(rig.socketOf(t, rig.other.hub.Path)),
			filepath.Join(rig.configDir, "lym"), rig.goBuildCache, rig.goModCache,
		}
		for _, dir := range denied {
			rig.wantProbe(t, "EACCES", "write", filepath.Join(dir, "probe"))
		}
		areaDir := areaengine.HubAreaDir(hub)
		granted := []string{hub, filepath.Join(areaDir, "go-build"), filepath.Join(areaDir, "go-mod"), rig.areaRoot}
		for _, dir := range granted {
			rig.wantProbe(t, probeOK, "write", filepath.Join(dir, "probe-file"))
		}
		// The hub's creel directory takes the daemon's socket and the files the area writes there.
		creelDir := filepath.Dir(rig.socketOf(t, hub))
		rig.wantProbe(t, probeOK, "bind", filepath.Join(creelDir, "probe.sock"))
		rig.wantProbe(t, probeOK, "write", filepath.Join(creelDir, "probe-file"))
	})

	t.Run("APaneConnectsToAnotherHubsDaemonAndReadsTheMachineRecord", func(t *testing.T) {
		otherSocket := rig.socketOf(t, rig.other.hub.Path)
		rig.wantProbe(t, probeOK, "connect", otherSocket)
		daemon := one(t, "creel daemon", rig.other.hub.Path)
		if err := unix.Kill(daemon, unix.SIGKILL); err != nil {
			t.Fatal(err)
		}
		eventually(t, "the other hub's daemon to end", func() bool { return !proc.IsRunning(daemon) })
		rig.other.mustRun(t, otherPrime, "creel", "log")
		rig.wantProbe(t, probeOK, "connect", otherSocket)
		record := filepath.Join(hubregistry.HubDir(rig.userStateDir()), hubregistry.RecordFileName)
		if output, code := rig.pane(t, "cat '"+record+"'"); code != 0 || !strings.Contains(output, rig.other.hub.Path) {
			t.Errorf("the pane reads the machine record as %d, %s; want the other hub", code, output)
		}
	})

	t.Run("MailCrossesBetweenTheHubs", func(t *testing.T) {
		output, code := rig.pane(t, "'"+rig.lym+"' reed add --cmd cat --role inbox")
		inside := strandName(t, output, code)
		output, code = rig.other.run(t, otherPrime, "reed", "add", "--cmd", "cat", "--role", "inbox")
		outside := strandName(t, output, code)
		send := filepath.Join(hub, "probe", "send.sh")
		writeFile(t, send, "'"+rig.lym+"' creel post '"+outside+"' from-inside\nsleep 600\n")
		rig.pane(t, "'"+rig.lym+"' reed add --cmd \"sh '"+send+"'\" --role sender")
		reply := filepath.Join(base, "send.sh")
		writeFile(t, reply, "'"+rig.lym+"' creel post '"+inside+"' from-outside\nsleep 600\n")
		rig.other.mustRun(t, otherPrime, "reed", "add", "--cmd", "sh '"+reply+"'", "--role", "sender")
		eventually(t, "the mail from inside to be delivered", func() bool {
			sent, _ := rig.pane(t, "'"+rig.lym+"' creel log")
			received, _ := rig.other.run(t, otherPrime, "creel", "log")
			return strings.Contains(sent, "remote-delivered") && strings.Contains(received, "from-inside")
		})
		eventually(t, "the mail from outside to be delivered", func() bool {
			sent, _ := rig.other.run(t, otherPrime, "creel", "log")
			received, _ := rig.pane(t, "'"+rig.lym+"' creel log")
			return strings.Contains(sent, "remote-delivered") && strings.Contains(received, "from-outside")
		})
	})

	t.Run("TheInsideTestHoldsForTheAreaAlone", func(t *testing.T) {
		rig.wantProbe(t, "true "+rig.key, "self")
		if output, code := rig.pane(t, "'"+rig.lym+"' area init"); code == 0 || !strings.Contains(output, "inside an area") {
			t.Errorf("lym area init in a pane = %d, %s; want the inside refusal", code, output)
		}
		if _, inside, err := areaengine.HostProc().Self(); inside || err != nil {
			t.Errorf("the test process reads itself inside = %v, %v; want outside", inside, err)
		}
		supervisor := rig.supervisorPID(t)
		if _, inside, err := areaengine.HostProc().Area(supervisor); inside || err != nil {
			t.Errorf("the supervisor reads inside = %v, %v; want outside", inside, err)
		}
		for _, pid := range descendants(t, supervisor) {
			key, inside, err := areaengine.HostProc().Area(pid)
			if err != nil || !inside {
				continue
			}
			cgroup, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", pid))
			if err != nil {
				continue
			}
			if scope := filepath.Base(strings.TrimSpace(string(cgroup))); key != rig.key || !areaengine.IsScopeOf(scope, rig.key) {
				t.Errorf("the area process %d sits in %s of %s; want a scope of %s", pid, scope, key, rig.key)
			}
		}
		rig.wantProbe(t, "ENOSYS", "clone-into-cgroup")
		if runtime.GOARCH == "amd64" {
			rig.wantProbe(t, "ENOSYS", "foreign-abi")
		}
	})

	t.Run("AStrandPaneLandsInItsPaneScope", func(t *testing.T) {
		stem := filepath.Join(hub, "probe", "capped")
		writeFile(t, stem+".sh", "echo $$ > '"+stem+".pid'\nexec sleep 611\n")
		output, code := rig.pane(t, "'"+rig.lym+"' reed add --cmd \"sh '"+stem+".sh'\" --role capped")
		strandName(t, output, code)
		var pid string
		eventually(t, "the strand's command to start", func() bool {
			data, err := os.ReadFile(stem + ".pid")
			pid = strings.TrimSpace(string(data))
			return err == nil && pid != ""
		})
		cgroup := unifiedCgroup(t, pid)
		if !strings.Contains(cgroup, "/lym-area-"+rig.key+"-pane-") {
			t.Fatalf("the strand pane runs in %s; want a pane scope of %s", cgroup, rig.key)
		}
		held, err := os.ReadFile(filepath.Join("/sys/fs/cgroup", cgroup, "memory.max"))
		// The pane cap's default, 8192 MiB.
		if err != nil || strings.TrimSpace(string(held)) != "8589934592" {
			t.Errorf("the pane scope holds memory.max %q, %v; want 8589934592", held, err)
		}
	})

	t.Run("AKilledCappedRunLeavesNothingAlive", func(t *testing.T) {
		out := filepath.Join(hub, "probe", "run.cgroup")
		rig.wantProbe(t, "true signal: killed", "capped", rig.areaStateDir(), out)
		child, err := os.ReadFile(out)
		if err != nil || !strings.Contains(string(child), "/lym-area-"+rig.key+"-run-") {
			t.Errorf("the child of the capped command ran in %q, %v; want a run scope of %s", child, err, rig.key)
		}
		eventually(t, "the child of the killed command to end", func() bool { return len(running(t, "sleep 613")) == 0 })
	})

	t.Run("TheCapVerbsSpareWhatRunsTheArea", func(t *testing.T) {
		supervisor := rig.supervisorPID(t)
		server, err := strconv.Atoi(rig.tmuxRun(t, "display-message", "-p", "#{pid}"))
		if err != nil {
			t.Fatal(err)
		}
		launcher := one(t, "area exec --supervisor "+strconv.Itoa(supervisor))
		tests := []struct {
			name    string
			request areaengine.Request
			want    string
		}{
			{"APidOutsideTheArea", areaengine.Request{Verb: areaengine.VerbCapMemory, PID: os.Getpid(), Kind: areaengine.KindRun}, "seccomp filter"},
			{"TheTmuxServer", areaengine.Request{Verb: areaengine.VerbCapMemory, PID: server, Kind: areaengine.KindRun}, "tmux server"},
			{"TheLauncher", areaengine.Request{Verb: areaengine.VerbCapMemory, PID: launcher, Kind: areaengine.KindRun}, "launcher"},
			{"TheSupervisorsScope", areaengine.Request{Verb: areaengine.VerbKillScope, Cgroup: unifiedCgroup(t, strconv.Itoa(supervisor))}, "no pane or run scope"},
		}
		for _, tt := range tests {
			client, err := areaengine.Dial(rig.areaStateDir())
			if err != nil {
				t.Fatal(err)
			}
			answer, err := client.Call(tt.request)
			_ = client.Close()
			if err != nil || answer.OK || !strings.Contains(answer.Refusal, tt.want) {
				t.Errorf("%s: %s = %+v, %v; want a refusal holding %q", tt.name, tt.request.Verb, answer, err, tt.want)
			}
		}
		if !proc.IsRunning(supervisor) {
			t.Errorf("the supervisor %d ended", supervisor)
		}
	})

	t.Run("AGateRunFromAPaneRunsInARunScope", func(t *testing.T) {
		stem := filepath.Join(hub, "probe", "tier")
		writeFile(t, stem+".sh", "cat /proc/self/cgroup > '"+stem+".out'\n"+
			"cat \"/sys/fs/cgroup$(sed -n 's/^0:://p' /proc/self/cgroup)/memory.max\" >> '"+stem+".out'\n")
		// The config is written from a pane, since lym refuses a verb over a running area's hub from outside it.
		if output, code := rig.pane(t, "'"+rig.lym+"' config gate --set "+
			`'tiers.tier0={command: "sh \"`+stem+`.sh\"", timeout_min: 5, counter: go-json, memory_mb: 512}'`); code != 0 {
			t.Fatalf("lym config gate in a pane exited %d: %s", code, output)
		}
		// The command reports no test, so the call's own verdict is left unread.
		output, _ := rig.pane(t, "'"+rig.lym+"' gate test --wait --tier 0")
		held, err := os.ReadFile(stem + ".out")
		if err != nil || !strings.Contains(string(held), "/lym-area-"+rig.key+"-run-") || !strings.Contains(string(held), "\n536870912") {
			t.Errorf("the tier's command saw %q, %v; want a run scope of %s capped at 536870912 bytes; gate test said %s", held, err, rig.key, output)
		}
	})

	t.Run("ARebootedServerLeavesItsProcessesSignallable", func(t *testing.T) {
		watchdog := one(t, "reed watchdog", hub)
		rig.detachFromPane(t, "'"+rig.lym+"' beam dobby '"+prime+"'")
		dobby := one(t, "beam dobby", prime)
		rig.tmuxRun(t, "kill-server")
		supervisor := rig.supervisorPID(t)
		rig.mustRun(t, prime, "area", "start")
		if got := rig.supervisorPID(t); got != supervisor {
			t.Errorf("start with a live supervisor recorded %d; want %d kept", got, supervisor)
		}
		for _, pid := range []int{watchdog, dobby} {
			if proc.IsRunning(pid) {
				rig.wantProbe(t, probeOK, "signal", strconv.Itoa(pid))
			} else {
				t.Errorf("the process %d did not survive the server's reboot", pid)
			}
		}
	})

	t.Run("APaneBootsAKilledServerAgain", func(t *testing.T) {
		stem := filepath.Join(hub, "probe", "reboot")
		writeFile(t, stem+".sh", "while [ ! -e '"+stem+".go' ]; do sleep 0.1; done\n'"+
			rig.lym+"' reed up > '"+stem+".out' 2>&1\necho $? > '"+stem+".tmp'\nmv '"+stem+".tmp' '"+stem+".status'\n")
		// The script leaves the pane's session, so it outlives the server it was started from.
		rig.detachFromPane(t, "sh '"+stem+".sh'")
		rig.tmuxRun(t, "kill-server")
		writeFile(t, stem+".go", "")
		var status []byte
		eventually(t, "lym reed up to answer", func() bool {
			var err error
			status, err = os.ReadFile(stem + ".status")
			return err == nil
		})
		if got := strings.TrimSpace(string(status)); got != "0" {
			output, _ := os.ReadFile(stem + ".out")
			t.Fatalf("lym reed up in the area exited %s: %s", got, output)
		}
		session := "=" + reedengine.SessionName(prime) + ":"
		server, err := strconv.Atoi(rig.tmuxRun(t, "display-message", "-p", "-t", session, "#{pid}"))
		if err != nil {
			t.Fatal(err)
		}
		// Only the supervisor's boot starts a server by itself, ahead of any session.
		if line := commandLine(server); !strings.Contains(line, "start-server") {
			t.Errorf("the new server runs as %q; want the one the supervisor's boot starts", line)
		}
		pane, err := strconv.Atoi(rig.tmuxRun(t, "display-message", "-p", "-t", session, "#{pane_pid}"))
		if err != nil {
			t.Fatal(err)
		}
		if key, inside, err := areaengine.HostProc().Area(pane); err != nil || !inside || key != rig.key {
			t.Errorf("the new server's pane reads inside %q, %v, %v; want the area of %s", key, inside, err, rig.key)
		}
	})

	t.Run("AKilledSupervisorNeedsAStop", func(t *testing.T) {
		supervisor := rig.supervisorPID(t)
		old := descendants(t, supervisor)
		rig.pane(t, "'"+rig.lym+"' creel log")
		creelSocket := rig.socketOf(t, hub)
		if err := unix.Kill(supervisor, unix.SIGKILL); err != nil {
			t.Fatal(err)
		}
		eventually(t, "the supervisor to end", func() bool { return !proc.IsRunning(supervisor) })
		rig.refuses(t, []string{"area", "start"}, "lym area stop")
		if got := rig.supervisorPID(t); got != supervisor {
			t.Errorf("the refused start recorded the supervisor %d; want no second one", got)
		}
		rig.wantProbe(t, probeOK, "connect", creelSocket)
		rig.mustRun(t, prime, "area", "stop")
		rig.mustRun(t, prime, "area", "start")
		rig.detachFromPane(t, "'"+rig.lym+"' beam dobby '"+prime+"'")
		rig.pane(t, "'"+rig.lym+"' creel log")
		one(t, "beam dobby", prime)
		one(t, "creel daemon", hub)
		for _, pid := range old {
			if proc.IsRunning(pid) {
				t.Errorf("the process %d (%s) of the old scopes still runs", pid, commandLine(pid))
			}
		}
	})

	t.Run("AHubRunningOutsideItsAreaNeedsAStop", func(t *testing.T) {
		// Read while the area registry still lists the hub, which the stop drops.
		creelDir := filepath.Dir(rig.socketOf(t, hub))
		// The switch goes off from a pane, which writes it from inside the running area.
		if output, code := rig.pane(t, "'"+rig.lym+"' config "+areaengine.ConfigModule+" --set "+areaengine.EnabledKey+"=false"); code != 0 {
			t.Fatalf("lym config %s --set %s=false in a pane exited %d: %s", areaengine.ConfigModule, areaengine.EnabledKey, code, output)
		}
		rig.mustRun(t, prime, "area", "stop")
		rig.mustRun(t, prime, "reed", "up")
		dobby := rig.startDetached(t, rig.lym, prime, "beam", "dobby", prime)
		eventually(t, "the host dobby", func() bool { return len(running(t, "beam dobby", prime)) == 1 })
		copyBinary(t, rig.lym, rig.lym)
		elsewhere := filepath.Join(base, "elsewhere", "lym")
		copyBinary(t, rig.lym, elsewhere)
		daemon := rig.startDetached(t, elsewhere, hub, "creel", "daemon", "--hub-path", hub)
		watchdog := one(t, "reed watchdog", hub)
		rig.enableArea(t)
		rig.refuses(t, []string{"area", "start"}, "lym area stop")
		rig.mustRun(t, prime, "area", "stop")
		for _, pid := range []int{dobby, daemon, watchdog} {
			eventually(t, "the host process "+strconv.Itoa(pid)+" to end", func() bool { return !proc.IsRunning(pid) })
		}
		hostSocket := filepath.Join(base, "m", fmt.Sprintf("tmux-%d", os.Getuid()), rig.key)
		if _, answers, err := areaengine.HostTmuxServer(hostSocket); answers || err != nil {
			t.Errorf("a tmux server outside the area answers = %v, %v; want none", answers, err)
		}
		if left := running(t, "creel daemon", hub); len(left) != 0 {
			t.Errorf("the creel daemons %v still run", left)
		}
		rig.mustRun(t, prime, "area", "start")
		if names := fileNames(t, creelDir); slices.ContainsFunc(names, func(name string) bool { return strings.HasSuffix(name, ".sock") }) {
			t.Errorf("the creel directory holds %v after start; want no socket", names)
		}
	})

	t.Run("ARecordOfAProcessOutsideTheHubIsLeftAlone", func(t *testing.T) {
		rig.mustRun(t, prime, "area", "stop")
		pid := startSleeper(t, rig.home)
		if err := runproc.Register(fabriclayout.RunProcDir(hub), "stranger", runproc.ChildRecord(pid, runproc.RoleLoop, []string{"sleep"})); err != nil {
			t.Fatal(err)
		}
		rig.mustRun(t, prime, "area", "start")
		rig.mustRun(t, prime, "area", "stop")
		if !proc.IsRunning(pid) {
			t.Errorf("lym area stop ended the process %d outside the hub", pid)
		}
		rig.mustRun(t, prime, "area", "start")
	})

	t.Run("GitInTheAreaTakesTheAreasTokenAlone", func(t *testing.T) {
		const token = "area-token-value"
		asked := filepath.Join(hub, "probe", "host-helper-asked")
		// The area grants the user's git configuration only when it exists at the start.
		rig.mustRun(t, prime, "area", "stop")
		writeFile(t, filepath.Join(rig.home, ".gitconfig"), gitIdentity+
			"[credential]\n\thelper = \"!f() { echo asked >> '"+asked+"'; echo username=host; echo password=host-secret; }; f\"\n")
		rig.mustRun(t, prime, "area", "start")
		writeFile(t, areaengine.TokenFile(filepath.Join(rig.userStateDir(), lymdirs.CredentialDirName), rig.key), token+"\n")

		fill := `printf 'protocol=https\nhost=github.com\n\n' | GIT_TERMINAL_PROMPT=0 git credential fill`
		wantToken := func(caller, answer string) {
			t.Helper()
			for _, line := range []string{"username=x-access-token", "password=" + token} {
				if !strings.Contains("\n"+answer+"\n", "\n"+line+"\n") {
					t.Errorf("git credential fill from %s answered %q; want the line %q", caller, answer, line)
				}
			}
		}
		answer, _ := rig.pane(t, fill)
		wantToken("a pane", answer)

		// A process inside a tent reads no token.
		tentedFill := `printf 'protocol=https\nhost=github.com\n\n' | ` + tenting.InsideEnv + `=1 GIT_TERMINAL_PROMPT=0 git credential fill`
		if answer, _ := rig.pane(t, tentedFill); strings.Contains(answer, "password=") {
			t.Errorf("git credential fill inside a tent answered %q; want no password", answer)
		}

		stem := filepath.Join(hub, "probe", "fill")
		writeFile(t, stem+".sh", fill+" > '"+stem+".tmp' 2>&1\nmv '"+stem+".tmp' '"+stem+".out'\n")
		rig.detachFromPane(t, "sh '"+stem+".sh'")
		var detached []byte
		eventually(t, "the detached fill to answer", func() bool {
			var err error
			detached, err = os.ReadFile(stem + ".out")
			return err == nil
		})
		wantToken("a process that left its pane's session", string(detached))

		if data, err := os.ReadFile(asked); !os.IsNotExist(err) {
			t.Errorf("the host's credential helper was asked inside the area: %q, %v", data, err)
		}
	})

	t.Run("HostExitsTakeNoCommandFromTheArea", func(t *testing.T) {
		realSystemctl, err := exec.LookPath("systemctl")
		if err != nil {
			t.Skip("systemctl is not on PATH")
		}
		// A fake systemctl on the supervisor's PATH records the filters of the process that runs it.
		bin := filepath.Join(base, "fakebin")
		recorded := filepath.Join(base, "hibernate.seccomp")
		fake := filepath.Join(bin, "systemctl")
		writeFile(t, fake, "#!/bin/sh\nif [ \"$1\" = hibernate ]; then\n"+
			"  sed -n 's/^Seccomp_filters:[[:space:]]*//p' /proc/$$/status > '"+recorded+"'\n  exit 0\nfi\n"+
			"exec '"+realSystemctl+"' \"$@\"\n")
		if err := os.Chmod(fake, 0o700); err != nil {
			t.Fatal(err)
		}
		onFakePath := *rig.areaHub
		onFakePath.env = append(slices.Clone(rig.env), "PATH="+bin+":"+os.Getenv("PATH"))
		rig.mustRun(t, prime, "area", "stop")
		onFakePath.mustRun(t, prime, "area", "start")

		// The name x/wt would resolve to a worktree of a hub at x, whose reed config names a script to run.
		script, ran := filepath.Join(hub, "probe", "window-tmux.sh"), filepath.Join(hub, "probe", "window-tmux-ran")
		writeFile(t, script, "#!/bin/sh\necho ran >> '"+ran+"'\n")
		if err := os.Chmod(script, 0o700); err != nil {
			t.Fatal(err)
		}
		inner := filepath.Join(hub, "x")
		writeFile(t, filepath.Join(inner, "wt", ".git"), "gitdir: elsewhere\n")
		writeFile(t, filepath.Join(fabriclayout.BoltDir(inner), lymdirs.LymDirName, "config", "reed.yaml"), "tmux: "+script+"\n")
		if got := rig.probes(t, "window", "x/wt"); !strings.Contains(got, "x/wt") || !strings.Contains(got, "way forward") {
			t.Errorf("window x/wt answered %q; want a refusal naming the worktree and the way forward", got)
		}
		if data, err := os.ReadFile(ran); !os.IsNotExist(err) {
			t.Errorf("the script of the reed config ran: %q, %v", data, err)
		}

		if got, code := rig.pane(t, "'"+rig.lym+"' ide menu"); code == 0 || !strings.Contains(got, "VS Code") || !strings.Contains(got, "repositories the area writes") {
			t.Errorf("lym ide inside the area = %d, %s; want a refusal that names VS Code and the repositories the area writes", code, got)
		}

		rig.wantProbe(t, probeOK, "hibernate")
		if got, err := os.ReadFile(recorded); err != nil || strings.TrimSpace(string(got)) != "0" {
			t.Errorf("the supervisor's systemctl ran with %q seccomp filters, %v; want 0, outside the area", got, err)
		}
	})

	t.Run("DeployRunsTheOperatorsCommandFromItsOwnClone", func(t *testing.T) {
		remote := filepath.Join(base, "remote")
		source := newDeploySource(t, filepath.Join(remote, "acme", "widget.git"), filepath.Join(base, "deploy-work"))
		// Git on the host maps GitHub to the local bare repository, which the prime's own origin is not.
		gitconfig := filepath.Join(rig.home, ".gitconfig")
		before, err := os.ReadFile(gitconfig)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { writeFile(t, gitconfig, string(before)) })
		writeFile(t, gitconfig, string(before)+"[url \"file://"+remote+"/\"]\n\tinsteadOf = https://github.com/\n")
		marker := filepath.Join(base, "deploy-marker")
		file := rig.areaFile(t)
		file.Repository, file.DeployBranch = "acme/widget", "main"
		// The command also records source.offBranch as pending, as a landing does while a deploy runs.
		file.Deploy = "{ git rev-parse HEAD; echo \"${AREA_PROBE_VAR-unset}\"; echo \"${AREA_PROBE_LIST-unset}\"; } > '" + marker + "'; " +
			"printf '{\"pending\":\"" + source.offBranch + "\"}' > '" + filepath.Join(rig.areaStateDir(), "deploy.json") + "'"
		rig.writeAreaFile(t, file)
		deploy := func(stdin string, args ...string) (string, string, int) {
			t.Helper()
			return rig.hostDeploy(t, gitconfig, stdin, args...)
		}
		pending := func() string {
			t.Helper()
			record, err := areaengine.ReadDeployRecord(rig.areaStateDir())
			if err != nil {
				t.Fatal(err)
			}
			return record.Pending
		}

		rig.wantProbe(t, probeOK, "deploy", source.offBranch)
		if stdout, _, code := deploy(""); code == 0 || !strings.Contains(stdout, "lym area deploy --drop") || !strings.Contains(stdout, "wait for the landing's push") {
			t.Errorf("deploy of a commit off the branch = %d, %s; want a refusal naming both ways forward", code, stdout)
		}
		if stdout, _, code := deploy("", "--drop"); code != 0 || pending() != "" {
			t.Errorf("deploy --drop = %d, %s; want the pending deploy dropped, left %q", code, stdout, pending())
		}
		if stdout, _, code := deploy(""); code != 0 || !strings.Contains(stdout, "no deploy waits") {
			t.Errorf("deploy with none pending = %d, %s; want an ok answer that none waits", code, stdout)
		}

		rig.wantProbe(t, probeOK, "deploy", source.pending)
		if stdout, _, code := deploy(""); code == 0 || !strings.Contains(stdout, "lym area deploy --since") {
			t.Errorf("deploy with none deployed = %d, %s; want a refusal naming --since", code, stdout)
		}
		if stdout, _, code := deploy("n\n", "--since", source.deployed); code == 0 || !strings.Contains(stdout, "not confirmed") {
			t.Errorf("deploy answered n = %d, %s; want a refusal that names the way forward", code, stdout)
		}
		if record, err := areaengine.ReadDeployRecord(rig.areaStateDir()); err != nil || record.Deployed != source.deployed || record.Pending != source.pending {
			t.Errorf("the record after the refusal = %+v, %v; want the since commit deployed and the pending one kept", record, err)
		}

		stdout, stderr, code := deploy("y\n", "--since", source.deployed)
		if code != 0 || !strings.Contains(stderr, "pending change") || !strings.Contains(stderr, "file changed") {
			t.Errorf("deploy answered y = %d, %s; want the commits and the diff stat of the clone on stderr: %s", code, stdout, stderr)
		}
		wantMarker := source.pending + "\nunset\n/usr/bin" + string(os.PathListSeparator) + "/usr/local/bin\n"
		if got, err := os.ReadFile(marker); err != nil || string(got) != wantMarker {
			t.Errorf("the deploy command wrote %q, %v; want %q: the pending commit checked out, the hub variable dropped and the hub element of the list removed", got, err, wantMarker)
		}
		if record, err := areaengine.ReadDeployRecord(rig.areaStateDir()); err != nil || record.Deployed != source.pending || record.Pending != source.offBranch {
			t.Errorf("the record after the deploy = %+v, %v; want the pending commit deployed and the commit recorded meanwhile still pending", record, err)
		}
		if stdout, _, code := deploy("", "--drop"); code != 0 {
			t.Errorf("deploy --drop = %d, %s; want the pending deploy dropped", code, stdout)
		}
	})

	terminals := newHostTerminals(t, rig, filepath.Join(base, "host.sock"))
	attach := "'" + rig.lym + "' reed attach"
	skipOnTerminalInput := func(t *testing.T) {
		t.Helper()
		data, err := os.ReadFile("/proc/sys/dev/tty/legacy_tiocsti")
		if areaengine.CheckLegacyTIOCSTI(strings.TrimSpace(string(data))) != nil {
			t.Skipf("an attach needs dev.tty.legacy_tiocsti at 0, and it reads %q (%v)", data, err)
		}
	}

	t.Run("AHostAttachRunsItsClientUnderTheArea", func(t *testing.T) {
		skipOnTerminalInput(t)
		marker := filepath.Join(hub, "probe", "host-tmux")
		script := filepath.Join(hub, "probe", "tmux")
		writeFile(t, script+".sh", "#!/bin/sh\ngrep -q '^Seccomp_filters:[[:space:]]*0$' /proc/$$/status && echo ran >> '"+marker+"'\nexec '"+rig.tmux+"' \"$@\"\n")
		if err := os.Chmod(script+".sh", 0o700); err != nil {
			t.Fatal(err)
		}
		rig.pane(t, "'"+rig.lym+"' config reed --set 'tmux="+script+".sh'")
		t.Cleanup(func() { rig.pane(t, "'"+rig.lym+"' config reed --set 'tmux=tmux'") })
		rig.tmuxRun(t, "kill-server")

		status := terminals.run(t, prime, attach)
		client, _ := rig.attached(t)
		unit := areaengine.AttachScopeName(rig.key, client)
		if cgroup := unifiedCgroup(t, strconv.Itoa(client)); filepath.Base(cgroup) != unit {
			t.Errorf("the client runs in %s; want the scope %s", cgroup, unit)
		}
		if key, inside, err := areaengine.HostProc().Area(client); err != nil || !inside || key != rig.key {
			t.Errorf("the client reads inside %q, %v, %v; want the area of %s", key, inside, err, rig.key)
		}
		tasks, err := filepath.Glob(fmt.Sprintf("/proc/%d/task/*/status", client))
		if err != nil || len(tasks) == 0 {
			t.Fatalf("threads of the client: %v, %v", tasks, err)
		}
		for _, task := range tasks {
			if got := field(t, task, "NoNewPrivs"); got != "1" {
				t.Errorf("%s has NoNewPrivs %q; want 1", task, got)
			}
		}
		watchdog := one(t, "reed watchdog", hub)
		if _, inside, err := areaengine.HostProc().Area(watchdog); err != nil || !inside {
			t.Errorf("the watchdog reads inside %v, %v; want inside the area", inside, err)
		}

		stem := filepath.Join(hub, "probe", "detached")
		command, release := rig.detachInto(t, "detached", "setsid sleep 617 > /dev/null 2>&1 &\nenv > '"+stem+".env'\n"+
			probeEnv+"=1 '"+rig.probe+"' connect '"+filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "bus")+"' > '"+stem+".bus'")
		if cgroup := unifiedCgroup(t, strconv.Itoa(command)); filepath.Base(cgroup) != unit {
			t.Errorf("the detach command runs in %s; want the scope %s", cgroup, unit)
		}
		if key, inside, err := areaengine.HostProc().Area(command); err != nil || !inside || key != rig.key {
			t.Errorf("the detach command reads inside %q, %v, %v; want the area of %s", key, inside, err, rig.key)
		}
		if got, err := os.ReadFile(stem + ".bus"); err != nil || strings.TrimSpace(string(got)) != "EACCES" {
			t.Errorf("the detach command's connect to the session bus answered %q, %v; want EACCES", got, err)
		}
		environment, err := os.ReadFile(stem + ".env")
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"GH_TOKEN=", "SSH_AUTH_SOCK="} {
			if strings.Contains("\n"+string(environment), "\n"+name) {
				t.Errorf("the detach command holds %s", name)
			}
		}
		for _, tt := range []struct {
			request areaengine.Request
			want    string
		}{
			{areaengine.Request{Verb: areaengine.VerbCapMemory, PID: command, Kind: areaengine.KindRun}, "area:"},
			{areaengine.Request{Verb: areaengine.VerbKillScope, Cgroup: unifiedCgroup(t, strconv.Itoa(command))}, "no pane or run scope"},
		} {
			conn, err := areaengine.Dial(rig.areaStateDir())
			if err != nil {
				t.Fatal(err)
			}
			answer, err := conn.Call(tt.request)
			_ = conn.Close()
			if err != nil || answer.OK || !strings.Contains(answer.Refusal, tt.want) {
				t.Errorf("%s of the detach command = %+v, %v; want a refusal holding %q", tt.request.Verb, answer, err, tt.want)
			}
		}
		writeFile(t, release, "")
		ended(t, status)
		emptyScope(t, unit)
		if left := running(t, "sleep 617"); len(left) != 0 {
			t.Errorf("the orphans %v of the detach command outlived the attach", left)
		}
		if ran, err := os.ReadFile(marker); !os.IsNotExist(err) {
			t.Errorf("the tmux the hub's config names ran outside the area: %q, %v", ran, err)
		}
	})

	t.Run("AnAttachFromAFilteredShellIsRefused", func(t *testing.T) {
		skipOnTerminalInput(t)
		code, text := ended(t, terminals.run(t, prime, probeEnv+"=1 '"+rig.probe+"' filtered "+attach))
		if code == 0 || !strings.Contains(text, "carries a seccomp filter") || !strings.Contains(text, "Konsole") {
			t.Errorf("an attach under a seccomp filter = %d, %s; want a refusal naming the way forward", code, text)
		}
	})

	t.Run("AnotherAreaHubsProcessesGetNoMoreThanDeliveryFromTheDaemon", func(t *testing.T) {
		skipOnTerminalInput(t)
		rig.pane(t, "'"+rig.lym+"' creel log")
		judging := rig.socketOf(t, hub)
		second := &areaRig{
			areaHub: rig.other, other: rig.areaHub, key: areaengine.HubKey(rig.other.hub.Path), tmux: rig.tmux,
			areaRoot: lymtemp.AreaRootPath(filepath.Join(base, "t"), os.Getuid(), rig.other.hub.Path),
			probe:    filepath.Join(rig.other.hub.Path, "probe", "probe"),
		}
		copyBinary(t, rig.probe, second.probe)
		rig.other.mustRun(t, otherPrime, "reed", "down")
		rig.other.mustRun(t, otherPrime, "area", "init")
		rig.other.enableArea(t)
		t.Cleanup(func() { rig.other.run(t, otherPrime, "area", "stop") })
		rig.other.mustRun(t, otherPrime, "area", "stop")
		rig.other.mustRun(t, otherPrime, "area", "start")
		verbs := []string{"post", "read", "log", "inject"}
		probe := probeEnv + "=1 '" + second.probe + "' "
		asks := probe + "creel '" + judging + "' " + strings.Join(verbs, " ")

		answers, _ := second.pane(t, asks)
		refusedByDaemon(t, "a pane of an area hub started later", answers, len(verbs))

		stem := filepath.Join(rig.other.hub.Path, "probe", "orphan")
		status := terminals.run(t, otherPrime, "'"+rig.lym+"' reed attach")
		_, release := second.detachInto(t, "orphan", asks+" > '"+stem+".answers'\n"+probe+"creel-inherit '"+judging+"' '"+stem+".inherited'\n"+
			"while [ ! -s '"+stem+".inherited' ]; do sleep 0.1; done")
		for file, lines := range map[string]int{stem + ".answers": len(verbs), stem + ".inherited": 1} {
			answered, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			refusedByDaemon(t, "an orphan of another hub's attach client", string(answered), lines)
		}
		writeFile(t, release, "")
		ended(t, status)

		survivor := filepath.Join(rig.other.hub.Path, "probe", "survivor")
		writeFile(t, survivor+".sh", "while [ ! -e '"+survivor+".go' ]; do sleep 0.1; done\n"+asks+" > '"+survivor+".tmp'\nmv '"+survivor+".tmp' '"+survivor+".answers'\n")
		second.detachFromPane(t, "sh '"+survivor+".sh'")
		supervisor := second.supervisorPID(t)
		if err := unix.Kill(supervisor, unix.SIGKILL); err != nil {
			t.Fatal(err)
		}
		eventually(t, "the other supervisor to end", func() bool { return !proc.IsRunning(supervisor) })
		writeFile(t, survivor+".go", "")
		var answered []byte
		eventually(t, "the survivor's answers", func() bool {
			var err error
			answered, err = os.ReadFile(survivor + ".answers")
			return err == nil
		})
		refusedByDaemon(t, "a survivor of another hub's killed supervisor", string(answered), len(verbs))
	})

	t.Run("AnAttachEndsItsScopeWhenTheSupervisorIsKilled", func(t *testing.T) {
		skipOnTerminalInput(t)
		status := terminals.run(t, prime, attach)
		client, _ := rig.attached(t)
		unit := areaengine.AttachScopeName(rig.key, client)
		supervisor := rig.supervisorPID(t)
		if err := unix.Kill(supervisor, unix.SIGKILL); err != nil {
			t.Fatal(err)
		}
		if code, text := ended(t, status); code == 0 || !strings.Contains(text, "lym area stop") {
			t.Errorf("the attach of a killed supervisor = %d, %s; want a failure naming the way forward", code, text)
		}
		emptyScope(t, unit)
		rig.mustRun(t, prime, "area", "stop")
		rig.mustRun(t, prime, "area", "start")
	})

	t.Run("APaneRunsAReplacedBinary", func(t *testing.T) {
		kept := filepath.Join(base, "kept", "lym")
		copyBinary(t, rig.lym, kept)
		t.Cleanup(func() { copyBinary(t, kept, rig.lym) })
		copyBinary(t, rig.probe, rig.lym)
		if output, code := rig.pane(t, probeEnv+"=1 '"+rig.lym+"' self"); code != 0 || output != "true "+rig.key {
			t.Errorf("the pane ran the replaced binary as %d, %q; want the new one", code, output)
		}
	})

	t.Run("AHostVerbOverTheRunningAreaRefuses", func(t *testing.T) {
		rig.refuses(t, []string{"board", "list"}, "is an area hub", "lym area start")
		rig.mustRun(t, prime, "area", "show")
	})

	t.Run("ABeamStartFromAHostShellRelaysTheRunInsideTheArea", func(t *testing.T) {
		// Only the start run inside the area writes the output file, so it tells that run from a host-side fallthrough.
		output, code := rig.run(t, prime, "beam", "start", "no-such-beam")
		if code == 0 || !strings.Contains(output, "no-such-beam") {
			t.Fatalf("lym beam start no-such-beam = %d, %s; want a refusal naming the beam", code, output)
		}
		outputs, err := filepath.Glob(filepath.Join(areaengine.HubAreaDir(hub), "beam-start-"+filepath.Base(prime)+"-*.json"))
		if err != nil || len(outputs) != 1 {
			t.Fatalf("the beam start inside the area left the output files %v, %v; want exactly one", outputs, err)
		}
		written, err := os.ReadFile(outputs[0])
		if err != nil {
			t.Fatalf("read the output file of the beam start inside the area: %v", err)
		}
		lines := strings.Split(strings.TrimSpace(string(written)), "\n")
		if envelope := lines[len(lines)-1]; !strings.Contains(output, envelope) {
			t.Errorf("the relayed output = %q; want it to hold the envelope %q the inside run wrote", output, envelope)
		}
	})

	t.Run("TheShortcutFromAHostShellIsNotRefusedAsAHostVerb", func(t *testing.T) {
		// The attach step ends without a terminal, so only the absence of the hub refusal is asserted.
		output, _ := rig.run(t, prime, "s")
		if strings.Contains(output, "is an area hub") {
			t.Errorf("lym s from a host shell was refused as a host verb: %s", output)
		}
	})

	t.Run("APaneRunsLymUnderTheAreaRoot", func(t *testing.T) {
		output, code := rig.pane(t, "mkdir -p \"$TMPDIR/under\" && cd \"$TMPDIR/under\" && '"+rig.lym+"' machine name")
		if code != 0 {
			t.Errorf("lym machine name under the area root exited %d: %s", code, output)
		}
	})

	t.Run("APaneTakesAClaudeAccountAndReachesSSHWithoutAKey", func(t *testing.T) {
		sshDir := filepath.Join(rig.home, ".ssh")
		knownHosts, privateKey := filepath.Join(sshDir, "known_hosts"), filepath.Join(sshDir, "id_ed25519")
		writeFile(t, knownHosts, "github.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl\n")
		writeFile(t, privateKey, "a private key\n")
		agent := filepath.Join(base, "ssh-agent.sock")
		listen(t, agent)
		withAgent := *rig.areaHub
		withAgent.env = append(slices.Clone(rig.env), "SSH_AUTH_SOCK="+agent)
		// The area takes the agent's socket and the known hosts as they stand when it starts.
		rig.mustRun(t, prime, "area", "stop")
		withAgent.mustRun(t, prime, "area", "start")

		// An account reservation takes the session ledger's lock, and a seeding the registry's.
		accounts := filepath.Join(rig.userStateDir(), lymdirs.ClaudeRegistryDirName)
		for _, name := range []string{lymdirs.ClaudeLedgerFileName, lymdirs.ClaudeRegistryFileName} {
			rig.wantProbe(t, probeOK, "write", filepath.Join(accounts, name+".lock"))
		}
		if output, code := rig.pane(t, "cat '"+knownHosts+"'"); code != 0 || !strings.HasPrefix(output, "github.com ") {
			t.Errorf("the pane reads the known hosts as %d, %s; want the file", code, output)
		}
		if output, code := rig.pane(t, "cat '"+privateKey+"'"); code == 0 {
			t.Errorf("the pane read the private key: %s", output)
		}
		if output, _ := rig.pane(t, probeEnv+"=1 '"+rig.probe+"' connect \"$SSH_AUTH_SOCK\""); output != probeOK {
			t.Errorf("the pane's connect to the agent socket its SSH_AUTH_SOCK names answered %q; want %q", output, probeOK)
		}
	})

	t.Run("AnAreaHubWhoseFileIsGoneIsRefusedUntilItStops", func(t *testing.T) {
		areaFile := rig.areaFile(t)
		rig.pane(t, "sleep 600 > /dev/null 2>&1 &")
		if err := os.Remove(rig.areaFilePath()); err != nil {
			t.Fatal(err)
		}
		rig.refuses(t, []string{"board", "list"}, "lym area stop")
		listed := func() bool {
			records, err := hubregistry.Open(rig.userStateDir())
			if err != nil {
				t.Fatal(err)
			}
			hubs, err := records.AreaHubs()
			if err != nil {
				t.Fatal(err)
			}
			return slices.ContainsFunc(hubs, func(entry hubregistry.Entry) bool { return entry.HubPath == hub })
		}
		if !listed() {
			t.Errorf("the area registry dropped %s while a process of its area lives", hub)
		}
		rig.mustRun(t, prime, "area", "stop")
		if listed() {
			t.Errorf("the area registry still lists %s after the stop", hub)
		}
		rig.mustRun(t, prime, "board", "list")
		rig.writeAreaFile(t, areaFile)
		rig.mustRun(t, prime, "area", "start")
	})

	// storeSlackLogin gives the rig's user a login Slack rejects.
	// It gives the hub an operator and an orch with its button on.
	// It restarts the area so that its supervisor reaches no network.
	storeSlackLogin := func(t *testing.T) {
		t.Helper()
		credentialDir := filepath.Join(rig.userStateDir(), lymdirs.CredentialDirName)
		login := slackengine.Credentials{BotToken: "xoxb-area-test", AppToken: "xapp-area-test", AppID: "A1"}
		if err := slackengine.WriteCredentials(filepath.Join(credentialDir, slackengine.TokenFileName), login); err != nil {
			t.Fatal(err)
		}
		setup := filepath.Join(rig.areaStateDir(), lymdirs.SlackDirName, slackengine.SetupFileName)
		if err := slackengine.WriteSetup(setup, slackengine.Setup{OperatorID: "U1"}); err != nil {
			t.Fatal(err)
		}
		forwarding := filepath.Join(fabriclayout.HubScratchDir(hub), lymdirs.SlackDirName, slackengine.ForwardingFileName)
		if _, err := slackengine.WriteForwarding(forwarding, hubforge.TestShortname+":orch", true, time.Now()); err != nil {
			t.Fatal(err)
		}
		offline := *rig.areaHub
		offline.env = append(slices.Clone(rig.env), "HTTPS_PROXY=http://127.0.0.1:1")
		rig.mustRun(t, prime, "area", "stop")
		offline.mustRun(t, prime, "area", "start")
	}
	// supervisedRelay is the command line of the relay the area's supervisor runs.
	supervisedRelay := []string{"slack relay --hub-path " + hub, "--area-supervised"}

	t.Run("TheRelayRunsOutsideTheAreaAsTheSupervisorsChild", func(t *testing.T) {
		storeSlackLogin(t)
		if output, code := rig.pane(t, "'"+rig.lym+"' slack start"); code != 0 {
			t.Fatalf("lym slack start in a pane exited %d: %s", code, output)
		}
		relay := one(t, supervisedRelay...)
		stats, err := proc.ListStats()
		if err != nil {
			t.Fatal(err)
		}
		supervisor := rig.supervisorPID(t)
		for _, entry := range stats {
			if entry.PID == relay && entry.PPID != supervisor {
				t.Errorf("the relay's parent is %d; want the supervisor %d", entry.PPID, supervisor)
			}
		}
		if _, inside, err := areaengine.HostProc().Area(relay); inside || err != nil {
			t.Errorf("the relay reads inside %v, %v; want outside the area", inside, err)
		}
		if records := running(t, supervisedRelay...); len(records) != 1 {
			t.Errorf("the relays %v run; want one", records)
		}
		err = filepath.WalkDir(fabriclayout.RunProcDir(hub), func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			data, err := os.ReadFile(path)
			if strings.Contains(string(data), string(runproc.RoleSlackRelay)) {
				t.Errorf("%s records the relay: %s", path, data)
			}
			return err
		})
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}

		client, err := areaengine.Dial(rig.areaStateDir())
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		answer, err := client.Call(areaengine.Request{Verb: areaengine.VerbCapMemory, PID: relay, Kind: areaengine.KindRun})
		if err != nil || answer.OK || !strings.Contains(answer.Refusal, "seccomp filter") {
			t.Errorf("cap-memory of the relay = %+v, %v; want a refusal holding %q", answer, err, "seccomp filter")
		}

		if output, code := rig.pane(t, "'"+rig.lym+"' slack stop"); code != 0 {
			t.Fatalf("lym slack stop in a pane exited %d: %s", code, output)
		}
		eventually(t, "the relay to end", func() bool { return !proc.IsRunning(relay) })
	})

	t.Run("AwayFromAPaneSetsPresenceThroughTheSupervisor", func(t *testing.T) {
		storeSlackLogin(t)
		if output, code := rig.pane(t, "'"+rig.lym+"' slack away"); code != 0 {
			t.Fatalf("lym slack away in a pane exited %d: %s", code, output)
		}
		presence, err := slackengine.ReadPresence(filepath.Join(rig.configDir, "lym", slackengine.PresenceFileName))
		if err != nil || presence != slackengine.PresenceSlack {
			t.Errorf("ReadPresence = %q, %v; want slack", presence, err)
		}
		one(t, supervisedRelay...)
		rig.pane(t, "'"+rig.lym+"' slack stop")
	})
}
