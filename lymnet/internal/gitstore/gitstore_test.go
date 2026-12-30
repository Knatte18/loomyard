package gitstore_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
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

	ctx := context.Background()
	source, taking, out := t.TempDir(), t.TempDir(), t.TempDir()
	run(source, "", "init", "-q")
	files := []struct {
		name, content string
		mode          os.FileMode
	}{
		{"plain.txt", "plain\n", 0o600},
		{"tool.sh", "#!/bin/sh\n", 0o700},
		{"crlf.txt", "first\nsecond\n", 0o600},
		{"ident.txt", "$Id$\n", 0o600},
		{"encoded.txt", "text\n", 0o600},
	}
	for _, file := range files {
		if err := os.WriteFile(filepath.Join(source, file.name), []byte(file.content), file.mode); err != nil {
			t.Fatal(err)
		}
	}
	run(source, "", "add", "--all")
	// Added after the files, so the blobs hold the files' bytes and only a checkout could convert them.
	attributes := "crlf.txt text eol=crlf\nident.txt ident\nencoded.txt working-tree-encoding=UTF-16\n"
	if err := os.WriteFile(filepath.Join(source, ".gitattributes"), []byte(attributes), 0o600); err != nil {
		t.Fatal(err)
	}
	run(source, "", "add", ".gitattributes")
	tree := strings.TrimSpace(run(source, "", "write-tree"))
	pack := run(source, tree+"\n", "pack-objects", "--stdout", "--revs")

	if err := gitstore.InitEmpty(ctx, taking, []string{"*.log", "build/"}); err != nil {
		t.Fatalf("InitEmpty() = %v; want nil", err)
	}
	excludes, err := os.ReadFile(filepath.Join(taking, ".git", "info", "exclude"))
	if want := "*.log\nbuild/\n"; err != nil || string(excludes) != want {
		t.Errorf("the exclude file = %q, %v; want %q", excludes, err, want)
	}
	if err := gitstore.TakePack(ctx, taking, []byte(pack)); err != nil {
		t.Fatalf("TakePack() = %v; want nil", err)
	}
	index := filepath.Join(t.TempDir(), "index")
	if err := gitstore.CheckOutTree(ctx, taking, tree, out, index); err != nil {
		t.Fatalf("CheckOutTree() = %v; want nil", err)
	}
	for _, file := range files {
		path := filepath.Join(out, file.name)
		content, err := os.ReadFile(path)
		if err != nil || string(content) != file.content {
			t.Errorf("%s holds %q, %v; want %q", file.name, content, err, file.content)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if executable, want := info.Mode()&0o100 != 0, file.mode&0o100 != 0; executable != want {
			t.Errorf("%s has mode %v; executable = %v, want %v", file.name, info.Mode(), executable, want)
		}
	}
	if _, err := os.Lstat(index); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Lstat() of the index file = %v; want fs.ErrNotExist", err)
	}
	if err := gitstore.TakePack(ctx, taking, []byte("no pack")); err == nil {
		t.Error("TakePack(garbage) = nil; want an error")
	}
	if line, err := gitstore.VersionLine(ctx); err != nil || !strings.HasPrefix(line, "git version ") || strings.HasSuffix(line, "\n") {
		t.Errorf("VersionLine() = %q, %v; want git's trimmed version line", line, err)
	}
}
