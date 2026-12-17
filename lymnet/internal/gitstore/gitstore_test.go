package gitstore_test

import (
	"context"
	"strings"
	"testing"

	"github.com/Knatte18/lymnet/internal/gitstore"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// Not parallel: the test sets an environment variable.
func TestGitActsOnTheStoreAlone(t *testing.T) {
	tiercheck.Require(t, 1)
	store, other := t.TempDir(), t.TempDir()
	run := func(dir, stdin string, args ...string) string {
		t.Helper()
		out, err := gitstore.Run(context.Background(), dir, strings.NewReader(stdin), args...)
		if err != nil {
			t.Fatalf("Run(%q) error = %v; want nil", args, err)
		}
		return out
	}
	run(store, "", "init", "-q", "--bare")
	run(other, "", "init", "-q", "--bare")
	t.Setenv("GIT_DIR", other)

	const blob = "blob content\n"
	hash := strings.TrimSpace(run(store, blob, "hash-object", "-w", "--stdin"))

	if got := run(store, "", "cat-file", "blob", hash); got != blob {
		t.Errorf("the store's blob = %q; want %q", got, blob)
	}
	if got, want := run(other, "", "count-objects"), "0 objects, 0 kilobytes\n"; got != want {
		t.Errorf("count-objects in the GIT_DIR store = %q; want %q", got, want)
	}

	_, err := gitstore.Run(context.Background(), store, nil, "cat-file", "-t", "absent")
	if err == nil || !strings.Contains(err.Error(), "git cat-file") || !strings.Contains(err.Error(), "Not a valid object name absent") {
		t.Errorf("Run(cat-file -t absent) error = %v; want the subcommand and git's own text", err)
	}
}
