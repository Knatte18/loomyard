// provision.go brings the farm to what a caller's runs need:
// the caller's toolchain and the OS packages it and its language need.
// It holds the provisioning rule, the toolchain directories, the dpkg status reader and the apt-get installer.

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
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/toolfloor"
)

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

// toolchainDistName is the directory under a toolchain distribution's staging directory that its stream is unpacked into.
const toolchainDistName = "dist"

// toolchainSpoolName is the file under a toolchain distribution's staging directory that holds its stream.
const toolchainSpoolName = "toolchain.tar"

// packageNamePattern is the form of a package name the server installs: a Debian package name.
var packageNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]*$`)

// heldLockMarks are the texts by which apt-get's output names a lock that another process holds.
var heldLockMarks = []string{"Could not get lock", "Unable to acquire the dpkg frontend lock", "Unable to lock directory"}

// validPackageName reports whether name is a package name the server installs.
func validPackageName(name string) bool {
	return packageNamePattern.MatchString(name)
}

// provisionPackages returns the OS packages the farm holds for a caller whose Provision is request:
// the packages it names, then those the libraries of its toolchains' languages come in.
func provisionPackages(request farmwire.Provision) []string {
	named := slices.Clone(request.Packages)
	for _, toolchain := range slices.Concat([]farmwire.Toolchain{request.Toolchain}, request.ExtraToolchains) {
		lang, ok := languageOf(toolchain.Language)
		if !ok {
			continue
		}
		for _, name := range lang.systemPackages() {
			if !slices.Contains(named, name) {
				named = append(named, name)
			}
		}
	}
	return named
}

// toolchainStream is the stream of one toolchain distribution the caller sends, and where it is spooled.
type toolchainStream struct {
	toolchain farmwire.Toolchain
	// spool is the stream's spool.
	spool *spool
	// staging is the directory the stream is spooled and unpacked in.
	staging string
}

// discardToolchainStreams closes the spool of each of streams and removes its staging directory.
func discardToolchainStreams(streams []toolchainStream) {
	for _, stream := range streams {
		_ = stream.spool.Close()
		if err := os.RemoveAll(stream.staging); err != nil {
			logger.Warn("farmserve: a toolchain distribution's staging directory is left behind", "dir", stream.staging, "err", err)
		}
	}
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
	// program is the apt-get program the installer runs; empty means the machine has no package tool.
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

// machine is what the server knows of the farm machine's provisioning: its toolchain distributions, packages and tools.
// It is safe for concurrent use.
type machine struct {
	// toolchains holds a toolchain directory per language, which holds a distribution per version.
	toolchains string
	// dpkgStatus is the dpkg status file the installed packages are read from.
	dpkgStatus string
	installer  *installer
	// readTools reads the version lines of git and tmux.
	readTools func() (git, tmux string)

	// mu guards the tool lines, which are read once and again after an install.
	mu        sync.Mutex
	toolsRead bool
	git, tmux string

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
// It names the toolchains of every language, and the Go versions alone too.
func (m *machine) state(named []string) farmwire.Hello {
	hello := farmwire.Hello{GoVersions: []string{}, Toolchains: []farmwire.Toolchain{}, Packages: []string{}}
	for _, lang := range servedLanguages() {
		for _, version := range toolchainVersions(m.toolchains, lang) {
			hello.Toolchains = append(hello.Toolchains, farmwire.Toolchain{Language: lang.name, Version: version})
			if lang.farm.Toolchain == langtable.ToolchainGoEnv {
				hello.GoVersions = append(hello.GoVersions, version)
			}
		}
	}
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
// streams are the distributions of request's toolchains that the caller sends, in order.
// Each is kept in its language's toolchain directory.
// Each stream's staging directory is removed before it returns.
// It returns why the farm takes no run of the caller, with the way forward, when a step fails.
// It starts nothing while an update is put in place, and that update waits for it to end.
// A provision that arrives during an update waits for it, and fails once ctx ends first.
// A machine with no package tool installs nothing, and serves without the packages it lacks,
// but a git or tmux below lym's floor fails there too.
func (m *machine) provision(ctx context.Context, request farmwire.Provision, streams []toolchainStream) ([]string, string) {
	if !m.enterProvision(ctx) {
		discardToolchainStreams(streams)
		return nil, "the farm server is restarting into an update; way forward: its next connection to the caller provisions it"
	}
	defer m.leaveProvision()
	for i, stream := range streams {
		if err := m.storeToolchain(stream.toolchain, stream.spool, stream.staging); err != nil {
			discardToolchainStreams(streams[i+1:])
			return nil, fmt.Sprintf("the farm could not keep the %s distribution %s the caller sent: %v; "+
				"way forward: the next connection sends it again", stream.toolchain.Language, stream.toolchain.Version, err)
		}
	}
	named := provisionPackages(request)
	install := packagesToInstall(m.state(named), named)
	if len(install) == 0 {
		return []string{}, ""
	}
	if m.installer.program == "" {
		// No install here ever has the tool lines read again, so only this shows an upgrade made by hand.
		m.forgetToolLines()
		if down := m.toolBelowFloor("fails lym's floor, and the farm has no package tool"); down != "" {
			return nil, down
		}
		logger.Info("farmserve: no package tool, so the farm serves without the packages it lacks", "packages", install)
		return []string{}, ""
	}
	logger.Info("farmserve: installing packages", "packages", install)
	if err := m.installer.install(ctx, install); err != nil {
		return nil, fmt.Sprintf("the farm could not install %s: %v; "+
			"way forward: fix the cause on the farm machine, then run `lym gate farm pair` on the hub's machine, which starts the farm again",
			strings.Join(install, ", "), err)
	}
	m.forgetToolLines()
	if down := m.toolBelowFloor("still fails lym's floor after the install"); down != "" {
		return nil, down
	}
	return install, ""
}

// toolBelowFloor returns why the farm takes no run when the machine's git or tmux fails lym's floor.
// It returns "" when neither does.
// failure is the clause that follows the tool's name there:
// it says that the tool fails the floor, and what kept an install from mending that.
// A version line that does not parse is admitted.
func (m *machine) toolBelowFloor(failure string) string {
	git, tmux := m.toolLines()
	for _, tool := range []struct {
		name, line string
		check      func(string) (bool, error)
	}{{gitPackage, git, toolfloor.CheckGit}, {tmuxPackage, tmux, toolfloor.CheckTmux}} {
		if parsed, err := tool.check(tool.line); parsed && err != nil {
			return fmt.Sprintf("the farm's %s %s: %v; "+
				"way forward: upgrade %s on the farm machine, then run `lym gate farm pair` on the hub's machine, which starts the farm again",
				tool.name, failure, err, tool.name)
		}
	}
	return ""
}

// holdToolchainParent creates the toolchain parent and marks this server live on it.
// It returns the release of the mark.
// Every live server holds the parent's live lock shared.
// A start that first takes that lock exclusive knows no other live server shares the parent.
// Only such a start removes the staging directories an earlier server left.
// A start beside a live server leaves them, since one may hold a distribution that server is still unpacking.
// A step that fails is warned about, and the start goes on without the removal or the mark.
func holdToolchainParent(parent string) func() {
	if err := os.MkdirAll(parent, 0o755); err != nil {
		logger.Warn("farmserve: the toolchain parent is not ready", "dir", parent, "err", err)
		return func() {}
	}
	path := filepath.Join(parent, lymdirs.FarmToolchainLiveLockName)
	sole, ok, err := lock.TryAcquireWriteLock(path)
	switch {
	case err != nil:
		logger.Warn("farmserve: the toolchain parent's live lock is not taken, so no staging directory is removed", "lock", path, "err", err)
	case ok:
		removeToolchainStaging(parent)
		if err := sole.Release(); err != nil {
			logger.Warn("farmserve: the toolchain parent's live lock is not released", "lock", path, "err", err)
		}
	default:
		logger.Info("farmserve: another live server shares the toolchain parent, so its staging directories stay", "dir", parent)
	}
	shared, err := lock.AcquireReadLock(path)
	if err != nil {
		logger.Warn("farmserve: this server is not marked live on the toolchain parent, "+
			"so a later start may remove a distribution it unpacks", "lock", path, "err", err)
		return func() {}
	}
	return func() { _ = shared.Release() }
}

// removeToolchainStaging removes the staging directories that a server which ended mid-stream left behind.
// It looks in the toolchain directory of each language under parent.
func removeToolchainStaging(parent string) {
	for _, lang := range servedLanguages() {
		dir := toolchainDir(parent, lang.name)
		stale, err := filepath.Glob(filepath.Join(dir, lymdirs.FarmToolchainIncomingPattern))
		if err != nil {
			logger.Warn("farmserve: a toolchain directory's staging directories are not listed", "dir", dir, "err", err)
			continue
		}
		for _, staging := range stale {
			if err := os.RemoveAll(staging); err != nil {
				logger.Warn("farmserve: a toolchain staging directory of an earlier server is left behind", "dir", staging, "err", err)
				continue
			}
			logger.Info("farmserve: removed a toolchain staging directory of an earlier server", "dir", staging)
		}
	}
}

// openToolchainStream makes a staging directory in the toolchain directory of toolchain's language,
// and the spool there that the distribution's stream fills.
// It refuses a language the farm does not run and a version that is no release of it.
func (m *machine) openToolchainStream(toolchain farmwire.Toolchain) (string, *spool, error) {
	lang, ok := languageOf(toolchain.Language)
	if !ok {
		return "", nil, fmt.Errorf("%q is no language the farm runs", toolchain.Language)
	}
	if !lang.validVersion(toolchain.Version) {
		return "", nil, fmt.Errorf("%q is no %s release the farm keeps", toolchain.Version, toolchain.Language)
	}
	dir := toolchainDir(m.toolchains, toolchain.Language)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", nil, fmt.Errorf("create the %s toolchain directory: %w", toolchain.Language, err)
	}
	staging, err := os.MkdirTemp(dir, lymdirs.FarmToolchainIncomingPattern)
	if err != nil {
		return "", nil, fmt.Errorf("create a staging directory in the %s toolchain directory: %w", toolchain.Language, err)
	}
	return staging, newSpool(filepath.Join(staging, toolchainSpoolName)), nil
}

// storeToolchain unpacks stream, which is the tar stream of a toolchain distribution.
// It keeps the distribution as its version's directory in its language's toolchain directory.
// It refuses a distribution that holds no toolchain program where its language has it.
// Every user may read the kept distribution and run its programs, whatever the server's umask.
// A version the directory already holds with its program keeps the distribution it holds, opened the same way;
// a kept copy that cannot be opened is replaced by the sent one, as is a version directory without a program.
// It removes staging, which holds the stream's spool, before it returns.
func (m *machine) storeToolchain(toolchain farmwire.Toolchain, stream io.ReadCloser, staging string) error {
	defer func() {
		if err := errors.Join(stream.Close(), os.RemoveAll(staging)); err != nil {
			logger.Warn("farmserve: a toolchain distribution's staging directory is left behind", "dir", staging, "err", err)
		}
	}()
	lang, ok := languageOf(toolchain.Language)
	if !ok {
		return fmt.Errorf("%q is no language the farm runs", toolchain.Language)
	}
	dist := filepath.Join(staging, toolchainDistName)
	if err := os.Mkdir(dist, 0o755); err != nil {
		return err
	}
	if err := unpackFiles(stream, dist); err != nil {
		return err
	}
	if !isRegularFile(lang.binaryIn(dist)) {
		return fmt.Errorf("the distribution holds no %s program at %s", toolchain.Language, filepath.ToSlash(lang.binaryIn("")))
	}
	if err := openToEveryUser(dist); err != nil {
		return err
	}
	// The check that a version is kept and the keeping of it are one step for every server that shares the parent.
	// So none replaces a distribution another just kept and runs from.
	storing, err := lock.AcquireWriteLock(filepath.Join(m.toolchains, lymdirs.FarmToolchainStoreLockName))
	if err != nil {
		return err
	}
	defer storing.Release()
	target := filepath.Join(toolchainDir(m.toolchains, toolchain.Language), toolchain.Version)
	if isRegularFile(lang.binaryIn(target)) {
		err := openToEveryUser(target)
		if err == nil {
			return nil
		}
		logger.Warn("farmserve: a kept toolchain distribution cannot be opened, the sent one replaces it",
			"dir", target, "err", err)
	}
	if err := os.RemoveAll(target); err != nil {
		return err
	}
	if err := os.Rename(dist, target); err != nil {
		return err
	}
	logger.Info("farmserve: keeps a toolchain distribution", "language", toolchain.Language, "version", toolchain.Version, "dir", target)
	return nil
}

// openToEveryUser gives every directory at or below dir mode 0755.
// A file there gets mode 0755 when its owner may execute it, and mode 0644 otherwise.
// A run's commands run as another user than the server,
// and the modes an unpack creates lose what the server's umask masks, which may be every other user's access.
// A symlink is left alone, so no file outside dir changes.
func openToEveryUser(dir string) error {
	return filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		mode := fs.FileMode(0o644)
		if entry.IsDir() || info.Mode()&0o100 != 0 {
			mode = 0o755
		}
		return os.Chmod(path, mode)
	})
}

// toolchainVersions returns the versions of lang held in its toolchain directory under parent.
// A version counts when its distribution holds its toolchain program.
func toolchainVersions(parent string, lang *language) []string {
	dir := toolchainDir(parent, lang.name)
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		logger.Warn("farmserve: a toolchain directory cannot be read", "dir", dir, "err", err)
	}
	var versions []string
	for _, entry := range entries {
		if !lang.validVersion(entry.Name()) {
			continue
		}
		if isRegularFile(lang.binaryIn(filepath.Join(dir, entry.Name()))) {
			versions = append(versions, entry.Name())
		}
	}
	return versions
}

// isRegularFile reports whether path names a regular file, following a link.
func isRegularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}
