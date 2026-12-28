// enforcement_test.go enforces the import rules of the test support:
// which files may import it, and which packages it may import.

package testkit

import (
	"go/parser"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	modulePath     = "github.com/Knatte18/loomyard/"
	testkitImport  = modulePath + "internal/testkit"
	lymbinImport   = testkitImport + "/lymbin"
	testmainImport = testkitImport + "/testmain"
	tmuxkitImport  = testkitImport + "/tmuxkit"
	llmkitImport   = testkitImport + "/llmkit"

	moduleTestkitImport = scankit.NetworkModulePath + "/testkit"
	moduleTestkitDir    = scankit.NetworkModuleDir + "/testkit/"

	// starterImport is the module's test support that starts processes, and starterDir the directory holding it.
	starterImport = moduleTestkitImport + "/farmstart"
	starterDir    = moduleTestkitDir + "farmstart/"
	spawnImport   = scankit.NetworkModulePath + "/spawn"
)

// moduleKitDeniedImports are the imports no non-test file of the network module's test support may carry.
// The starter alone may import `os/exec` and the spawn package.
var moduleKitDeniedImports = []string{
	"os/exec",
	spawnImport,
	scankit.NetworkModulePath + "/internal/gitstore",
	starterImport,
}

// kitDeniedImports are the imports no kit's non-test file may carry.
var kitDeniedImports = []string{
	"os/exec",
	modulePath + "internal/gitexec",
	modulePath + "internal/gitkit",
	modulePath + "internal/hubforge",
	lymbinImport,
	testmainImport,
	tmuxkitImport,
	llmkitImport,
	starterImport,
}

// kitMayImport reports whether the kit named kit may carry the denied import ip.
// lymbin, testmain, tmuxkit, llmkit and execkit may import `os/exec`, each within the bound its package doc states.
// tmuxkit alone may import testmain, which it builds on.
func kitMayImport(kit, ip string) bool {
	switch ip {
	case "os/exec":
		return kit == "lymbin" || kit == "testmain" || kit == "tmuxkit" || kit == "llmkit" || kit == "execkit"
	case testmainImport:
		return kit == "tmuxkit"
	}
	return false
}

// testmainClosure maps each package every test binary links through testmain to its allowed imports.
// Those are the imports outside the standard library that its non-test files may carry.
// lymtemp and fswatch are left out, since their own leaf tests hold their imports;
// the watcher fswatch wraps is in, since it has no such test.
var testmainClosure = map[string][]string{
	"internal/testkit/testmain": {
		modulePath + "internal/fswatch",
		modulePath + "internal/lymtemp",
		modulePath + "internal/proc",
		testkitImport + "/costkit",
		testkitImport + "/tiergate",
	},
	"internal/lock/oslock": {"github.com/gofrs/flock", modulePath + "internal/proc"},
	"internal/proc":        {"golang.org/x/sys/unix", "golang.org/x/sys/windows"},
	"internal/testkit/costkit": {
		"golang.org/x/sys/unix",
		modulePath + "internal/proc",
		modulePath + "internal/testcost",
	},
	"internal/testcost":                     nil,
	"internal/testkit/tiergate":             nil,
	scankit.NetworkModuleDir + "/filewatch": {"github.com/fsnotify/fsnotify"},
}

// isTestkitPath reports whether p is the import path of testkit or of a package under it.
func isTestkitPath(p string) bool {
	return p == testkitImport || strings.HasPrefix(p, testkitImport+"/")
}

// isCLIImport reports whether p is the import path of a package directly under the module's internal/
// whose name ends in "cli".
func isCLIImport(p string) bool {
	rest, ok := strings.CutPrefix(p, modulePath+"internal/")
	return ok && !strings.Contains(rest, "/") && strings.HasSuffix(rest, "cli")
}

//lym:guard
func TestEnforcement_TestkitInvariant(t *testing.T) {
	tiergate.Require(t, 0)
	var importerFailures, cliFailures, spawnFailures []string

	parsed := scankit.Walk(t, scankit.Options{Roots: scankit.SourceRoots("tools")}, func(f *scankit.File) {
		var imports []string
		for _, imp := range f.AST(t, parser.ImportsOnly).Imports {
			imports = append(imports, strings.Trim(imp.Path.Value, `"`))
		}
		importer, cli, spawning := testkitFindings(f.Rel, imports)
		importerFailures = append(importerFailures, importer...)
		cliFailures = append(cliFailures, cli...)
		spawnFailures = append(spawnFailures, spawning...)
	})

	scankit.RequireFloor(t, parsed, 1, "Testkit Invariant scan")
	if len(importerFailures) > 0 {
		t.Errorf("Testkit Invariant importer rule violated; a non-test file outside the test support imports it: %v", importerFailures)
	}
	if len(cliFailures) > 0 {
		t.Errorf("Testkit Invariant *cli rule violated; a kit imports a *cli package: %v", cliFailures)
	}
	if len(spawnFailures) > 0 {
		t.Errorf("Testkit Invariant spawn-import rule violated; a kit imports a spawning package: %v", spawnFailures)
	}
}

// testkitFindings judges one non-test file by its module-relative path and its imports.
// Each finding reads "path: import".
// An importer finding is test support imported from outside it.
// A cli finding is a kit importing a CLI package.
// A spawning finding is test support importing a package that starts processes.
func testkitFindings(rel string, imports []string) (importer, cli, spawning []string) {
	rest, inKit := strings.CutPrefix(rel, "internal/testkit/")
	kit, _, _ := strings.Cut(rest, "/")
	inModuleKit := strings.HasPrefix(rel, moduleTestkitDir)

	for _, ip := range imports {
		finding := rel + ": " + ip
		isModuleKit := ip == moduleTestkitImport || strings.HasPrefix(ip, moduleTestkitImport+"/")
		if !inKit && isTestkitPath(ip) || !inModuleKit && isModuleKit {
			importer = append(importer, finding)
		}
		starterMayImport := strings.HasPrefix(rel, starterDir) && (ip == "os/exec" || ip == spawnImport)
		if inModuleKit && slices.Contains(moduleKitDeniedImports, ip) && !starterMayImport {
			spawning = append(spawning, finding)
		}
		if !inKit {
			continue
		}
		if isCLIImport(ip) {
			cli = append(cli, finding)
		}
		if slices.Contains(kitDeniedImports, ip) && !kitMayImport(kit, ip) {
			spawning = append(spawning, finding)
		}
	}
	return importer, cli, spawning
}

func TestTestkitFindings(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const netkit = moduleTestkitImport + "/netkit"
	tests := []struct {
		name         string
		rel          string
		imports      []string
		wantImporter []string
		wantSpawning []string
	}{
		{"ACommandImportingTheModuleKit", "cmd/lym/a.go", []string{netkit}, []string{"cmd/lym/a.go: " + netkit}, nil},
		{"AModulePackageImportingTheModuleKit", "lymnet/peerengine/a.go", []string{netkit}, []string{"lymnet/peerengine/a.go: " + netkit}, nil},
		{"AnotherKitImportingTheModuleKit", "internal/testkit/envkit/a.go", []string{netkit}, []string{"internal/testkit/envkit/a.go: " + netkit}, nil},
		{"TheModuleKitImportingExec", "lymnet/testkit/netkit/a.go", []string{"os/exec"}, nil, []string{"lymnet/testkit/netkit/a.go: os/exec"}},
		{"TheModuleKitImportingSpawn", "lymnet/testkit/netkit/a.go", []string{spawnImport}, nil, []string{"lymnet/testkit/netkit/a.go: " + spawnImport}},
		{"ACleanModuleKit", "lymnet/testkit/netkit/a.go", []string{"testing", moduleTestkitImport + "/tiercheck", scankit.NetworkModulePath + "/lymrelease"}, nil, nil},
		{"TheStarterImportingSpawn", "lymnet/testkit/farmstart/a.go", []string{spawnImport}, nil, nil},
		{"TheModuleKitImportingTheStarter", "lymnet/testkit/netkit/a.go", []string{starterImport}, nil, []string{"lymnet/testkit/netkit/a.go: " + starterImport}},
		{"ARootKitImportingTheStarter", "internal/testkit/envkit/a.go", []string{starterImport},
			[]string{"internal/testkit/envkit/a.go: " + starterImport}, []string{"internal/testkit/envkit/a.go: " + starterImport}},
		{"TheTmuxKitBuildingOnTheTestMainKit", "internal/testkit/tmuxkit/a.go", []string{"os/exec", testmainImport}, nil, nil},
		{"TheExecKitImportingExec", "internal/testkit/execkit/a.go", []string{"os/exec"}, nil, nil},
		{"AnotherKitImportingTheTestMainKit", "internal/testkit/envkit/a.go", []string{testmainImport},
			nil, []string{"internal/testkit/envkit/a.go: " + testmainImport}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			importer, cli, spawning := testkitFindings(tt.rel, tt.imports)
			if !slices.Equal(importer, tt.wantImporter) || len(cli) != 0 || !slices.Equal(spawning, tt.wantSpawning) {
				t.Errorf("testkitFindings(%q, %q) = %q, %q, %q; want %q, none, %q",
					tt.rel, tt.imports, importer, cli, spawning, tt.wantImporter, tt.wantSpawning)
			}
		})
	}
}

// TestEnforcement_ScankitStdlibOnly fails when a non-test scankit file imports a package outside the standard library.
//
//lym:guard
//lym:watch internal/testkit/scankit/*.go
func TestEnforcement_ScankitStdlibOnly(t *testing.T) {
	tiergate.Require(t, 0)
	scankit.AssertImportAllowlist(t, "internal/testkit/scankit")
}

// TestEnforcement_PermkitStdlibOnly fails when a non-test permkit file imports a package outside the standard library.
//
//lym:guard
//lym:watch internal/testkit/permkit/*.go
func TestEnforcement_PermkitStdlibOnly(t *testing.T) {
	tiergate.Require(t, 0)
	scankit.AssertImportAllowlist(t, "internal/testkit/permkit")
}

// TestEnforcement_TestmainClosureReachesNoDirectoryNames holds every package testmain links to a closed import set,
// and every import the set lists must be in use.
// Every test binary links that closure, so a package added to it reaches every test binary;
// the set keeps lym's directory names and logger out of it.
//
//lym:guard
//lym:watch internal/testkit/testmain/*.go internal/lock/oslock/*.go internal/proc/*.go internal/testkit/costkit/*.go internal/testcost/*.go internal/testkit/tiergate/*.go lymnet/filewatch/*.go
func TestEnforcement_TestmainClosureReachesNoDirectoryNames(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	for dir, allowed := range testmainClosure {
		t.Run(dir, func(t *testing.T) {
			t.Parallel()
			scankit.AssertImportAllowlistNoStale(t, dir, allowed...)
		})
	}
}

// TestEnforcement_FabrickitLeafOnly holds the imports of non-test fabrickit files to a closed set.
// The set is the standard library, fabric's layout and fabric's core, and the last two must both be imported.
//
//lym:guard
//lym:watch internal/testkit/fabrickit/*.go internal/testkit/scankit/*.go
func TestEnforcement_FabrickitLeafOnly(t *testing.T) {
	tiergate.Require(t, 0)
	scankit.AssertImportAllowlistNoStale(t, "internal/testkit/fabrickit",
		modulePath+"internal/fabriclayout", modulePath+"internal/fabriccore")
}
