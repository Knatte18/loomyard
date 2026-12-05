// language.go holds the hub side's language seam: the code behind each toolchain kind and each dependency kind.
// A farm language is a row of the language table that owns a farm block, which names one kind of each.
// The toolchain kind reads this machine's toolchain and the share of it a farm gets.
// The dependency kind reads how a worktree names its dependencies, and sends them.

package farmlisten

import (
	"context"
	"fmt"
	"path"
	"strings"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/langtable"
)

// hubToolchain is what the hub reads and sends of one toolchain kind.
type hubToolchain interface {
	// callerToolchain returns this machine's toolchain of language as program resolves in the directory dir.
	// It also returns the root of the toolchain's distribution.
	callerToolchain(ctx context.Context, language farmwire.Language, program, dir string) (farmwire.Toolchain, string, error)
	// keepsDistributionEntry returns whether the entry at a slash path of toolchain's distribution travels to a farm.
	keepsDistributionEntry(toolchain farmwire.Toolchain) func(name string) bool
	// dependencyProgram returns the toolchain program that finds and fetches the dependencies.
	// goBinary is the call's own go binary, and an empty result names the language's program on PATH.
	dependencyProgram(goBinary string) string
}

// hubToolchains holds the hub's code for every toolchain kind.
var hubToolchains = map[langtable.ToolchainKind]hubToolchain{
	langtable.ToolchainGoEnv:     goEnvToolchain{},
	langtable.ToolchainDotnetSDK: dotnetSDKToolchain{},
}

// hubDependencies is what the hub reads and sends of one dependency kind.
type hubDependencies interface {
	// worktreeDependencies returns the dependencies the worktree at root names.
	worktreeDependencies(root string) ([]farmwire.Dependency, error)
	// archive returns the stream of the dependency files of missing that source's machine holds or can fetch.
	archive(ctx context.Context, source DependencySource, missing []farmwire.Dependency) (*DependencyArchive, error)
}

// hubDependencyKinds holds the hub's code for every dependency kind.
var hubDependencyKinds = map[langtable.DependencyKind]hubDependencies{
	langtable.DependenciesNone:      noDependencies{},
	langtable.DependenciesGoSum:     goSumDependencies{},
	langtable.DependenciesNuGetLock: nugetLockDependencies{},
}

// hubLanguage is one farm language as the hub reads and sends its runs: its farm block and the code behind its kinds.
type hubLanguage struct {
	name         farmwire.Language
	farm         langtable.Farm
	toolchain    hubToolchain
	dependencies hubDependencies
}

// hubLanguageOf returns the farm language named name in languages,
// and an error for a name whose row owns no farm block.
func hubLanguageOf(languages langtable.Table, name farmwire.Language) (hubLanguage, error) {
	farm, ok := languages.FarmOf(string(name))
	if !ok {
		return hubLanguage{}, fmt.Errorf("farmlisten: %q is no language a farm runs", name)
	}
	return hubLanguage{
		name: name, farm: farm, toolchain: hubToolchains[farm.Toolchain], dependencies: hubDependencyKinds[farm.Dependencies],
	}, nil
}

// callerToolchain returns this machine's toolchain of the language as it resolves in the directory dir.
// It also returns the root of the toolchain's distribution.
func (l hubLanguage) callerToolchain(ctx context.Context, dir string) (farmwire.Toolchain, string, error) {
	return l.toolchain.callerToolchain(ctx, l.name, l.farm.Programs[0], dir)
}

// goEnvToolchain is the Go toolchain `go env` describes.
type goEnvToolchain struct{}

// callerToolchain implements hubToolchain: the toolchain `go env GOVERSION GOROOT` names.
func (goEnvToolchain) callerToolchain(ctx context.Context, language farmwire.Language, program, dir string) (farmwire.Toolchain, string, error) {
	out, err := runToolchain(ctx, dir, program, "env", "GOVERSION", "GOROOT")
	if err != nil {
		return farmwire.Toolchain{}, "", err
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 2 {
		return farmwire.Toolchain{}, "", fmt.Errorf("farmlisten: `go env GOVERSION GOROOT` printed %q, not two lines", out)
	}
	return farmwire.Toolchain{Language: language, Version: strings.TrimSpace(lines[0])}, strings.TrimSpace(lines[1]), nil
}

// keepsDistributionEntry implements hubToolchain: every entry of a Go distribution travels.
func (goEnvToolchain) keepsDistributionEntry(farmwire.Toolchain) func(string) bool {
	return func(string) bool { return true }
}

// dependencyProgram implements hubToolchain: the call's own go binary.
func (goEnvToolchain) dependencyProgram(goBinary string) string {
	return goBinary
}

// dotnetSDKToolchain is a .NET SDK.
type dotnetSDKToolchain struct{}

// callerToolchain implements hubToolchain: the SDK `dotnet --version` names in dir.
// Its root is the directory that holds the sdk directory `dotnet --list-sdks` lists.
func (dotnetSDKToolchain) callerToolchain(ctx context.Context, language farmwire.Language, program, dir string) (farmwire.Toolchain, string, error) {
	version, err := runToolchain(ctx, dir, program, "--version")
	if err != nil {
		return farmwire.Toolchain{}, "", err
	}
	version = strings.TrimSpace(version)
	sdks, err := runToolchain(ctx, dir, program, "--list-sdks")
	if err != nil {
		return farmwire.Toolchain{}, "", err
	}
	root, ok := dotnetRoot(sdks, version)
	if !ok {
		return farmwire.Toolchain{}, "", fmt.Errorf("farmlisten: `dotnet --list-sdks` printed %q, which names no SDK %s", sdks, version)
	}
	return farmwire.Toolchain{Language: language, Version: version}, root, nil
}

// keepsDistributionEntry implements hubToolchain.
// Of the SDKs in the sdk directory, only the one of toolchain's version travels.
func (dotnetSDKToolchain) keepsDistributionEntry(toolchain farmwire.Toolchain) func(string) bool {
	return func(name string) bool {
		dir, base := path.Split(name)
		return dir != dotnetSDKDirName+"/" || base == toolchain.Version
	}
}

// dependencyProgram implements hubToolchain: the dotnet program on PATH.
func (dotnetSDKToolchain) dependencyProgram(string) string {
	return ""
}

// noDependencies is the dependency kind of a language whose worktree names no dependency.
type noDependencies struct{}

// worktreeDependencies implements hubDependencies: none.
func (noDependencies) worktreeDependencies(string) ([]farmwire.Dependency, error) {
	return nil, nil
}

// archive implements hubDependencies: a language that keeps no dependency cache has none to send.
func (noDependencies) archive(_ context.Context, source DependencySource, missing []farmwire.Dependency) (*DependencyArchive, error) {
	return nil, fmt.Errorf("farmlisten: the %s language keeps no dependency cache, so %s cannot be sent", source.Language, dependencyNames(missing))
}

// goSumDependencies is the dependency kind of the Go module versions a go.sum names.
type goSumDependencies struct{}

// worktreeDependencies implements hubDependencies: the module versions of the go.sum at the worktree's root.
func (goSumDependencies) worktreeDependencies(root string) ([]farmwire.Dependency, error) {
	return worktreeModules(root)
}

// archive implements hubDependencies: the module cache files of the modules.
func (goSumDependencies) archive(ctx context.Context, source DependencySource, missing []farmwire.Dependency) (*DependencyArchive, error) {
	return source.moduleArchive(ctx, missing)
}

// nugetLockDependencies is the dependency kind of the NuGet packages a worktree's lock and assets files name.
type nugetLockDependencies struct{}

// worktreeDependencies implements hubDependencies: the NuGet packages of the worktree's lock and assets files.
func (nugetLockDependencies) worktreeDependencies(root string) ([]farmwire.Dependency, error) {
	return worktreePackages(root)
}

// archive implements hubDependencies: the global packages folder files of the packages.
func (nugetLockDependencies) archive(ctx context.Context, source DependencySource, missing []farmwire.Dependency) (*DependencyArchive, error) {
	return source.packageArchive(ctx, missing)
}

// DependencyProgram returns the toolchain program that finds and fetches the dependencies of language.
// language is a farm language of languages, and goBinary is the call's own go binary, which a Go run uses.
// An empty result names the language's program on PATH, as it does for a language no farm runs.
func DependencyProgram(languages langtable.Table, language farmwire.Language, goBinary string) string {
	row, err := hubLanguageOf(languages, language)
	if err != nil {
		return ""
	}
	return row.toolchain.dependencyProgram(goBinary)
}
