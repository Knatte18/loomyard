// toolchainkeeping.go records when the farm's toolchain distributions were last used, and removes the unused ones.
// It ends the connections of callers that were told of a distribution before the farm removes it.

package farmserve

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/internal/filelock"
	"github.com/Knatte18/lymnet/internal/tempdir"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/netlog"
)

const (
	// toolchainKeep is how long a toolchain distribution goes without a use before it counts as unused.
	// A distribution is hundreds of MB to send, so a hub that runs nothing over some days off finds its own still held.
	toolchainKeep = 7 * 24 * time.Hour
	// toolchainLookInterval is the time between two looks of a running server at the toolchain distributions.
	toolchainLookInterval = time.Hour
	// toolchainGraceLooks is how many looks in a row find a distribution unused before the next one removes it.
	// Every other server on the toolchain parent looks at least once meanwhile.
	toolchainGraceLooks = 2
)

// unusedToolchain is a toolchain distribution that went unused for too long.
type unusedToolchain struct {
	toolchain farmwire.Toolchain
	// dir is the distribution's directory, and lastUse its modification time, which each use sets.
	dir     string
	lastUse time.Time
	// looks counts the looks in a row that found the distribution so, with no use between them.
	looks int
}

// unusedToolchains returns the distributions of every language under parent that were last used before since.
// One without its toolchain program counts too.
// A link to a distribution elsewhere is left out, since no server put it there.
func unusedToolchains(parent string, since time.Time) []unusedToolchain {
	var unused []unusedToolchain
	for _, lang := range servedLanguages() {
		dir := toolchainDir(parent, lang.name)
		entries, err := os.ReadDir(dir)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			netlog.Warn("farmserve: a toolchain directory cannot be read", "dir", dir, "err", err)
		}
		for _, entry := range entries {
			toolchain, ok := farmwire.ToolchainOfDir(lang.name, entry.Name())
			if !ok || !entry.IsDir() || !lang.validVersion(toolchain.Version) {
				continue
			}
			info, err := entry.Info()
			if err != nil || !info.ModTime().Before(since) {
				continue
			}
			unused = append(unused, unusedToolchain{
				toolchain: toolchain, dir: filepath.Join(dir, entry.Name()), lastUse: info.ModTime(),
			})
		}
	}
	return unused
}

// remove removes the distribution unless it was used since it was found unused.
// It returns an error only for a distribution that is still in place.
// Files of a removed one that cannot be deleted are only logged.
func (u unusedToolchain) remove(parent string) error {
	aside, err := u.setAside(parent)
	if aside == "" {
		return err
	}
	removeErr := removeTree(aside)
	if err != nil {
		return errors.Join(err, removeErr)
	}
	if removeErr != nil {
		netlog.Warn("farmserve: a removed toolchain distribution's files are left behind; "+
			"a start with no other live server on the toolchain parent removes them", "dir", aside, "err", removeErr)
		return nil
	}
	netlog.Info("farmserve: removed a toolchain distribution no run has used for a while",
		"language", u.toolchain.Language, "version", u.toolchain.Version, "dir", u.dir, "last_use", u.lastUse)
	return nil
}

// setAside moves the distribution into a new staging directory beside it, which it returns.
// The path is empty when the distribution was used since it was found unused, or is gone.
func (u unusedToolchain) setAside(parent string) (string, error) {
	storing, err := filelock.Acquire(filepath.Join(parent, netdirs.FarmToolchainStoreLockName))
	if err != nil {
		return "", err
	}
	defer storing.Release()
	info, err := os.Lstat(u.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !info.ModTime().Equal(u.lastUse) {
		return "", nil
	}
	aside, err := tempdir.Make(filepath.Dir(u.dir), netdirs.FarmToolchainIncomingPattern)
	if err != nil {
		return "", err
	}
	return aside, os.Rename(u.dir, filepath.Join(aside, toolchainDistName))
}

// removeUnusedToolchains removes the unused distributions under parent.
// No server may serve a caller from parent meanwhile.
func removeUnusedToolchains(parent string) {
	for _, unused := range unusedToolchains(parent, time.Now().Add(-toolchainKeep)) {
		if err := unused.remove(parent); err != nil {
			netlog.Warn("farmserve: an unused toolchain distribution stays", "dir", unused.dir, "err", err)
		}
	}
}

// markToolchainsUsed records a use, now, of the distribution a run of each of toolchains gets.
// One the farm holds none of is left out.
func (m *machine) markToolchainsUsed(toolchains []farmwire.Toolchain) {
	m.setToolchainUse(m.distributionDirs(toolchains), time.Now())
}

// distributionDirs returns the directory of the distribution a run of each of toolchains gets.
// The directory of one the farm holds none of may not exist.
// One of no language, release or digest the farm keeps is left out.
func (m *machine) distributionDirs(toolchains []farmwire.Toolchain) []string {
	var dirs []string
	for _, toolchain := range toolchains {
		lang, ok := languageOf(toolchain.Language)
		if !ok || !lang.validVersion(toolchain.Version) || toolchain.Digest != "" && !farmwire.ValidDigest(toolchain.Digest) {
			continue
		}
		dirs = append(dirs, distributionDir(m.toolchains, asHeld(m.toolchains, lang, toolchain)))
	}
	return dirs
}

// setToolchainUse makes used the last use of each distribution directory of dirs whose last use is earlier.
// A path that is no directory is left alone.
// A failure is only logged.
func (m *machine) setToolchainUse(dirs []string, used time.Time) {
	earlier := func(dir string) bool {
		info, err := os.Lstat(dir)
		return err == nil && info.IsDir() && info.ModTime().Before(used)
	}
	if !slices.ContainsFunc(dirs, earlier) {
		return
	}
	storing, err := filelock.Acquire(filepath.Join(m.toolchains, netdirs.FarmToolchainStoreLockName))
	if err != nil {
		netlog.Warn("farmserve: the last use of toolchain distributions was not recorded", "dirs", dirs, "err", err)
		return
	}
	defer storing.Release()
	for _, dir := range dirs {
		if !earlier(dir) {
			continue
		}
		if err := os.Chtimes(dir, used, used); err != nil {
			netlog.Warn("farmserve: the last use of a toolchain distribution was not recorded", "dir", dir, "err", err)
		}
	}
}

// lookAtToolchains removes the distributions that enough looks in a row found unused.
// live are the connections the server serves now.
// What the caller of one was provisioned with counts as used.
// What counts as used so, or is kept by a busy connection, stays also when that use cannot be recorded.
// A connection that was told the farm holds an unused distribution keeps it while it is busy, and is closed otherwise.
// So its caller connects again and is told what the farm holds then.
// One goroutine alone may call it.
func (m *machine) lookAtToolchains(live []*connection) {
	// inUse holds the directories that stay whatever the record of their last use says.
	inUse := map[string]bool{}
	for _, c := range live {
		dirs := m.distributionDirs(c.provisionedToolchains())
		m.setToolchainUse(dirs, time.Now())
		for _, dir := range dirs {
			inUse[dir] = true
		}
	}
	now := time.Now()
	unused := slices.DeleteFunc(unusedToolchains(m.toolchains, now.Add(-toolchainKeep)),
		func(u unusedToolchain) bool { return inUse[u.dir] })
	for _, c := range live {
		var kept []string
		for _, told := range c.toolchainsToldOf(unused) {
			kept = append(kept, told.dir)
		}
		if len(kept) == 0 || c.closeUnlessBusy() {
			continue
		}
		// Past the limit again by the next look, so a lease alone never makes the distribution count as used for longer.
		m.setToolchainUse(kept, now.Add(toolchainLookInterval/2-toolchainKeep))
		for _, dir := range kept {
			inUse[dir] = true
		}
	}
	found := map[string]unusedToolchain{}
	for _, u := range unused {
		if inUse[u.dir] {
			continue
		}
		if earlier, ok := m.unused[u.dir]; ok && earlier.lastUse.Equal(u.lastUse) {
			u.looks = earlier.looks
		}
		if u.looks < toolchainGraceLooks {
			u.looks++
			found[u.dir] = u
			continue
		}
		if err := u.remove(m.toolchains); err != nil {
			netlog.Warn("farmserve: an unused toolchain distribution stays until the next look", "dir", u.dir, "err", err)
			found[u.dir] = u
		}
	}
	m.unused = found
}

// provisionedToolchains returns the toolchains the caller's Provision names, none before it arrived.
func (c *connection) provisionedToolchains() []farmwire.Toolchain {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.toolchains
}

// toolchainsToldOf returns those of unused that the connection's Hello named.
func (c *connection) toolchainsToldOf(unused []unusedToolchain) []unusedToolchain {
	var told []unusedToolchain
	for _, u := range unused {
		if slices.Contains(c.told, u.toolchain) {
			told = append(told, u)
		}
	}
	return told
}

// closeUnlessBusy closes the connection unless it holds or waits for a lease, or its caller's Provision is being met.
// It reports whether it closed.
func (c *connection) closeUnlessBusy() bool {
	c.mu.Lock()
	busy := len(c.runs) > 0
	if c.toolchains != nil {
		select {
		case <-c.provisioned:
		default:
			busy = true
		}
	}
	c.mu.Unlock()
	if busy {
		return false
	}
	netlog.Info("farmserve: closes a connection whose caller was told of a toolchain distribution that is to go", "hub", c.served.key)
	c.conn.Close()
	return true
}

// liveConnections returns the connection each hub is served over now.
func (s *server) liveConnections() []*connection {
	s.mu.Lock()
	defer s.mu.Unlock()
	var live []*connection
	for _, hub := range s.hubs {
		hub.mu.Lock()
		if hub.live != nil {
			live = append(live, hub.live)
		}
		hub.mu.Unlock()
	}
	return live
}

// keepToolchains looks at the toolchain distributions once an interval for as long as the server runs.
func (s *server) keepToolchains() {
	timer := time.NewTimer(toolchainLookInterval)
	defer timer.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-timer.C:
		}
		s.machine.lookAtToolchains(s.liveConnections())
		timer.Reset(toolchainLookInterval)
	}
}
