// machine_test.go covers the confinement the operator's session that `lym claude login` and `run` start gets in a hub.

package claudecli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// TestOperatorLaunchInTenter_AShuttleConfigThatFailsToLoadRefusesTheStart pins a refusal in place of an unconfined start.
// The hub's default layer turns tenting on, and a local file the load refuses sits above it.
func TestOperatorLaunchInTenter_AShuttleConfigThatFailsToLoadRefusesTheStart(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	dirs := fabricengine.ConfigDirs(h.Location)
	pairs := []yamlengine.KV{{Key: shuttleengine.TentingKey, Value: "true"}}
	if _, err := configengine.Set(dirs, shuttleengine.ConfigSpec(), configengine.LayerDefault, pairs); err != nil {
		t.Fatal(err)
	}
	// Only the hub's default layer may set the switch, so the load refuses a local file that turns it off.
	local := configengine.LocalFile(dirs.Anchor, shuttleengine.ConfigSpec().Name)
	if err := os.MkdirAll(filepath.Dir(local), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(local, []byte(shuttleengine.TentingKey+": false\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var stderr bytes.Buffer
	got, err := operatorLaunchInTenter(shuttleengine.OperatorLaunch{Binary: "claude"}, h.Location, &stderr)

	const wantPrefix = "the session does not start: shuttle: read shuttle.tenting: "
	if err == nil || !strings.HasPrefix(err.Error(), wantPrefix) || !strings.Contains(err.Error(), "way forward:") {
		t.Errorf("operatorLaunchInTenter() = %+v, %v; want a refusal opening %q that names a way forward", got, err, wantPrefix)
	}
	if stderr.Len() != 0 {
		t.Errorf("operatorLaunchInTenter() stderr = %q; want no warning, since the session does not start", stderr.String())
	}
}
