package testmain

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/lymtemp"
)

func TestMain(m *testing.M) {
	// The process run directory is made before Main, so a refused re-exec has a directory to remove.
	if _, err := lymtemp.Dir(); err != nil {
		panic(err)
	}
	os.Exit(Main(m))
}
