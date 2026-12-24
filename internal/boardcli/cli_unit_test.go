// cli_unit_test.go holds the boardcli CLI tests that never reach layout resolution.
// They spawn no git repo and seed no board config, so they stay in the untagged Tier 1 loop.
// runCLI lives here because the untagged build must expose it to the integration-tagged cli_test.go.

package boardcli_test

import (
	"bytes"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardcli"
	"github.com/Knatte18/loomyard/internal/clihelp"
)

// runCLI runs the board command with args and returns its exit code and the JSON it wrote.
// The caller must first call `seedCwd`, or otherwise set up the working directory and a repository,
// and must set the environment variable `BOARD_SKIP_GIT`.
func runCLI(t *testing.T, args ...string) (exitCode int, stdout string) {
	t.Helper()

	var buf bytes.Buffer
	code := clihelp.Execute(boardcli.Command(), &buf, args)
	return code, buf.String()
}
