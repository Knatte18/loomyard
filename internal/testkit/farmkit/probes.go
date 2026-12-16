// probes.go hands tests the recordings of the files a farm server's start probes read,
// and the serve mode's flags that point the probes at a machine set up as a farm wants.

package farmkit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/peerengine"
	"github.com/Knatte18/loomyard/internal/testkit/scankit"
)

// probeRecordingsDir holds the recordings, module-relative, beside the sources.yaml that names the source of each.
const probeRecordingsDir = "internal/farmserve/testdata/probes"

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
}

// Probes returns the recordings, with NoSwaps cut into a file of the test's own.
func Probes(t testing.TB) ProbeRecordings {
	t.Helper()
	root, err := scankit.ModuleRoot()
	if err != nil {
		t.Fatalf("farmkit: %v", err)
	}
	dir := filepath.Join(root, filepath.FromSlash(probeRecordingsDir))
	recordings := ProbeRecordings{
		NeveSwaps:     filepath.Join(dir, "neve-swaps"),
		NoSwaps:       filepath.Join(t.TempDir(), "swaps"),
		NeveMounts:    filepath.Join(dir, "neve-mounts"),
		SeptimMounts:  filepath.Join(dir, "septim-mounts"),
		SeptimWSLConf: filepath.Join(dir, "septim-wsl.conf"),
	}
	data, err := os.ReadFile(recordings.NeveSwaps)
	if err != nil {
		t.Fatal(err)
	}
	header, _, _ := strings.Cut(string(data), "\n")
	if err := os.WriteFile(recordings.NoSwaps, []byte(header+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return recordings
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

// ProbeFlags returns the serve mode's flags that point its start probes at a machine set up as a farm wants:
// the recordings NoSwaps, SeptimMounts and SeptimWSLConf.
// It also names a policy that approves Peer for Origin, so a server started with the kit's pairing admits it.
// The policy flag takes effect beside the test root flag, which every caller of the kit passes.
func ProbeFlags(t testing.TB) []string {
	t.Helper()
	recordings := Probes(t)
	policy := peerengine.Policy{Peers: []peerengine.PolicyPeer{{
		Name: Peer, Hubs: []peerengine.AcceptedHub{{Origin: Origin}}, Slots: kitPeerSlots,
	}}}
	return []string{
		"-test-swaps", recordings.NoSwaps,
		"-test-mounts", recordings.SeptimMounts,
		"-test-wsl-conf", recordings.SeptimWSLConf,
		"-test-policy", PolicyFile(t, policy),
	}
}
