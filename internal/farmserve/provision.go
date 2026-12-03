// provision.go brings the farm to what a caller's runs need: the caller's Go version and the OS packages it names.
// It holds the provisioning rule, the Go directory, the dpkg status reader and the apt-get installer.

package farmserve

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/toolfloor"
)

// dpkgStatusFile is the dpkg database of the farm distribution's installed packages.
const dpkgStatusFile = "/var/lib/dpkg/status"

// aptGetProgram is the distribution's package tool, found on the server's PATH.
const aptGetProgram = "apt-get"

// AptLockBound is the longest the server waits for a package lock that another process holds:
// the install's lock timeout, and the span over which a refused update is run again.
const AptLockBound = 300 * time.Second

// AptRetryPeriod is the wait before an update that found its lock held runs again.
const AptRetryPeriod = 5 * time.Second

// aptFrontendEnv keeps every package tool from asking a question, since nobody answers one on the farm.
const aptFrontendEnv = "DEBIAN_FRONTEND=noninteractive"

// The packages that hold the tools whose version lym checks against a floor.
const (
	gitPackage  = "git"
	tmuxPackage = "tmux"
)

// goDistName is the directory under a Go distribution's staging directory that its stream is unpacked into.
const goDistName = "dist"

// goSpoolName is the file under a Go distribution's staging directory that holds its stream.
const goSpoolName = "go.tar"

// packageNamePattern is the form of a package name the server installs: a Debian package name.
var packageNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]*$`)

// goVersionPattern is the form of a Go version the server keeps a distribution of.
// It matches a release as `go env GOVERSION` prints it.
var goVersionPattern = regexp.MustCompile(`^go[0-9]+(\.[0-9]+){0,2}((rc|beta)[0-9]+)?$`)

// heldLockMarks are the texts by which apt-get's output names a lock that another process holds.
var heldLockMarks = []string{"Could not get lock", "Unable to acquire the dpkg frontend lock", "Unable to lock directory"}

// validPackageName reports whether name is a package name the server installs.
func validPackageName(name string) bool {
	return packageNamePattern.MatchString(name)
}

// validGoVersion reports whether version is a Go release the server keeps a distribution of.
func validGoVersion(version string) bool {
	return goVersionPattern.MatchString(version)
}

// packagesToInstall returns what the farm whose state hello describes installs for a caller that names named:
// each named package hello lacks, then git and tmux when its version line fails lym's floor.
// A version line that does not parse is admitted.
func packagesToInstall(hello farmwire.Hello, named []string) []string {
	var install []string
	add := func(name string) {
		if !slices.Contains(install, name) {
			install = append(install, name)
		}
	}
	for _, name := range named {
		if !slices.Contains(hello.Packages, name) {
			add(name)
		}
	}
	if parsed, err := toolfloor.CheckGit(hello.Git); parsed && err != nil {
		add(gitPackage)
	}
	if parsed, err := toolfloor.CheckTmux(hello.Tmux); parsed && err != nil {
		add(tmuxPackage)
	}
	return install
}

// aptUpdateArgs returns the arguments of the update that refreshes the package lists from the distribution's sources.
func aptUpdateArgs() []string {
	return []string{"update"}
}

// aptInstallArgs returns the arguments of the install of packages, which waits on the dpkg lock for AptLockBound.
func aptInstallArgs(packages []string) []string {
	return append([]string{
		"-o", "DPkg::Lock::Timeout=" + strconv.Itoa(int(AptLockBound.Seconds())),
		"install", "-y", "--no-install-recommends",
	}, packages...)
}

// aptEnv returns the environment apt-get runs with: base and the setting that keeps it from asking.
func aptEnv(base []string) []string {
	return append(slices.Clone(base), aptFrontendEnv)
}

// aptAnswer is what one apt-get run gave: its output and its exit code.
type aptAnswer struct {
	stdout, stderr string
	exit           int
}

// namesHeldLock reports whether answer's output names a package lock that another process holds.
func namesHeldLock(answer aptAnswer) bool {
	for _, mark := range heldLockMarks {
		if strings.Contains(answer.stdout, mark) || strings.Contains(answer.stderr, mark) {
			return true
		}
	}
	return false
}

// aptCause returns the error lines of answer's output, or its last line when it has none.
func aptCause(answer aptAnswer) string {
	var errorLines []string
	last := ""
	for _, output := range []string{answer.stdout, answer.stderr} {
		for line := range strings.Lines(output) {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			last = line
			if strings.HasPrefix(line, "E: ") {
				errorLines = append(errorLines, line)
			}
		}
	}
	if len(errorLines) > 0 {
		return strings.Join(errorLines, "; ")
	}
	return last
}

// installer installs OS packages with apt-get, one install at a time.
type installer struct {
	// program is the apt-get program the installer runs.
	program string
	// after waits as time.After does between two updates.
	after func(time.Duration) <-chan time.Time
	// now tells the time the lock bound is measured by.
	now func() time.Time

	mu sync.Mutex
}

// install refreshes the package lists and installs packages from the distribution's configured sources.
// An update whose output names a held lock runs again every AptRetryPeriod, until AptLockBound has passed.
// It refuses a package name of another form before it runs anything.
// It returns an error naming the step and its cause when a step fails.
func (i *installer) install(ctx context.Context, packages []string) error {
	for _, name := range packages {
		if !validPackageName(name) {
			return fmt.Errorf("%q is no package name the farm installs, which matches %s", name, packageNamePattern)
		}
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if err := i.update(ctx); err != nil {
		return err
	}
	answer, err := i.run(ctx, aptInstallArgs(packages))
	if err != nil {
		return err
	}
	if answer.exit != 0 {
		return fmt.Errorf("apt-get install exited %d: %s", answer.exit, aptCause(answer))
	}
	return nil
}

// update runs `apt-get update`, again every AptRetryPeriod while its output names a held lock, within AptLockBound.
func (i *installer) update(ctx context.Context) error {
	deadline := i.now().Add(AptLockBound)
	for {
		answer, err := i.run(ctx, aptUpdateArgs())
		if err != nil {
			return err
		}
		if answer.exit == 0 {
			return nil
		}
		if !namesHeldLock(answer) || i.now().Add(AptRetryPeriod).After(deadline) {
			return fmt.Errorf("apt-get update exited %d: %s", answer.exit, aptCause(answer))
		}
		logger.Info("farmserve: apt-get update found a package lock held, and runs again", "after", AptRetryPeriod)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-i.after(AptRetryPeriod):
		}
	}
}

// run runs the apt-get program with args and returns its answer.
// It returns an error for a program that could not run, and ctx's error once ctx has ended.
func (i *installer) run(ctx context.Context, args []string) (aptAnswer, error) {
	cmd := exec.CommandContext(ctx, i.program, args...)
	cmd.Env = aptEnv(os.Environ())
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	logger.Info("farmserve: spawn apt-get", "program", i.program, "args", args)
	err := cmd.Run()
	logger.Info("farmserve: apt-get ended", "args", args, "err", err)
	answer := aptAnswer{stdout: stdout.String(), stderr: stderr.String()}
	// A cancelled context kills the program, whose exit code then says nothing of apt-get.
	if ctx.Err() != nil {
		return answer, ctx.Err()
	}
	var exited *exec.ExitError
	if errors.As(err, &exited) {
		answer.exit = exited.ExitCode()
		return answer, nil
	}
	if err != nil {
		return answer, fmt.Errorf("run %s %s: %w", i.program, strings.Join(args, " "), err)
	}
	return answer, nil
}

// readInstalledPackages returns the names of the packages the dpkg status file at path holds as installed.
func readInstalledPackages(path string) (map[string]bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("farmserve: read the dpkg status: %w", err)
	}
	installed := map[string]bool{}
	name, status := "", ""
	// A stanza ends at a blank line; its Status field's last word is the package's state.
	flush := func() {
		if fields := strings.Fields(status); name != "" && len(fields) == 3 && fields[2] == "installed" {
			installed[name] = true
		}
		name, status = "", ""
	}
	for line := range strings.Lines(string(data)) {
		line = strings.TrimRight(line, "\r\n")
		if strings.TrimSpace(line) == "" {
			flush()
			continue
		}
		if value, found := strings.CutPrefix(line, "Package:"); found {
			name = strings.TrimSpace(value)
		} else if value, found := strings.CutPrefix(line, "Status:"); found {
			status = value
		}
	}
	flush()
	return installed, nil
}

// machine is what the server knows of the farm machine's provisioning: its Go distributions, packages and tools.
// It is safe for concurrent use.
type machine struct {
	// goDir holds the Go distributions, one directory per version.
	goDir string
	// dpkgStatus is the dpkg status file the installed packages are read from.
	dpkgStatus string
	installer  *installer
	// readTools reads the version lines of git and tmux.
	readTools func() (git, tmux string)

	// mu guards the tool lines, which are read once and again after an install.
	mu        sync.Mutex
	toolsRead bool
	git, tmux string

	// goStoring makes the check that a version is kept and the keeping of it one step.
	goStoring sync.Mutex

	// provisionsMu guards provisions, swapReleased and provisionsIdle.
	provisionsMu sync.Mutex
	// provisions counts the provisions in progress.
	provisions int
	// swapReleased is non-nil while an update is put in place, which no provision may run beside.
	// It is closed once that update was not put in place.
	swapReleased chan struct{}
	// provisionsIdle is closed once no provision runs while an update is put in place; nil once closed.
	provisionsIdle chan struct{}
}

// enterProvision counts a provision in progress once no update is being put in place.
// It waits while one is, and reports false when ctx ends first.
func (m *machine) enterProvision(ctx context.Context) bool {
	for {
		m.provisionsMu.Lock()
		released := m.swapReleased
		if released == nil {
			m.provisions++
			m.provisionsMu.Unlock()
			return true
		}
		m.provisionsMu.Unlock()
		select {
		case <-released:
		case <-ctx.Done():
			return false
		}
	}
}

// leaveProvision ends the count of a provision that enterProvision counted.
func (m *machine) leaveProvision() {
	m.provisionsMu.Lock()
	defer m.provisionsMu.Unlock()
	m.provisions--
	if m.provisions == 0 && m.provisionsIdle != nil {
		close(m.provisionsIdle)
		m.provisionsIdle = nil
	}
}

// holdProvisions holds off every later provision for an update and returns a channel closed once none runs.
func (m *machine) holdProvisions() <-chan struct{} {
	m.provisionsMu.Lock()
	defer m.provisionsMu.Unlock()
	m.swapReleased = make(chan struct{})
	idle := make(chan struct{})
	if m.provisions == 0 {
		close(idle)
	} else {
		m.provisionsIdle = idle
	}
	return idle
}

// releaseProvisions lets the provisions that wait run, once an update was not put in place.
func (m *machine) releaseProvisions() {
	m.provisionsMu.Lock()
	defer m.provisionsMu.Unlock()
	if m.swapReleased != nil {
		close(m.swapReleased)
	}
	m.swapReleased, m.provisionsIdle = nil, nil
}

// state returns the machine's provisioning as a Hello reports it, with the installed packages of named.
func (m *machine) state(named []string) farmwire.Hello {
	hello := farmwire.Hello{GoVersions: goVersions(m.goDir), Packages: []string{}}
	hello.Git, hello.Tmux = m.toolLines()
	if len(named) == 0 {
		return hello
	}
	installed, err := readInstalledPackages(m.dpkgStatus)
	if err != nil {
		logger.Warn("farmserve: no package counts as installed", "err", err)
	}
	for _, name := range named {
		if installed[name] {
			hello.Packages = append(hello.Packages, name)
		}
	}
	return hello
}

// toolLines returns the version lines of the machine's git and tmux, empty for a tool that does not run.
func (m *machine) toolLines() (git, tmux string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.toolsRead {
		m.git, m.tmux = m.readTools()
		m.toolsRead = true
	}
	return m.git, m.tmux
}

// readToolLines returns the lines `git --version` and `tmux -V` print, each "" when its tool does not run.
func readToolLines() (git, tmux string) {
	return readGitLine(), readTmuxLine()
}

// forgetToolLines makes the next state read the tool lines again, as after an install that may have changed them.
func (m *machine) forgetToolLines() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.toolsRead = false
}

// readGitLine returns the line `git --version` prints, or "" when git does not run.
func readGitLine() string {
	line, err := gitexec.VersionLine()
	if err != nil {
		logger.Info("farmserve: git does not run", "err", err)
		return ""
	}
	return line
}

// readTmuxLine returns the line `tmux -V` prints, or "" when tmux does not run.
func readTmuxLine() string {
	logger.Info("farmserve: spawn tmux -V")
	out, err := exec.Command("tmux", "-V").Output()
	if err != nil {
		logger.Info("farmserve: tmux does not run", "err", err)
		return ""
	}
	return strings.TrimSpace(string(out))
}

// provision brings the machine to what request names and returns the packages it installed.
// stream, when not nil, is the Go distribution of request's version, which is kept in the Go directory.
// staging is the directory the stream is spooled and unpacked in, removed before it returns.
// It returns why the farm takes no run of the caller, with the way forward, when a step fails.
// It starts nothing while an update is put in place, and that update waits for it to end.
// A provision that arrives during an update waits for it, and fails once ctx ends first.
func (m *machine) provision(ctx context.Context, request farmwire.Provision, stream *spool, staging string) ([]string, string) {
	if !m.enterProvision(ctx) {
		if stream != nil {
			_ = stream.Close()
		}
		if err := os.RemoveAll(staging); err != nil {
			logger.Warn("farmserve: a Go distribution's staging directory is left behind", "dir", staging, "err", err)
		}
		return nil, "the farm server is restarting into an update; way forward: its next connection to the caller provisions it"
	}
	defer m.leaveProvision()
	if stream != nil {
		err := m.storeGo(request.GoVersion, stream, staging)
		if err != nil {
			return nil, fmt.Sprintf("the farm could not keep the Go distribution %s the caller sent: %v; "+
				"way forward: the next connection sends it again", request.GoVersion, err)
		}
	}
	install := packagesToInstall(m.state(request.Packages), request.Packages)
	if len(install) == 0 {
		return []string{}, ""
	}
	logger.Info("farmserve: installing packages", "packages", install)
	if err := m.installer.install(ctx, install); err != nil {
		return nil, fmt.Sprintf("the farm could not install %s: %v; "+
			"way forward: fix the cause on the farm machine, then run `lym gate farm pair` on the hub's machine, which starts the farm again",
			strings.Join(install, ", "), err)
	}
	m.forgetToolLines()
	if down := m.toolBelowFloor(); down != "" {
		return nil, down
	}
	return install, ""
}

// toolBelowFloor returns why the machine's git or tmux still fails lym's floor, or "" when neither does.
// A version line that does not parse is admitted.
func (m *machine) toolBelowFloor() string {
	git, tmux := m.toolLines()
	for _, tool := range []struct {
		name, line string
		check      func(string) (bool, error)
	}{{gitPackage, git, toolfloor.CheckGit}, {tmuxPackage, tmux, toolfloor.CheckTmux}} {
		if parsed, err := tool.check(tool.line); parsed && err != nil {
			return fmt.Sprintf("the farm's %s still fails lym's floor after the install: %v; "+
				"way forward: upgrade %s on the farm machine, then run `lym gate farm pair` on the hub's machine, which starts the farm again",
				tool.name, err, tool.name)
		}
	}
	return ""
}

// removeGoStaging removes the staging directories that a server which ended mid-stream left in the Go directory goDir.
func removeGoStaging(goDir string) {
	stale, err := filepath.Glob(filepath.Join(goDir, lymdirs.FarmGoIncomingPattern))
	if err != nil {
		logger.Warn("farmserve: the Go directory's staging directories are not listed", "dir", goDir, "err", err)
		return
	}
	for _, dir := range stale {
		if err := os.RemoveAll(dir); err != nil {
			logger.Warn("farmserve: a Go staging directory of an earlier server is left behind", "dir", dir, "err", err)
			continue
		}
		logger.Info("farmserve: removed a Go staging directory of an earlier server", "dir", dir)
	}
}

// openGoStream makes a staging directory in the Go directory and the spool there that a Go distribution's stream fills.
// It refuses a version that is no Go release.
func (m *machine) openGoStream(version string) (string, *spool, error) {
	if !validGoVersion(version) {
		return "", nil, fmt.Errorf("%q is no Go release the farm keeps, which matches %s", version, goVersionPattern)
	}
	if err := os.MkdirAll(m.goDir, 0o755); err != nil {
		return "", nil, fmt.Errorf("create the Go directory: %w", err)
	}
	staging, err := os.MkdirTemp(m.goDir, lymdirs.FarmGoIncomingPattern)
	if err != nil {
		return "", nil, fmt.Errorf("create a staging directory in the Go directory: %w", err)
	}
	return staging, newSpool(filepath.Join(staging, goSpoolName)), nil
}

// storeGo unpacks stream, a Go distribution's tar stream, and keeps it as version's directory in the Go directory.
// It refuses a distribution that holds no go binary at bin/go.
// A version the directory already holds with its go binary keeps the distribution it holds;
// a version directory without one is replaced.
// It removes staging, which holds the stream's spool, before it returns.
func (m *machine) storeGo(version string, stream io.ReadCloser, staging string) error {
	defer func() {
		if err := errors.Join(stream.Close(), os.RemoveAll(staging)); err != nil {
			logger.Warn("farmserve: a Go distribution's staging directory is left behind", "dir", staging, "err", err)
		}
	}()
	dist := filepath.Join(staging, goDistName)
	if err := os.Mkdir(dist, 0o755); err != nil {
		return err
	}
	if err := unpackFiles(stream, dist); err != nil {
		return err
	}
	if !isRegularFile(goBinaryIn(dist)) {
		return errors.New("the distribution holds no go binary at bin/go")
	}
	// The mode is set again, since Mkdir applies the umask; every user reads the distribution.
	if err := os.Chmod(dist, 0o755); err != nil {
		return err
	}
	m.goStoring.Lock()
	defer m.goStoring.Unlock()
	target := filepath.Join(m.goDir, version)
	if isRegularFile(goBinaryIn(target)) {
		return nil
	}
	if err := os.RemoveAll(target); err != nil {
		return err
	}
	if err := os.Rename(dist, target); err != nil {
		return err
	}
	logger.Info("farmserve: keeps a Go distribution", "version", version, "dir", target)
	return nil
}

// goVersions returns the Go versions the Go directory goDir holds a distribution of, each with its go binary.
func goVersions(goDir string) []string {
	entries, err := os.ReadDir(goDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		logger.Warn("farmserve: the Go directory cannot be read", "dir", goDir, "err", err)
	}
	versions := []string{}
	for _, entry := range entries {
		if !validGoVersion(entry.Name()) {
			continue
		}
		if isRegularFile(goBinaryOf(goDir, entry.Name())) {
			versions = append(versions, entry.Name())
		}
	}
	return versions
}

// goBinaryOf returns the go binary of version's distribution in the Go directory goDir.
func goBinaryOf(goDir, version string) string {
	return goBinaryIn(filepath.Join(goDir, version))
}

// goBinaryIn returns the go binary of the distribution whose root is root.
func goBinaryIn(root string) string {
	return filepath.Join(root, "bin", "go")
}

// isRegularFile reports whether path names a regular file, following a link.
func isRegularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}
