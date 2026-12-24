// shorttemp.go gives a test temp directories with short paths, for a hub that holds unix sockets.

package hubforge

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/lymtemp"
)

// shortTempTB is a testing.TB whose temp directories have short paths.
type shortTempTB struct {
	testing.TB
}

// WithShortTempDir returns tb with a TempDir whose path does not hold the test's name.
// A hub copied with it leaves room for a unix socket path below the hub, which the system limits to about 100 bytes.
func WithShortTempDir(tb testing.TB) testing.TB {
	return shortTempTB{TB: tb}
}

// TempDir implements testing.TB.
func (s shortTempTB) TempDir() string {
	s.Helper()
	dir, err := lymtemp.MkdirTemp("h-")
	if err != nil {
		s.Fatalf("hubforge: make a short temp directory: %v", err)
	}
	s.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			s.Errorf("hubforge: remove the short temp directory: %v", err)
		}
	})
	return dir
}
