// layout_test.go covers the layouts' validation and stylesheet, and the filtered hubs panel.

package hubview

import (
	"math"
	"net/url"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/viewconfig"
)

func TestValidateLayouts(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("ShippedTemplatePasses", func(t *testing.T) {
		t.Parallel()
		cfg, err := viewconfig.LoadConfig(configengine.Dirs{Board: t.TempDir()})
		if err != nil {
			t.Fatalf("LoadConfig() error = %v", err)
		}
		if len(cfg.Layouts) != 1 {
			t.Fatalf("LoadConfig() layouts = %v; want one", cfg.Layouts)
		}
		if got := layoutSegment(cfg.Layouts[0]); got != "now" {
			t.Errorf("layoutSegment() = %q; want %q", got, "now")
		}
		if err := validateLayout(cfg, 0); err != nil {
			t.Errorf("validateLayout() error = %v; want nil", err)
		}
	})

	good := viewconfig.Layout{Name: "Good", Tiles: []viewconfig.Tile{{Panel: "hubs", Width: 4, Height: 2}}}
	var misspelt viewconfig.Tile
	if err := yaml.Unmarshal([]byte("{panel: hubs, colum: 6, width: 4, height: 2}"), &misspelt); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}
	refusals := []struct {
		name string
		tile viewconfig.Tile
		want string
	}{
		{"BelowSmallestSize", viewconfig.Tile{Panel: "hubs", Width: 3, Height: 2}, "width of at least 4"},
		{"UnknownPanel", viewconfig.Tile{Panel: "nope", Width: 4, Height: 2}, "one of: farm, gate-runs, hubs, inbox"},
		{"PastTheLastColumn", viewconfig.Tile{Panel: "hubs", Col: 10, Width: 4, Height: 2}, "12 columns"},
		{"ColumnAtTheIntegerMaximum", viewconfig.Tile{Panel: "hubs", Col: math.MaxInt, Width: 4, Height: 2}, "12 columns"},
		{"MisspeltKey", misspelt, "unknown keys colum"},
	}
	for _, tt := range refusals {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			bad := viewconfig.Layout{Name: "Bad", Tiles: []viewconfig.Tile{tt.tile}}
			cfg := viewconfig.Config{Layouts: []viewconfig.Layout{good, bad}}
			if err := validateLayout(cfg, 0); err != nil {
				t.Errorf("validateLayout(good) error = %v; want nil", err)
			}
			err := validateLayout(cfg, 1)
			if err == nil {
				t.Fatal("validateLayout(bad) error = nil; want a refusal")
			}
			panel := `(panel "` + tt.tile.Panel + `")`
			for _, want := range []string{`layout "Bad"`, "tile 0", panel, tt.want, "view.layouts"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("validateLayout(bad) error = %q; want it to hold %q", err, want)
				}
			}
		})
	}

	t.Run("StylesheetPlacesEachTile", func(t *testing.T) {
		t.Parallel()
		layout := viewconfig.Layout{Tiles: []viewconfig.Tile{
			{Width: 12, Height: 3},
			{Col: 6, Row: 3, Width: 6, Height: 2},
		}}
		want := ".tile-0 { grid-column: 1 / span 12; grid-row: 1 / span 3; }\n" +
			".tile-1 { grid-column: 7 / span 6; grid-row: 4 / span 2; }\n"
		if got := string(layoutStylesheet(layout)); got != want {
			t.Errorf("layoutStylesheet() = %q; want %q", got, want)
		}
	})

	t.Run("HubsPanelFiltersUnreadable", func(t *testing.T) {
		t.Parallel()
		readable := Hub{Shortname: "good", Path: "/hubs/good"}
		broken := Hub{Shortname: "broken", Path: "/hubs/broken", Cause: "no prime resolves"}
		var page strings.Builder
		err := hubsPanel{}.Render(&page, PanelRequest{
			Hub:    readable,
			Hubs:   []Hub{readable, broken},
			Layout: "now",
			Size:   Size{Width: 4, Height: 4},
			Query:  url.Values{"hubs": {"unreadable"}},
		})
		if err != nil {
			t.Fatalf("Render() error = %v", err)
		}
		got := page.String()
		if strings.Contains(got, "/hubs/good") {
			t.Errorf("Render() = %q; want the readable hub left out", got)
		}
		counts := map[string]int{
			"/hubs/broken":                           1,
			"no prime resolves":                      1,
			`hx-get="/h/good/l/now"`:                 1,
			`hx-get="/h/good/l/now?hubs=unreadable"`: 1,
			`hx-target="body"`:                       2,
			`hx-push-url="true"`:                     2,
		}
		for text, want := range counts {
			if n := strings.Count(got, text); n != want {
				t.Errorf("Render() = %q; holds %q %d times, want %d", got, text, n, want)
			}
		}
	})
}
