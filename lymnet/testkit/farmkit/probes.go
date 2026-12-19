// probes.go hands tests the recordings of the files a farm server's start probes read,
// and the serve mode's flags that point the probes at a machine set up as a farm wants.

package farmkit

import (
	"embed"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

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

// Peer is the machine name the kit's pairing names as its sender.
const Peer = "peer"

// Origin is the hub origin the kit's pairing names.
const Origin = "https://example.invalid/hub.git"

// kitPeerSlots is the slot cap of the policy ProbeFlags names, high enough to bound no test.
const kitPeerSlots = 64

// PolicyFile writes policy to a file of the test's own and returns its path.
func PolicyFile(t testing.TB, policy peerengine.Policy) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "policy.json")
	WritePolicy(t, path, policy)
	return path
}

// WritePolicy makes the policy file at path state policy.
// Each write of the file is whole, so a server rereading it never sees a part.
// Of each peer it takes the name, the hubs' origins and the slot cap.
// It also takes whether serving is off and the kept-off rows.
func WritePolicy(t testing.TB, path string, policy peerengine.Policy) {
	t.Helper()
	writePolicyThroughRecord(t, path, policy)
}

// PeerPolicy returns a policy that approves Peer for Origin with a cap of slots, which is also the pool it offers.
func PeerPolicy(slots int) peerengine.Policy {
	return peerengine.Policy{Peers: []peerengine.PolicyPeer{{
		Name: Peer, Hubs: []peerengine.AcceptedHub{{Origin: Origin}}, Slots: slots,
	}}}
}

// ProbeFlags returns the serve mode's flags that point its start probes at a machine set up as a farm wants:
// the recordings NoSwaps, SeptimMounts, SeptimWSLConf and SeptimKernelRelease, and no WSLInterop file.
// It also names a policy that approves Peer for Origin, so a server started with the kit's pairing admits it.
// The policy's cap is high enough to bound no test.
// The policy flag takes effect beside the test root flag, which every caller of the kit passes.
func ProbeFlags(t testing.TB) []string {
	t.Helper()
	return ProbeFlagsWithPolicy(t, PolicyFile(t, PeerPolicy(kitPeerSlots)))
}

// ProbeFlagsWithPolicy returns ProbeFlags' flags with the policy file at policyFile in place of its own policy.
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
