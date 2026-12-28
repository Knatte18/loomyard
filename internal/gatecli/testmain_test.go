// testmain_test.go runs the test binary under the hermetic git environment and tmux isolation.
// It also runs the test binary as the helper role that an environment variable names.
// It has no build tag, so it compiles under every tag set;
// the helper roles register from the integration-tagged file.

package gatecli

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/testkit/accountkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// helperEnv is the environment variable that, when it names a helper role, makes the test binary run as that role.
const helperEnv = "GATECLI_TEST_HELPER"

// helperPollEnv, helperLeaseReadEnv and helperSlotPollEnv each hold a duration that replaces a production period:
// the poll period, the lease read period and the pause between slot acquire attempts, in that order.
// helperReleaseEnv holds a path: the stand-in role waits at its start until a file exists there.
const (
	helperPollEnv      = "GATECLI_TEST_POLL"
	helperLeaseReadEnv = "GATECLI_TEST_LEASE_READ"
	helperSlotPollEnv  = "GATECLI_TEST_SLOT_POLL"
	helperReleaseEnv   = "GATECLI_TEST_RELEASE"
)

// releasePollPeriod is how often a held helper looks for its release file.
const releasePollPeriod = 10 * time.Millisecond

// awaitRelease returns once a file exists at path, and at once for an empty path.
func awaitRelease(path string) {
	if path == "" {
		return
	}
	for {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(releasePollPeriod)
	}
}

// helperRoles maps each helper role to the function that runs it and returns the process's exit code.
// It is empty outside the integration tier.
var helperRoles = map[string]func() int{}

func TestMain(m *testing.M) {
	if role, ok := helperRoles[os.Getenv(helperEnv)]; ok {
		if os.Getenv(helperEnv) == helperRoleStandIn {
			awaitRelease(os.Getenv(helperReleaseEnv))
		}
		os.Exit(role())
	}
	gitkit.HermeticGitEnv()
	// An in-process gate settles an account, which must never be one of the machine running the tests.
	if err := accountkit.SeedNoAccounts(); err != nil {
		fmt.Fprintf(os.Stderr, "gatecli: %v\n", err)
		if err := lymtemp.Remove(); err != nil {
			fmt.Fprintf(os.Stderr, "gatecli: %v\n", err)
		}
		os.Exit(1)
	}
	os.Exit(testmain.Main(m))
}
