// accountlisting_integration_test.go drives the account cells of the `list --text` listing over a hubforge hub:
// what each entry's cell takes from the row its worktree holds and from the hub's letters.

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

// TestListedAccountCells pins the account cell the listing reads for each entry.
// A task with a row shows the row's account number with the hub letter that maps to it now.
// The letter the row recorded, and the row's setting or pin, change nothing.
// A task with no row, an entry that is no task and the root show none.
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
	for _, slug := range []string{"remapped", "pinned", "idle", "idea"} {
		hubforge.AddPairWith(t, h, slug, fabricengine.AddOptions{SkipPush: true})
	}
	// The hub lists its letters, so the cells follow the list and never this machine's registry.
	write(configengine.ConfigFile(fabriclayout.BoltDir(h.Location.HubPath), "claude"), "account_letters: [A, B, C]\n")
	write(filepath.Join(fabriclayout.ClaudeAccountsDir(h.Location.HubPath), lymdirs.ClaudeAccountsFileName), `{"rows":{`+
		`"remapped":{"value":"auto","letter":"C","account":"2"},`+
		`"pinned":{"value":"A","letter":"A","account":"1","pinned":true},`+
		`"idea":{"value":"A","letter":"A","account":"1"}}}`)

	listed := []boardengine.BriefTask{
		{Slug: boardengine.RootSubject, Kind: boardengine.KindProject},
		{Slug: "remapped", Kind: boardengine.KindTask},
		{Slug: "pinned", Kind: boardengine.KindTask},
		{Slug: "idle", Kind: boardengine.KindTask},
		{Slug: "idea", Kind: boardengine.KindNote},
	}
	want := map[string]string{
		"remapped": "account B [2]",
		"pinned":   "account A [1]",
	}
	if diff := cmp.Diff(want, listedAccountCells(h.Location, listed)); diff != "" {
		t.Errorf("listedAccountCells() mismatch (-want +got):\n%s", diff)
	}
}
