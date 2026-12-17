package watch_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/internal/watch"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestWatchDeliversTheNamedEntriesUntilClosed(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	dir := t.TempDir()

	if _, err := watch.Watch(filepath.Join(dir, "missing")); err == nil {
		t.Error("Watch(missing directory) = nil error; want an error")
	}

	w, err := watch.Watch(dir, "named")
	if err != nil {
		t.Fatalf("Watch() = %v; want nil", err)
	}
	t.Cleanup(func() { _ = w.Close() })
	for _, name := range []string{"unnamed", "named"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case event := <-w.Events():
		if event.Name != "named" || event.Op != "create" {
			t.Errorf("first event = %+v; want the creation of %q", event, "named")
		}
	case <-time.After(time.Minute):
		t.Fatal("no event within a minute")
	}

	if err := w.Close(); err != nil {
		t.Errorf("Close() = %v; want nil", err)
	}
	if err := w.Close(); err != nil {
		t.Errorf("second Close() = %v; want nil", err)
	}
	if event, open := <-w.Events(); open {
		t.Errorf("Events() after Close delivered %+v; want a closed channel", event)
	}
}
