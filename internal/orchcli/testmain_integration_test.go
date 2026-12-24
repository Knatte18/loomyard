// testmain_integration_test.go wires this package's integration test binary into the hermetic git test environment,
// since its tests spawn git (Test Tier Purity Invariant / Hermetic Git Test Environment Invariant).

package orchcli

import (
	"fmt"
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/shuttleengine/claudeengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine/codexengine"
	"github.com/Knatte18/loomyard/internal/testkit/accountkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain gives the tests a hermetic git environment before any of them spawns git.
// It gives them a test home before any of them reads an account,
// so a launch on auto runs on account 1 whatever accounts the machine running the tests registers.
// It points both engines' lym binary at a stand-in path, since the test binary is no lym.
func TestMain(m *testing.M) {
	// A binary started as a stand-in process of a test runs that role and no test.
	if code, ran := runDobbyHelper(); ran {
		os.Exit(code)
	}
	gitkit.HermeticGitEnv()
	if err := accountkit.SeedHome(); err != nil {
		fmt.Fprintf(os.Stderr, "orchcli: %v\n", err)
		if err := lymtemp.Remove(); err != nil {
			fmt.Fprintf(os.Stderr, "orchcli: %v\n", err)
		}
		os.Exit(1)
	}
	standIn := func() (string, error) { return "/stub/lym", nil }
	claudeengine.LymBinary = standIn
	codexengine.LymBinary = standIn
	os.Exit(testmain.Main(m))
}
