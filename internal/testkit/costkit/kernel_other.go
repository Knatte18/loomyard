// kernel_other.go reads no kernel counts and reaps no orphans on a platform other than Linux.

//go:build !linux

package costkit

import (
	"os"

	"github.com/Knatte18/loomyard/internal/testcost"
)

// kernelCounts returns nil, since this platform's kit reads no kernel counts.
func kernelCounts() *testcost.KernelCounts {
	return nil
}

// discountBuildKernel takes nothing off, since this platform's kit reads no kernel counts.
func discountBuildKernel(*os.ProcessState) {}

// startReaping leaves the binary no subreaper, which this platform has no such role for.
func startReaping() {}

// stopReaping does nothing, since the binary adopts no orphan here.
func stopReaping() {}
