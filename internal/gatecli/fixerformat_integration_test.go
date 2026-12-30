// fixerformat_integration_test.go covers the formatting of the files a card gate's cold fixer left.
// It runs over a real git repository.

package gatecli

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestFormatFixerEdits_KeepsTheCardsWorkUncommitted(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const unformatted, formatted = "package a\n\nvar x =1\n", "package a\n\nvar x = 1\n"
	root := t.TempDir()
	gitkit.Git(t, root, "init", "-q")
	gitkit.CommitFile(t, root, "untouched.go", unformatted, "a file nobody edits")
	gitkit.CommitFile(t, root, "card.go", "package a\n", "a file the card edits")
	gitkit.CommitFile(t, root, "tidy.go", "package a\n", "a file the card edits and leaves formatted")
	plankit.WriteTree(t, root, map[string]string{"card.go": unformatted, "new/card.go": unformatted, "tidy.go": formatted})
	before := treeIdentityAt(root)
	contentBefore, err := readWorktreeContent(root)
	if err != nil {
		t.Fatal(err)
	}
	gitkit.CommitFile(t, root, "fixed_test.go", unformatted, "fix: the fixer's own commit")
	plankit.WriteTree(t, root, map[string]string{"new/card.go": unformatted + "\nvar y = 2\n"})
	contentAfter, err := readWorktreeContent(root)
	if err != nil {
		t.Fatal(err)
	}
	if changed, err := changedFiles(root, contentBefore, contentAfter); err != nil || !slices.Equal(changed, []string{"fixed_test.go", "new/card.go"}) {
		t.Errorf("changedFiles() = %q, %v; want the committed file and the card's file edited again", changed, err)
	}
	plankit.WriteTree(t, root, map[string]string{"new/card.go": unformatted})

	if !formatFixerEdits(context.Background(), nil, root, t.TempDir(), before, treeIdentityAt(root)) {
		t.Error("formatFixerEdits() = false; want true for rewritten files")
	}

	for file, want := range map[string]string{"fixed_test.go": formatted, "card.go": formatted, "new/card.go": formatted, "tidy.go": formatted, "untouched.go": unformatted} {
		got, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file)))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Errorf("%s = %q; want %q", file, got, want)
		}
	}
	after := treeIdentityAt(root)
	if !slices.Equal(after.Dirty, before.Dirty) {
		t.Errorf("dirty paths = %q; want the card's own work alone, %q", after.Dirty, before.Dirty)
	}
	if formatFixerEdits(context.Background(), nil, root, t.TempDir(), before, after) {
		t.Error("formatFixerEdits() over formatted files = true; want false")
	}
}
