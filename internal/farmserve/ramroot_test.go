// ramroot_test.go covers what a server's start keeps of each peer's directories,
// and the directories a new or emptied run directory holds.

package farmserve

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/farmkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestSweepKeepsEachPeersStoresAlone(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	root := &ramRoot{dir: t.TempDir()}
	peer := root.peerAt("neve").dir
	// The tree store and the build cache lie where an earlier build shared them between the peers.
	earlierStore := filepath.Join(root.dir, lymdirs.FarmTreeStoreDirName, "neve", "hub")
	earlierCache := filepath.Join(root.dir, lymdirs.FarmGoCacheDirName)
	leftoverRun := filepath.Join(peer, "ab12")
	store, cache := filepath.Join(peer, lymdirs.FarmTreeStoreDirName, "hub"), filepath.Join(peer, lymdirs.FarmGoCacheDirName)
	for _, dir := range []string{earlierStore, earlierCache, leftoverRun, store, cache} {
		mustDo(t, os.MkdirAll(dir, 0o700))
	}

	mustDo(t, root.sweep())

	for _, gone := range []string{earlierStore, earlierCache, leftoverRun} {
		if _, err := os.Stat(gone); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("stat of %s after the sweep = %v; want it removed", gone, err)
		}
	}
	for _, kept := range []string{store, cache} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("stat of %s after the sweep = %v; want it kept", kept, err)
		}
	}
}

func TestPruneRemovesThePeersThePolicyNoLongerApproves(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// policyFile returns the policy file the server reads.
		policyFile func(t *testing.T) string
		wantKept   bool
	}{
		{"AWrittenPolicy", func(t *testing.T) string { return farmkit.PolicyFile(t, kitPolicy(1, farmkit.Origin)) }, false},
		// A policy that is not there says nothing of any peer, so every peer's pairings and caches stay.
		{"NoPolicy", func(t *testing.T) string { return filepath.Join(t.TempDir(), "missing") }, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := &ramRoot{dir: t.TempDir()}
			opts := Options{InstallDir: t.TempDir(), PolicyFile: tt.policyFile(t)}
			dirsOf := func(peer string) []string {
				return []string{filepath.Join(pairingsDir(opts.InstallDir), peer), root.peerAt(peer).dir}
			}
			revoked := dirsOf("revoked")
			for _, dir := range append(dirsOf(farmkit.Peer), revoked...) {
				mustDo(t, os.MkdirAll(filepath.Join(dir, "m@v1.0.0"), 0o700))
				// Go extracts a module read-only.
				mustDo(t, os.Chmod(filepath.Join(dir, "m@v1.0.0"), 0o500))
			}

			pruneRevokedPeers(opts, root)

			for _, dir := range dirsOf(farmkit.Peer) {
				if _, err := os.Stat(dir); err != nil {
					t.Errorf("stat of the approved peer's %s = %v; want it kept", dir, err)
				}
			}
			for _, dir := range revoked {
				if _, err := os.Stat(dir); (err == nil) != tt.wantKept {
					t.Errorf("stat of the unapproved peer's %s = %v; want it kept: %v", dir, err, tt.wantKept)
				}
			}
		})
	}
}

func TestEmptyingARunOfAnotherIdentityMakesItsDirectoryAnew(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("needs Linux, whose files alone are given to another identity")
	}
	// The test's own ids stand as an identity of the run's own, since giving a file to them takes no capability.
	peer := &peerRoot{dir: t.TempDir(), as: runIdentity{uid: os.Getuid(), gid: os.Getgid()}}
	run, err := peer.newRun()
	mustDo(t, err)
	held, err := os.Open(run.path)
	mustDo(t, err)
	t.Cleanup(func() { _ = held.Close() })

	mustDo(t, run.empty())

	before, err := held.Stat()
	mustDo(t, err)
	after, err := os.Stat(run.path)
	mustDo(t, err)
	if os.SameFile(before, after) {
		t.Errorf("the emptied run directory is the one a handle from before names; want another")
	}
}

func TestOnePeerWithNoIdentityLeavesTheOthersListed(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("needs Linux, whose files alone belong to a subordinate id")
	}
	// The range holds one id, the test's own, which the first peer's caches take.
	ids := SubordinateIDs{UIDs: []IDRange{{First: os.Getuid(), Count: 1}}, GIDs: []IDRange{{First: os.Getgid(), Count: 1}}}
	root := &ramRoot{dir: t.TempDir(), own: &ownStores{installDir: t.TempDir(), ids: ids}}
	mustDo(t, os.MkdirAll(root.peerAt("neve").stores, 0o700))
	mustDo(t, os.MkdirAll(root.peerAt("septim").dir, 0o700))

	peers, err := root.peers()

	if err != nil || len(peers) != 1 || peers[0].dir != root.peerAt("neve").dir {
		t.Errorf("peers() = %+v, %v; want the peer with an identity alone", peers, err)
	}
}

// newRunIn returns a new run directory of one peer of root.
func newRunIn(t *testing.T, root *ramRoot) runDir {
	t.Helper()
	peer, err := root.peer(farmkit.Peer)
	mustDo(t, err)
	run, err := peer.newRun()
	mustDo(t, err)
	return run
}

func TestRunDirectory_HomeHoldsTheDotnetSharedMemoryDirectory(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// prepare returns the run directory the test reads, made from a fresh RAM root.
		prepare func(t *testing.T, root *ramRoot) runDir
	}{
		{"NewRun", newRunIn},
		{"EmptiedRun", func(t *testing.T, root *ramRoot) runDir {
			run := newRunIn(t, root)
			mustDo(t, run.empty())
			return run
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			run := tt.prepare(t, &ramRoot{dir: t.TempDir()})

			shm := filepath.Join(run.path, "home", ".dotnet", "corefx", "Runtime", "SharedMemory", ".dotnet", "shm")
			info, err := os.Stat(shm)
			if err != nil {
				t.Fatalf("stat the run's .NET shared-memory directory: %v; want it present", err)
			}
			if !info.IsDir() || info.Mode().Perm() != 0o700 {
				t.Errorf("%s has mode %v; want a directory of mode 0700", shm, info.Mode())
			}
		})
	}
}
