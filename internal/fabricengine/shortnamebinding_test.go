// shortnamebinding_test.go covers the .lym-shortname record's read and write helpers.

package fabricengine

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

//testtiming:keep the shortname record round-tripping through its file; coverage of its blocks by other tests does not show an assertion of this
func TestShortnameRecord_RoundTrip(t *testing.T) {
	tiergate.Require(t, 0)
	dir := t.TempDir()
	if err := WriteShortname(dir, "lx"); err != nil {
		t.Fatalf("WriteShortname() error = %v; want nil", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, fabriclayout.ShortnameFileName))
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "lx\n" {
		t.Errorf("record = %q; want %q", raw, "lx\n")
	}
	if shortname, found := ReadShortname(dir); !found || shortname != "lx" {
		t.Errorf("ReadShortname() = %q, %v; want %q, true", shortname, found, "lx")
	}
}

func TestReadShortname_NotFound(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name    string
		content *string
	}{
		{name: "absent"},
		{name: "blank", content: ptr("  \n")},
		{name: "grammar", content: ptr("LX-1\n")},
		{name: "too short", content: ptr("a\n")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if tt.content != nil {
				if err := os.WriteFile(filepath.Join(dir, fabriclayout.ShortnameFileName), []byte(*tt.content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if shortname, found := ReadShortname(dir); found || shortname != "" {
				t.Errorf("ReadShortname() = %q, %v; want empty, false", shortname, found)
			}
		})
	}
}

func ptr(s string) *string { return &s }
