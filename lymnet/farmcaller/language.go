// language.go holds the hub side's language seam, the code behind the kinds a farm language's facts name, one of each:
// a toolchain kind, which reads this machine's toolchain and the share of it a farm gets,
// and a dependency kind, which reads how a worktree names its dependencies, and sends them.

package farmcaller

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/lymnet/farmlang"
	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmwire"
)

// pinLocalToolchain returns a copy of env whose one GOTOOLCHAIN entry, last, is `GOTOOLCHAIN=local`.
// A nil env stands for the process's environment.
func pinLocalToolchain(env []string) []string {
	if env == nil {
		env = os.Environ()
	}
	pinned := slices.DeleteFunc(slices.Clone(env), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return name == "GOTOOLCHAIN"
	})
	return append(pinned, "GOTOOLCHAIN=local")
}

// hubToolchain is what the hub reads and sends of one toolchain kind.
type hubToolchain interface {
	// callerToolchain returns this machine's toolchain of language as programs resolve in the directory dir.
	// programs are the language's, the first the one that reports the version.
	// It also returns the root of the toolchain's distribution.
	callerToolchain(ctx context.Context, language farmwire.Language, programs []string, dir string) (farmwire.Toolchain, string, error)
	// keepsDistributionEntry returns whether the entry at a slash path of toolchain's distribution travels to a farm.
	keepsDistributionEntry(toolchain farmwire.Toolchain) func(name string) bool
	// carriedFiles returns the files from outside the distribution's root that travel with it.
	// They are keyed by the slash path they take in the distribution, and programs are the language's.
	carriedFiles(programs []string) (map[string]string, error)
	// writtenPrograms returns the executable scripts the hub writes into the distribution, keyed by slash path.
	// Each takes the place of the distribution's own entry at its path.
	writtenPrograms() map[string]string
	// dependencyProgram returns the toolchain program that finds and fetches the dependencies.
	// goBinary is the call's own go binary, and an empty result names the language's program on PATH.
	dependencyProgram(goBinary string) string
	// wayForward is the way forward when worktree resolves no toolchain of the kind.
	// worktree is a phrase naming a worktree or a folder of one.
	// build is the hub's build command, empty when the hub declares none.
	wayForward(worktree, build string) string
}

// hubToolchains holds the hub's code for every toolchain kind.
var hubToolchains = map[farmlang.ToolchainKind]hubToolchain{
	farmlang.ToolchainGoEnv:     goEnvToolchain{},
	farmlang.ToolchainDotnetSDK: dotnetSDKToolchain{},
	farmlang.ToolchainUVPython:  uvPythonToolchain{},
	farmlang.ToolchainNodeDist:  nodeDistToolchain{},
	farmlang.ToolchainRustup:    rustupToolchain{},
}

// hubDependencies is what the hub reads and sends of one dependency kind.
type hubDependencies interface {
	// worktreeDependencies returns the dependencies the worktree at root names for a run of commands.
	// Nil commands stand for any run, and a kind whose files name one set for the whole worktree does not read them.
	// toolchain returns the toolchain the caller resolves for the run, which a kind that reads it calls.
	// restored holds the projects the caller has restored, which a kind that restores reads.
	worktreeDependencies(root string, commands []RunCommand, toolchain ToolchainReader, restored *RestoreRecord) ([]farmwire.Dependency, error)
	// localCause returns why no farm run can be sent the dependencies the worktree at root names for commands.
	// It returns "" when there is no cause.
	localCause(root string, commands []RunCommand, toolchain ToolchainReader) string
	// lockFiles returns the paths of the lock files that pick the dependencies commands need in the worktree at root.
	// One of them may not exist.
	lockFiles(root string, commands []RunCommand) ([]string, error)
	// archive returns the stream of the dependency files of missing that source's machine holds or can fetch.
	archive(ctx context.Context, source DependencySource, missing []farmwire.Dependency) (*DependencyArchive, error)
}

// ToolchainReader returns the toolchain the caller resolves for a run.
// A toolchain with no version names none, as for a language the farm runs only beside the hub's own.
type ToolchainReader func() (farmwire.Toolchain, error)

// hubDependencyKinds holds the hub's code for every dependency kind.
var hubDependencyKinds = map[farmlang.DependencyKind]hubDependencies{
	farmlang.DependenciesNone:      noDependencies{},
	farmlang.DependenciesGoSum:     goSumDependencies{},
	farmlang.DependenciesNuGetLock: nugetLockDependencies{},
	farmlang.DependenciesUVLock:    uvLockDependencies{},
	farmlang.DependenciesNPMLock:   npmLockDependencies{},
	farmlang.DependenciesCargoLock: cargoLockDependencies{},
}

// hubLanguage is one farm language as the hub reads and sends its runs: its facts and the code behind its kinds.
type hubLanguage struct {
	name         farmwire.Language
	facts        farmlang.Facts
	toolchain    hubToolchain
	dependencies hubDependencies
}

// hubLanguageOf returns the farm language named name in languages.
func hubLanguageOf(languages farmlang.Table, name farmwire.Language) (hubLanguage, error) {
	facts, ok := languages.Of(string(name))
	if !ok {
		return hubLanguage{}, fmt.Errorf("farmlisten: %q is no language a farm runs", name)
	}
	return hubLanguage{
		name: name, facts: facts, toolchain: hubToolchains[facts.Toolchain], dependencies: hubDependencyKinds[facts.Dependencies],
	}, nil
}

// ToolchainCause returns why a farm run of the toolchain resolved stays on this machine.
// It reads that from record, the listener's state record.
// place is a phrase naming where the toolchain resolves, such as "the worktree" or "the folder backend".
// The cause names place and the way forward.
// It returns "" when the farm holds that toolchain or the listener provisions it.
// It also returns "" when the record lists no provisioned toolchain, which leaves the toolchain for the farm to judge.
// A version no farm keeps is the cause itself.
// Otherwise it names the resolved version and the provisioned one.
// When the listener provisions no version of that language, it names what the hub's anchor worktree lacks instead,
// and the way forward names build, the hub's build command, for a toolchain the build step makes.
// languages holds the facts of the toolchain's language, which name its toolchain kind.
func ToolchainCause(record farmlisten.State, languages farmlang.Table, place string, resolved farmwire.Toolchain, build string) string {
	if slices.Contains(record.Provisioned, resolved) || slices.Contains(record.Held, resolved) {
		return ""
	}
	if len(record.Provisioned) == 0 {
		return ""
	}
	if cause := UnkeptVersionCause(languages, resolved, place); cause != "" {
		return cause
	}
	provisioned := ""
	for _, toolchain := range record.Provisioned {
		if toolchain.Language == resolved.Language {
			provisioned = toolchain.Version
		}
	}
	const redrain = "the farm listener then drains, and the next gate call starts one that provisions it"
	if provisioned == "" {
		way := toolchainWayForward(languages, resolved.Language, "the hub's anchor worktree", build)
		return fmt.Sprintf("the %s toolchain %s of %s is on neither the farm nor the farm listener's provision, "+
			"since the listener read no %s toolchain in the hub's anchor worktree; way forward: %s; %s",
			resolved.Language, resolved.Version, place, resolved.Language, way, redrain)
	}
	return fmt.Sprintf("the %s toolchain %s of %s is neither the %s the farm listener provisions from the hub's anchor worktree nor one the farm holds; "+
		"way forward: make %s resolve the anchor's %s, or, to move the hub to %s, rebuild the anchor worktree's toolchain; %s",
		resolved.Language, resolved.Version, place, provisioned, place, provisioned, resolved.Version, redrain)
}

// UnkeptVersionCause returns why no farm keeps toolchain, which worktree resolves.
// worktree is a phrase naming a worktree or a folder of one.
// The cause names the way forward.
// It is "" for a version a farm keeps, and for a toolchain of no farm language.
func UnkeptVersionCause(languages farmlang.Table, toolchain farmwire.Toolchain, worktree string) string {
	facts, ok := languages.Of(string(toolchain.Language))
	if !ok || facts.VersionPattern.MatchString(toolchain.Version) {
		return ""
	}
	return fmt.Sprintf("the %s toolchain %q that %s resolves is of a version no farm keeps, such as a development build's; "+
		"way forward: make %s use a released %s toolchain", toolchain.Language, toolchain.Version, worktree, worktree, toolchain.Language)
}

// UnreadToolchainCause returns why a farm run gets no toolchain of language from worktree, and the way forward.
// worktree is a phrase naming a worktree or a folder of one, and err is the failed read of the toolchain there.
// build is the hub's build command, which the way forward names for a kind the build step makes, such as a .venv.
// It is empty when the hub declares none.
func UnreadToolchainCause(languages farmlang.Table, language farmwire.Language, worktree, build string, err error) string {
	return fmt.Sprintf("this machine's %s toolchain cannot be read in %s: %v; way forward: %s",
		language, worktree, err, toolchainWayForward(languages, language, worktree, build))
}

// toolchainWayForward returns the way forward when worktree resolves no toolchain of language.
// worktree is a phrase naming a worktree or a folder of one.
// build is the hub's build command, empty when the hub declares none.
func toolchainWayForward(languages farmlang.Table, language farmwire.Language, worktree, build string) string {
	row, err := hubLanguageOf(languages, language)
	if err != nil {
		return "make this machine's toolchain readable in " + worktree
	}
	return row.toolchain.wayForward(worktree, build)
}

// callerToolchain returns this machine's toolchain of the language as it resolves in the directory dir.
// It also returns the root of the toolchain's distribution.
func (l hubLanguage) callerToolchain(ctx context.Context, dir string) (farmwire.Toolchain, string, error) {
	return l.toolchain.callerToolchain(ctx, l.name, l.facts.Programs, dir)
}

// goEnvToolchain is the Go toolchain `go env` describes.
type goEnvToolchain struct{}

// callerToolchain implements hubToolchain: the toolchain `go env GOVERSION GOROOT` names under `GOTOOLCHAIN=local`.
// A go.mod in dir therefore makes go neither download nor report another release.
func (goEnvToolchain) callerToolchain(ctx context.Context, language farmwire.Language, programs []string, dir string) (farmwire.Toolchain, string, error) {
	out, err := runToolchain(ctx, dir, pinLocalToolchain(nil), programs[0], "env", "GOVERSION", "GOROOT")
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

// keptDotnetEntries are the slash paths a .NET install consists of beside its SDKs, all of which travel to a farm.
// The packs and manifests of the installed workloads are among them, and so are the workload install records.
// Any other entry stays behind, since a root such as ~/.dotnet also holds the user's state, private keys included.
var keptDotnetEntries = []string{
	"dotnet", "dnx", "LICENSE.txt", "ThirdPartyNotices.txt", "host", "shared", "packs", "templates",
	"sdk-manifests", "metadata/workloads", "library-packs", "template-packs", "tool-packs",
}

// keepsBelow reports whether the entry at the slash path name is one of kept, lies below one or is a directory above one.
func keepsBelow(kept []string, name string) bool {
	return slices.ContainsFunc(kept, func(entry string) bool {
		return name == entry || strings.HasPrefix(entry, name+"/") || strings.HasPrefix(name, entry+"/")
	})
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
// Only what a .NET install consists of travels, and of its SDKs only the one of toolchain's version.
func (dotnetSDKToolchain) keepsDistributionEntry(toolchain farmwire.Toolchain) func(string) bool {
	kept := append(slices.Clone(keptDotnetEntries), path.Join(dotnetSDKDirName, toolchain.Version))
	return func(name string) bool { return keepsBelow(kept, name) }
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

// uvPythonToolchain is a uv-managed CPython install, whose interpreter uv finds in a directory.
// Its language's programs are the interpreter's name and uv's, in that order.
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
// Either path may go through links, as a virtual environment's interpreter links into its install.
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

// keepsDistributionEntry implements hubToolchain: every entry of the install travels but its bytecode caches.
// The interpreter writes those as it runs, so they would change the distribution's digest from one read to the next.
func (uvPythonToolchain) keepsDistributionEntry(farmwire.Toolchain) func(string) bool {
	return func(name string) bool { return path.Base(name) != "__pycache__" }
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

// wayForward implements hubToolchain: make the .venv of worktree, through the hub's build step when it declares one.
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
func (noDependencies) worktreeDependencies(string, []RunCommand, ToolchainReader, *RestoreRecord) ([]farmwire.Dependency, error) {
	return nil, nil
}

// localCause implements hubDependencies: none.
func (noDependencies) localCause(string, []RunCommand, ToolchainReader) string {
	return ""
}

// lockFiles implements hubDependencies: none.
func (noDependencies) lockFiles(string, []RunCommand) ([]string, error) {
	return nil, nil
}

// archive implements hubDependencies: a language that keeps no dependency cache has none to send.
func (noDependencies) archive(_ context.Context, source DependencySource, missing []farmwire.Dependency) (*DependencyArchive, error) {
	return nil, fmt.Errorf("farmlisten: the %s language keeps no dependency cache, so %s cannot be sent", source.Language, dependencyNames(missing))
}

// goSumDependencies is the dependency kind of the Go module versions a go.sum names.
type goSumDependencies struct{}

// worktreeDependencies implements hubDependencies: the module versions of the go.sum of each module of the worktree.
func (goSumDependencies) worktreeDependencies(root string, _ []RunCommand, _ ToolchainReader, _ *RestoreRecord) ([]farmwire.Dependency, error) {
	return worktreeModules(root)
}

// localCause implements hubDependencies: a module directory outside the worktree keeps a run here.
// `go mod download` fetches any other module.
func (goSumDependencies) localCause(root string, commands []RunCommand, _ ToolchainReader) string {
	if err := checkModuleDirectories(root, commands); err != nil {
		return err.Error()
	}
	return ""
}

// lockFiles implements hubDependencies: the go.sum beside the go.mod that holds for each command.
// Under a go.work it also names the go.sum of each module the go.work uses,
// and a go.work.sum with its go.work.
func (goSumDependencies) lockFiles(root string, commands []RunCommand) ([]string, error) {
	files, err := runLockFiles(root, commands, toolLock{name: goModName})
	if err != nil {
		return nil, err
	}
	for i, file := range files {
		files[i] = filepath.Join(filepath.Dir(file), goSumName)
	}
	workspace, err := workspaceSumFiles(root, commands)
	if err != nil {
		return nil, err
	}
	return append(files, workspace...), nil
}

// archive implements hubDependencies: the module cache files of the modules.
func (goSumDependencies) archive(ctx context.Context, source DependencySource, missing []farmwire.Dependency) (*DependencyArchive, error) {
	return source.moduleArchive(ctx, missing)
}

// nugetLockDependencies is the dependency kind of the NuGet packages of the projects a run reaches.
type nugetLockDependencies struct{}

// worktreeDependencies implements hubDependencies: the NuGet packages of the projects commands reach.
func (nugetLockDependencies) worktreeDependencies(root string, commands []RunCommand, toolchain ToolchainReader, restored *RestoreRecord) ([]farmwire.Dependency, error) {
	return worktreePackages(root, commands, toolchain, restored)
}

// localCause implements hubDependencies: a project outside the worktree keeps a run here.
// So does a project with no lock file whose restore took a version that only a package source tells.
// A package this machine lacks shows only once the farm asks for it.
func (nugetLockDependencies) localCause(root string, commands []RunCommand, _ ToolchainReader) string {
	if err := checkProjects(root, commands); err != nil {
		return err.Error()
	}
	return ""
}

// lockFiles implements hubDependencies: the lock file of each project commands build.
func (nugetLockDependencies) lockFiles(root string, commands []RunCommand) ([]string, error) {
	projects, err := builtProjects(root, commands)
	if err != nil {
		return nil, err
	}
	var files []string
	for _, project := range projects {
		dir := filepath.Dir(project)
		if file, held := restoredAssets(dir).lockFile(dir, project); held {
			files = append(files, file)
		}
	}
	return files, nil
}

// archive implements hubDependencies: the global packages folder files of the packages.
func (nugetLockDependencies) archive(ctx context.Context, source DependencySource, missing []farmwire.Dependency) (*DependencyArchive, error) {
	return source.packageArchive(ctx, missing)
}

// DependencyProgram returns the toolchain program that finds and fetches the dependencies of language.
// language is a farm language of languages, and goBinary is the call's own go binary, which a Go run uses.
// An empty result names the language's program on PATH, as it does for a language no farm runs.
func DependencyProgram(languages farmlang.Table, language farmwire.Language, goBinary string) string {
	row, err := hubLanguageOf(languages, language)
	if err != nil {
		return ""
	}
	return row.toolchain.dependencyProgram(goBinary)
}
