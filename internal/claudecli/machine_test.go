// machine_test.go covers the confinement the operator's session that `lym claude login` and `run` start gets in a hub.

package claudecli

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// TestOperatorLaunchInTenter pins the records worktree a confined start fills in a hub.
// It pins that the session gets a shell level beside the variables its launch names for a start inside tenter.
// It pins a refusal of a start asked for from inside a tent.
// It pins a refusal in place of an unconfined start once the config fails to load.
// On a kernel that cannot enforce tenter's grants it pins the unchanged launch with no warning instead.
// It is not parallel: it sets PATH to reach a stand-in for tenter, and it sets the tent mark.
// It also sets HOME, under which a start creates the hub's agent cache.
func TestOperatorLaunchInTenter(t *testing.T) {
	tiergate.Require(t, 1)
	stubDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(stubDir, tenting.Program), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", stubDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv(tenting.InsideEnv, "")

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	dirs := fabricengine.ConfigDirs(h.Location)
	pairs := []yamlengine.KV{{Key: shuttleengine.TentingKey, Value: "true"}}
	if _, err := configengine.Set(dirs, shuttleengine.ConfigSpec(), configengine.LayerDefault, pairs); err != nil {
		t.Fatal(err)
	}
	configDir := tenting.ConfigDirOf(dirs.Board)
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(configDir, "grants.yaml"), []byte("placeholders:\n  agent_cache: {kind: dir}\n  records: {kind: dir}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	var startWarnings bytes.Buffer
	launch := shuttleengine.OperatorLaunch{Binary: "claude", TentEnv: map[string]string{"ENGINE_QUIET": "1"}}
	confined, err := operatorLaunchInTenter(launch, h.Location, &startWarnings)
	if tenting.KernelEnforces() {
		for _, want := range []string{"records=" + fabricengine.RecordsWorktree(h.Location), "SHLVL=1", "ENGINE_QUIET=1"} {
			if err != nil || !slices.Contains(confined.Args, want) {
				t.Errorf("operatorLaunchInTenter() = %+v, %v; want the argument %q", confined, err, want)
			}
		}
	} else if err != nil || confined.Binary != "claude" || len(confined.Args) != 0 || startWarnings.Len() != 0 {
		t.Errorf("operatorLaunchInTenter() = %+v, %v, stderr %q; want the launch unchanged and no warning", confined, err, startWarnings.String())
	}

	t.Setenv(tenting.InsideEnv, "1")
	nested, err := operatorLaunchInTenter(shuttleengine.OperatorLaunch{Binary: "claude"}, h.Location, &startWarnings)
	if tenting.KernelEnforces() && (err == nil || !strings.Contains(err.Error(), "from inside a tent") || !strings.Contains(err.Error(), "way forward:")) {
		t.Errorf("operatorLaunchInTenter() inside a tent = %+v, %v; want a refusal that names a way forward", nested, err)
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
