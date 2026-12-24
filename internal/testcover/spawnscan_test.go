// spawnscan_test.go tests the spawn scan's verdicts on fixture packages and testkits.

package testcover_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/testcover"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	fixtureModule = "example.com/m"

	fixtureProd = `package p

import "os"

func prodExecutable() { _, _ = os.Executable() }
`

	// An untagged file: its tests are judged whatever they reference.
	fixtureUntaggedTests = `package p

import (
	"testing"

	"example.com/m/internal/testkit/lymbin"
)

func TestUntaggedLymbin(t *testing.T) { lymbin.Build(t) }

func TestUntaggedUnresolved(t *testing.T) {
	f := func() {}
	f()
}
`

	// A tier1 file: the rules decide.
	fixtureIntegrationTests = `//go:build tier1

package p

import (
	"context"
	"os"
	"os/exec"
	"testing"

	"example.com/m/internal/gitkit"
	"example.com/m/internal/hubforge"
	"example.com/m/internal/prod"
	"example.com/m/internal/testkit/execkit"
	"example.com/m/internal/testkit/gitonlykit"
	"example.com/m/internal/testkit/gokit"
	"example.com/m/internal/testkit/quietkit"
	"example.com/m/internal/testkit/lymbin"
)

type row struct{ fn func() }

func TestLymbin(t *testing.T) { lymbin.Build(t) }

func TestExecutable(t *testing.T) { _, _ = os.Executable() }

func TestArgsProgram(t *testing.T) { _ = os.Args[0] }

func TestArgsRest(t *testing.T) { _ = os.Args[1:] }

func TestGoCommand(t *testing.T) { _ = exec.Command("go", "build") }

func TestGoCommandContext(t *testing.T) { _ = exec.CommandContext(context.Background(), "go", "build") }

func TestGitCommand(t *testing.T) { _ = exec.Command("git", "status") }

func TestKitGoCommandContext(t *testing.T) { _ = execkit.CommandContext(context.Background(), "go", "build") }

func TestKitSleepCommand(t *testing.T) { _ = execkit.Command("sleep", "1") }

func TestHelperChain(t *testing.T) { helperA() }
func helperA()                     { helperB() }
func helperB()                     { _, _ = os.Executable() }

func TestHermetic(t *testing.T) { gitkit.HermeticGitEnv() }

func TestGitkitSpawn(t *testing.T) { gitkit.Run() }

func TestHubforge(t *testing.T) { hubforge.NewHub(t) }

func TestFuncValue(t *testing.T) {
	f := func() {}
	f()
}

func TestFuncField(t *testing.T) {
	r := row{}
	r.fn()
}

func TestProdCall(t *testing.T) { prod.Run() }

func TestSamePackageProd(t *testing.T) { prodExecutable() }

func TestKitGitOnly(t *testing.T) { gitonlykit.Do() }

func TestKitRunsGo(t *testing.T) { gokit.Do() }

func TestKitQuiet(t *testing.T) { quietkit.Do() }

func TestPlain(t *testing.T) { t.Helper() }
`

	fixtureTier2LinuxTests = "//go:build tier2 && linux\n\npackage p\n\nimport \"testing\"\n\nfunc TestTier2LinuxTier(t *testing.T) { t.Helper() }\n"

	fixtureTier2Tests = "//go:build tier2\n\npackage p\n\nimport \"testing\"\n\nfunc TestTier2Tier(t *testing.T) { t.Helper() }\n"

	// A file whose test opens with a tier2 Require.
	fixtureRequireTier2Tests = "package p\n\nimport (\n\t\"testing\"\n\n\t\"github.com/Knatte18/loomyard/internal/testkit/tiergate\"\n)\n\nfunc TestRequireTier2(t *testing.T) {\n\ttiergate.Require(t, 2)\n}\n"

	// A tier0 file counts as untagged: its tests are judged whatever they reference.
	fixtureTier0Tests = "//go:build tier0\n\npackage p\n\nimport \"os\"\nimport \"testing\"\n\nfunc TestTier0Tier(t *testing.T) { _, _ = os.Executable() }\n"

	fixtureGitOnlyKit = "package gitonlykit\n\nimport \"os/exec\"\n\nfunc Do() { _ = exec.Command(\"git\", \"init\") }\n"
	fixtureGoKit      = "package gokit\n\nimport \"os/exec\"\n\nfunc Do() { _ = exec.Command(\"go\", \"build\") }\n"
	fixtureQuietKit   = "package quietkit\n\nfunc Do() {}\n"
)

// writeFixture writes body to the file name in dir, creating dir when it is missing.
func writeFixture(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScanSpawns(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	root := t.TempDir()
	pkgDir := filepath.Join(root, "p")
	kitRoot := filepath.Join(root, "kits")
	writeFixture(t, pkgDir, "p.go", fixtureProd)
	writeFixture(t, pkgDir, "untagged_test.go", fixtureUntaggedTests)
	writeFixture(t, pkgDir, "integration_test.go", fixtureIntegrationTests)
	writeFixture(t, pkgDir, "tier2linux_test.go", fixtureTier2LinuxTests)
	writeFixture(t, pkgDir, "tier2_test.go", fixtureTier2Tests)
	writeFixture(t, pkgDir, "tier0_test.go", fixtureTier0Tests)
	writeFixture(t, pkgDir, "requiretier2_test.go", fixtureRequireTier2Tests)
	writeFixture(t, filepath.Join(kitRoot, "gitonlykit"), "gitonlykit.go", fixtureGitOnlyKit)
	writeFixture(t, filepath.Join(kitRoot, "gokit"), "gokit.go", fixtureGoKit)
	writeFixture(t, filepath.Join(kitRoot, "quietkit"), "quietkit.go", fixtureQuietKit)

	got, err := testcover.ScanSpawns(fixtureModule, kitRoot, pkgDir)
	if err != nil {
		t.Fatal(err)
	}

	outOfProcess := testcover.SpawnVerdict{OutOfProcess: true}
	unresolved := testcover.SpawnVerdict{Unresolved: true}
	want := map[string]testcover.SpawnVerdict{
		"TestUntaggedLymbin":      {},
		"TestUntaggedUnresolved":  {},
		"TestLymbin":              outOfProcess,
		"TestExecutable":          outOfProcess,
		"TestArgsProgram":         outOfProcess,
		"TestArgsRest":            {},
		"TestGoCommand":           outOfProcess,
		"TestGoCommandContext":    outOfProcess,
		"TestGitCommand":          {},
		"TestKitGoCommandContext": outOfProcess,
		"TestKitSleepCommand":     {},
		"TestHelperChain":         outOfProcess,
		"TestHermetic":            {},
		"TestGitkitSpawn":         {},
		"TestHubforge":            {},
		"TestFuncValue":           unresolved,
		"TestFuncField":           unresolved,
		"TestProdCall":            {},
		"TestSamePackageProd":     outOfProcess,
		"TestKitGitOnly":          {},
		"TestKitRunsGo":           outOfProcess,
		"TestKitQuiet":            {},
		"TestPlain":               {},
		"TestTier2LinuxTier":      outOfProcess,
		"TestTier2Tier":           outOfProcess,
		"TestTier0Tier":           {},
		"TestRequireTier2":        outOfProcess,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ScanSpawns =\n%+v\nwant\n%+v", got, want)
	}
}
