// kernel_other_test.go checks that the kit reports no kernel counts on a platform other than Linux.

//go:build !linux

package costkit_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/costkit"
)

// checkKernelCounts checks that the kit reads no kernel counts here.
func checkKernelCounts(t *testing.T) {
	t.Helper()
	if got := costkit.Snapshot(); got.Kernel != nil {
		t.Errorf("Snapshot() kernel counts = %+v; want none off Linux", *got.Kernel)
	}
}
