// peer_netns_linux_test.go pins the daemon's read of a peer's network namespace against a real namespace.
// The peer is started in a network namespace of its own, as tenter starts the program it confines.

package creelengine

import (
	"errors"
	"os"
	"syscall"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestPeerProcess_OtherNetNamespace(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	// The peer sleeps in a user and network namespace of its own, the clone tenter makes for the program it starts.
	peer := execkit.Command("sleep", "60")
	peer.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWNET,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}},
	}
	if err := peer.Start(); err != nil {
		if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES) {
			t.Skipf("this host refuses an unprivileged network namespace, which a tented start needs: %v", err)
		}
		t.Fatalf("start the peer in a network namespace of its own: %v", err)
	}
	t.Cleanup(func() {
		_ = peer.Process.Kill()
		_ = peer.Wait()
	})
	tests := []struct {
		name      string
		pid       int
		wantOther bool
	}{
		{"APeerInANetworkNamespaceOfItsOwnReadsAsAnother", peer.Process.Pid, true},
		{"APeerInTheDaemonsNamespaceReadsAsTheSame", os.Getpid(), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			other, err := peerProcess{pid: tt.pid}.otherNetNamespace()
			if err != nil || other != tt.wantOther {
				t.Errorf("otherNetNamespace() of pid %d = %v, %v; want %v", tt.pid, other, err, tt.wantOther)
			}
		})
	}
}
