// setup_integration_test.go has the shell check the syntax of the peer setup script that WriteRootSteps writes.

package peerengine_test

import (
	"os/exec"
	"testing"

	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestThePeerSetupScriptPassesTheShellSyntaxCheck(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()

	dirs := machineDirs(t, trustedSeed, true)
	// The quote in the path pins the quoting of a word the script runs as root.
	dirs.Lym = "/opt/operator's/lym"
	scripts, err := peerengine.WriteRootSteps(dirs, peerengine.RootSteps{Port: "2222", FarmUser: true, Packages: []string{"libicu-dev"}})
	if err != nil {
		t.Fatalf("WriteRootSteps() failed: %v", err)
	}

	if out, err := exec.Command("sh", "-n", scripts.Peer).CombinedOutput(); err != nil {
		t.Errorf("sh -n rejects the script: %v\n%s", err, out)
	}
}
