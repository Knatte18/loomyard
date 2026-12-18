// serverenviron_test.go pins the kit's server-environment filter against the scrub the engines declare.

package tmuxkit_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

// TestServerEnviron_MatchesEveryEnginesScrub pins what the filter drops.
// That is what every engine's scrub drops, the trace id, the strand name, the parent and the run-process mark.
func TestServerEnviron_MatchesEveryEnginesScrub(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	environ := []string{
		"HOME=/home/x", "CLAUDECODE=1", "CLAUDE_CODE_ENTRYPOINT=cli", "CLAUDE_CONFIG_DIR=/x", "CLAUDE_CODEX=keep", "CODEX_HOME=/home/x/.lym/codex",
		logger.TraceIDEnv + "=abc", "LYM_STRAND_NAME=ab:orch", "LYM_PARENT=ab:driver", pauserecord.RunProcessEnv + "=1", "LYM_OTHER=keep", "PATH=/bin",
	}

	clean, _ := shuttleengines.EnvScrub().Apply(environ)
	var want []string
	for _, entry := range clean {
		switch strings.SplitN(entry, "=", 2)[0] {
		case logger.TraceIDEnv, "LYM_STRAND_NAME", "LYM_PARENT", pauserecord.RunProcessEnv:
		default:
			want = append(want, entry)
		}
	}
	if got := tmuxkit.ServerEnviron(environ); !reflect.DeepEqual(got, want) {
		t.Errorf("ServerEnviron = %q; want %q", got, want)
	}
}
