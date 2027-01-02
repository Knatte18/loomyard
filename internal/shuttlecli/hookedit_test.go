// hookedit_test.go pins that the hook verbs taking an engine and a file run outside a hub.
// It also pins that hook-edit, which sessions of an older build still run, stays silent and writes no file.

package shuttlecli

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestHookVerbs_RunOutsideAHub(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		verb, engine string
		// wantReport opens the verb's output; empty wants no output at all.
		wantReport string
	}{
		{verb: "hook-edit", engine: "claude"},
		{verb: "hook-edit", engine: "codex"},
		// Hub resolution outside a git repository would print its error envelope in place of the verb's own report.
		{verb: "hook-ask-end", engine: "no-such-engine", wantReport: "shuttle: the engine"},
	}
	for _, tt := range tests {
		t.Run(tt.verb+" "+tt.engine, func(t *testing.T) {
			t.Parallel()
			file := filepath.Join(t.TempDir(), "hook-file")
			command := Command()
			command.SetIn(strings.NewReader(`{"tool_name":"Edit","tool_input":{"file_path":"/w/a.go"}}`))
			var out bytes.Buffer
			code := clihelp.ExecuteIn(command, t.TempDir(), &out, []string{tt.verb, tt.engine, file})
			if code != 0 || !strings.HasPrefix(out.String(), tt.wantReport) || (tt.wantReport == "" && out.Len() != 0) {
				t.Errorf("exit %d, output %q; want exit 0 and output opening %q", code, out.String(), tt.wantReport)
			}
			if _, err := os.Stat(file); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("stat of the verb's file: %v; want no file written", err)
			}
		})
	}
}
