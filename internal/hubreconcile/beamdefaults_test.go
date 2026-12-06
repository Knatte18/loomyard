// beamdefaults_test.go covers the move of the hub's beam settings where it never reaches the prime's git.

package hubreconcile

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestMoveBeamDefaultsToPrime_KeepsARefusedValueWithoutOpeningThePrime moves a board's refused per-task beam setting.
// The value stays in the board's file and its line is reported.
// The move neither opens the prime nor defers the stamp.
func TestMoveBeamDefaultsToPrime_KeepsARefusedValueWithoutOpeningThePrime(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	board, primeAnchor := t.TempDir(), t.TempDir()
	boardBeam := configengine.ConfigFile(board, "beam")
	const refused = "autonomy: \"maybe\"\n"
	writeConfigFile(t, boardBeam, refused)
	prime := fabriclayout.CodeWorktree{Path: filepath.Join(t.TempDir(), "no-such-prime"), Anchor: primeAnchor, Main: true}

	changed, deferred, lines, err := moveBeamDefaultsToPrime(board, prime, "build")

	if err != nil || changed || deferred {
		t.Fatalf("moveBeamDefaultsToPrime() = (changed %v, deferred %v, err %v); want (false, false, nil)", changed, deferred, err)
	}
	if len(lines) != 1 || !strings.HasPrefix(lines[0], "beam.yaml beam.autonomy: maybe is not a value the key takes") {
		t.Errorf("moveBeamDefaultsToPrime() lines = %q; want one line saying the refused value stays", lines)
	}
	assertConfigFile(t, boardBeam, []byte(refused), "after the move,")
	assertConfigFile(t, configengine.ConfigFile(primeAnchor, "beam"), nil, "after the move,")
}
