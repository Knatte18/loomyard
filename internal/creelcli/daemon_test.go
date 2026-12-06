// daemon_test.go pins the options the creel daemon is started with.

package creelcli

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestDaemonOptions_FallBackAfterTheModulesStaleBound(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	root := t.TempDir()
	geometry := creelengine.Geometry{Shortname: "ly", HubPath: filepath.Join(root, "hub")}
	opts := daemonOptions(geometry, geometry.HubPath, root, "key")
	if want := 5 * time.Minute; opts.FallbackAfter != want {
		t.Errorf("daemonOptions().FallbackAfter = %v; want %v", opts.FallbackAfter, want)
	}
}
