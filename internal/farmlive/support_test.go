// support_test.go holds the helpers the release and run tests of this package share.

package farmlive_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fswatch"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/pollkit"
	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmserve"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/netkit"
)

// sessionDeadline bounds a wait of a test that hangs; no passing wait comes near it.
const sessionDeadline = time.Minute

func mustDo(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// eventBackstop bounds how long a wait on file events goes without checking its condition,
// so a change whose event the kernel dropped still ends the wait.
const eventBackstop = time.Second

// waitUntil checks done each time an entry of dir changes, until it holds, failing the test past the session deadline.
// Until dir exists its parent is watched, and dir itself once it appears.
// Where neither can be watched, it polls done.
func waitUntil(t *testing.T, what, dir string, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(sessionDeadline)
	var watcher *fswatch.Watcher
	watched := ""
	defer func() {
		if watcher != nil {
			watcher.Close()
		}
	}()
	for {
		target := dir
		if !exists(dir) {
			target = filepath.Dir(dir)
		}
		// The watch opens before the check, so a change between the two still wakes the wait.
		if target != watched {
			if watcher != nil {
				watcher.Close()
			}
			opened, err := fswatch.Watch(target)
			if err != nil {
				watcher = nil
				if !pollkit.Until(time.Until(deadline), 5*time.Millisecond, done) {
					t.Fatalf("%s did not happen", what)
				}
				return
			}
			watcher, watched = opened, target
		}
		if done() {
			return
		}
		if !time.Now().Before(deadline) {
			t.Fatalf("%s did not happen", what)
		}
		select {
		case <-watcher.Events():
		case <-time.After(eventBackstop):
		}
	}
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// buildOf writes the farm server binary bin with extra appended to a file of its own, and returns its path and build id.
// Bytes past the program change the build id and nothing else, as a dirty tree changes a build's recorded state alone.
func buildOf(t *testing.T, bin, extra string) (string, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "lymfarm")
	// The copy streams, since a binary held whole in memory by each parallel test passes the run's memory limit.
	lymbin.CopyExecutable(t, bin, path)
	// No process forks while the file is open for writing, or a start of it could find it busy.
	syscall.ForkLock.RLock()
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err == nil {
		_, err = file.WriteString(extra)
		err = errors.Join(err, file.Close())
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
	return path, buildIDOf(t, path)
}

// buildIDOf returns the build id of the binary at path.
func buildIDOf(t *testing.T, path string) string {
	t.Helper()
	id, err := farmserve.BuildID(path)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// holding returns the option change of a listener whose lym is machine's and which holds machine's release.
func holding(machine lymrelease.Machine) func(*farmlisten.Options) {
	return func(opts *farmlisten.Options) { opts.FarmBinary, opts.Release = machine.Lym, &machine }
}

// storeOnFarm pins the release machines' key in installDir and stores there a release with serial of the binary at lym.
func storeOnFarm(t *testing.T, installDir, lym string, serial uint64) {
	t.Helper()
	signer := netkit.Signer(1)
	farm := lymrelease.Machine{Dirs: lymrelease.Dirs{State: installDir}}
	netkit.Pin(t, farm, signer)
	ref, tar := netkit.Plugin(t, "the plugin of the release")
	netkit.Hold(t, farm, netkit.Release(t, signer, serial, "c0ffee", lym, ref, tar), tar)
}

// storedSerial returns the serial of the release dir stores once it verifies against signer's key.
// It returns 0 when dir stores none.
func storedSerial(t *testing.T, dir string, signer ed25519.PrivateKey) uint64 {
	t.Helper()
	signed, found, err := lymrelease.ReadRelease(dir)
	mustDo(t, err)
	if !found {
		return 0
	}
	manifest, err := lymrelease.Verify(signed, signer.Public().(ed25519.PublicKey), lymrelease.ThisPlatform())
	mustDo(t, err)
	return manifest.Serial
}

// lowPortsHandedOut holds the ports addressBelowEphemeralPorts returned in this process, which it never returns again.
var lowPortsHandedOut sync.Map

// addressBelowEphemeralPorts returns a free loopback address whose port lies below the machine's ephemeral port range.
// Neither an outgoing connection nor a bind to port 0 takes such a port,
// so a listener stopped there can start there again.
// The search starts at an offset taken from the process id, so test processes running at once probe apart,
// and it skips every port it returned before, so the tests of one process never share one.
func addressBelowEphemeralPorts(t testing.TB) string {
	t.Helper()
	const lowestUnprivileged = 1024
	data, err := os.ReadFile("/proc/sys/net/ipv4/ip_local_port_range")
	if err != nil {
		t.Fatal(err)
	}
	firstEphemeral, err := strconv.Atoi(strings.Fields(string(data))[0])
	if err != nil {
		t.Fatal(err)
	}
	span := firstEphemeral - lowestUnprivileged
	for i := range span {
		port := lowestUnprivileged + (os.Getpid()+i)%span
		if _, taken := lowPortsHandedOut.LoadOrStore(port, true); taken {
			continue
		}
		listener, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err != nil {
			continue
		}
		address := listener.Addr().String()
		listener.Close()
		return address
	}
	t.Fatalf("no free loopback port below the ephemeral range, which starts at %d", firstEphemeral)
	return ""
}

// checkRefused restarts the listener of opts, which stop ends, so the farm greets it anew.
// It then checks that the farm names the release with serial as refused.
// It returns the listener's state and the stop of the new listener.
// The address of opts must lie where no other socket takes it while the listener is down.
func checkRefused(t *testing.T, opts farmlisten.Options, stop func(), serial uint64) (farmlisten.State, func()) {
	t.Helper()
	stop()
	restarted := farmkit.RestartListener(t, opts)
	refused := fmt.Sprintf("refused release %d", serial)
	record := farmkit.WaitState(t, opts.Paths, func(s farmlisten.State) bool {
		return len(s.Farms) == 1 && slices.Contains(s.Farms[0].ReleaseSerials, serial) &&
			strings.Contains(s.Farms[0].ReleaseDown, refused)
	})
	return record, restarted
}

// commandRequest returns the request of one command with line in tree, with short bounds.
func commandRequest(tree, line string) farmwire.RunRequest {
	return farmwire.RunRequest{
		Tier:           "tier1",
		Toolchain:      farmwire.Toolchain{Language: farmwire.LanguageGo},
		Commands:       []farmwire.TierCommand{{Line: line, Dir: tree}},
		PipeWaitDelay:  100 * time.Millisecond,
		TimeoutSeconds: 1,
		GraceSeconds:   2,
	}
}

// leaseThrough returns a lease of one slot through the listener of paths, released with the test.
func leaseThrough(t *testing.T, paths farmlisten.Paths) *farmlisten.FarmLease {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), sessionDeadline)
	defer cancel()
	lease, err := farmlisten.RequestFarmLease(ctx, paths.Socket, farmwire.LeaseRequest{Slots: 1, Tier: "tier1"})
	if err != nil {
		t.Fatalf("RequestFarmLease() error = %v", err)
	}
	t.Cleanup(func() { _ = lease.Release() })
	return lease
}

// leaseEnded is what one call of a lease's Run returned.
type leaseEnded struct {
	ok  bool
	err error
}

// runOn runs request under lease over the tree that tree writes, and returns the outcome to come.
func runOn(lease *farmlisten.FarmLease, request farmwire.RunRequest, tree func(io.Writer) error) <-chan leaseEnded {
	returned := make(chan leaseEnded, 1)
	go func() {
		_, ok, err := lease.Run(context.Background(), request, tree, &bytes.Buffer{})
		returned <- leaseEnded{ok, err}
	}()
	return returned
}

func noTree(io.Writer) error { return nil }
