// cli_test.go checks what the move verb tells the move of its caller: its arguments, working directory and session.

package hubcli_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubcli"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestMoveVerb_ReadsItsCallersFolderAndSession(t *testing.T) {
	// Not parallel: the rows set the session's name in the environment.
	tiergate.Require(t, 0)
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolve the temp dir: %v", err)
	}
	filekit.Write(t, filepath.Join(base, "shop-LYMHUB", fabriclayout.BoltDirName, ".git"), "gitdir: ../gone\n")
	if err := os.Mkdir(filepath.Join(base, "new"), 0o755); err != nil {
		t.Fatalf("make the new parent folder: %v", err)
	}

	tests := []struct {
		name    string
		session string
		cwd     string
		args    []string
		want    string
	}{
		{"AnAgentSessionIsRefused", "tst:task:darn", base, []string{"shop-LYMHUB", "new"}, "the agent session tst:task:darn"},
		{"RelativePathsAreReadFromTheWorkingDirectory", "", base, []string{"shop-LYMHUB", "."}, "already stands at " + filepath.Join(base, "shop-LYMHUB")},
		{"AWorkingDirectoryInTheHubIsRefused", "", filepath.Join(base, "shop-LYMHUB", fabriclayout.BoltDirName), []string{"..", "../../new"}, "lies inside the hub"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(agentname.StrandNameEnv, tt.session)
			var out bytes.Buffer

			code := clihelp.ExecuteIn(hubcli.Command(), tt.cwd, &out, append([]string{"move"}, tt.args...))

			if code != 1 {
				t.Errorf("lym hub move %v = exit %d; want 1", tt.args, code)
			}
			envelope.RequireErr(t, out.String(), tt.want)
		})
	}
}
