// lint_test.go checks FileFailure over fixture sources held as string literals.

package tierlint_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/tierlint"
)

func TestFileFailure_FixtureSources(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const header = "package p\n\nimport (\n\t\"testing\"\n\n\t\"github.com/Knatte18/loomyard/internal/testkit/tiergate\"\n)\n\n"
	const tier0Func = header + "func TestX(t *testing.T) {\n\ttiergate.Require(t, 0)\n}\n"
	const tier1Func = header + "func TestY(t *testing.T) {\n\ttiergate.Require(t, 1)\n}\n"
	const mainOnly = "package p\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestMain(m *testing.M) { os.Exit(m.Run()) }\n\nfunc helper() {}\n"
	const literalOnly = "package p\n\nconst src = \"func TestX(t *testing.T) {}\"\n"
	const moduleFunc = "func TestX(t *testing.T) {\n\ttiercheck.Require(t, 0)\n}\n"
	const moduleCheck = "package p\n\nimport (\n\t\"testing\"\n\n\t\"github.com/Knatte18/lymnet/testkit/tiercheck\"\n)\n\n" + moduleFunc
	const otherModuleCheck = "package p\n\nimport (\n\t\"testing\"\n\n\t\"github.com/example/other/testkit/tiercheck\"\n)\n\n" + moduleFunc

	tests := []struct {
		name     string
		source   string
		wantFail bool
	}{
		{"RequiredTestFunction", tier0Func, false},
		{"TestFunctionWithoutRequire", "package p\n\nimport \"testing\"\n\nfunc TestX(t *testing.T) {}\n", true},
		{"RequireNotFirst", header + "func TestX(t *testing.T) {\n\tt.Parallel()\n\ttiergate.Require(t, 0)\n}\n", true},
		{"BenchmarkWithRequire", header + "func BenchmarkX(b *testing.B) {\n\ttiergate.Require(b, 0)\n}\n", false},
		{"ExampleFunction", "package p\n\nfunc ExampleX() {}\n", true},
		{"TwoTiersInOneFile", tier0Func + "\nfunc TestY(t *testing.T) {\n\ttiergate.Require(t, 1)\n}\n", true},
		{"TierTag", "//go:build tier1\n\n" + tier1Func, true},
		{"TierTagBesidePlatformTerm", "//go:build tier2 && !windows\n\n" + tier1Func, true},
		{"NegatedTierTagOnSupport", "//go:build !tier1\n\n" + mainOnly, true},
		{"RetiredSpelling", "//go:build integration\n\n" + tier1Func, true},
		{"PlatformTermOnly", "//go:build !windows\n\n" + tier1Func, false},
		{"MainAndHelpers", mainOnly, false},
		{"FunctionInsideStringLiteral", literalOnly, false},
		{"ModuleTierCheck", moduleCheck, false},
		{"TierCheckOfAnotherModule", otherModuleCheck, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := tierlint.FileFailure("p/a_test.go", []byte(tt.source))
			if (got != "") != tt.wantFail {
				t.Errorf("FileFailure(%q) = %q; want failure %v", tt.name, got, tt.wantFail)
			}
		})
	}
}
