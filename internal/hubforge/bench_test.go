// bench_test.go holds the benchmarks of building the hub fixture and of its bare-copy step.
// b.TempDir() cleanup accumulates until the benchmark returns, as it does in real tests until each test ends.
// Run them with: LYM_TEST_TIER=1 go test -bench 'BenchmarkNewHub|BenchmarkCopyBares' -run '^$' ./internal/hubforge

package hubforge

import "testing"

import "github.com/Knatte18/loomyard/internal/testkit/tiergate"

// BenchmarkNewHub measures the full fixture — bare copy plus clone plus wire — serially.
func BenchmarkNewHub(b *testing.B) {
	tiergate.Require(b, 1)
	for b.Loop() {
		NewHub(b, ".")
	}
}

// BenchmarkNewHubParallel measures the full fixture under b.RunParallel.
// It exercises the parallel safety of NewHub.
func BenchmarkNewHubParallel(b *testing.B) {
	tiergate.Require(b, 1)
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			NewHub(b, ".")
		}
	})
}

// BenchmarkCopyBares measures the bare-copy step of the full fixture alone.
// That isolation lets the clone-versus-copy comparison be reproduced from inside the repository.
func BenchmarkCopyBares(b *testing.B) {
	tiergate.Require(b, 1)
	for b.Loop() {
		copyBares(b)
	}
}
