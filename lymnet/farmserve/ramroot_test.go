// ramroot_test.go covers what a server's start keeps of each peer's directories, which peers are listed,
// the directories a new or emptied run directory holds,
// and the making anew of an emptied run directory of another identity.

package farmserve

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestSweepKeepsEachPeersStoresAlone(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	root := &storageRoot{dir: t.TempDir()}
	peer := root.peerAt("neve").dir
	// The tree store and the build cache lie where an earlier build shared them between the peers.
	earlierStore := filepath.Join(root.dir, netdirs.FarmTreeStoreDirName, "neve", "hub")
	earlierCache := filepath.Join(root.dir, netdirs.FarmGoCacheDirName)
	leftoverRun := filepath.Join(peer, "ab12")
	store, cache := filepath.Join(peer, netdirs.FarmTreeStoreDirName, "hub"), filepath.Join(peer, netdirs.FarmGoCacheDirName)
	dataFiles := filepath.Join(peer, netdirs.FarmDataStoreDirName, "hub")
	for _, dir := range []string{earlierStore, earlierCache, leftoverRun, store, cache, dataFiles} {
		mustDo(t, os.MkdirAll(dir, 0o700))
	}

	mustDo(t, root.sweep())

	for _, gone := range []string{earlierStore, earlierCache, leftoverRun} {
		if _, err := os.Stat(gone); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("stat of %s after the sweep = %v; want it removed", gone, err)
		}
	}
	for _, kept := range []string{store, cache, dataFiles} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("stat of %s after the sweep = %v; want it kept", kept, err)
		}
	}
}

func TestPruneRemovesThePeersThePolicyNoLongerCovers(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	covering := func(t *testing.T) string { return farmkit.PolicyFile(t, kitPolicy(1, farmkit.Origin)) }
	tests := []struct {
		name string
		// policyFile returns the policy file the server reads.
		policyFile func(t *testing.T) string
		// running says a look of a running server removes, right after a clean-up, in place of its start.
		running                  bool
		wantCovered, wantRevoked bool
	}{
		{name: "AWrittenPolicy", policyFile: covering, wantCovered: true},
		// A policy that is not there says nothing of any peer, so every peer's caches stay.
		{name: "NoPolicy", policyFile: func(t *testing.T) string { return filepath.Join(t.TempDir(), "missing") },
			wantCovered: true, wantRevoked: true},
		{name: "ALookRightAfterACleanUpUnderAPolicyThatCoversNoPeer",
			policyFile: func(t *testing.T) string { return farmkit.PolicyFile(t, peerengine.Policy{Slots: 1}) }, running: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			now := func() time.Time { return time.Unix(1_000_000_000, 0) }
			root, err := openDiskRoot(filepath.Join(t.TempDir(), "disk"), "",
				func() peerengine.DiskRootSettings { return peerengine.DiskRootSettings{} }, now)
			mustDo(t, err)
			opts := Options{InstallDir: t.TempDir(), PolicyFile: tt.policyFile(t), Now: now}
			root.clean(func() time.Time { return time.Time{} })
			covered, revoked := root.peerAt(farmkit.Peer).dir, root.peerAt("revoked").dir
			for _, dir := range []string{covered, revoked} {
				mustDo(t, os.MkdirAll(filepath.Join(dir, "m@v1.0.0"), 0o700))
				// Go extracts a module read-only.
				mustDo(t, os.Chmod(filepath.Join(dir, "m@v1.0.0"), 0o500))
			}

			if tt.running {
				sched := newScheduler(1, &fakeRoot{free: 8000}, now)
				sched.useDisk(root)
				s := &server{
					opts: opts, sched: sched, roots: farmRoots{disk: root}, links: newPeerLinks(),
					updates: &updater{releases: newReleaseStore(opts)},
				}
				if !s.statusRecord().HoldsDisk {
					t.Error("HoldsDisk before the look = false; want true beside the peers' files")
				}
				s.lookAtRoots(time.Time{})
				if s.statusRecord().HoldsDisk {
					t.Error("HoldsDisk after the look = true; want false with every peer's files gone")
				}
			} else {
				pruneRevokedPeers(opts, farmRoots{disk: root})
			}

			if _, err := os.Stat(covered); (err == nil) != tt.wantCovered {
				t.Errorf("stat of the covered peer's %s = %v; want it kept: %v", covered, err, tt.wantCovered)
			}
			if _, err := os.Stat(revoked); (err == nil) != tt.wantRevoked {
				t.Errorf("stat of the revoked peer's %s = %v; want it kept: %v", revoked, err, tt.wantRevoked)
			}
		})
	}
}

func TestEmptyingARunOfAnotherIdentityMakesItsDirectoryAnew(t *testing.T) {
	tiercheck.Require(t, 0)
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
	tiercheck.Require(t, 0)
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("needs Linux, whose files alone belong to a subordinate id")
	}
	// The range holds one id, the test's own, which the first peer's recorded identity takes.
	ids := SubordinateIDs{UIDs: []IDRange{{First: os.Getuid(), Count: 1}}, GIDs: []IDRange{{First: os.Getgid(), Count: 1}}}
	root := &storageRoot{dir: t.TempDir(), own: &ownStores{installDir: t.TempDir(), ids: ids}}
	mustDo(t, os.MkdirAll(filepath.Join(root.own.dir(), "neve"), 0o700))
	mustDo(t, os.MkdirAll(root.peerAt("neve").stores, 0o700))
	mustDo(t, os.MkdirAll(root.peerAt("septim").dir, 0o700))

	peers, err := root.peers()

	if err != nil || len(peers) != 1 || peers[0].dir != root.peerAt("neve").dir {
		t.Errorf("peers() = %+v, %v; want the peer with an identity alone", peers, err)
	}
}

// newRunIn returns a new run directory of one peer of root.
func newRunIn(t *testing.T, root *storageRoot) runDir {
	t.Helper()
	peer, err := root.peer(farmkit.Peer)
	mustDo(t, err)
	run, err := peer.newRun()
	mustDo(t, err)
	return run
}

func TestRunDirectory_HomeHoldsTheDotnetSharedMemoryDirectory(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// prepare returns the run directory the test reads, made from a fresh RAM root.
		prepare func(t *testing.T, root *storageRoot) runDir
	}{
		{"NewRun", newRunIn},
		{"EmptiedRun", func(t *testing.T, root *storageRoot) runDir {
			run := newRunIn(t, root)
			mustDo(t, run.empty())
			return run
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			run := tt.prepare(t, &storageRoot{dir: t.TempDir()})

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
