// version_test.go drives the pure `-V` parser and the versionAtLeast comparator in version.go.
// It feeds the parser psmux's output shape and malformed input.
// It also covers every relevant versionAtLeast boundary.

package reedengine

import "testing"

import "github.com/Knatte18/loomyard/internal/testkit/tiergate"

func TestParseTmuxVersionWindows(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name    string
		out     string
		want    [3]int
		wantErr bool
	}{
		{"valid Windows tmux-port (psmux) -V line", "psmux 3.3.4\n", [3]int{3, 3, 4}, false},
		{"malformed input", "psmux dev-build\n", [3]int{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseTmuxVersionWindows(tt.out)
			if (err != nil) != tt.wantErr {
				t.Fatalf("parseTmuxVersionWindows(%q) error = %v, wantErr %v", tt.out, err, tt.wantErr)
			}
			if err == nil && got != tt.want {
				t.Errorf("parseTmuxVersionWindows(%q) = %v, want %v", tt.out, got, tt.want)
			}
		})
	}
}

func TestVersionAtLeast(t *testing.T) {
	tiergate.Require(t, 0)
	pin := [3]int{3, 3, 3}
	tests := []struct {
		name string
		got  [3]int
		min  [3]int
		want bool
	}{
		{"above pin", [3]int{3, 3, 4}, pin, true},
		{"at pin", [3]int{3, 3, 3}, pin, true},
		{"below pin", [3]int{3, 3, 2}, pin, false},
		{"below pin on minor", [3]int{3, 2, 9}, pin, false},
		{"above pin on major", [3]int{4, 0, 0}, pin, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := versionAtLeast(tt.got, tt.min); got != tt.want {
				t.Errorf("versionAtLeast(%v, %v) = %v, want %v", tt.got, tt.min, got, tt.want)
			}
		})
	}
}
