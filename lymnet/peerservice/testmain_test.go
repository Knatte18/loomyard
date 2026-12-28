// testmain_test.go runs the package's tests cut off from the operator's temp, state, config and git files.
// The `ssh` they run is the test binary, which relays its session to a unix socket on this machine.
// The warnings the package logs go to standard error, and a test can look them up.

package peerservice_test

import (
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/internal/tempdir"
	"github.com/Knatte18/lymnet/netlog"
	"github.com/Knatte18/lymnet/testkit/testmain"
)

// warningLog prints each warning to standard error and keeps its values.
// Its zero value holds none, and it is safe for concurrent use.
type warningLog struct {
	mu     sync.Mutex
	values [][]any
}

// warnings holds every warning logged in this process.
var warnings warningLog

// warn prints and keeps one warning.
func (l *warningLog) warn(msg string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	fmt.Fprintf(os.Stderr, "warning: %s %q\n", msg, args)
	l.values = append(l.values, args)
}

// naming returns how many warnings hold value among their values.
func (l *warningLog) naming(value any) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	count := 0
	for _, args := range l.values {
		if slices.Contains(args, value) {
			count++
		}
	}
	return count
}

// sshStandInDelay is how long the stand-in for ssh holds what its input gave before it forwards it.
const sshStandInDelay = 100 * time.Millisecond

func TestMain(m *testing.M) {
	if filepath.Base(os.Args[0]) == "ssh" {
		// The destination stands ahead of the command word, and names the socket to reach.
		os.Exit(standInForSSH(os.Args[len(os.Args)-2]))
	}
	netlog.Set(netlog.Sink{Warn: warnings.warn})
	remove, err := installSSHStandIn()
	if err != nil {
		fmt.Fprintf(os.Stderr, "install the stand-in for ssh: %v\n", err)
		os.Exit(1)
	}
	code := testmain.Main(m)
	remove()
	os.Exit(code)
}

// installSSHStandIn puts the test binary first on PATH under the name ssh, and returns what removes it.
// Windows lets a test make no symlink, so there it installs nothing.
func installSSHStandIn() (func(), error) {
	if runtime.GOOS == "windows" {
		return func() {}, nil
	}
	binary, err := os.Executable()
	if err != nil {
		return nil, err
	}
	dir, removeRun, err := tempdir.NewRun()
	if err != nil {
		return nil, err
	}
	remove := func() { _ = removeRun() }
	if err := os.Symlink(binary, filepath.Join(dir, "ssh")); err != nil {
		remove()
		return nil, err
	}
	if err := os.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH")); err != nil {
		remove()
		return nil, err
	}
	return remove, nil
}

// standInForSSH copies the standard streams to and from the unix socket at path until the socket's far end closes.
// It returns the exit code.
func standInForSSH(path string) int {
	conn, err := net.Dial("unix", path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 255
	}
	defer conn.Close()
	go func() {
		chunk := make([]byte, 32*1024)
		for {
			n, err := os.Stdin.Read(chunk)
			if n > 0 {
				time.Sleep(sshStandInDelay)
				if _, err := conn.Write(chunk[:n]); err != nil {
					return
				}
			}
			if err != nil {
				_ = conn.(*net.UnixConn).CloseWrite()
				return
			}
		}
	}()
	_, _ = io.Copy(os.Stdout, conn)
	return 0
}
