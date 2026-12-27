// sharedtrace_test.go covers the shared trace files: what moves into one, what stays out, and reading one trace back.

package logger

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// The test is not parallel: it rewrites the process's sink and trace identity.
func TestShareTraceFile_CommandsShareOneFileAndReadBackAlone(t *testing.T) {
	tiergate.Require(t, 0)
	dir := t.TempDir()
	SetDurableSinkDir(dir)
	t.Cleanup(func() { SetDurableSinkDir("") })

	// logAs logs message as a command of the trace id and returns the command's own trace file.
	logAs := func(id, message string) string {
		resetTraceState(t)
		t.Setenv(TraceIDEnv, id)
		SetDurableSinkDir(dir)
		Info(message)
		return TraceFile()
	}
	share := func() {
		if err := ShareTraceFile("batten-step-a/slug"); err != nil {
			t.Fatalf("ShareTraceFile() = %v; want nil", err)
		}
	}

	for i, message := range []string{"first command", "second command"} {
		own := logAs(hexID(i+1), message)
		share()
		assertAbsent(t, own)
		// A process killed during its write leaves the shared file ending mid-line.
		ended, err := filepath.Glob(filepath.Join(dir, "trace-shared-*.log"))
		if err != nil || len(ended) != 1 {
			t.Fatalf("Glob(shared files) = %v, %v; want one", ended, err)
		}
		content, err := os.ReadFile(ended[0])
		if err != nil {
			t.Fatalf("read the shared file: %v", err)
		}
		if err := os.WriteFile(ended[0], append(content, "level=INFO msg=cut-short"...), 0o644); err != nil {
			t.Fatalf("cut the shared file short: %v", err)
		}
	}
	files, err := TraceFilesFor(dir, hexID(2))
	if err != nil || len(files) != 1 || !strings.HasSuffix(files[0], "-batten-step-a-slug.log") {
		t.Fatalf("TraceFilesFor(second) = %v, %v; want the one shared file", files, err)
	}
	shared := files[0]
	content, err := TraceContent(shared, hexID(2))
	if err != nil {
		t.Fatalf("TraceContent() = %v; want nil", err)
	}
	if text := string(content); !strings.HasPrefix(text, "command=") || !strings.Contains(text, "second command") || strings.Contains(text, "first command") {
		t.Errorf("TraceContent(second) = %q; want the second command's header and record alone", text)
	}
	if none, err := TraceFilesFor(dir, hexID(9)); err != nil || len(none) != 0 {
		t.Errorf("TraceFilesFor(unknown trace) = %v, %v; want none", none, err)
	}

	reported := logAs(hexID(3), "command with a heap report")
	if err := os.WriteFile(reported+HeapReportFileSuffix, []byte("{}"), 0o644); err != nil {
		t.Fatalf("write the heap report: %v", err)
	}
	share()
	assertExists(t, reported)

	if err := os.Truncate(shared, sinkMaxBytes); err != nil {
		t.Fatalf("fill the shared file: %v", err)
	}
	overflowing := logAs(hexID(4), "command past the cap")
	share()
	assertExists(t, overflowing)
	if info, err := os.Stat(shared); err != nil || info.Size() != sinkMaxBytes {
		t.Errorf("shared file after an append past the cap = %v, %v; want it unchanged", info, err)
	}
}

func TestAppendShared_ConcurrentWritersKeepEveryBlockWhole(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	path := filepath.Join(t.TempDir(), sharedFileName("many", time.Now()))
	const writers = 20
	blockOf := func(i int) string {
		id := hexID(i)
		return fmt.Sprintf("command=lym argv=step trace=%s pid=%d worktree_root=/w\n", id, i+1) +
			strings.Repeat("level=INFO trace="+id+"\n", 500)
	}

	var wg sync.WaitGroup
	for i := range writers {
		wg.Go(func() {
			if shared, err := appendShared(path, []byte(blockOf(i))); err != nil || !shared {
				t.Errorf("appendShared(%d) = %v, %v; want true, nil", i, shared, err)
			}
		})
	}
	wg.Wait()

	for i := range writers {
		if got, err := TraceContent(path, hexID(i)); err != nil || string(got) != blockOf(i) {
			t.Errorf("TraceContent(%d) = %d bytes, %v; want the writer's whole block of %d bytes", i, len(got), err, len(blockOf(i)))
		}
	}
}
