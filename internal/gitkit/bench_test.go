// bench_test.go holds the permanent CopyRepo benchmark behind the numbers in docs/benchmarks/fixture-copy.md.
// Run it with:
//
//	go test -tags integration -bench BenchmarkCopyRepo -run '^$' ./internal/gitkit
//
// Each iteration's temp dir stays until the benchmark function returns,
// as a real test keeps its fixture until the test ends.

package gitkit

import "testing"

import "github.com/Knatte18/loomyard/internal/testkit/tiergate"

// BenchmarkCopyRepo measures the serial cost of a CopyRepo call.
func BenchmarkCopyRepo(b *testing.B) {
	tiergate.Require(b, 1)
	for b.Loop() {
		CopyRepo(b)
	}
}
