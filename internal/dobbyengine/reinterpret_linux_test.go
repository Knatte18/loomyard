// reinterpret_linux_test.go pins that the rewrite of a worktree's beam.yaml replaces the file in one write.

package dobbyengine

import (
	"bytes"
	"encoding/binary"
	"path/filepath"
	"reflect"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRenameWorktreeValuesMovesACellInOneWrite(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	board, anchor := t.TempDir(), t.TempDir()
	writeBeamLayer(t, board, "max_runs: 5\n")
	markCellsCurrent(t, board)
	writeBeamLayer(t, anchor, "autonomy_cells: {queue-move@halts: operator}\n")
	path := configengine.ConfigFile(anchor, "beam")
	renames := watchRenamesOnto(t, path)

	if _, err := RenameWorktreeValues(board, anchor); err != nil {
		t.Fatalf("RenameWorktreeValues() error = %v; want nil", err)
	}

	if got := renames(); got != 1 {
		t.Errorf("renames onto %s = %d; want 1", path, got)
	}
	want := map[string]any{"autonomy_cells": map[string]any{"queue-move@off": "operator"}}
	if got := readBeamValues(t, anchor); !reflect.DeepEqual(got, want) {
		t.Errorf("worktree beam.yaml = %v; want %v", got, want)
	}
}

// watchRenamesOnto watches the directory of path and returns a function that counts the files renamed onto path since.
func watchRenamesOnto(t *testing.T, path string) (count func() int) {
	t.Helper()
	watch, err := unix.InotifyInit1(unix.IN_NONBLOCK | unix.IN_CLOEXEC)
	if err != nil {
		t.Fatalf("InotifyInit1() = %v; want nil", err)
	}
	t.Cleanup(func() { unix.Close(watch) })
	// The kernel merges an event into an identical unread one before it.
	// Watching the rename's other half too, which names the source file, keeps two renames apart.
	if _, err := unix.InotifyAddWatch(watch, filepath.Dir(path), unix.IN_MOVED_FROM|unix.IN_MOVED_TO); err != nil {
		t.Fatalf("InotifyAddWatch(%q) = %v; want nil", filepath.Dir(path), err)
	}
	return func() (renames int) {
		t.Helper()
		events := make([]byte, 4096)
		read, err := unix.Read(watch, events)
		if err == unix.EAGAIN {
			return 0
		}
		if err != nil {
			t.Fatalf("Read() of the watch = %v; want nil", err)
		}
		// Each event is a fixed header, whose last field is the length of the zero-padded name after it.
		for offset := 0; offset < read; {
			start := offset + unix.SizeofInotifyEvent
			offset = start + int(binary.NativeEndian.Uint32(events[start-4:start]))
			if string(bytes.TrimRight(events[start:offset], "\x00")) == filepath.Base(path) {
				renames++
			}
		}
		return renames
	}
}
