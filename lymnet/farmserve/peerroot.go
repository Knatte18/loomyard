// peerroot.go holds one peer's directory in a root: its run directories, its hubs' stores and its shared caches.
// It also holds what a runner of the peer sees of them.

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

	"github.com/Knatte18/lymnet/farmjob"
	"github.com/Knatte18/lymnet/netdirs"
)

// The names of the run directories, as the server finds them.
const (
	runNameLength   = 4
	runNameAlphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	// runNameAttempts bounds the draws of a name that is not taken.
	runNameAttempts = 100
)

// peerRoot is the directory of one peer, which no other peer's runner reaches.
type peerRoot struct {
	// dir holds the peer's run directories and its hubs' tree stores, kept builds and data files.
	dir string
	// stores holds the caches the peer's runs share and write: every language's and the prebuilt binaries.
	stores string
	// view is the directory at which a runner sees its run's directory and the caches.
	view string
	// as is the identity of the peer's runs, which own what they work in and the caches.
	as runIdentity
	// jobs is the root's, through which the peer's prebuilt binaries are listed.
	jobs farmjob.Jobs
}

// prebuiltStoreDir returns the store of prebuilt binaries in the caches at stores.
// Its lock lies beside it, so the store is a directory of its own inside the shared one.
func prebuiltStoreDir(stores string) string {
	return filepath.Join(stores, netdirs.FarmPrebuiltDirName, netdirs.FarmPrebuiltStoreName)
}

// makeStores creates each shared cache directory, so a runner finds every one it mounts.
func (p *peerRoot) makeStores() error {
	return p.as.act(func() error {
		for _, name := range sharedDirNames() {
			if err := os.MkdirAll(filepath.Join(p.stores, name), 0o755); err != nil {
				return fmt.Errorf("farmserve: create the caches of a peer: %w", err)
			}
		}
		return nil
	})
}

// runDir is the directory of one run.
type runDir struct {
	// path is where the server finds the directory, and view where the run's own processes do.
	// Every run of a root has the same view, so a build that stores its tree's path holds for a later run too.
	path, view string
	// peer is the peer whose run it is.
	peer *peerRoot
	// temp is where the run has its temporary files in the RAM root;
	// nil for a run whose temporary files lie in the directory itself.
	// The server's own temporary files of the run lie in the directory itself either way.
	temp *ramTemp
}

// newRun creates a run directory under a name no other run of the peer holds, with the directories a run works in.
func (p *peerRoot) newRun() (runDir, error) {
	for range runNameAttempts {
		var name strings.Builder
		for range runNameLength {
			name.WriteByte(runNameAlphabet[rand.IntN(len(runNameAlphabet))])
		}
		// The peer's directory may hold each cache under its own name beside the runs' directories.
		if slices.Contains(sharedDirNames(), name.String()) {
			continue
		}
		run := runDir{path: filepath.Join(p.dir, name.String()), view: filepath.Join(p.view, netdirs.FarmRunViewName), peer: p}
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
	return runDir{}, fmt.Errorf("farmserve: create a run directory under %s: %d names taken", p.dir, runNameAttempts)
}

// runView returns what the runner of the run sees at the view: the run's own directory and its peer's caches alone.
// Temporary files in the RAM root are seen in the run's directory, where those of any other run lie.
func (d runDir) runView() RunView {
	name := filepath.Base(d.view)
	view := RunView{Root: d.peer.view, Binds: []ViewBind{{Name: name, Source: d.path}}}
	if d.temp != nil {
		view.Binds = append(view.Binds, ViewBind{Name: filepath.Join(name, netdirs.FarmRunTmpName), Source: d.temp.tempDir()})
	}
	for _, name := range sharedDirNames() {
		view.Binds = append(view.Binds, ViewBind{Name: name, Source: filepath.Join(d.peer.stores, name)})
	}
	return view
}

// resultsParent returns the directory whose temporary directory holds what the run's commands wrote there.
func (d runDir) resultsParent() string {
	if d.temp != nil {
		return d.temp.dir.path
	}
	return d.path
}

// freeMB returns the free space in MB the run has: that of root, which holds the run directory,
// or that of the root of its temporary files when it is the lower.
func (d runDir) freeMB(root *storageRoot) (int64, error) {
	free, err := root.freeMB()
	if err != nil || d.temp == nil {
		return free, err
	}
	tempFree, err := d.temp.freeMB()
	return min(free, tempFree), err
}

// makeWorkDirs creates the directories a run works in inside the run directory.
// It also creates in the run's home the directories every language's toolchain needs, readable by their owner alone.
// An identity of the run's own gets the temporary directory at once, and the rest when the directory is handed over.
// The run directory is the server's until then, since git asks whether its user may pass to the tree it lays out,
// and that answer counts no capability.
func (d runDir) makeWorkDirs() error {
	for _, child := range []string{
		netdirs.FarmRunTreeName, netdirs.FarmRunPoolName, netdirs.FarmRunHomeName, netdirs.FarmRunTmpName,
	} {
		if err := os.Mkdir(filepath.Join(d.path, child), 0o700); err != nil {
			return err
		}
	}
	for _, dir := range languageHomeDirs() {
		if err := os.MkdirAll(filepath.Join(d.path, netdirs.FarmRunHomeName, filepath.FromSlash(dir)), 0o700); err != nil {
			return err
		}
	}
	if !d.peer.as.separate() {
		return nil
	}
	return errors.Join(
		os.Lchown(d.path, os.Getuid(), os.Getgid()), makePassable(d.path),
		d.peer.as.own(filepath.Join(d.path, netdirs.FarmRunTmpName)),
	)
}

// handOver makes everything in the run directory belong to the run's identity.
// The server lays the tree out as itself, so hand over after that and before the runner starts.
func (d runDir) handOver() error {
	if err := d.peer.as.ownTree(d.path); err != nil {
		return fmt.Errorf("farmserve: give a run its directory: %w", err)
	}
	return nil
}

// empty removes everything in the run directory and creates the directories a run works in anew,
// so a follow-up run of the lease starts as a run in a new directory does.
// A run's own identity is its peer's, so another run of the peer may hold a handle on the directory.
// Under such an identity the directory itself is therefore made anew.
// Its temporary files in the RAM root go too, and their share of that root stays the lease's.
func (d runDir) empty() error {
	if d.temp != nil {
		if err := d.temp.dir.empty(); err != nil {
			return err
		}
	}
	if d.peer.as.separate() {
		if err := d.removeFiles(); err != nil {
			return err
		}
		if err := os.Mkdir(d.path, 0o700); err != nil {
			return err
		}
	} else if err := emptyDir(d.path); err != nil {
		return err
	}
	return d.makeWorkDirs()
}

// remove deletes the run directory and everything in it, and the run's temporary files in the RAM root.
func (d runDir) remove() error {
	if d.temp == nil {
		return d.removeFiles()
	}
	return errors.Join(d.removeFiles(), d.temp.remove())
}

// removeFiles deletes the run directory and everything in it, and leaves temporary files in the RAM root.
func (d runDir) removeFiles() error {
	// Only without an identity of its own: a change of mode by path could follow a link another run of the peer plants.
	if !d.peer.as.separate() {
		return removeTree(d.path)
	}
	return os.RemoveAll(d.path)
}
