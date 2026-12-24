// testmain_test.go runs the test binary under the hermetic git environment and tmux isolation.
// It also doubles as the holder child when the test binary is re-executed.
// It carries no build tag, so it compiles into every tag set.

package gateslot

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// childSlotDirEnv, when set, turns the test binary into a child that holds the only slot of that directory.
// The child holds the slot until it is killed.
const childSlotDirEnv = "GATESLOT_TEST_CHILD_SLOT_DIR"

// childHeldLine is what the child prints once it holds the slot.
const childHeldLine = "held"

// TestMain runs the tests, or the holder child when the environment names a slot directory for it.
func TestMain(m *testing.M) {
	if dir := os.Getenv(childSlotDirEnv); dir != "" {
		os.Exit(holdSlotUntilKilled(dir))
	}
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}

// holdSlotUntilKilled holds the only slot of dir until the process is killed.
// It prints a line to standard output once it holds the slot.
func holdSlotUntilKilled(dir string) int {
	pool := &Pool{Dir: dir, Limits: singleSlotLimits}
	if _, err := pool.Acquire(context.Background(), Holder{Site: "child"}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Println(childHeldLine)
	select {}
}

// singleSlotLimits returns a fixed limit of one slot.
func singleSlotLimits() (Limits, error) {
	return Limits{Slots: 1}, nil
}
