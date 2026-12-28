// provision.go brings the farm to what a caller's runs need: the caller's toolchain.
// It checks the OS packages the caller and its language need, which the server does not install.
// It holds the provisioning rule, the toolchain directories and the dpkg status reader.

package farmserve

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Knatte18/lymnet/farmlang"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/internal/filelock"
	"github.com/Knatte18/lymnet/internal/gitstore"
	"github.com/Knatte18/lymnet/internal/tempdir"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/netlog"
	"github.com/Knatte18/lymnet/spawn"
)

// The packages that hold the tools whose version is checked against a floor.
const (
	gitPackage  = "git"
	tmuxPackage = "tmux"
)

// toolchainDistName is the directory under a toolchain distribution's staging directory that its stream is unpacked into.
const toolchainDistName = "dist"

// toolchainSpoolName is the file under a toolchain distribution's staging directory that holds its stream.
const toolchainSpoolName = "toolchain.tar"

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
	spool     *spool
	// staging is the directory the stream is spooled and unpacked in.
	staging string
}

// discardToolchainStreams closes the spool of each of streams and removes its staging directory.
func discardToolchainStreams(streams []toolchainStream) {
	for _, stream := range streams {
		_ = stream.spool.Close()
		if err := os.RemoveAll(stream.staging); err != nil {
			netlog.Warn("farmserve: a toolchain distribution's staging directory is left behind", "dir", stream.staging, "err", err)
		}
	}
}

// lackingPackages returns what the farm whose state hello describes lacks for a caller that names named:
// each named package hello lacks, then git and tmux when its version line fails its floor of floors.
// A version line that does not parse is admitted.
func lackingPackages(hello farmwire.Hello, named []string, floors ToolFloors) []string {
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
	if floors.checkGit(hello.Git) != nil {
		add(gitPackage)
	}
	if floors.checkTmux(hello.Tmux) != nil {
		add(tmuxPackage)
	}
	return install
}

// readInstalledPackages returns the names of the packages the dpkg status file at path holds as installed.
func readInstalledPackages(path string) (map[string]bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("farmserve: read the dpkg status: %w", err)
	}
	installed := map[string]bool{}
	name, status := "", ""
	// A stanza ends at a blank line;
	// its Status field's last word is the package's state.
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
	// toolchains holds a toolchain directory per language, which holds a directory per distribution.
	toolchains string
	// dpkgStatus is the dpkg status file the installed packages are read from.
	dpkgStatus string
	// readTools reads the version lines of git and tmux.
	readTools func() (git, tmux string)
	// ownUser is set on a machine that serves as the operator's own user, which has no setup script.
	ownUser bool
	// floors are the oldest git and tmux the farm takes runs on.
	floors ToolFloors
	// unused holds, by directory, what the last look at the toolchain distributions found unused and left.
	// It belongs to the goroutine that looks.
	unused map[string]unusedToolchain

	// mu guards the tool lines.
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

// leaveProvision ends the count of a provision that was counted as in progress.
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
// A toolchain whose distribution counts as unused is left out, since it may be removed.
func (m *machine) state(named []string) farmwire.Hello {
	hello := farmwire.Hello{GoVersions: []string{}, Toolchains: []farmwire.Toolchain{}, Packages: []string{}}
	unused := unusedToolchains(m.toolchains, time.Now().Add(-toolchainKeep))
	for _, lang := range servedLanguages() {
		hello.Languages = append(hello.Languages, lang.name)
		for _, toolchain := range heldToolchains(m.toolchains, lang) {
			if slices.ContainsFunc(unused, func(u unusedToolchain) bool { return u.toolchain == toolchain }) {
				continue
			}
			hello.Toolchains = append(hello.Toolchains, toolchain)
			if lang.farm.Toolchain == farmlang.ToolchainGoEnv && !slices.Contains(hello.GoVersions, toolchain.Version) {
				hello.GoVersions = append(hello.GoVersions, toolchain.Version)
			}
		}
	}
	hello.Git, hello.Tmux = m.toolLines()
	if len(named) == 0 {
		return hello
	}
	installed, err := readInstalledPackages(m.dpkgStatus)
	if err != nil {
		netlog.Warn("farmserve: no package counts as installed", "err", err)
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

// forgetToolLines makes the tool lines be read again when next needed, as after an upgrade on the farm machine.
func (m *machine) forgetToolLines() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.toolsRead = false
}

// readGitLine returns the line `git --version` prints, or "" when git does not run.
func readGitLine() string {
	line, err := gitstore.VersionLine(context.Background())
	if err != nil {
		netlog.Info("farmserve: git does not run", "err", err)
		return ""
	}
	return line
}

// readTmuxLine returns the line `tmux -V` prints, or "" when tmux does not run.
func readTmuxLine() string {
	out, err := spawn.Output(spawn.Command(context.Background(), "tmux", "-V"), "tmux -V")
	if err != nil {
		netlog.Info("farmserve: tmux does not run", "err", err)
		return ""
	}
	return strings.TrimSpace(string(out))
}

// provision brings the machine to what request names.
// streams are the distributions of request's toolchains that the caller sends, in order.
// Each is kept in its language's toolchain directory.
// The distribution of each toolchain request names counts as used now.
// Each stream's staging directory is removed before it returns.
// It returns why the farm takes no run of the caller when a step fails, and "" otherwise.
// refused says the failed step was the keeping of a distribution the caller sent.
// Any other cause names its way forward.
// It starts nothing while an update is put in place, and that update waits for it to end.
// A provision that arrives during an update waits for it until ctx ends.
// The server installs no package, since that needs root.
// The farm takes runs on a machine that lacks packages, but not on one whose git or tmux is below lym's floor.
func (m *machine) provision(ctx context.Context, request farmwire.Provision, streams []toolchainStream) (down string, refused bool) {
	if !m.enterProvision(ctx) {
		discardToolchainStreams(streams)
		return "the farm server is restarting into an update; way forward: its next connection to the caller provisions it", false
	}
	defer m.leaveProvision()
	for i, stream := range streams {
		if err := m.storeToolchain(stream.toolchain, stream.spool, stream.staging); err != nil {
			discardToolchainStreams(streams[i+1:])
			return fmt.Sprintf("the farm could not keep the %s distribution %s the caller sent: %v",
				stream.toolchain.Language, stream.toolchain.Version, err), true
		}
	}
	m.markToolchainsUsed(append([]farmwire.Toolchain{request.Toolchain}, request.ExtraToolchains...))
	named := provisionPackages(request)
	lacking := lackingPackages(m.state(named), named, m.floors)
	if len(lacking) == 0 {
		return "", false
	}
	// An upgrade made on the farm machine since the last read shows only once the lines are read again.
	m.forgetToolLines()
	if down := m.toolBelowFloor(); down != "" {
		return down, false
	}
	forward := "run `lym peer start` on the farm machine, which prints the peer setup script that installs them; " +
		"a package a hub has just added reaches the farm machine over the link from the hub's machine within a minute"
	if m.ownUser {
		forward = "install them as root on that machine, then end the farm server there and run `lym machine start`"
	}
	netlog.Warn("farmserve: the farm serves without the packages it lacks; way forward: "+forward, "packages", lacking)
	return "", false
}

// toolBelowFloor returns why the farm takes no run when the machine's git or tmux fails lym's floor.
// It returns "" when neither does.
// A version line that does not parse is admitted.
func (m *machine) toolBelowFloor() string {
	git, tmux := m.toolLines()
	for _, tool := range []struct {
		name, line string
		check      func(string) error
	}{{gitPackage, git, m.floors.checkGit}, {tmuxPackage, tmux, m.floors.checkTmux}} {
		if err := tool.check(tool.line); err != nil {
			forward := fmt.Sprintf("upgrade %s on the farm machine as root, "+
				"then end the farm's server as the farm user there, which that machine's peer service starts again", tool.name)
			if m.ownUser {
				forward = fmt.Sprintf("upgrade %s on that machine as root, then end the farm server there and run `lym machine start`",
					tool.name)
			}
			return fmt.Sprintf("the farm's %s fails lym's floor: %v; way forward: %s", tool.name, err, forward)
		}
	}
	return ""
}

// holdToolchainParent creates the toolchain parent and marks this server live on it.
// It returns the release of the mark.
// Only a start with no other live server on the parent removes the staging directories an earlier server left,
// and the distributions that count as unused.
// A start beside a live server leaves them, since that server may still unpack or use one.
// A failure is only logged.
func holdToolchainParent(parent string) func() {
	if err := os.MkdirAll(parent, 0o755); err != nil {
		netlog.Warn("farmserve: the toolchain parent is not ready", "dir", parent, "err", err)
		return func() {}
	}
	path := filepath.Join(parent, netdirs.FarmToolchainLiveLockName)
	sole, ok, err := filelock.TryAcquire(path)
	switch {
	case err != nil:
		netlog.Warn("farmserve: the toolchain parent's live lock is not taken, so no staging directory or unused distribution is removed", "lock", path, "err", err)
	case ok:
		removeToolchainStaging(parent)
		removeUnusedToolchains(parent)
		if err := sole.Release(); err != nil {
			netlog.Warn("farmserve: the toolchain parent's live lock is not released", "lock", path, "err", err)
		}
	default:
		netlog.Info("farmserve: another live server shares the toolchain parent, so its staging directories and unused distributions stay", "dir", parent)
	}
	shared, err := filelock.AcquireShared(path)
	if err != nil {
		netlog.Warn("farmserve: this server is not marked live on the toolchain parent, "+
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
		stale, err := filepath.Glob(filepath.Join(dir, netdirs.FarmToolchainIncomingPattern))
		if err != nil {
			netlog.Warn("farmserve: a toolchain directory's staging directories are not listed", "dir", dir, "err", err)
			continue
		}
		for _, staging := range stale {
			if err := os.RemoveAll(staging); err != nil {
				netlog.Warn("farmserve: a toolchain staging directory of an earlier server is left behind", "dir", staging, "err", err)
				continue
			}
			netlog.Info("farmserve: removed a toolchain staging directory of an earlier server", "dir", staging)
		}
	}
}

// openToolchainStream makes a staging directory in the toolchain directory of toolchain's language,
// and the spool there that the distribution's stream fills.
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
	staging, err := tempdir.Make(dir, netdirs.FarmToolchainIncomingPattern)
	if err != nil {
		return "", nil, fmt.Errorf("create a staging directory in the %s toolchain directory: %w", toolchain.Language, err)
	}
	return staging, newSpool(filepath.Join(staging, toolchainSpoolName)), nil
}

// storeToolchain unpacks stream, which is the tar stream of a toolchain distribution.
// It keeps the distribution in its language's toolchain directory, in a directory named by its version and digest.
// So it stands beside another distribution of the same version, which other callers' runs may use.
// A stream whose content has another digest than toolchain names is refused.
// Every user may read the kept distribution and run its programs, whatever the server's umask.
// A distribution already held with its program is kept, opened the same way and counted as used now;
// a kept copy that cannot be opened is replaced by the sent one, as is a directory without a program.
// It removes staging, which holds the stream's spool, before it returns.
func (m *machine) storeToolchain(toolchain farmwire.Toolchain, stream io.ReadCloser, staging string) error {
	defer func() {
		if err := errors.Join(stream.Close(), os.RemoveAll(staging)); err != nil {
			netlog.Warn("farmserve: a toolchain distribution's staging directory is left behind", "dir", staging, "err", err)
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
	digest, err := unpackDigested(stream, dist)
	if err != nil {
		return err
	}
	if toolchain.Digest != "" && digest != toolchain.Digest {
		return fmt.Errorf("the distribution sent has the digest %s, and the caller named %s", digest, toolchain.Digest)
	}
	toolchain.Digest = digest
	if !isRegularFile(lang.binaryIn(dist)) {
		return fmt.Errorf("the distribution holds no %s program at %s", toolchain.Language, filepath.ToSlash(lang.binaryIn("")))
	}
	if err := openToEveryUser(dist); err != nil {
		return err
	}
	// The check that a distribution is kept and the keeping of it are one step for every server that shares the parent.
	// So none replaces a distribution another just kept and runs from.
	storing, err := filelock.Acquire(filepath.Join(m.toolchains, netdirs.FarmToolchainStoreLockName))
	if err != nil {
		return err
	}
	defer storing.Release()
	target := distributionDir(m.toolchains, toolchain)
	if isRegularFile(lang.binaryIn(target)) {
		err := openToEveryUser(target)
		if err == nil {
			// The caller may send one the farm no longer reports as held, which must not be removed now.
			now := time.Now()
			return os.Chtimes(target, now, now)
		}
		netlog.Warn("farmserve: a kept toolchain distribution cannot be opened, the sent one replaces it",
			"dir", target, "err", err)
	}
	if err := os.RemoveAll(target); err != nil {
		return err
	}
	if err := os.Rename(dist, target); err != nil {
		return err
	}
	netlog.Info("farmserve: keeps a toolchain distribution", "language", toolchain.Language, "version", toolchain.Version, "dir", target)
	return nil
}

// unpackDigested unpacks stream, the tar stream of a toolchain distribution, into dir and returns its digest.
func unpackDigested(stream io.Reader, dir string) (string, error) {
	copied, writer := io.Pipe()
	var digest string
	var digestErr error
	digested := make(chan struct{})
	go func() {
		defer close(digested)
		digest, digestErr = farmwire.DistributionDigest(copied)
		// A reader that stopped early must not block the unpack for good.
		copied.CloseWithError(digestErr)
	}()
	err := unpackFiles(io.TeeReader(stream, writer), dir)
	writer.CloseWithError(err)
	<-digested
	if err != nil {
		return "", err
	}
	return digest, digestErr
}

// openToEveryUser gives every directory at or below dir mode 0755.
// A file there gets mode 0755 when its owner may execute it, and mode 0644 otherwise.
// These modes are the same whatever the process's umask.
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

// distributionDir returns the directory under parent that keeps the distribution of toolchain.
func distributionDir(parent string, toolchain farmwire.Toolchain) string {
	return filepath.Join(toolchainDir(parent, toolchain.Language), toolchain.DirName())
}

// heldToolchains returns the toolchains of lang held in its toolchain directory under parent, in name order.
// One counts when its distribution holds its toolchain program.
func heldToolchains(parent string, lang *language) []farmwire.Toolchain {
	dir := toolchainDir(parent, lang.name)
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		netlog.Warn("farmserve: a toolchain directory cannot be read", "dir", dir, "err", err)
	}
	var held []farmwire.Toolchain
	for _, entry := range entries {
		toolchain, ok := farmwire.ToolchainOfDir(lang.name, entry.Name())
		if ok && lang.validVersion(toolchain.Version) && isRegularFile(lang.binaryIn(filepath.Join(dir, entry.Name()))) {
			held = append(held, toolchain)
		}
	}
	return held
}

// asHeld returns toolchain, one of lang, with the digest of the distribution under parent that a run of it uses.
// That is the first one held of its version when toolchain names no digest.
// A toolchain that names one, or whose version is not held, is returned as it is.
func asHeld(parent string, lang *language, toolchain farmwire.Toolchain) farmwire.Toolchain {
	if toolchain.Digest != "" {
		return toolchain
	}
	for _, held := range heldToolchains(parent, lang) {
		if held.Version == toolchain.Version {
			return held
		}
	}
	return toolchain
}

// asProvisioned returns toolchain with the digest provisioned names for its language and version.
// A toolchain provisioned does not name is returned by its version alone.
func asProvisioned(provisioned []farmwire.Toolchain, toolchain farmwire.Toolchain) farmwire.Toolchain {
	named := toolchain.VersionOnly()
	for _, own := range provisioned {
		if own.VersionOnly() == named {
			return own
		}
	}
	return named
}

// isRegularFile reports whether path names a regular file, following a link.
func isRegularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}
