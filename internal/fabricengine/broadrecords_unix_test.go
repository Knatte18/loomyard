//go:build !windows

// broadrecords_unix_test.go drives the reads of a gone pair's records while the records repository's config breaks.

package fabricengine_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// breakConfigAtRefsRead calls read and makes the config of the repository at root malformed during the call.
// The config breaks when read first opens the repository's packed refs, and read goes on only after that.
// It is whole again once breakConfigAtRefsRead returns.
func breakConfigAtRefsRead(t *testing.T, root string, read func()) {
	t.Helper()
	config := filepath.Join(root, ".git", "config")
	packedRefs := filepath.Join(root, ".git", "packed-refs")
	wholeConfig, err := os.ReadFile(config)
	if err != nil {
		t.Fatalf("read the config: %v", err)
	}
	refs, err := os.ReadFile(packedRefs)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read the packed refs: %v", err)
	}
	pipe, plain := packedRefs+".pipe", packedRefs+".plain"
	filekit.Write(t, plain, string(refs))
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatalf("make the pipe: %v", err)
	}
	if err := os.Rename(pipe, packedRefs); err != nil {
		t.Fatalf("put the pipe in place of the packed refs: %v", err)
	}

	broken := make(chan error, 1)
	go func() {
		// The open blocks until a reader opens the pipe, and that reader then waits for the close.
		writer, err := os.OpenFile(packedRefs, os.O_WRONLY, 0)
		if err != nil {
			broken <- err
			return
		}
		err = errors.Join(
			os.WriteFile(config, []byte("[remote \"origin\n"), 0o644),
			os.Rename(plain, packedRefs),
		)
		_, writeErr := writer.Write(refs)
		broken <- errors.Join(err, writeErr, writer.Close())
	}()

	read()

	// A read that never opened the pipe leaves the writer blocked until this opens it.
	release, err := os.OpenFile(packedRefs, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatalf("open the packed refs: %v", err)
	}
	brokenErr := <-broken
	_ = release.Close()
	if brokenErr != nil {
		t.Fatalf("break the config during the read: %v", brokenErr)
	}
	filekit.Write(t, config, string(wholeConfig))
}

func TestGonePairRecordsReads_FailWhenTheOriginCannotBeRead(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := newBroadHub(t)
	l := h.Location
	root := mustRecordsRepoRoot(t, l)
	const slug, tag, branch, record = "gone", "archive/gone/1", "gone-records", "_lym/record.txt"
	commitFile(t, root, record, "run record\n")
	mustGit(root, "push", "--quiet", "origin", "HEAD:refs/heads/"+branch)
	tagDatedCommit(t, root, tag, "2020-01-01T00:00:00Z", "HEAD^{tree}")
	mustGit(root, "push", "--quiet", "origin", "refs/tags/"+tag)
	mustGit(root, "tag", "--delete", tag)

	reads := []struct {
		name string
		// read reports whether the read found what only origin holds.
		read func() (bool, error)
	}{
		{"SlugRecordsTags", func() (bool, error) {
			tags, err := fabricengine.SlugRecordsTags(l, slug, nil)
			return len(tags) == 1 && tags[0].Name == tag, err
		}},
		{"RecordsBranchFile", func() (bool, error) {
			content, found, err := fabricengine.RecordsBranchFile(l, branch, record)
			return found && string(content) == "run record\n", err
		}},
	}
	for _, tt := range reads {
		breakConfigAtRefsRead(t, root, func() {
			if found, err := tt.read(); err == nil || !strings.Contains(err.Error(), "read the origin of") {
				t.Errorf("%s with an unreadable config = found %v, %v; want the failed read of the origin", tt.name, found, err)
			}
		})
		if found, err := tt.read(); err != nil || !found {
			t.Errorf("%s with the config whole again = found %v, %v; want what origin holds", tt.name, found, err)
		}
	}
}
