// relay_linux_test.go covers a lease relayed to a held farm before the listener has read its own lym binary.
// The binary is a named pipe, so the test decides when that read ends.

package farmlisten_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testkit/farmkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestALeaseRelayedBeforeTheDownCauseIsRecordedIsRefused(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	pipe := filepath.Join(t.TempDir(), "lym")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	opts, _ := startOnFreePort(t, farmkit.ShortPaths(t), func(opts *farmlisten.Options) {
		opts.FarmBinary = pipe
	})
	// Registered after the start, so it runs ahead of the listener's stop, which waits on the pipe's read.
	t.Cleanup(func() {
		if opened, err := os.OpenFile(pipe, os.O_RDWR, 0); err == nil {
			opened.Close()
		}
	})
	farmBuild := strings.Repeat("0", 64)
	conn := greetAs(t, opts.Addr, farmwire.Hello{
		BuildID: farmBuild, Protocol: farmwire.ProtocolVersion, Slots: 1, Machine: "septim",
	})
	waitState(t, opts.Paths, func(s farmlisten.State) bool { return len(s.Farms) == 1 })

	// The deadline ends the wait of a lease that is never answered.
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	refused := make(chan error, 1)
	go func() {
		_, err := gateslot.RequestFarmLease(ctx, opts.Paths.Socket, farmwire.LeaseRequest{Slots: 1, Tier: "unit"})
		refused <- err
	}()
	receiveMessage[farmwire.LeaseRequest](t, conn, farmwire.FrameLeaseRequest)
	if err := os.WriteFile(pipe, []byte("this hub's lym"), 0); err != nil {
		t.Fatal(err)
	}

	err := <-refused
	var refusal *gateslot.FarmRefusal
	if !errors.As(err, &refusal) {
		t.Fatalf("RequestFarmLease() error = %v; want a *gateslot.FarmRefusal", err)
	}
	sum := sha256.Sum256([]byte("this hub's lym"))
	for _, want := range []string{"build " + farmBuild[:12], "build " + hex.EncodeToString(sum[:])[:12]} {
		if !strings.Contains(refusal.Reason, want) {
			t.Errorf("Reason = %q; want it to name %q", refusal.Reason, want)
		}
	}
}
