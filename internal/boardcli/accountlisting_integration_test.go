// accountlisting_integration_test.go drives the account cells of the board over a hubforge hub:
// what each entry's cell of the `list --text` listing takes from the row its worktree holds and from the hub's letters,
// and that the rendered board shows a running task's account once the task takes it, with no board write.

package boardcli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/testkit/accountkit"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/pollkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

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

	// A running task that takes its first account shows it on the rendered board, though nothing writes the board.
	boardkit.WriteBoard(t, h.BoardDir(),
		`{"id":0,"slug":"idle","title":"Idle","kind":"task","labels":["bug"],"status":"running"}`)
	home := t.TempDir()
	if err := accountkit.SeedLoggedInAccount(home); err != nil {
		t.Fatal(err)
	}
	env := []string{
		"HOME=" + home,
		standalonestate.StateHomeEnv + "=" + t.TempDir(),
		agentname.StrandNameEnv + "=",
		"FABRIC_SKIP_PUSH=1",
		"BOARD_SKIP_GIT=1",
	}
	out, code, err := lymbin.RunWithEnv(lymbin.Build(t), h.PairCodeWorktree("idle"), env, time.Minute, "claude", "account", "set", "A")
	if err != nil || code != 0 {
		t.Fatalf("lym claude account set A = exit %d, %v:\n%s", code, err, out)
	}
	// The verb registers the render it starts before it exits, so an empty record means the render has ended.
	pollkit.WaitFor(t, time.Minute, 10*time.Millisecond, "the board's render to end", func() bool {
		live, err := runproc.List(fabriclayout.RunProcDir(h.Location.HubPath), runproc.HubOwner)
		return err == nil && len(live) == 0
	})
	readme, err := os.ReadFile(filepath.Join(h.BoardDir(), "README.md"))
	if err != nil || !strings.Contains(string(readme), "`A [1]`") {
		t.Errorf("README.md after the task took account A = %v:\n%s\nwant it to hold the account cell `A [1]`", err, readme)
	}
}
