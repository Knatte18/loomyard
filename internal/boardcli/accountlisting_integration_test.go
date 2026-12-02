// accountlisting_integration_test.go drives the account cells of the `list --text` listing over a hubforge hub:
// what each entry's cell takes from its chain of project links and from the row its worktree holds.

package boardcli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestListedAccountCells pins the account cell the listing resolves for each entry.
// A value from above is marked inherited, and an auto task with a row also shows the letter its latest session took.
// A task's pinned row wins over its entry.
// A row that is no pin shows nothing beside a letter.
// An entry that is no task shows no row.
// A beam not on this machine is named.
func TestListedAccountCells(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(path), err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("WriteFile(%q) = %v; want nil", path, err)
		}
	}
	for _, slug := range []string{"under", "own", "same", "idea"} {
		hubforge.AddPairWith(t, h, slug, fabricengine.AddOptions{SkipPush: true})
	}
	write(configengine.LocalFile(h.Location.AnchorPath(), "beam"), "account: C\n")
	write(filepath.Join(h.BoardDir(), "board.json"), `{"version":1,"entries":[`+
		`{"id":0,"slug":"grp","title":"Grp","kind":"project","labels":["bug"],"account":"auto"},`+
		`{"id":1,"slug":"under","title":"Under","kind":"task","labels":["bug"],"project":"grp"},`+
		`{"id":2,"slug":"own","title":"Own","kind":"task","labels":["bug"],"account":"B"},`+
		`{"id":3,"slug":"same","title":"Same","kind":"task","labels":["bug"],"account":"B"},`+
		`{"id":4,"slug":"idea","title":"Idea","kind":"note","labels":["bug"],"account":"B"},`+
		`{"id":5,"slug":"far-beam","title":"Far","kind":"project","labels":["bug"],"beam":true},`+
		`{"id":6,"slug":"far","title":"Far task","kind":"task","labels":["bug"],"project":"far-beam"}]}`)
	write(filepath.Join(fabriclayout.ClaudeAccountsDir(h.Location.HubPath), lymdirs.ClaudeAccountsFileName), `{"rows":{`+
		`"under":{"value":"auto","letter":"A","account":"1"},`+
		`"own":{"value":"A","letter":"A","account":"1","pinned":true},`+
		`"same":{"value":"B","letter":"B","account":"2"},`+
		`"idea":{"value":"A","letter":"A","account":"1"}}}`)

	listed := []boardengine.BriefTask{
		{Slug: boardengine.RootSubject, Kind: boardengine.KindProject},
		{Slug: "grp", Kind: boardengine.KindProject},
		{Slug: "under", Kind: boardengine.KindTask},
		{Slug: "own", Kind: boardengine.KindTask},
		{Slug: "same", Kind: boardengine.KindTask},
		{Slug: "idea", Kind: boardengine.KindNote},
		{Slug: "far", Kind: boardengine.KindTask},
	}
	want := map[string]string{
		boardengine.RootSubject: "account C",
		"grp":                   "account auto",
		"under":                 "account auto → A (inherited)",
		"own":                   "account A",
		"same":                  "account B",
		"idea":                  "account B",
		"far":                   "account unresolved (beam far-beam not on this machine)",
	}
	if diff := cmp.Diff(want, listedAccountCells(h.Location, h.BoardDir(), listed)); diff != "" {
		t.Errorf("listedAccountCells() mismatch (-want +got):\n%s", diff)
	}
}
