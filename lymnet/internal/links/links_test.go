// links_test.go tests the creating and copying of symlinks.

package links_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/lymnet/internal/links"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestLinks(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	dir := t.TempDir()

	nested := filepath.Join(dir, "a", "b", "link")
	if err := links.Create(nested, "target"); err != nil {
		t.Fatalf("Create(%s) = %v; want nil", nested, err)
	}
	assertLinkText(t, nested, "target")

	held := filepath.Join(dir, "held")
	if err := os.WriteFile(held, []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := links.Create(held, "target"); err == nil || !strings.Contains(err.Error(), held) {
		t.Errorf("Create over a file = %v; want an error naming %s", err, held)
	}
	if data, err := os.ReadFile(held); err != nil || string(data) != "kept" {
		t.Errorf("held file = %q, %v; want %q", data, err, "kept")
	}

	// Neither text names anything that exists.
	for name, text := range map[string]string{
		"relative": filepath.Join("..", "sibling"),
		"dangling": filepath.Join(dir, "missing"),
	} {
		source := filepath.Join(dir, name+"-source")
		if err := os.Symlink(text, source); err != nil {
			t.Fatal(err)
		}
		copied := filepath.Join(dir, "copies", name)
		if err := links.Copy(source, copied); err != nil {
			t.Fatalf("Copy(%s) = %v; want nil", name, err)
		}
		assertLinkText(t, copied, text)
	}
}

// assertLinkText reports a test error unless link is a symlink whose text is want.
func assertLinkText(t *testing.T, link, want string) {
	t.Helper()
	if got, err := os.Readlink(link); err != nil || got != want {
		t.Errorf("Readlink(%s) = %q, %v; want %q", link, got, err, want)
	}
}
