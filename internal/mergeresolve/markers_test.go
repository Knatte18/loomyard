package mergeresolve

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestScanMarked(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// content is written to f.txt, unless asDirectory or absent is set.
		content     string
		asDirectory bool
		absent      bool
		want        []string
	}{
		{name: "ours marker", content: "<<<<<<< HEAD\nmine\n", want: []string{"f.txt"}},
		{name: "middle marker", content: "=======\n", want: []string{"f.txt"}},
		{name: "theirs marker", content: ">>>>>>> feature\ntheirs\n", want: []string{"f.txt"}},
		{name: "mid-line marker passes", content: "note: this line mentions <<<<<<< HEAD only in passing\nordinary content\n"},
		{name: "marker after a line of several MiB", content: strings.Repeat("a", 3<<20) + "\n<<<<<<< HEAD\nmine\n", want: []string{"f.txt"}},
		{name: "mid-line marker in a line of several MiB passes", content: "a" + strings.Repeat("=", 3<<20) + "\nordinary content\n"},
		{name: "absent file holds no marker", absent: true},
		{name: "a path that is no regular file holds no marker", asDirectory: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			switch {
			case tt.asDirectory:
				if err := os.Mkdir(filepath.Join(dir, "f.txt"), 0o755); err != nil {
					t.Fatalf("Mkdir: %v", err)
				}
			case !tt.absent:
				if err := os.WriteFile(filepath.Join(dir, "f.txt"), []byte(tt.content), 0o644); err != nil {
					t.Fatalf("WriteFile: %v", err)
				}
			}

			marked, err := scanMarked(dir, []string{"f.txt"})
			if err != nil {
				t.Fatalf("scanMarked() error = %v; want nil", err)
			}
			if len(marked) != len(tt.want) || (len(tt.want) == 1 && marked[0] != tt.want[0]) {
				t.Errorf("scanMarked() = %v; want %v", marked, tt.want)
			}
		})
	}
}
