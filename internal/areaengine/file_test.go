// file_test.go covers the area file's reader and writer and the names of the area's directories.

package areaengine_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestFile covers the area file's round trip, the files LoadFile refuses and the area's directory names.
func TestFile(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("WrittenFileLoadsBackEqual", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), "area.yaml")
		want := areaengine.File{
			Read:            []string{"/usr", "/opt/go"},
			Write:           []string{"/srv/scratch"},
			Exec:            []string{"/usr/bin"},
			Connect:         []string{"/run/sock"},
			Tmux:            "/usr/bin/tmux",
			Shortname:       "hub",
			Repository:      "github.com/o/r",
			Deploy:          "make deploy",
			DeployBranch:    "main",
			WindowPlacement: "next",
		}
		if err := areaengine.WriteFile(path, want); err != nil {
			t.Fatalf("WriteFile() error = %v; want nil", err)
		}
		got, err := areaengine.LoadFile(path)
		if err != nil {
			t.Fatalf("LoadFile() error = %v; want nil", err)
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("LoadFile() mismatch (-want +got):\n%s", diff)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("area file mode = %v; want 0600", info.Mode().Perm())
		}
	})

	refused := []struct {
		name    string
		content string
		want    string
	}{
		{"BarrierKey", "shortname: hub\nbarrier: true\n", "barrier"},
		{"RelativeReadEntry", "shortname: hub\nread:\n  - usr/lib\n", "usr/lib"},
		{"UncleanWriteEntry", "shortname: hub\nwrite:\n  - /a/../b\n", "/a/../b"},
		{"RelativeTmux", "shortname: hub\ntmux: tmux\n", "tmux"},
		{"NoShortname", "read:\n  - /usr\n", "shortname"},
		{"UnknownWindowPlacement", "shortname: hub\nwindow_placement: sideways\n", "sideways"},
	}
	for _, tt := range refused {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "area.yaml")
			if err := os.WriteFile(path, []byte(tt.content), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := areaengine.LoadFile(path)
			if err == nil || !strings.Contains(err.Error(), tt.want) || !strings.Contains(err.Error(), path) {
				t.Errorf("LoadFile() error = %v; want one naming %q and %s", err, tt.want, path)
			}
		})
	}

	placements := []struct {
		name    string
		content string
		want    string
	}{
		{"NoWindowPlacementPlacesFromTheSameDesktop", "shortname: hub\n", "same"},
		{"WindowPlacementOffIsKept", "shortname: hub\nwindow_placement: \"off\"\n", "off"},
	}
	for _, tt := range placements {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "area.yaml")
			if err := os.WriteFile(path, []byte(tt.content), 0o600); err != nil {
				t.Fatal(err)
			}
			file, err := areaengine.LoadFile(path)
			if err != nil {
				t.Fatalf("LoadFile() error = %v; want nil", err)
			}
			if got := file.PlacementMode(); got != tt.want {
				t.Errorf("PlacementMode() = %q; want %q", got, tt.want)
			}
		})
	}

	t.Run("MissingFile", func(t *testing.T) {
		t.Parallel()
		if _, err := areaengine.LoadFile(filepath.Join(t.TempDir(), "absent.yaml")); err == nil {
			t.Error("LoadFile() error = nil; want an error for a missing file")
		}
	})

	const key = "lym-hub-0123abcd"
	names := []struct {
		name string
		got  string
		want string
	}{
		{"StateDir", areaengine.StateDir("/s", key), "/s/area/lym-hub-0123abcd"},
		{"SupervisorSocket", areaengine.SupervisorSocket("/s/area/lym-hub-0123abcd"), "/s/area/lym-hub-0123abcd/supervisor.sock"},
		{"TokenFile", areaengine.TokenFile("/c/lym", key), "/c/lym/area-token-lym-hub-0123abcd/token"},
		{"HubAreaDir", areaengine.HubAreaDir("/h"), "/h/" + lymdirs.BoltDirName + "/.lym/area"},
	}
	for _, tt := range names {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if tt.got != tt.want {
				t.Errorf("%s = %q; want %q", tt.name, tt.got, tt.want)
			}
		})
	}
}
