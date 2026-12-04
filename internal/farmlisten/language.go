// language.go holds the hub side's language seam.
// It is what the listener reads, sends and provisions for the runs of one language.
// Each language owns how a worktree names its dependencies and how they are sent.
// It also owns its toolchain and the share of it a farm gets.

package farmlisten

import (
	"context"
	"fmt"
	"path"
	"strings"

	"github.com/Knatte18/loomyard/internal/farmwire"
)

// hubLanguage is what the hub reads and sends for the runs of one programming language.
type hubLanguage interface {
	// worktreeDependencies returns the dependencies the worktree at root names.
	worktreeDependencies(root string) ([]farmwire.Dependency, error)
	// archive returns the stream of the dependency files of missing that source's machine holds or can fetch.
	archive(ctx context.Context, source DependencySource, missing []farmwire.Dependency) (*DependencyArchive, error)
	// callerToolchain returns this machine's toolchain as it resolves in the directory dir, and the root of its distribution.
	callerToolchain(ctx context.Context, dir string) (farmwire.Toolchain, string, error)
	// keepsDistributionEntry returns whether the entry at a slash path of toolchain's distribution travels to a farm.
	keepsDistributionEntry(toolchain farmwire.Toolchain) func(name string) bool
	// program returns the toolchain program that finds and fetches the dependencies, given the call's own go binary.
	// It is empty for the program of the language on PATH.
	program(goBinary string) string
}

// hubLanguages holds every language the hub sends runs of.
var hubLanguages = map[farmwire.Language]hubLanguage{
	farmwire.LanguageGo:     goHub{},
	farmwire.LanguageDotnet: dotnetHub{},
}

// hubLanguageOf returns the language named name, and an error for one no farm runs.
func hubLanguageOf(name farmwire.Language) (hubLanguage, error) {
	language, ok := hubLanguages[name]
	if !ok {
		return nil, fmt.Errorf("farmlisten: %q is no language a farm runs", name)
	}
	return language, nil
}

// goHub is the Go language of the hub.
type goHub struct{}

// worktreeDependencies implements hubLanguage: the module versions of the go.sum at the worktree's root.
func (goHub) worktreeDependencies(root string) ([]farmwire.Dependency, error) {
	return worktreeModules(root)
}

// archive implements hubLanguage: the module cache files of the modules.
func (goHub) archive(ctx context.Context, source DependencySource, missing []farmwire.Dependency) (*DependencyArchive, error) {
	return source.moduleArchive(ctx, missing)
}

// callerToolchain implements hubLanguage: the toolchain `go env GOVERSION GOROOT` names.
func (goHub) callerToolchain(ctx context.Context, dir string) (farmwire.Toolchain, string, error) {
	out, err := runToolchain(ctx, dir, farmwire.LanguageGo.Program(), "env", "GOVERSION", "GOROOT")
	if err != nil {
		return farmwire.Toolchain{}, "", err
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 2 {
		return farmwire.Toolchain{}, "", fmt.Errorf("farmlisten: `go env GOVERSION GOROOT` printed %q, not two lines", out)
	}
	return farmwire.Toolchain{Language: farmwire.LanguageGo, Version: strings.TrimSpace(lines[0])}, strings.TrimSpace(lines[1]), nil
}

// keepsDistributionEntry implements hubLanguage: every entry of a Go distribution travels.
func (goHub) keepsDistributionEntry(farmwire.Toolchain) func(string) bool {
	return func(string) bool { return true }
}

// program implements hubLanguage: the call's own go binary.
func (goHub) program(goBinary string) string {
	return goBinary
}

// dotnetHub is the .NET language of the hub.
type dotnetHub struct{}

// worktreeDependencies implements hubLanguage: the NuGet packages of the worktree's lock and assets files.
func (dotnetHub) worktreeDependencies(root string) ([]farmwire.Dependency, error) {
	return worktreePackages(root)
}

// archive implements hubLanguage: the global packages folder files of the packages.
func (dotnetHub) archive(ctx context.Context, source DependencySource, missing []farmwire.Dependency) (*DependencyArchive, error) {
	return source.packageArchive(ctx, missing)
}

// callerToolchain implements hubLanguage: the SDK `dotnet --version` names in dir.
// Its root is the directory that holds the sdk directory `dotnet --list-sdks` lists.
func (dotnetHub) callerToolchain(ctx context.Context, dir string) (farmwire.Toolchain, string, error) {
	version, err := runToolchain(ctx, dir, farmwire.LanguageDotnet.Program(), "--version")
	if err != nil {
		return farmwire.Toolchain{}, "", err
	}
	version = strings.TrimSpace(version)
	sdks, err := runToolchain(ctx, dir, farmwire.LanguageDotnet.Program(), "--list-sdks")
	if err != nil {
		return farmwire.Toolchain{}, "", err
	}
	root, ok := dotnetRoot(sdks, version)
	if !ok {
		return farmwire.Toolchain{}, "", fmt.Errorf("farmlisten: `dotnet --list-sdks` printed %q, which names no SDK %s", sdks, version)
	}
	return farmwire.Toolchain{Language: farmwire.LanguageDotnet, Version: version}, root, nil
}

// keepsDistributionEntry implements hubLanguage.
// Of the SDKs in the sdk directory, only the one of toolchain's version travels.
func (dotnetHub) keepsDistributionEntry(toolchain farmwire.Toolchain) func(string) bool {
	return func(name string) bool {
		dir, base := path.Split(name)
		return dir != dotnetSDKDirName+"/" || base == toolchain.Version
	}
}

// program implements hubLanguage: the dotnet program on PATH.
func (dotnetHub) program(string) string {
	return ""
}

// DependencyProgram returns the toolchain program that finds and fetches the dependencies of language.
// goBinary is the call's own go binary, which a Go run uses.
// An empty result names the language's program on PATH, as it does for a language no farm runs.
func DependencyProgram(language farmwire.Language, goBinary string) string {
	row, err := hubLanguageOf(language)
	if err != nil {
		return ""
	}
	return row.program(goBinary)
}
