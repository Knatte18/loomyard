// areaboot_linux_test.go tests the refusals of a hub whose area.enabled is on while it has no area file.
// The switch is read with no symbolic link followed, which Linux alone offers.

package hubgeom

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestSwitchOnWithoutAreaFileRefusesBootAndSpawn pins the refusals for a hub asking for an area it has no file for.
// Neither its tmux server nor a dobby or creel daemon starts.
// Each refusal names `lym area init`.
// It redirects the user config directory through t.Setenv, which is process-global state, so it does not run in parallel.
func TestSwitchOnWithoutAreaFileRefusesBootAndSpawn(t *testing.T) {
	tiergate.Require(t, 0)
	// A test binary that inherits the tent mark would get the tent refusal instead of the one under test.
	t.Setenv(tenting.InsideEnv, "")
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "LOCALAPPDATA"} {
		t.Setenv(name, t.TempDir())
	}
	hub, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	switchFile := configengine.ConfigFile(fabriclayout.BoltDir(hub), areaengine.ConfigModule)
	mkdir(t, filepath.Dir(switchFile))
	writeFile(t, switchFile, areaengine.EnabledKey+": true\n")

	boot, err := areaBoot(hub)
	if err != nil || boot == nil {
		t.Fatalf("areaBoot(%q) = %v, %v; want a refusing boot", hub, boot != nil, err)
	}
	const why = "lym area init"
	if err := boot(); err == nil || !strings.Contains(err.Error(), why) {
		t.Errorf("the boot error = %v; want a refusal naming %q", err, why)
	}
	if err := RefuseSpawnOutsideArea(hub); err == nil || !strings.Contains(err.Error(), why) {
		t.Errorf("RefuseSpawnOutsideArea(%q) = %v; want a refusal naming %q", hub, err, why)
	}
}
