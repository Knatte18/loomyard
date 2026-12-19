// Package boardtest holds the cross-cutting test suites for the boardengine module:
// benchmarks and concurrency stress tests.
// They live apart from internal/boardengine.
//
// Everything here is black-box:
// it imports github.com/Knatte18/loomyard/internal/boardengine and exercises only the exported API.
// The benchmarks of bench_cli_test.go run at tier1 through tiergate.Require, with no build tag.
package boardtest
