// testmain_test.go runs the package's tests under the hermetic git environment and tmuxkit.Main,
// so the hub-backed tests never reach the operator's gitconfig or heddle.json,
// and every temp file lives in the process run directory.

package heddlecli

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	hermeticOperatorLayer()
	os.Exit(tmuxkit.Main(m))
}

// hermeticOperatorLayer points the per-user lym config directory at a path no test creates,
// so a verb reads an empty operator layer instead of the operator's own heddle.json.
// A test that writes the operator layer sets its receiver's operatorDir instead.
func hermeticOperatorLayer() {
	absent := filepath.Join(os.TempDir(), fmt.Sprintf("heddlecli-no-operator-layer-%d", os.Getpid()))
	for _, name := range []string{"XDG_CONFIG_HOME", "LOCALAPPDATA"} {
		if err := os.Setenv(name, absent); err != nil {
			panic(fmt.Sprintf("set %s: %v", name, err))
		}
	}
}
