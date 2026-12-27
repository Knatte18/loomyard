// clipboard_test.go covers which clipboard tool a client's environment gets.

package reedengine

import (
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestClipboardArgv_WritesOnlyTheClientsOwnDesktop(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const wayland, x11 = "WAYLAND_DISPLAY=wayland-0", "DISPLAY=:0"
	xclip := []string{"/bin/xclip", "-selection", "clipboard", "-in"}
	tests := []struct {
		name      string
		environ   []string
		installed []string
		want      []string
	}{
		{"Wayland", []string{wayland, x11}, []string{"wl-copy", "xclip"}, []string{"/bin/wl-copy", "--type", "text/plain"}},
		{"WaylandWithOnlyAnX11Tool", []string{wayland, x11}, []string{"xclip", "xsel"}, xclip},
		{"X11WithAWaylandToolInstalled", []string{x11}, []string{"wl-copy", "xclip"}, xclip},
		{"X11WithOnlyXsel", []string{x11}, []string{"xsel"}, []string{"/bin/xsel", "--clipboard", "--input"}},
		{"SSHWithAForwardedDisplay", []string{x11, "SSH_CONNECTION=10.0.0.2 50000 10.0.0.1 22"}, []string{"xclip"}, nil},
		{"NoDisplay", nil, []string{"wl-copy", "xclip", "xsel"}, nil},
		{"NoTool", []string{wayland, x11}, nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			find := func(tool, path string) string {
				if path == "/bin" && slices.Contains(tt.installed, tool) {
					return "/bin/" + tool
				}
				return ""
			}
			if got := clipboardArgv(append([]string{"PATH=/bin"}, tt.environ...), find); !slices.Equal(got, tt.want) {
				t.Errorf("clipboardArgv(%q) = %q; want %q", tt.environ, got, tt.want)
			}
		})
	}
}
