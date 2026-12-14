// main_test.go covers the deploy's helpers: the dirty-tree refusal and the marketplace parse.
// It also covers the binary install and its program order.
// It covers the build flags of each program, the stray-binary report and the -dev destination.
// The drift guards pin the -X path, lymMainPackage and go.mod.
// The tests spawn no git, go build or go env.
// The stray-binary tests work in t.TempDir.
// goBinDir(), the pushed-to-main gate and the git-driven listing in syncPlugins are not covered here.

package main

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/tools/internal/devbin"
)

// TestResolveDest_DevUsesDerivedDevBinDir verifies -dev resolves to devbin.Dir().
func TestResolveDest_DevUsesDerivedDevBinDir(t *testing.T) {
	tiergate.Require(t, 0)
	want, err := devbin.Dir()
	if err != nil {
		t.Fatalf("devbin.Dir() error: %v", err)
	}

	got, err := resolveDest(true)
	if err != nil {
		t.Fatalf("resolveDest(true) error: %v", err)
	}
	if got != want {
		t.Errorf("resolveDest(true) = %q; want %q", got, want)
	}
}

// TestDirtyError_RefusesAnyChange verifies production refuses any tree git reports as changed.
// It accepts a clean one.
func TestDirtyError_RefusesAnyChange(t *testing.T) {
	tiergate.Require(t, 0)
	if err := dirtyError(""); err != nil {
		t.Errorf("dirtyError(\"\") = %v; want nil for a clean tree", err)
	}
	for _, porcelain := range []string{" M tools/deploy/main.go", "?? new.go"} {
		if err := dirtyError(porcelain); err == nil {
			t.Errorf("dirtyError(%q) = nil; want a refusal", porcelain)
		}
	}
}

// TestParseMarketplace_ReadsPluginEntries verifies the fields the plugin sync depends on.
func TestParseMarketplace_ReadsPluginEntries(t *testing.T) {
	tiergate.Require(t, 0)
	m, err := parseMarketplace([]byte(`{"name":"loomyard","plugins":[{"name":"ly","version":"1.0.0","source":"./plugins/ly"}]}`))
	if err != nil {
		t.Fatalf("parseMarketplace error: %v", err)
	}
	if m.Name != "loomyard" || len(m.Plugins) != 1 || m.Plugins[0].Source != "./plugins/ly" || m.Plugins[0].Version != "1.0.0" {
		t.Errorf("parseMarketplace = %+v; want loomyard with one ly@1.0.0 entry sourced at ./plugins/ly", m)
	}
	if _, err := parseMarketplace([]byte(`{"plugins":[]}`)); err == nil {
		t.Error("parseMarketplace without a name = nil error; want an error")
	}
}

// TestOtherLymBinaries_ReportsEachLymCopyOutsideTheDestDirOnce verifies a second lym on PATH is reported once.
// It reports a copy whether it sits before or after the production dir.
// It never reports the production binary or a foreign program of the same name.
// It also never reports a second PATH entry that reaches an already seen file through a directory link.
// The test binary stands in for lym, recognised by its own main package path.
func TestOtherLymBinaries_ReportsEachLymCopyOutsideTheDestDirOnce(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable() error: %v", err)
	}
	selfInfo, ok := debug.ReadBuildInfo()
	if !ok {
		t.Fatal("debug.ReadBuildInfo() reports no build info for the test binary")
	}
	content, err := os.ReadFile(self)
	if err != nil {
		t.Fatalf("read test binary: %v", err)
	}

	name := binaryName()
	base := t.TempDir()
	dir := func(rel string) string { return filepath.Join(base, rel) }
	write := func(rel string, data []byte) {
		if err := os.MkdirAll(dir(rel), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir(rel), name), data, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	link := func(rel, target string) {
		if err := fslink.CreateDirLink(dir(rel), dir(target)); err != nil {
			t.Fatal(err)
		}
	}
	write("go/bin", content)
	write("a", content)
	write("c", content)
	write("foreign", []byte("#!/bin/sh\necho LyX document processor\n"))
	link("alias-a", "a")
	link("alias-dest", "go/bin")
	pathDirs := []string{dir("a"), dir("alias-dest"), dir("go/bin"), dir("foreign"), dir("alias-a"), "", dir("b"), dir("c"), dir("go/bin") + "/"}

	tests := []struct {
		name        string
		mainPackage string
		want        []string
	}{
		{"LymCopies", selfInfo.Path, []string{filepath.Join(dir("a"), name), filepath.Join(dir("c"), name)}},
		{"OtherMainPackage", "example.com/other/cmd/lym", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := otherLymBinaries(pathDirs, dir("go/bin"), name, tt.mainPackage)
			if strings.Join(got, "|") != strings.Join(tt.want, "|") {
				t.Errorf("otherLymBinaries(%q) = %v; want %v", tt.mainPackage, got, tt.want)
			}
		})
	}
}

// repoRoot returns the module root that devbin.RepoRoot locates, and fails the test if it cannot.
func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := devbin.RepoRoot()
	if err != nil {
		t.Fatalf("devbin.RepoRoot() error: %v", err)
	}
	return root
}

// TestLdflagsPath_MatchesBuildinfoChannel guards the -X stamp that tools/deploy/main.go passes to the linker.
// The linker does not error on an unmatched -X.
// A rename of either the variable or its package therefore leaves a -dev build behaving as production.
// The failure is silent: there is no build error and no test failure.
// Its one visible symptom is stencils refreshing when they should not.
func TestLdflagsPath_MatchesBuildinfoChannel(t *testing.T) {
	tiergate.Require(t, 0)
	root := repoRoot(t)

	wantLdflags := []string{
		"-X github.com/Knatte18/loomyard/internal/buildinfo.Channel=dev",
		"-X github.com/Knatte18/loomyard/internal/buildinfo.Channel=production",
	}

	mainSrc, err := os.ReadFile(filepath.Join(root, "tools", "deploy", "main.go"))
	if err != nil {
		t.Fatalf("read tools/deploy/main.go: %v", err)
	}
	for _, wantLdflag := range wantLdflags {
		if !strings.Contains(string(mainSrc), wantLdflag) {
			t.Errorf("tools/deploy/main.go does not contain %q; the linker silently ignores an "+
				"unmatched -X, so a rename of internal/buildinfo.Channel or its package would leave "+
				"a build unstamped with no build error, no test failure, and no "+
				"visible symptom until someone notices stencils refreshing when they should not", wantLdflag)
		}
	}
	wantLdflag := wantLdflags[0]

	buildinfoPath := filepath.Join(root, "internal", "buildinfo", "buildinfo.go")
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, buildinfoPath, nil, 0)
	if err != nil {
		t.Fatalf("parse internal/buildinfo/buildinfo.go: %v", err)
	}

	if !declaresExportedVar(file, "Channel") {
		t.Errorf("internal/buildinfo/buildinfo.go declares no exported var Channel; the linker "+
			"silently ignores an unmatched -X, so if this symbol is renamed or moved, tools/deploy's "+
			"%q stamp would stop matching and a -dev build would behave as production with no build "+
			"error, no test failure, and no visible symptom until someone notices stencils "+
			"refreshing when they should not", wantLdflag)
	}
}

// TestLymMainPackage_MatchesModulePath guards lymMainPackage against drift from go.mod's module path:
// a stale constant matches no installed lym, so the foreign-lym warning would never fire with every other test green.
func TestLymMainPackage_MatchesModulePath(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	goMod, err := os.ReadFile(filepath.Join(repoRoot(t), "go.mod"))
	if err != nil {
		t.Fatalf("read go.mod: %v", err)
	}
	var modulePath string
	for _, line := range strings.Split(string(goMod), "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "module "); ok {
			modulePath = strings.TrimSpace(rest)
			break
		}
	}
	if modulePath == "" {
		t.Fatal("go.mod declares no module path")
	}
	if want := modulePath + "/cmd/lym"; lymMainPackage != want {
		t.Errorf("lymMainPackage = %q; want %q", lymMainPackage, want)
	}
}

// declaresExportedVar reports whether file declares a package-level exported var named name.
func declaresExportedVar(file *ast.File, name string) bool {
	for _, decl := range file.Decls {
		genDecl, ok := decl.(*ast.GenDecl)
		if !ok || genDecl.Tok != token.VAR {
			continue
		}
		for _, spec := range genDecl.Specs {
			valueSpec, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for _, ident := range valueSpec.Names {
				if ident.Name == name && ident.IsExported() {
					return true
				}
			}
		}
	}
	return false
}

// TestInstallPrograms_WritesTheFarmFirstAndStopsOnAFailedBuild verifies the programs a deploy installs and their order.
// A failed farm build leaves lym unbuilt.
func TestInstallPrograms_WritesTheFarmFirstAndStopsOnAFailedBuild(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	farm, lym := "lymfarm", "lym"
	if runtime.GOOS == "windows" {
		farm, lym = "lymfarm.exe", "lym.exe"
	}
	buildErr := errors.New("build failed")
	tests := []struct {
		name      string
		farmErr   error
		wantErr   error
		wantBuilt []string
		wantFiles []string
	}{
		{"BothBuild", nil, nil, []string{farm + " 0", lym + " 1"}, []string{lym, farm}},
		{"TheFarmBuildFails", buildErr, buildErr, []string{farm + " 0"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			var built []string

			err := installPrograms(dir, programs(false), func(program buildProgram, out string) error {
				built = append(built, program.name+" "+program.cgoEnabled)
				if err := os.WriteFile(out, []byte("new"), 0o755); err != nil {
					return err
				}
				if program.name == farm {
					return tt.farmErr
				}
				return nil
			})

			if !errors.Is(err, tt.wantErr) {
				t.Errorf("installPrograms() error = %v; want %v", err, tt.wantErr)
			}
			if !slices.Equal(built, tt.wantBuilt) {
				t.Errorf("built = %q; want %q", built, tt.wantBuilt)
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			var files []string
			for _, entry := range entries {
				files = append(files, entry.Name())
			}
			if !slices.Equal(files, tt.wantFiles) {
				t.Errorf("destination = %q; want %q", files, tt.wantFiles)
			}
		})
	}
}

// TestBuildCommand_ProductionLymLinksStatically verifies the build flags that link the production lym statically.
// It also verifies that the dev lym and the farm server carry none of them.
// It checks the flags only: that the static lym parses source on an older userland is checked by hand.
// That check runs on a machine with a container tool, in the image buildpack-deps:bullseye-scm.
// The image is an older userland that holds the git the query needs.
// In the command, <checkout> is a plain clone of the repository and <lym> is the production lym:
//
//	docker run --rm -v <checkout>:/src -v <lym>:/usr/local/bin/lym:ro -w /src \
//		buildpack-deps:bullseye-scm \
//		sh -c 'git config --global --add safe.directory /src && lym quarry toc internal/lymdirs/dirs.go'
func TestBuildCommand_ProductionLymLinksStatically(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const stamp = "-X example.Channel=stamp"
	productionArgs := []string{"go", "build", "-o", "out",
		"-trimpath", "-tags", "netgo,osusergo",
		"-ldflags", stamp + " -linkmode external -extldflags -static", "./cmd/lym"}
	// macOS links no static executable.
	if runtime.GOOS == "darwin" {
		productionArgs = []string{"go", "build", "-o", "out", "-ldflags", stamp, "./cmd/lym"}
	}
	tests := []struct {
		name     string
		dev      bool
		pkg      string
		wantArgs []string
		wantCgo  string
	}{
		{"ProductionLym", false, "./cmd/lym", productionArgs, "CGO_ENABLED=1"},
		{"DevLym", true, "./cmd/lym",
			[]string{"go", "build", "-o", "out", "-ldflags", stamp, "./cmd/lym"}, "CGO_ENABLED=1"},
		{"ProductionFarm", false, "./cmd/lymfarm",
			[]string{"go", "build", "-o", "out", "-ldflags", stamp, "./cmd/lymfarm"}, "CGO_ENABLED=0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			progs := programs(tt.dev)
			i := slices.IndexFunc(progs, func(p buildProgram) bool { return p.pkg == tt.pkg })
			if i < 0 {
				t.Fatalf("programs(%t) holds no %s", tt.dev, tt.pkg)
			}

			build := buildCommand("", "out", stamp, progs[i])

			if !slices.Equal(build.Args, tt.wantArgs) {
				t.Errorf("argv = %q; want %q", build.Args, tt.wantArgs)
			}
			// The last entry of a repeated variable is the one the child sees.
			if got := build.Env[len(build.Env)-1]; got != tt.wantCgo {
				t.Errorf("last environment entry = %q; want %q", got, tt.wantCgo)
			}
		})
	}
}

// TestInstallBinary_RenameFailureRemovesTheBuild verifies a failed rename leaves the target as it was.
// It also leaves no temporary file behind.
func TestInstallBinary_RenameFailureRemovesTheBuild(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir := t.TempDir()
	// A non-empty directory at the target makes the rename of the built file over it fail.
	dest := filepath.Join(dir, "lym")
	if err := os.MkdirAll(filepath.Join(dest, "keep"), 0o755); err != nil {
		t.Fatal(err)
	}

	err := installBinary(dest, func(out string) error {
		return os.WriteFile(out, []byte("new"), 0o755)
	})

	if err == nil {
		t.Fatal("installBinary() error = nil; want the rename failure")
	}
	if _, statErr := os.Stat(filepath.Join(dest, "keep")); statErr != nil {
		t.Errorf("target after the failed rename: %v; want it untouched", statErr)
	}
	entries, readErr := os.ReadDir(dir)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if len(entries) != 1 || entries[0].Name() != "lym" {
		t.Errorf("install directory = %v; want the target alone", entries)
	}
}

// TestInstallBinary_RenamesTheBuildOverTheTarget verifies a deploy never rewrites the installed binary in place:
// a reader holding the old file keeps its content, and the install directory ends with the target alone.
func TestInstallBinary_RenamesTheBuildOverTheTarget(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	buildErr := errors.New("go build: exit status 1")
	tests := []struct {
		name        string
		buildErr    error
		wantErr     error
		wantContent string
	}{
		{"BuildSucceeds", nil, nil, "new"},
		{"BuildFails", buildErr, buildErr, "old"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			dest := filepath.Join(dir, "lym")
			if err := os.WriteFile(dest, []byte("old"), 0o755); err != nil {
				t.Fatal(err)
			}
			held, err := os.Open(dest)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { held.Close() })

			err = installBinary(dest, func(out string) error {
				if err := os.WriteFile(out, []byte("new"), 0o755); err != nil {
					return err
				}
				return tt.buildErr
			})

			if !errors.Is(err, tt.wantErr) {
				t.Errorf("installBinary() error = %v; want %v", err, tt.wantErr)
			}
			if got, _ := os.ReadFile(dest); string(got) != tt.wantContent {
				t.Errorf("target content = %q; want %q", got, tt.wantContent)
			}
			if got, _ := io.ReadAll(held); string(got) != "old" {
				t.Errorf("held old file content = %q; want \"old\", never rewritten in place", got)
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 1 || entries[0].Name() != "lym" {
				t.Errorf("install directory = %v; want the target alone", entries)
			}
		})
	}
}
