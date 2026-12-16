// ramroot.go holds the server's RAM root, the in-memory directory of its runs, and the run directories in it.

package farmserve

import (
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// A run directory's name is short, since unix socket paths below it have a length limit.
const (
	runNameLength   = 4
	runNameAlphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	// runNameAttempts bounds the draws of a name that is not taken.
	runNameAttempts = 100
)

// ramRoot is a directory with a tmpfs mounted at it, which holds the files of the server's runs.
type ramRoot struct {
	dir string
	// boundMB bounds what the root's cache items hold together, in MB.
	// They are the Go caches, the prebuilt binaries, the hubs' tree stores and kept builds, and the log.
	boundMB int64
	// log is the server's log in the root, which its runners write to as well; nil until openLog opens it.
	log *os.File
}

// openLog opens the server's log in the root, readable by its owner alone, and sends the server's own log lines there.
// Lines logged before it is called go to the server's standard error.
// The logger's durable trace sink is untouched.
// It writes only inside a lym worktree, which a farm server started from its install directory never runs in.
func (r *ramRoot) openLog() error {
	file, err := os.OpenFile(filepath.Join(r.dir, lymdirs.FarmLogName), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("farmserve: open the log in the RAM root: %w", err)
	}
	r.log = file
	logger.SetOutput(file)
	return nil
}

// sharedDirNames returns the directories directly under the root that every run shares and a sweep keeps:
// the prebuilt binaries and the top directory of every language's caches, such as the dependency root.
func sharedDirNames() []string {
	names := []string{lymdirs.FarmPrebuiltDirName}
	for _, name := range languageCacheDirNames() {
		top, _, _ := strings.Cut(filepath.ToSlash(name), "/")
		names = append(names, top)
	}
	return names
}

// openRAMRoot creates dir and has a tmpfs mounted at it, whose caches boundMB bounds.
// A tmpfs already mounted there, such as the farm machine's own of the farm user, is kept as it is.
// Otherwise one of size is mounted, which needs the capability to mount.
func openRAMRoot(dir, size string, boundMB int64) (*ramRoot, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("farmserve: create the RAM root: %w", err)
	}
	if err := mountTmpfs(dir, size); err != nil {
		return nil, fmt.Errorf("farmserve: mount the RAM root %s: %w", dir, err)
	}
	return &ramRoot{dir: dir, boundMB: boundMB}, nil
}

// noRoot is the gauge of a server with no RAM root, which grants nothing.
type noRoot struct {
	// dir is the RAM root the server could not keep.
	dir string
}

func (n noRoot) pressure() (string, error) { return "", n.err() }

func (n noRoot) trim() {}

func (n noRoot) freeMB() (int64, error) { return 0, n.err() }

// err says the server has no RAM root.
func (n noRoot) err() error { return fmt.Errorf("farmserve: no RAM root at %q", n.dir) }

// sweep removes what an earlier server's runs left in the root.
// The prebuilt binaries, every language's caches and the hubs' tree stores stay.
// A tree store in an earlier build's place goes.
// A directory no language names any more, such as a dependency cache's old place, goes with the rest.
func (r *ramRoot) sweep() error {
	entries, err := os.ReadDir(r.dir)
	if err != nil {
		return fmt.Errorf("farmserve: list the RAM root: %w", err)
	}
	var failures []error
	for _, entry := range entries {
		if entry.Name() == lymdirs.FarmTreeStoreDirName {
			failures = append(failures, r.sweepEarlierStores())
			continue
		}
		if slices.Contains(sharedDirNames(), entry.Name()) {
			continue
		}
		failures = append(failures, os.RemoveAll(filepath.Join(r.dir, entry.Name())))
	}
	return errors.Join(failures...)
}

// sweepEarlierStores removes each tree store that lies at `trees/<hub>`, where an earlier build kept one.
// Such a directory holds a store's own files, which a peer's directory never does.
// A trim reads it as a peer's directory and fails on the files in it.
func (r *ramRoot) sweepEarlierStores() error {
	trees := filepath.Join(r.dir, lymdirs.FarmTreeStoreDirName)
	entries, err := os.ReadDir(trees)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("farmserve: list the tree stores: %w", err)
	}
	var failures []error
	for _, entry := range entries {
		dir := filepath.Join(trees, entry.Name())
		for _, own := range []string{".git", lymdirs.FarmTreeListName} {
			if _, err := os.Lstat(filepath.Join(dir, own)); err == nil {
				failures = append(failures, os.RemoveAll(dir))
				break
			}
		}
	}
	return errors.Join(failures...)
}

// linkSharedCaches replaces each language's cache directory in the root with a link to its namesake in shared.
// It creates that directory, and the link's parent in the root, when missing.
// Every server that links to one shared directory so shares its caches with the others.
func (r *ramRoot) linkSharedCaches(shared string) error {
	var failures []error
	for _, name := range languageCacheDirNames() {
		target, link := filepath.Join(shared, name), filepath.Join(r.dir, name)
		err := os.MkdirAll(target, 0o755)
		if err == nil {
			err = os.MkdirAll(filepath.Dir(link), 0o755)
		}
		if err == nil {
			err = os.RemoveAll(link)
		}
		if err == nil {
			err = fslink.CreateDirLink(link, target)
		}
		failures = append(failures, err)
	}
	return errors.Join(failures...)
}

// makeStores creates the root's tree store and build store directories, which hold the server's own files.
// They exist before any run starts, so each runner's masks cover them and no run can create them first.
func (r *ramRoot) makeStores() error {
	return errors.Join(
		os.MkdirAll(filepath.Join(r.dir, lymdirs.FarmTreeStoreDirName), 0o700),
		os.MkdirAll(filepath.Join(r.dir, lymdirs.FarmBuildStoreDirName), 0o700),
	)
}

// runDir is the directory of one run in the RAM root.
type runDir struct {
	path string
}

// newRun creates a run directory under a name no other run holds, with the directories a run works in.
func (r *ramRoot) newRun() (runDir, error) {
	for range runNameAttempts {
		var name strings.Builder
		for range runNameLength {
			name.WriteByte(runNameAlphabet[rand.IntN(len(runNameAlphabet))])
		}
		run := runDir{path: filepath.Join(r.dir, name.String())}
		err := os.Mkdir(run.path, 0o700)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return runDir{}, fmt.Errorf("farmserve: create a run directory: %w", err)
		}
		if err := run.makeWorkDirs(); err != nil {
			return runDir{}, errors.Join(fmt.Errorf("farmserve: create a run directory: %w", err), run.remove())
		}
		return run, nil
	}
	return runDir{}, fmt.Errorf("farmserve: create a run directory under %s: %d names taken", r.dir, runNameAttempts)
}

// makeWorkDirs creates the directories a run works in inside the run directory.
// It also creates in the run's home the directories every language's toolchain needs, readable by their owner alone.
func (d runDir) makeWorkDirs() error {
	for _, child := range []string{
		lymdirs.FarmRunTreeName, lymdirs.FarmRunPoolName, lymdirs.FarmRunHomeName, lymdirs.FarmRunTmpName,
	} {
		if err := os.Mkdir(filepath.Join(d.path, child), 0o700); err != nil {
			return err
		}
	}
	for _, dir := range languageHomeDirs() {
		if err := os.MkdirAll(filepath.Join(d.path, lymdirs.FarmRunHomeName, filepath.FromSlash(dir)), 0o700); err != nil {
			return err
		}
	}
	return nil
}

// empty removes everything in the run directory and creates the directories a run works in anew,
// so a follow-up run of the lease starts as a run in a new directory does.
func (d runDir) empty() error {
	entries, err := os.ReadDir(d.path)
	if err != nil {
		return err
	}
	var failures []error
	for _, entry := range entries {
		failures = append(failures, os.RemoveAll(filepath.Join(d.path, entry.Name())))
	}
	if err := errors.Join(failures...); err != nil {
		return err
	}
	return d.makeWorkDirs()
}

// remove deletes the run directory and everything in it.
func (d runDir) remove() error {
	return os.RemoveAll(d.path)
}
