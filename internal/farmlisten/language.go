// language.go holds the hub side's language seam: the code behind each toolchain kind and each dependency kind.
// A farm language is a row of the language table that owns a farm block, which names one kind of each.
// The toolchain kind reads this machine's toolchain and the share of it a farm gets.
// The dependency kind reads how a worktree names its dependencies, and sends them.

package farmlisten

import (
	"context"
	"fmt"
	"os/exec"
	"path"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gocmdenv"
	"github.com/Knatte18/loomyard/internal/langtable"
)

// hubToolchain is what the hub reads and sends of one toolchain kind.
type hubToolchain interface {
	// callerToolchain returns this machine's toolchain of language as programs resolve in the directory dir.
	// programs are the farm block's, the first the one that reports the version.
	// It also returns the root of the toolchain's distribution.
	callerToolchain(ctx context.Context, language farmwire.Language, programs []string, dir string) (farmwire.Toolchain, string, error)
	// keepsDistributionEntry returns whether the entry at a slash path of toolchain's distribution travels to a farm.
	keepsDistributionEntry(toolchain farmwire.Toolchain) func(name string) bool
	// carriedFiles returns the files from outside the distribution's root that travel with it.
	// They are keyed by the slash path they take in the distribution, and programs are the farm block's.
	carriedFiles(programs []string) (map[string]string, error)
	// writtenPrograms returns the executable scripts the hub writes into the distribution, keyed by slash path.
	// Each takes the place of the distribution's own entry at its path.
	writtenPrograms() map[string]string
	// dependencyProgram returns the toolchain program that finds and fetches the dependencies.
	// goBinary is the call's own go binary, and an empty result names the language's program on PATH.
	dependencyProgram(goBinary string) string
	// wayForward is the way forward when worktree, a phrase naming a worktree, resolves no toolchain of the kind.
	// build is the hub's build command, empty when the hub declares none.
	wayForward(worktree, build string) string
}

// hubToolchains holds the hub's code for every toolchain kind.
var hubToolchains = map[langtable.ToolchainKind]hubToolchain{
	langtable.ToolchainGoEnv:     goEnvToolchain{},
	langtable.ToolchainDotnetSDK: dotnetSDKToolchain{},
	langtable.ToolchainUVPython:  uvPythonToolchain{},
	langtable.ToolchainNodeDist:  nodeDistToolchain{},
	langtable.ToolchainRustup:    rustupToolchain{},
}

// hubDependencies is what the hub reads and sends of one dependency kind.
type hubDependencies interface {
	// worktreeDependencies returns the dependencies the worktree at root names.
	// toolchain returns the worktree's toolchain, which a kind that reads it calls.
	worktreeDependencies(root string, toolchain ToolchainReader) ([]farmwire.Dependency, error)
	// localCause returns why the worktree at root names dependencies no farm run can be sent, or "" when none.
	localCause(root string, toolchain ToolchainReader) string
	// archive returns the stream of the dependency files of missing that source's machine holds or can fetch.
	archive(ctx context.Context, source DependencySource, missing []farmwire.Dependency) (*DependencyArchive, error)
}

// ToolchainReader returns the toolchain a worktree resolves to, as CallerToolchain reads it.
// A toolchain with no version names none, as for a language the farm runs only beside the hub's own.
type ToolchainReader func() (farmwire.Toolchain, error)

// hubDependencyKinds holds the hub's code for every dependency kind.
var hubDependencyKinds = map[langtable.DependencyKind]hubDependencies{
	langtable.DependenciesNone:      noDependencies{},
	langtable.DependenciesGoSum:     goSumDependencies{},
	langtable.DependenciesNuGetLock: nugetLockDependencies{},
	langtable.DependenciesUVLock:    uvLockDependencies{},
	langtable.DependenciesNPMLock:   npmLockDependencies{},
	langtable.DependenciesCargoLock: cargoLockDependencies{},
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

// UnreadToolchainCause returns why a farm run gets no toolchain of language from worktree, and the way forward.
// worktree is a phrase naming a worktree, and err is the failed read of the toolchain there.
// build is the hub's build command, which the way forward names for a kind the build step makes, such as a .venv.
// It is empty when the hub declares none.
func UnreadToolchainCause(languages langtable.Table, language farmwire.Language, worktree, build string, err error) string {
	return fmt.Sprintf("this machine's %s toolchain cannot be read in %s: %v; way forward: %s",
		language, worktree, err, toolchainWayForward(languages, language, worktree, build))
}

// toolchainWayForward returns the way forward when worktree resolves no toolchain of language.
// worktree is a phrase naming a worktree, and build is the hub's build command, empty when the hub declares none.
func toolchainWayForward(languages langtable.Table, language farmwire.Language, worktree, build string) string {
	row, err := hubLanguageOf(languages, language)
	if err != nil {
		return "make this machine's toolchain readable in " + worktree
	}
	return row.toolchain.wayForward(worktree, build)
}

// callerToolchain returns this machine's toolchain of the language as it resolves in the directory dir.
// It also returns the root of the toolchain's distribution.
func (l hubLanguage) callerToolchain(ctx context.Context, dir string) (farmwire.Toolchain, string, error) {
	return l.toolchain.callerToolchain(ctx, l.name, l.farm.Programs, dir)
}

// goEnvToolchain is the Go toolchain `go env` describes.
type goEnvToolchain struct{}

// callerToolchain implements hubToolchain: the toolchain `go env GOVERSION GOROOT` names under `GOTOOLCHAIN=local`.
// A go.mod in dir therefore makes go neither download nor report another release.
func (goEnvToolchain) callerToolchain(ctx context.Context, language farmwire.Language, programs []string, dir string) (farmwire.Toolchain, string, error) {
	out, err := runToolchain(ctx, dir, gocmdenv.Local(nil), programs[0], "env", "GOVERSION", "GOROOT")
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

// carriedFiles implements hubToolchain: a Go distribution carries nothing from outside it.
func (goEnvToolchain) carriedFiles([]string) (map[string]string, error) {
	return nil, nil
}

// writtenPrograms implements hubToolchain: a Go distribution travels with its own programs.
func (goEnvToolchain) writtenPrograms() map[string]string {
	return nil
}

// dependencyProgram implements hubToolchain: the call's own go binary.
func (goEnvToolchain) dependencyProgram(goBinary string) string {
	return goBinary
}

// wayForward implements hubToolchain.
func (goEnvToolchain) wayForward(string, string) string {
	return "put go on the PATH the hub's gate calls run with"
}

// dotnetSDKToolchain is a .NET SDK.
type dotnetSDKToolchain struct{}

// callerToolchain implements hubToolchain: the SDK `dotnet --version` names in dir.
// Its root is the directory that holds the sdk directory `dotnet --list-sdks` lists.
func (dotnetSDKToolchain) callerToolchain(ctx context.Context, language farmwire.Language, programs []string, dir string) (farmwire.Toolchain, string, error) {
	version, err := runToolchain(ctx, dir, nil, programs[0], "--version")
	if err != nil {
		return farmwire.Toolchain{}, "", err
	}
	version = strings.TrimSpace(version)
	sdks, err := runToolchain(ctx, dir, nil, programs[0], "--list-sdks")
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

// carriedFiles implements hubToolchain: a .NET distribution carries nothing from outside it.
func (dotnetSDKToolchain) carriedFiles([]string) (map[string]string, error) {
	return nil, nil
}

// writtenPrograms implements hubToolchain: a .NET distribution travels with its own programs.
func (dotnetSDKToolchain) writtenPrograms() map[string]string {
	return nil
}

// dependencyProgram implements hubToolchain: the dotnet program on PATH.
func (dotnetSDKToolchain) dependencyProgram(string) string {
	return ""
}

// wayForward implements hubToolchain.
func (dotnetSDKToolchain) wayForward(worktree, _ string) string {
	return "put dotnet on the PATH the hub's gate calls run with, with the SDK the global.json of " + worktree + " names"
}

// uvPythonToolchain is a uv-managed CPython install, whose interpreter uv finds in a worktree.
// Its farm block's programs are the interpreter's name and uv's, in that order.
type uvPythonToolchain struct{}

// callerToolchain implements hubToolchain.
// The interpreter is the one `uv python find` prints in dir.
// Its root is the install below `uv python dir` that the interpreter resolves into.
// The version is the interpreter's, then `+uv` and uv's.
// An interpreter outside that directory, such as a system Python, is no toolchain a farm can be sent.
func (uvPythonToolchain) callerToolchain(ctx context.Context, language farmwire.Language, programs []string, dir string) (farmwire.Toolchain, string, error) {
	uv := programs[1]
	found, err := runToolchain(ctx, dir, nil, uv, "python", "find")
	if err != nil {
		return farmwire.Toolchain{}, "", err
	}
	installs, err := runToolchain(ctx, dir, nil, uv, "python", "dir")
	if err != nil {
		return farmwire.Toolchain{}, "", err
	}
	root, interpreter, err := uvInstallOf(strings.TrimSpace(installs), strings.TrimSpace(found))
	if err != nil {
		return farmwire.Toolchain{}, "", err
	}
	pythonVersion, err := runToolchain(ctx, dir, nil, interpreter, "--version")
	if err != nil {
		return farmwire.Toolchain{}, "", err
	}
	uvVersion, err := runToolchain(ctx, dir, nil, uv, "--version")
	if err != nil {
		return farmwire.Toolchain{}, "", err
	}
	version, err := uvPythonVersion(pythonVersion, uvVersion)
	if err != nil {
		return farmwire.Toolchain{}, "", err
	}
	return farmwire.Toolchain{Language: language, Version: version}, root, nil
}

// uvInstallOf returns the uv-managed install that interpreter belongs to, below uv's Python directory installs.
// It also returns the interpreter's resolved path.
// Both paths are resolved through their links first, as a virtual environment's interpreter links into its install.
// It returns an error for an interpreter outside installs.
func uvInstallOf(installs, interpreter string) (string, string, error) {
	resolvedInstalls, err := filepath.EvalSymlinks(installs)
	if err != nil {
		return "", "", fmt.Errorf("farmlisten: resolve uv's Python directory %s: %w", installs, err)
	}
	resolved, err := filepath.EvalSymlinks(interpreter)
	if err != nil {
		return "", "", fmt.Errorf("farmlisten: resolve the interpreter %s: %w", interpreter, err)
	}
	relative, err := filepath.Rel(resolvedInstalls, resolved)
	first, rest, nested := strings.Cut(filepath.ToSlash(relative), "/")
	if err != nil || !filepath.IsLocal(relative) || !nested || rest == "" {
		return "", "", fmt.Errorf("farmlisten: the interpreter %s resolves to %s, outside uv's Python directory %s, so it is no uv-managed CPython",
			interpreter, resolved, resolvedInstalls)
	}
	return filepath.Join(resolvedInstalls, first), resolved, nil
}

// uvPythonVersion returns the toolchain version of an interpreter and uv, from what their `--version` printed:
// such as `3.12.7+uv0.13.9` from `Python 3.12.7` and `uv 0.13.9 (x86_64-unknown-linux-gnu)`.
func uvPythonVersion(pythonPrinted, uvPrinted string) (string, error) {
	python := strings.Fields(pythonPrinted)
	uv := strings.Fields(uvPrinted)
	if len(python) < 2 || python[0] != "Python" || len(uv) < 2 || uv[0] != "uv" {
		return "", fmt.Errorf("farmlisten: `python --version` printed %q and `uv --version` %q; want `Python <version>` and `uv <version>`",
			pythonPrinted, uvPrinted)
	}
	return python[1] + "+uv" + uv[1], nil
}

// keepsDistributionEntry implements hubToolchain: every entry of the install travels.
func (uvPythonToolchain) keepsDistributionEntry(farmwire.Toolchain) func(string) bool {
	return func(string) bool { return true }
}

// carriedFiles implements hubToolchain: the uv program on this machine's PATH, which travels into the install's bin.
func (uvPythonToolchain) carriedFiles(programs []string) (map[string]string, error) {
	uv, err := exec.LookPath(programs[1])
	if err != nil {
		return nil, fmt.Errorf("farmlisten: find %s, which travels with the CPython install: %w", programs[1], err)
	}
	return map[string]string{path.Join("bin", programs[1]): uv}, nil
}

// writtenPrograms implements hubToolchain: a CPython install travels with its own programs.
func (uvPythonToolchain) writtenPrograms() map[string]string {
	return nil
}

// dependencyProgram implements hubToolchain: none, since the wheels are fetched from the URLs the lock names.
func (uvPythonToolchain) dependencyProgram(string) string {
	return ""
}

// wayForward implements hubToolchain: make the worktree's .venv, through the hub's build step when it declares one.
func (uvPythonToolchain) wayForward(worktree, build string) string {
	// The install comes first, since uv falls back to a system Python while it manages none.
	const install = "install a CPython with `uv python install`, then make the .venv of"
	if build == "" {
		return fmt.Sprintf("%s %s with `uv venv`", install, worktree)
	}
	return fmt.Sprintf("%s %s by running the hub's build step there: `%s`", install, worktree, build)
}

// noDependencies is the dependency kind of a language whose worktree names no dependency.
type noDependencies struct{}

// worktreeDependencies implements hubDependencies: none.
func (noDependencies) worktreeDependencies(string, ToolchainReader) ([]farmwire.Dependency, error) {
	return nil, nil
}

// localCause implements hubDependencies: none.
func (noDependencies) localCause(string, ToolchainReader) string {
	return ""
}

// archive implements hubDependencies: a language that keeps no dependency cache has none to send.
func (noDependencies) archive(_ context.Context, source DependencySource, missing []farmwire.Dependency) (*DependencyArchive, error) {
	return nil, fmt.Errorf("farmlisten: the %s language keeps no dependency cache, so %s cannot be sent", source.Language, dependencyNames(missing))
}

// goSumDependencies is the dependency kind of the Go module versions a go.sum names.
type goSumDependencies struct{}

// worktreeDependencies implements hubDependencies: the module versions of the go.sum of each module of the worktree.
func (goSumDependencies) worktreeDependencies(root string, _ ToolchainReader) ([]farmwire.Dependency, error) {
	return worktreeModules(root)
}

// localCause implements hubDependencies: `go mod download` fetches any module, so none keeps a run here.
func (goSumDependencies) localCause(string, ToolchainReader) string {
	return ""
}

// archive implements hubDependencies: the module cache files of the modules.
func (goSumDependencies) archive(ctx context.Context, source DependencySource, missing []farmwire.Dependency) (*DependencyArchive, error) {
	return source.moduleArchive(ctx, missing)
}

// nugetLockDependencies is the dependency kind of the NuGet packages a worktree's lock and assets files name.
type nugetLockDependencies struct{}

// worktreeDependencies implements hubDependencies: the NuGet packages of the worktree's lock and assets files.
func (nugetLockDependencies) worktreeDependencies(root string, _ ToolchainReader) ([]farmwire.Dependency, error) {
	return worktreePackages(root)
}

// localCause implements hubDependencies: a package this machine lacks refuses the run once the farm asks for it.
func (nugetLockDependencies) localCause(string, ToolchainReader) string {
	return ""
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
