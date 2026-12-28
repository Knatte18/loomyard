// runs.go leases from a farm and starts runs on it, for tests that play the calling side.

package farmkit

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmwire"
)

// leaseWaitBound bounds the wait for a lease; no passing wait comes near it.
const leaseWaitBound = time.Minute

// CommandRequest returns the request of one command with line in tree, with short bounds.
func CommandRequest(tree, line string) farmwire.RunRequest {
	return farmwire.RunRequest{
		Tier:           "tier1",
		Toolchain:      farmwire.Toolchain{Language: farmwire.LanguageGo},
		Commands:       []farmwire.TierCommand{{Line: line, Dir: tree}},
		PipeWaitDelay:  100 * time.Millisecond,
		TimeoutSeconds: 1,
		GraceSeconds:   2,
	}
}

// LeaseThrough returns a lease of one slot through the listener of paths, released with the test.
func LeaseThrough(t testing.TB, paths farmlisten.Paths) *farmlisten.FarmLease {
	t.Helper()
	return LeaseIn(t, paths, "")
}

// LeaseIn returns a lease of one slot that names storage, through the listener of paths, released with the test.
func LeaseIn(t testing.TB, paths farmlisten.Paths, storage farmwire.Storage) *farmlisten.FarmLease {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), leaseWaitBound)
	defer cancel()
	lease, err := farmlisten.RequestFarmLease(ctx, paths.Socket, farmwire.LeaseRequest{Slots: 1, Tier: "tier1", Storage: storage})
	if err != nil {
		t.Fatalf("RequestFarmLease(%q) error = %v", storage, err)
	}
	t.Cleanup(func() { _ = lease.Release() })
	return lease
}

// EndedRun is what one call of a lease's Run returned, without the result itself.
type EndedRun struct {
	// OK says the run gave a result.
	OK  bool
	Err error
}

// RunOn runs request under lease over the tree that tree writes, and returns the outcome to come.
func RunOn(lease *farmlisten.FarmLease, request farmwire.RunRequest, tree func(io.Writer) error) <-chan EndedRun {
	returned := make(chan EndedRun, 1)
	go func() {
		_, ok, err := lease.Run(context.Background(), request, tree, io.Discard)
		returned <- EndedRun{ok, err}
	}()
	return returned
}

// NoTree writes no tree, for a run that needs none.
func NoTree(io.Writer) error { return nil }

// ScriptRunner writes a shell script of body as a farm server binary and returns its path.
func ScriptRunner(t testing.TB, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "runner.sh")
	// No process forks while the file is open for writing, or the script's start could find it busy.
	syscall.ForkLock.RLock()
	err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755)
	syscall.ForkLock.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
	return path
}

// HeldSleep returns a command piece that runs a shell sleeping in the background, under a path in the run named name.
// The piece writes that path to marker once the shell can start, and marker never holds only part of it.
// The runner's /proc is its own, so the path, not a pid, identifies the sleep in the test's process table.
func HeldSleep(name, marker string) string {
	// The shell, not the sleep, is copied: a multicall sleep refuses to run under another name.
	return `cp "$(command -v sh)" "$TMPDIR/` + name + `" && echo "$TMPDIR/` + name + `" >'` + marker + `.part' && ` +
		`mv '` + marker + `.part' '` + marker + `' && setsid "$TMPDIR/` + name + `" -c 'sleep 600; true' &`
}
