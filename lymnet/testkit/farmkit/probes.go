// probes.go hands tests the recordings of the files a farm server's start probes read,
// and the serve mode's flags that point the probes at a machine set up as a farm wants.

package farmkit

import (
	"embed"
	"errors"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/peerengine"
)

// probeRecordingsDir holds the recordings, beside the sources.yaml that names the source of each.
const probeRecordingsDir = "probes"

// probeRecordings carries the recordings into every test binary that imports the kit.
//
//go:embed probes
var probeRecordings embed.FS

// ProbeRecordings are the paths of the recordings of the files a farm server's start probes read.
type ProbeRecordings struct {
	// NeveSwaps is a desktop's swap table, which lists one swap file.
	NeveSwaps string
	// NoSwaps is NeveSwaps cut to its header line: a swap table that lists no swap.
	NoSwaps string
	// NeveMounts is a desktop's mount table.
	NeveMounts string
	// SeptimMounts is the one 9p line of a WSL2 mount table, whose source is no Windows drive.
	SeptimMounts string
	// SeptimWSLConf is WSL settings that turn interop and automount off.
	SeptimWSLConf string
	// NeveKernelRelease is the kernel release of a machine that runs Linux natively.
	NeveKernelRelease string
	// SeptimKernelRelease is the kernel release of a WSL2 distribution.
	SeptimKernelRelease string
}

// Probes returns the recordings, written into a directory of the test's own, with NoSwaps cut beside them.
func Probes(t testing.TB) ProbeRecordings {
	t.Helper()
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		file := filepath.Join(dir, name)
		if err := os.WriteFile(file, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return file
	}
	recorded := func(name string) []byte {
		data, err := probeRecordings.ReadFile(path.Join(probeRecordingsDir, name))
		if err != nil {
			t.Fatalf("farmkit: %v", err)
		}
		return data
	}
	swaps := recorded("neve-swaps")
	header, _, _ := strings.Cut(string(swaps), "\n")
	return ProbeRecordings{
		NeveSwaps:           write("neve-swaps", swaps),
		NoSwaps:             write("swaps", []byte(header+"\n")),
		NeveMounts:          write("neve-mounts", recorded("neve-mounts")),
		SeptimMounts:        write("septim-mounts", recorded("septim-mounts")),
		SeptimWSLConf:       write("septim-wsl.conf", recorded("septim-wsl.conf")),
		NeveKernelRelease:   write("neve-osrelease", recorded("neve-osrelease")),
		SeptimKernelRelease: write("septim-osrelease", recorded("septim-osrelease")),
	}
}

// Cgroups is a cgroup hierarchy written below a directory of the test's own.
type Cgroups struct {
	// Listing names the cgroup of a farm server, as /proc/self/cgroup does.
	Listing string
	// Root stands in for the mount point of the hierarchy.
	Root string
}

// WriteCgroups writes the cgroup of the test user's systemd manager, which holds controllers.
// Below it lies the cgroup of a farm server's unit, whose memory.swap.max is swapMax, and in that one the server's own.
func WriteCgroups(t testing.TB, swapMax, controllers string) Cgroups {
	t.Helper()
	uid := strconv.Itoa(os.Getuid())
	dir := t.TempDir()
	manager := path.Join("user.slice", "user-"+uid+".slice", "user@"+uid+".service")
	unit := path.Join(manager, "app.slice", netdirs.OwnFarmServerUnitName)
	cgroups := Cgroups{Listing: filepath.Join(dir, "listing"), Root: filepath.Join(dir, "cgroup")}
	files := map[string]string{
		cgroups.Listing: "0::/" + path.Join(unit, "server") + "\n",
		filepath.Join(cgroups.Root, manager, "cgroup.controllers"):     controllers + "\n",
		filepath.Join(cgroups.Root, unit, "memory.swap.max"):           swapMax + "\n",
		filepath.Join(cgroups.Root, unit, "server", "memory.swap.max"): "max\n",
	}
	for file, content := range files {
		if err := errors.Join(os.MkdirAll(filepath.Dir(file), 0o755), os.WriteFile(file, []byte(content), 0o644)); err != nil {
			t.Fatal(err)
		}
	}
	return cgroups
}

// Peer is the machine name the kit's pairing names as its sender.
const Peer = "peer"

// Origin is the hub origin the kit's pairing names.
const Origin = "https://example.invalid/hub.git"

// kitPoolSlots is the pool of the kit's own policy, high enough to bound no test.
const kitPoolSlots = 64

// PolicyFile writes policy to a file of the test's own and returns its path.
func PolicyFile(t testing.TB, policy peerengine.Policy) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "policy.json")
	WritePolicy(t, path, policy)
	return path
}

// WritePolicy makes the policy file at path state policy.
// Each write of the file is whole, so a server rereading it never sees a part.
// Of each peer it takes the name and the hubs' origins.
// It also takes the pool, whether serving is off and the kept-off rows.
func WritePolicy(t testing.TB, path string, policy peerengine.Policy) {
	t.Helper()
	writePolicyThroughRecord(t, path, policy)
}

// PeerPolicy returns a policy that covers Peer for Origin and offers a pool of slots.
func PeerPolicy(slots int) peerengine.Policy {
	return peerengine.Policy{Slots: slots, Peers: []peerengine.PolicyPeer{{
		Name: Peer, Hubs: []peerengine.AcceptedHub{{Origin: Origin}},
	}}}
}

// ProbeFlags returns the serve mode's flags that point its start probes at a machine set up as a farm wants:
// the recordings NoSwaps, SeptimMounts, SeptimWSLConf and SeptimKernelRelease, and no WSLInterop file.
// It also names a policy that covers Peer for Origin, so a server started with the kit's pairing admits it.
// The policy's pool is high enough to bound no test.
// The policy flag takes effect beside the test root flag.
func ProbeFlags(t testing.TB) []string {
	t.Helper()
	return ProbeFlagsWithPolicy(t, PolicyFile(t, PeerPolicy(kitPoolSlots)))
}

// ProbeFlagsWithPolicy returns the serve mode's flags that point its start probes at a machine set up as a farm wants,
// with the policy file at policyFile.
func ProbeFlagsWithPolicy(t testing.TB, policyFile string) []string {
	t.Helper()
	recordings := Probes(t)
	return []string{
		"-test-swaps", recordings.NoSwaps,
		"-test-mounts", recordings.SeptimMounts,
		"-test-wsl-conf", recordings.SeptimWSLConf,
		"-test-kernel-release", recordings.SeptimKernelRelease,
		"-test-wsl-interop", filepath.Join(t.TempDir(), "WSLInterop"),
		"-test-policy", policyFile,
	}
}
