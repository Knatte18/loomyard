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
	modulePath    = "github.com/Knatte18/loomyard/"
	testkitImport = modulePath + "internal/testkit"
	lymbinImport  = testkitImport + "/lymbin"
	tmuxkitImport = testkitImport + "/tmuxkit"
	llmkitImport  = testkitImport + "/llmkit"

	moduleTestkitImport = scankit.NetworkModulePath + "/testkit"
	moduleTestkitDir    = scankit.NetworkModuleDir + "/testkit/"
	// moduleTestkitImporter is the one directory outside the network module's test support that may import it.
	// Its kit builds a farm on the module's release kit; the exemption ends when the kit moves into the module.
	moduleTestkitImporter = "internal/testkit/farmkit/"
)

// moduleKitDeniedImports are the imports no non-test file of the network module's test support may carry.
var moduleKitDeniedImports = []string{
	"os/exec",
	scankit.NetworkModulePath + "/spawn",
	scankit.NetworkModulePath + "/internal/gitstore",
}

// kitDeniedImports are the imports no kit's non-test file may carry.
var kitDeniedImports = []string{
	"os/exec",
	modulePath + "internal/gitexec",
	modulePath + "internal/gitkit",
	modulePath + "internal/hubforge",
	lymbinImport,
	tmuxkitImport,
	llmkitImport,
}

func isTestkitPath(p string) bool {
	return p == testkitImport || strings.HasPrefix(p, testkitImport+"/")
}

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
	mayImportModuleKit := inModuleKit || strings.HasPrefix(rel, moduleTestkitImporter)

	for _, ip := range imports {
		finding := rel + ": " + ip
		isModuleKit := ip == moduleTestkitImport || strings.HasPrefix(ip, moduleTestkitImport+"/")
		if !inKit && isTestkitPath(ip) || !mayImportModuleKit && isModuleKit {
			importer = append(importer, finding)
		}
		if inModuleKit && slices.Contains(moduleKitDeniedImports, ip) {
			spawning = append(spawning, finding)
		}
		if !inKit {
			continue
		}
		if isCLIImport(ip) {
			cli = append(cli, finding)
		}
		if slices.Contains(kitDeniedImports, ip) && !(ip == "os/exec" && (kit == "lymbin" || kit == "tmuxkit" || kit == "llmkit")) {
			spawning = append(spawning, finding)
		}
	}
	return importer, cli, spawning
}

// TestTestkitFindings proves which imports of test support, and by it, are findings.
func TestTestkitFindings(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const netkit = moduleTestkitImport + "/netkit"
	const spawnImport = scankit.NetworkModulePath + "/spawn"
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
		{"TheExemptKitImportingTheModuleKit", "internal/testkit/farmkit/a.go", []string{netkit}, nil, nil},
		{"TheModuleKitImportingExec", "lymnet/testkit/netkit/a.go", []string{"os/exec"}, nil, []string{"lymnet/testkit/netkit/a.go: os/exec"}},
		{"TheModuleKitImportingSpawn", "lymnet/testkit/netkit/a.go", []string{spawnImport}, nil, []string{"lymnet/testkit/netkit/a.go: " + spawnImport}},
		{"ACleanModuleKit", "lymnet/testkit/netkit/a.go", []string{"testing", moduleTestkitImport + "/tiercheck", scankit.NetworkModulePath + "/lymrelease"}, nil, nil},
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
// A narrowed gate runs it only when a scankit file changes; a whole gate always runs it.
//
//lym:guard
//lym:watch internal/testkit/scankit/*.go
func TestEnforcement_ScankitStdlibOnly(t *testing.T) {
	tiergate.Require(t, 0)
	scankit.AssertImportAllowlist(t, "internal/testkit/scankit")
}

// TestEnforcement_PermkitStdlibOnly fails when a non-test permkit file imports a package outside the standard library.
// A narrowed gate runs it only when a permkit file changes; a whole gate always runs it.
//
//lym:guard
//lym:watch internal/testkit/permkit/*.go
func TestEnforcement_PermkitStdlibOnly(t *testing.T) {
	tiergate.Require(t, 0)
	scankit.AssertImportAllowlist(t, "internal/testkit/permkit")
}

// TestEnforcement_FabrickitLeafOnly holds the imports of non-test fabrickit files to a closed set.
// The set is the standard library, fabric's layout and fabric's core.
// It also fails when the layout or the core is no longer imported.
// A narrowed gate runs it only when a fabrickit or scankit file changes; a whole gate always runs it.
//
//lym:guard
//lym:watch internal/testkit/fabrickit/*.go internal/testkit/scankit/*.go
func TestEnforcement_FabrickitLeafOnly(t *testing.T) {
	tiergate.Require(t, 0)
	scankit.AssertImportAllowlistNoStale(t, "internal/testkit/fabrickit",
		modulePath+"internal/fabriclayout", modulePath+"internal/fabriccore")
}
