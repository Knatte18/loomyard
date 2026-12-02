// accountletters_integration_test.go drives the hub-wide account letter list check over a hubforge hub:
// the board's entries and the hub's claude.yaml default layer.

package hubgeom_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/shuttleengine/claudeengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestCheckAccountLetterList_NamesTheEntriesWhoseLetterTheListLacks pins the refusal of a list that lacks a letter.
// The letter is one a board entry names.
// The refusal names the entry holding the letter, and never one holding a legacy number.
func TestCheckAccountLetterList_NamesTheEntriesWhoseLetterTheListLacks(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	board := `{"version":1,"entries":[` +
		`{"id":0,"slug":"by-letter","title":"By letter","kind":"task","labels":["bug"],"account":"B"},` +
		`{"id":1,"slug":"by-number","title":"By number","kind":"task","labels":["bug"],"account":"2"}]}`
	if err := os.WriteFile(filepath.Join(h.BoardDir(), "board.json"), []byte(board), 0o644); err != nil {
		t.Fatalf("write board.json: %v", err)
	}
	claudeLayer := configengine.ConfigFile(h.BoardDir(), "claude")
	if err := os.MkdirAll(filepath.Dir(claudeLayer), 0o755); err != nil {
		t.Fatalf("create the config directory: %v", err)
	}
	list := strings.Replace(claudeengine.ConfigTemplate(), "account_letters: []", "account_letters: [A]", 1)
	if err := os.WriteFile(claudeLayer, []byte(list), 0o644); err != nil {
		t.Fatalf("write the hub's claude.yaml: %v", err)
	}

	err := hubgeom.CheckAccountLetterList(h.BoardDir())
	if err == nil || !strings.Contains(err.Error(), `"by-letter"`) {
		t.Errorf("CheckAccountLetterList() = %v; want a refusal naming the entry \"by-letter\"", err)
	}
	if err != nil && strings.Contains(err.Error(), `"by-number"`) {
		t.Errorf("CheckAccountLetterList() = %v; want no mention of the legacy-number entry \"by-number\"", err)
	}
}
