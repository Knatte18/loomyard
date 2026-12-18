//go:build unix

// starthost_test.go builds the host under which a copy of this test binary serves the farm modes.

package farmserve_test

import (
	"os"
	"path/filepath"

	"github.com/Knatte18/lymnet/farmserve"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/testkit/farmstart"
	"github.com/Knatte18/lymnet/testkit/netkit"
)

// testMachine is the name a farm server under the test host gives its machine.
const testMachine = "farm-test-machine"

// serveFarmMode runs the farm mode args name under the test host.
// It returns the mode's exit code and reports whether args named a mode.
func serveFarmMode(args []string) (int, bool) {
	mode, named := farmserve.ModeArgs(args)
	if !named {
		return 0, false
	}
	return farmserve.RunMode(testHost(), mode), true
}

// testHost returns a host that runs a run's commands directly and takes the shipped languages.
func testHost() farmserve.Host {
	return farmserve.Host{
		Jobs:      farmstart.Jobs{},
		Languages: netkit.ShippedFarmLanguages(),
		Floors:    farmserve.ToolFloors{Git: "2.43.0", Tmux: "3.4"},
		HubFacts:  netkit.StandInHubFacts{Set: "none"},
		Lym:       os.Executable,
		Machine:   func() (string, error) { return testMachine, nil },
		Peers:     testPeerDirs,
		TempDir:   testTempDir,
	}
}

// testPeerDirs returns the peer directories under the state directory the environment names.
func testPeerDirs() (peerengine.Dirs, error) {
	base := os.Getenv("LYM_STATE_HOME")
	if !filepath.IsAbs(base) {
		base = os.Getenv("XDG_STATE_HOME")
	}
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return peerengine.Dirs{}, err
		}
		base = filepath.Join(home, ".local", "state")
	}
	return peerengine.UserDirs(filepath.Join(base, "lym")), nil
}

// testTempDir returns the process's temp directory, below the one TMPDIR names, creating it when absent.
func testTempDir() (string, error) {
	dir := filepath.Join(os.TempDir(), "farm-host")
	return dir, os.MkdirAll(dir, 0o700)
}
