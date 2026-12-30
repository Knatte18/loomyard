// settings_test.go tests the reading of a module's settings from its layers and its marks for the hub view.

package configengine_test

import (
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestSettings_NameTheValueItsLayerAndTheShippedOne(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const marker = "${env:LYM_SETTINGS_TEST_ABSENT:-low}"
	spec := configengine.Spec{
		Name: layerModule,
		Template: []byte("name: tpl  # what it is called\n" +
			"# how many\n# at once\nslots: 2\n" +
			"area:  # the area\n  on: true\n  deep: " + marker + "  # how deep\n" +
			"list:  # the items\n  - a\n  - b\n" +
			"names: {}  # the operator's own\n" +
			"run: echo\n"),
		PerNameMaps: []string{"names"},
		Categories: map[string]configengine.Category{
			"name": configengine.CategoryNone, "slots": configengine.CategoryMachine, "area": configengine.CategoryNone,
			"list": configengine.CategoryNone, "names": configengine.CategoryNone, "run": configengine.CategoryExecutable,
		},
		// The mark on run has no effect on an executable key, and area.deep has no mark.
		HubView: configengine.HubViewKeys{Writable: []string{"name", "slots", "area.on", "list", "names", "run"}},
	}
	dirs := configengine.Dirs{Anchor: t.TempDir(), Board: t.TempDir(), Prime: true}
	writeLayerFile(t, configengine.ConfigFile(dirs.Board, layerModule), "name: hub\nlist: ['a', b]\nnames:\n  mine: x\ngone: 1\n")
	writeLayerFile(t, configengine.MachineFile(dirs.Board, layerModule), "slots: 4\n")
	writeLayerFile(t, configengine.LocalFile(dirs.Anchor, layerModule), "name: own\n")
	// The anchor's .env is never read in a hub, so area.deep keeps the marker's default.
	writeLayerFile(t, filepath.Join(dirs.Anchor, ".env"), "LYM_SETTINGS_TEST_ABSENT=high\n")

	got, err := configengine.Settings(dirs, spec)
	if err != nil {
		t.Fatalf("Settings() error = %v", err)
	}
	want := []configengine.Setting{
		{
			Path: "name", About: "what it is called", Value: "hub", Layer: configengine.LayerDefault,
			Shipped: "tpl", HasShipped: true, Changed: true, Overridden: true, Writable: true,
		},
		{
			Path: "slots", About: "how many at once", Value: "4", Layer: configengine.LayerMachine,
			Shipped: "2", HasShipped: true, Changed: true, Writable: true,
		},
		{
			Path: "area.on", About: "the area", Value: "true", Boolean: true, Layer: configengine.LayerTemplate,
			Shipped: "true", HasShipped: true, Writable: true,
		},
		{
			Path: "area.deep", About: "how deep", Value: marker, Expanded: "low", HasMarker: true, Layer: configengine.LayerTemplate,
			Shipped: marker, HasShipped: true,
		},
		{
			Path: "list", About: "the items", Value: "['a', b]", Layer: configengine.LayerDefault,
			Shipped: "[a, b]", HasShipped: true, Writable: true,
		},
		{Path: "run", Value: "echo", Layer: configengine.LayerTemplate, Shipped: "echo", HasShipped: true},
		{Path: "names.mine", Value: "x", Layer: configengine.LayerDefault, Changed: true, Writable: true},
	}
	if len(got) != len(want) {
		t.Fatalf("Settings() = %+v; want %d settings", got, len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("Settings()[%d] = %+v; want %+v", i, got[i], want[i])
		}
	}
}
