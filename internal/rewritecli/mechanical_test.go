// mechanical_test.go drives `lym rewrite reflow` and `lym rewrite swap` over files outside any repository.

package rewritecli_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestReflowAndSwapEditOnlyTheFilesTheyMay(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir := t.TempDir()
	const latin1 = "One host. Two h\xf8st.\n"
	files := map[string]string{
		"a.md": "One host. Two.\n", "docs/b.md": "One. Two.\n", "docs/latin1.md": latin1, "docs/sub.md/c.txt": "host. Two.\n",
	}
	for name, content := range files {
		filekit.Write(t, filepath.Join(dir, name), content)
	}
	if err := os.Chmod(filepath.Join(dir, "a.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	for link, target := range map[string]string{"link.md": "a.md", "broken.md": "gone.md"} {
		if err := os.Symlink(target, filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	requireFiles := func(step string) {
		t.Helper()
		for name, want := range files {
			if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(got) != want {
				t.Errorf("after %s, %s holds %q (%v); want %q", step, name, got, err, want)
			}
		}
	}
	requireField := func(raw map[string]any, field string, want any) {
		t.Helper()
		if !reflect.DeepEqual(raw[field], want) {
			t.Errorf("%s = %v; want %v", field, raw[field], want)
		}
	}
	refused := []any{map[string]any{"path": "docs/latin1.md", "reason": "the file is not UTF-8 text"}}

	envelope.RequireErr(t, run(dir, "reflow", "a.md", "missing.md"), "missing.md")
	unusable := envelope.RequireErr(t, run(dir, "reflow", "--dry-run", "a.md", "docs", "broken.md"), "refused")
	requireField(unusable.Raw, "changed", []any{"a.md"})
	var unusablePaths []any
	entries, _ := unusable.Raw["refused"].([]any)
	for _, entry := range entries {
		file, _ := entry.(map[string]any)
		unusablePaths = append(unusablePaths, file["path"])
	}
	if want := []any{"docs", "broken.md"}; !reflect.DeepEqual(unusablePaths, want) {
		t.Errorf("refused paths = %v; want %v", unusablePaths, want)
	}
	envelope.RequireErr(t, run(dir, "swap", "host", "code tree", "a.md"), "code tree")
	envelope.RequireErr(t, run(dir, "swap", "host", "pair", "--skip", "(", "a.md"), "--skip")
	dry := envelope.RequireErr(t, run(dir, "reflow", "--dry-run", "link.md", "a.md", "docs/*.md"), "refused")
	requireField(dry.Raw, "changed", []any{"link.md", "docs/b.md"})
	requireField(dry.Raw, "refused", refused)
	requireFiles("calls that may write nothing")

	reflowed := envelope.RequireErr(t, run(dir, "reflow", "link.md", "a.md", "docs/*.md"), "refused")
	requireField(reflowed.Raw, "refused", refused)
	files["a.md"], files["docs/b.md"] = "One host.\nTwo.\n", "One.\nTwo.\n"
	requireFiles("reflow")

	swapped := envelope.RequireErr(t, run(dir, "swap", "host", "pair", "a.md", "docs/*.md"), "refused")
	requireField(swapped.Raw, "changed", []any{"a.md"})
	requireField(swapped.Raw, "unchanged", float64(1))
	requireField(swapped.Raw, "refused", refused)
	files["a.md"] = "One pair.\nTwo.\n"
	requireFiles("swap")

	filekit.Write(t, filepath.Join(dir, "a.md"), "hosts\n")
	doubtful := envelope.RequireErr(t, run(dir, "swap", "host", "pair", "a.md"), "doubtful")
	requireField(doubtful.Raw, "doubtful", []any{map[string]any{"path": "a.md", "line_number": float64(1), "text": "hosts"}})
	envelope.RequireOK(t, run(dir, "swap", "host", "pair", "--skip", "^hosts$", "a.md"))

	link, err := os.Lstat(filepath.Join(dir, "link.md"))
	if err != nil || link.Mode()&os.ModeSymlink == 0 {
		t.Errorf("link.md = %v (%v); want it still a link", link, err)
	}
	if info, err := os.Stat(filepath.Join(dir, "a.md")); err != nil || info.Mode().Perm() != 0o755 {
		t.Errorf("a.md = %v (%v); want its mode 0755 kept", info, err)
	}
}
