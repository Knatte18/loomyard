// movedhub_test.go tests that a running server's list of hubs is left when a hub is moved.

package hubview_test

import (
	"errors"
	"testing"

	"github.com/Knatte18/loomyard/internal/hubview"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/movedpath"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestMendMovedHub_LeavesTheListOfARunningServer(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	paths := hubview.Paths(t.TempDir())
	if err := state.WriteJSON(paths.State, paths.StateLock, hubview.State{Hubs: []hubview.HandedHub{{Path: "/old/shop"}}}); err != nil {
		t.Fatalf("write the state: %v", err)
	}
	server, err := lock.AcquireWriteLock(paths.Lock)
	if err != nil {
		t.Fatalf("hold the server's lock: %v", err)
	}
	t.Cleanup(func() { _ = server.Release() })

	mended, err := hubview.MendMovedHub(paths, movedpath.New([]string{"/old/shop"}, "/new/shop"))

	if mended || !errors.Is(err, hubview.ErrServerRuns) {
		t.Errorf("MendMovedHub() = %v, %v; want ErrServerRuns", mended, err)
	}
	if record, _, err := hubview.ReadState(paths); err != nil || record.Hubs[0].Path != "/old/shop" {
		t.Errorf("the list = %+v, %v; want it left as it was", record.Hubs, err)
	}
	if other, err := hubview.MendMovedHub(paths, movedpath.New([]string{"/old/other"}, "/new/other")); other || err != nil {
		t.Errorf("MendMovedHub() of a hub that is not listed = %v, %v; want nothing to do", other, err)
	}
}
