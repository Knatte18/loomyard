// hookedit_test.go pins the hidden hook-edit verb:
// the record it appends for an edit, its silence on standard output, and the exit code 0 it keeps on every failure.
// It also pins that the hook verbs taking an engine and a file run outside a hub.

package shuttlecli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestHookEditVerb_RunsOutsideAHub(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	for _, verb := range []string{"hook-edit", "hook-ask-end"} {
		var out bytes.Buffer
		code := clihelp.ExecuteIn(Command(), t.TempDir(), &out, []string{verb, "no-such-engine", "unused-file"})
		// Hub resolution outside a git repository would print its error envelope in place of the verb's own report.
		if code != 0 || !strings.HasPrefix(out.String(), "shuttle: the engine") {
			t.Errorf("ExecuteIn(%s) = exit %d, output %q; want exit 0 and the verb's own report", verb, code, out.String())
		}
	}
}

func TestHookEditVerb(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name   string
		engine string
		input  string
		// wantRecord is a text the appended record holds; empty wants nothing appended.
		wantRecord string
		// wantStderr is a text the standard error names; empty wants it empty.
		wantStderr string
	}{
		{name: "AnEditAppendsItsRecord", engine: "claude", input: `{"tool_name":"Edit","tool_input":{"file_path":"/w/a.go"}}`, wantRecord: `"file_path":"/w/a.go"`},
		{name: "UnknownEngineIsReportedAndExitsZero", engine: "no-such-engine", input: "{}", wantStderr: `the engine "no-such-engine" has no edit hook`},
		{name: "MalformedInputIsReportedAndExitsZero", engine: "claude", input: "{not json", wantStderr: "parse the edit hook input"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			recordsPath := filepath.Join(t.TempDir(), shuttleengine.EditRecordsFileName)
			if err := os.WriteFile(recordsPath, nil, 0o644); err != nil {
				t.Fatalf("seed the edit records file: %v", err)
			}

			cmd := hookEditCmd()
			var stdout, stderr bytes.Buffer
			cmd.SetIn(strings.NewReader(tt.input))
			cmd.SetOut(&stdout)
			cmd.SetErr(&stderr)
			cmd.SetArgs([]string{tt.engine, recordsPath})
			if err := cmd.Execute(); err != nil {
				t.Fatalf("Execute() error: %v; want nil on every path", err)
			}

			if stdout.Len() != 0 {
				t.Errorf("standard output = %q; want empty", stdout.String())
			}
			if tt.wantStderr == "" && stderr.Len() != 0 {
				t.Errorf("standard error = %q; want empty", stderr.String())
			}
			if tt.wantStderr != "" && !strings.Contains(stderr.String(), tt.wantStderr) {
				t.Errorf("standard error = %q; want it to name %q", stderr.String(), tt.wantStderr)
			}
			data, err := os.ReadFile(recordsPath)
			if err != nil {
				t.Fatalf("read the edit records file: %v", err)
			}
			if tt.wantRecord == "" && len(data) != 0 {
				t.Errorf("edit records file = %q; want nothing appended", data)
			}
			if tt.wantRecord != "" && !strings.Contains(string(data), tt.wantRecord) {
				t.Errorf("edit records file = %q; want a record holding %s", data, tt.wantRecord)
			}
		})
	}
}
