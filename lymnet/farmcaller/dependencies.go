// dependencies.go reads the dependencies a worktree names, per language.
// It gathers those a farm lacks from this machine's dependency cache.
// It writes them as the stream that opens a run's data.

package farmcaller

import (
	"archive/tar"
	"bytes"
	"cmp"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"maps"
	"math/rand/v2"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/lymnet/farmlang"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netlog"
	"github.com/Knatte18/lymnet/spawn"
)

// goSumName is the file of a Go module that names the module versions its builds may need.
const goSumName = "go.sum"

// goModSuffix ends the version of a go.sum line that names a module version's go.mod alone.
const goModSuffix = "/go.mod"

// The files of a .NET worktree that name the NuGet packages its builds need.
const (
	// packagesLockName is a project's lock file, which names the version a restore resolved for each package.
	packagesLockName = "packages.lock.json"
	// A lock file named after its project opens and ends so, with the project's name between.
	packagesLockPrefix = "packages."
	packagesLockSuffix = ".lock.json"
	// assetsFileName is the file a restore writes into a project's obj directory, naming every package it resolved.
	assetsFileName = "project.assets.json"
	// objDirName is the directory of a project that holds its assets file.
	objDirName = "obj"
)

// errorLogLevel is the level of an entry of an assets file's log that records an error of the restore.
const errorLogLevel = "Error"

// ErrPackagesLacking marks a failed restore of the worktree for NuGet packages this machine's packages folders lack.
// A caller matches it with errors.Is to tell that failure from any other.
var ErrPackagesLacking = errors.New("farmlisten: packages are missing on this machine")

// ErrOnlyHere marks a run whose NuGet packages no farm can be sent, while a run on this machine may still get them.
var ErrOnlyHere = errors.New("farmlisten: the run needs this machine")

// skippedDirNames are the directories a walk of a .NET worktree does not enter, since none holds a project's own files.
// A testdata directory holds fixtures, which no build of the worktree restores.
var skippedDirNames = []string{".git", "node_modules", "bin", "testdata"}

// projectFileSuffixes end the name of a .NET project file.
var projectFileSuffixes = []string{".csproj", ".fsproj", ".vbproj"}

// globalPackagesPrefix opens the line `dotnet nuget locals global-packages --list` prints.
const globalPackagesPrefix = "global-packages:"

// RunCommand is one shell command of a run.
// It tells which projects the run builds, which lock files hold and how the run installs its packages.
type RunCommand struct {
	// Dir is the absolute directory the command runs in.
	Dir string
	// Words are the words of the command's shell text and then its raw ones.
	// Those of the text are split at every space, a quoted one too, with no placeholder among them.
	// Nil stands for any command run in Dir.
	Words []string
	// RawWords counts the last of Words that reach the program as they are, since no shell reads them.
	RawWords int
}

// WorktreeDependencies returns the dependencies of language that the worktree at root names.
// language is a farm language of languages.
// commands are those of the run that needs the dependencies, and nil stands for any run of the worktree.
// A Go worktree names the module versions of the go.sum of each module of the worktree:
// its root, then every other module by its directory.
// One under a testdata, vendor, node_modules or dot directory counts only as a target of a replace in the root's go.mod.
// Each version is named once, in the order first read.
// One whose every line in every file names its go.mod alone is MetadataOnly, and a module with no go.sum names none.
// A .NET worktree names the packages in the lock files and assets files of the projects that commands reach.
// Those are the projects their solution and project files name, and every project one of these references.
// When commands do not tell, every project of the worktree counts.
// A project's lock file is the one its assets file names.
// It is otherwise the packages.<project>.lock.json or packages.lock.json beside the project.
// Its assets file is the project.assets.json in its obj directory.
// An assets file of a project with no lock file beside it also names the lowest version each package dependency admits.
// A restore with no lock file reads that version while it resolves, even when a higher one wins.
// It reads what that version depends on too, so the lowest version of each dependency of each such package is named.
// One of those that only a package's own manifest names is left out when the global packages folder lacks it.
// The packages of a project's command-line tool references are named too.
// A reference counts only when it writes out its version.
// One whose package this machine's global packages folder lacks after a restore newer than the reference does not.
// The project SDKs of its projects and global.json files are named, and so are the tools of its tool manifests.
// One that no packages folder of this machine holds is left out.
// It names each package once, ordered by id and version.
// Projects with neither a lock file that fits their references nor a current restore result give an *UnrestoredError.
// So does a project with a lock file alone that targets another framework than the one of toolchain's own version.
// Its lock file does not name the targeting packs that takes.
// So does a project that names a PackageDownload and has a lock file alone, since no lock file names that package either.
// A restore result is current when no file that decides the project's packages is newer.
// restored holds the .NET projects the caller has had restored, and nil holds none.
// A project with an import only MSBuild can tell counts as not restored unless restored holds it.
// So does one with no current restore result and a lock file whose fit only MSBuild can tell.
// A project that takes a package at a floating version with no lock file gives an error that matches ErrOnlyHere.
// So does one with no lock file whose restore found the lowest version it asked for at no package source.
// A Python worktree names the registry packages of the uv.lock files of commands that an install on the farm reaches.
// That install runs on Linux, on this machine's architecture, with the CPython of the toolchain the caller resolves.
// toolchain returns that toolchain, and one with no version names no package.
// A TypeScript worktree names the tarballs of the package-lock.json files of commands that an install on the farm takes.
// That install runs on Linux with glibc, on this machine's architecture.
// A Rust worktree names the crates.io crates of the Cargo.lock files of commands.
// The uv.lock, package-lock.json or Cargo.lock of a command is that of the workspace its directory belongs to.
// For a directory of no workspace it is the nearest in that directory or one above it, up to root.
// A command with none adds nothing while another has one, and nil commands take the one at root.
func WorktreeDependencies(languages farmlang.Table, language farmwire.Language, root string, commands []RunCommand, toolchain ToolchainReader, restored *RestoreRecord) ([]farmwire.Dependency, error) {
	row, err := hubLanguageOf(languages, language)
	if err != nil {
		return nil, err
	}
	return row.dependencies.worktreeDependencies(root, commands, toolchain, restored)
}

// LocalCause returns why the dependencies of language that the worktree at root names cannot be sent to a farm.
// It returns "" when they can, and when a failed read of them shows only once the farm asks for them.
// language is a farm language of languages, and toolchain returns the toolchain the caller resolves for the run.
// commands are those of the run that needs the dependencies.
// Their directories name the lock files that hold for it, and their words tell how it installs from them.
// No run's can be sent when it builds with a package, module, crate or project from a path outside the worktree.
// A source that .cargo/config.toml names, and a go.work above the worktree, are not read.
// A .NET run's cannot be sent when a project's restore took a package at a floating version with no lock file.
// Nor can they when such a restore found the lowest version it asked for at no package source.
// A Python run's cannot be sent when a uv.lock of it cannot be read or is of another version than 1.
// Nor can they when an install on the farm reaches a package from git, a URL or a local folder of wheels.
// Nor can they when it reaches one with no wheel that fits the farm.
// Nor can they when a uv command of the run installs the lock's packages from the addresses the lock names.
// A TypeScript run's cannot be sent when a package-lock.json of it cannot be read or is of another version than 2 or 3.
// Nor can they when an install on the farm takes an entry with no https source or no SHA-512 integrity.
func LocalCause(languages farmlang.Table, language farmwire.Language, root string, commands []RunCommand, toolchain ToolchainReader) string {
	row, err := hubLanguageOf(languages, language)
	if err != nil {
		return ""
	}
	return row.dependencies.localCause(root, commands, toolchain)
}

// worktreeModules returns the module versions that the go.sum of each module of the worktree at root names.
func worktreeModules(root string) ([]farmwire.Dependency, error) {
	dirs, err := worktreeModuleDirs(root)
	if err != nil {
		return nil, fmt.Errorf("farmlisten: find the worktree's Go modules: %w", err)
	}
	var modules []farmwire.Dependency
	at := map[[2]string]int{}
	for _, dir := range dirs {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(dir), goSumName))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("farmlisten: read the worktree's go.sum: %w", err)
		}
		for line := range strings.Lines(string(data)) {
			// A go.sum line is a module path, a version and a hash;
			// any other line names nothing.
			fields := strings.Fields(line)
			if len(fields) != 3 {
				continue
			}
			version, goModOnly := strings.CutSuffix(fields[1], goModSuffix)
			key := [2]string{fields[0], version}
			if index, seen := at[key]; seen {
				modules[index].MetadataOnly = modules[index].MetadataOnly && goModOnly
				continue
			}
			at[key] = len(modules)
			modules = append(modules, farmwire.Dependency{Name: fields[0], Version: version, MetadataOnly: goModOnly})
		}
	}
	return modules, nil
}

// packagesLock is the part of a packages.lock.json that names packages: per target framework, each dependency.
type packagesLock struct {
	Dependencies map[string]map[string]struct {
		// Type is Direct, Transitive, CentralTransitive or Project;
		// a project names no package.
		Type string `json:"type"`
		// Requested is the range the project asks for, and empty for a package it does not ask for itself.
		Requested string `json:"requested"`
		Resolved  string `json:"resolved"`
	} `json:"dependencies"`
}

// projectAssets is the part of a project.assets.json that names packages:
// its libraries, keyed `<id>/<version>`, the dependencies of each library per target,
// and each framework's download dependencies, such as a targeting pack.
type projectAssets struct {
	Libraries map[string]struct {
		// Type is package or project;
		// a project names no package.
		Type string `json:"type"`
	} `json:"libraries"`
	// Targets holds per target each library, keyed `<id>/<version>`, with the version range of each of its dependencies.
	Targets map[string]map[string]struct {
		// Type is package or project.
		Type string `json:"type"`
		// Dependencies names packages and referenced projects alike.
		Dependencies map[string]string `json:"dependencies"`
	} `json:"targets"`
	Project struct {
		Restore struct {
			// ProjectPath is the path of the project file.
			ProjectPath string `json:"projectPath"`
			// PackagesPath is the global packages folder the restore used.
			PackagesPath string `json:"packagesPath"`
			// FallbackFolders are the further folders the restore read packages from.
			FallbackFolders []string `json:"fallbackFolders"`
			LockProperties  struct {
				// LockFilePath is the lock file the project names, relative to its directory, and empty when it names none.
				LockFilePath string `json:"nuGetLockFilePath"`
			} `json:"restoreLockProperties"`
		} `json:"restore"`
		Frameworks map[string]struct {
			// Dependencies are the packages the project itself references.
			Dependencies map[string]struct {
				// Version is a range, whose lower bound holds a star when the project floats the version.
				Version string `json:"version"`
			} `json:"dependencies"`
			DownloadDependencies []struct {
				Name string `json:"name"`
				// Version is one range or several joined by semicolons, each naming one version as `[<version>, <version>]`.
				Version string `json:"version"`
			} `json:"downloadDependencies"`
		} `json:"frameworks"`
	} `json:"project"`
	// Logs are the warnings and errors of the restore.
	Logs []struct {
		Code  string `json:"code"`
		Level string `json:"level"`
		// LibraryID is the package the entry is about.
		LibraryID string `json:"libraryId"`
	} `json:"logs"`
}

// packageSet holds NuGet packages by their id and version in lower case.
// Two names of one package that differ in case only are one package.
type packageSet map[[2]string]farmwire.Dependency

// add adds the package name at version, and nothing when either is empty.
func (s packageSet) add(name, version string) {
	if name == "" || version == "" {
		return
	}
	key := packageKey(name, version)
	if _, seen := s[key]; !seen {
		s[key] = farmwire.Dependency{Name: name, Version: version}
	}
}

// packageKey returns the key of a packageSet for the package name at version.
func packageKey(name, version string) [2]string {
	return [2]string{strings.ToLower(name), strings.ToLower(version)}
}

// addLock adds the packages that the lock file at file names.
func (s packageSet) addLock(file string) error {
	var lock packagesLock
	if err := readJSON(file, &lock); err != nil {
		return err
	}
	for _, framework := range lock.Dependencies {
		for name, dep := range framework {
			if dep.Type != "Project" {
				s.add(name, dep.Resolved)
			}
		}
	}
	return nil
}

// addResolved adds the package libraries and the download dependencies that assets names.
func (s packageSet) addResolved(assets projectAssets) {
	for key, library := range assets.Libraries {
		if name, version, ok := strings.Cut(key, "/"); ok && library.Type == "package" {
			s.add(name, version)
		}
	}
	for _, framework := range assets.Project.Frameworks {
		for _, download := range framework.DownloadDependencies {
			for versionRange := range strings.SplitSeq(download.Version, ";") {
				if version, ok := exactVersion(versionRange); ok {
					s.add(download.Name, version)
				}
			}
		}
	}
}

// addLowerBounds adds the lowest version each package range of the targets of assets admits.
func (s packageSet) addLowerBounds(assets projectAssets) {
	for _, target := range assets.Targets {
		// A dependency on a referenced project is written as a bare version, like one on a package.
		// One id may be a project in one target and a package in another.
		referenced := map[string]bool{}
		for key, library := range target {
			if library.Type == "project" {
				name, _, _ := strings.Cut(key, "/")
				referenced[strings.ToLower(name)] = true
			}
		}
		for _, library := range target {
			for name, versionRange := range library.Dependencies {
				if referenced[strings.ToLower(name)] {
					continue
				}
				if version, ok := minimumVersion(versionRange); ok {
					s.add(name, version)
				}
			}
		}
	}
}

// worktreePackages returns the NuGet packages that the projects commands reach in the worktree at root name.
// Each is named once, ordered by id and version.
// Projects whose packages no lock file and no assets file names give an *UnrestoredError.
// toolchain returns the run's SDK, and record holds the projects the caller has had restored.
func worktreePackages(root string, commands []RunCommand, toolchain ToolchainReader, record *RestoreRecord) ([]farmwire.Dependency, error) {
	restored, err := readRestoredPackages(root, commands, toolchain, record)
	if err != nil {
		return nil, err
	}
	found := packageSet{}
	for _, list := range restored.lists() {
		for _, pkg := range restored[list] {
			found.add(pkg.Name, pkg.Version)
		}
	}
	return found.sorted(), nil
}

// sorted returns the packages of the set, ordered by id and version.
func (s packageSet) sorted() []farmwire.Dependency {
	return slices.SortedFunc(maps.Values(s), func(a, b farmwire.Dependency) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)),
			cmp.Compare(strings.ToLower(a.Version), strings.ToLower(b.Version)))
	})
}

// readRestoredPackages returns the NuGet packages that the projects commands reach in the worktree at root name.
// Those are every project of the worktree when commands do not tell.
// Each package is under the packages folders of the restore that names it.
// A directory it may not read is left out.
// Projects whose packages no lock file and no assets file names give an *UnrestoredError.
// A project with no lock file and a version only a package source tells gives an error that matches ErrOnlyHere.
// toolchain returns the run's SDK, and record holds the projects the caller has had restored.
func readRestoredPackages(root string, commands []RunCommand, toolchain ToolchainReader, record *RestoreRecord) (restoredPackages, error) {
	reached, known := reachedProjects(commands)
	reachedDirs := map[string]bool{}
	for project := range reached {
		reachedDirs[filepath.Dir(project)] = true
	}
	found, unlocked := restoredPackages{}, restoredPackages{}
	var projects, versionFiles []string
	err := filepath.WalkDir(root, func(file string, entry fs.DirEntry, err error) error {
		if err != nil {
			return skipUnreadableDir(root, file, entry, err)
		}
		if entry.IsDir() {
			if file != root && slices.Contains(skippedDirNames, entry.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		dir := filepath.Dir(file)
		switch {
		case isProjectFile(entry.Name()):
			if !known || reached[file] {
				projects = append(projects, file)
			}
		case isLockFileName(entry.Name()):
			if !known || reachedDirs[dir] {
				return found.addLockBeside(dir, file)
			}
		case entry.Name() == assetsFileName && filepath.Base(dir) == objDirName:
			if projectDir := filepath.Dir(dir); !known || reachedDirs[projectDir] {
				return addRestoreResult(found, unlocked, projectDir, file)
			}
		case slices.Contains(versionFileNames, entry.Name()):
			versionFiles = append(versionFiles, file)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("farmlisten: read the worktree's NuGet packages: %w", err)
	}
	if err := checkUnlockedVersions(projects); err != nil {
		return nil, err
	}
	unrestored, err := unrestoredProjects(projects, sdkFrameworkOf(toolchain), record)
	if err != nil {
		return nil, err
	}
	if len(unrestored) > 0 {
		return nil, &UnrestoredError{Projects: unrestored}
	}
	for _, project := range projects {
		if err := unlocked.addItems(project); err != nil {
			return nil, fmt.Errorf("farmlisten: read the NuGet packages of the tools of %s: %w", project, err)
		}
	}
	unlocked.addVersionFiles(versionFiles, slices.Concat(found.lists(), unlocked.lists()))
	unlocked.addClosedTo(found)
	return found, nil
}

// skipUnreadableDir returns what a walk of root answers to err, which it met at file.
// A directory below root that it may not read is skipped, and any other error ends the walk.
func skipUnreadableDir(root, file string, entry fs.DirEntry, err error) error {
	if file != root && entry != nil && entry.IsDir() && errors.Is(err, fs.ErrPermission) {
		netlog.Debug("farmlisten: a directory of the worktree is not read for dependencies", "dir", file, "err", err)
		return filepath.SkipDir
	}
	return err
}

// byteOrderMark is the UTF-8 mark some editors open a file with, which no JSON decoder takes.
const byteOrderMark = "\ufeff"

// readJSON decodes the JSON file at file into value.
func readJSON(file string, value any) error {
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(bytes.TrimPrefix(data, []byte(byteOrderMark)), value); err != nil {
		return fmt.Errorf("decode %s: %w", file, err)
	}
	return nil
}

// exactVersion returns the one version a NuGet range of the form `[<version>, <version>]` names.
// It reports false for any other range.
func exactVersion(versionRange string) (string, bool) {
	inner, ok := strings.CutPrefix(versionRange, "[")
	if !ok {
		return "", false
	}
	inner, ok = strings.CutSuffix(inner, "]")
	if !ok {
		return "", false
	}
	low, high, ok := strings.Cut(inner, ",")
	low, high = strings.TrimSpace(low), strings.TrimSpace(high)
	if !ok || low == "" || low != high {
		return "", false
	}
	return low, true
}

// minimumVersion returns the lowest version a NuGet dependency range admits, when the range includes it.
// A bare version is such a lowest version, as is the first bound of a range that opens with `[`.
// It reports false for a range whose lower bound is exclusive or absent, and for a floating version.
func minimumVersion(versionRange string) (string, bool) {
	low := strings.TrimSpace(versionRange)
	if strings.HasPrefix(low, "(") {
		return "", false
	}
	if inner, bracketed := strings.CutPrefix(low, "["); bracketed {
		low, _, _ = strings.Cut(inner, ",")
		low = strings.TrimSuffix(strings.TrimSpace(low), "]")
	}
	low = strings.TrimSpace(low)
	if low == "" || strings.Contains(low, "*") {
		return "", false
	}
	return low, true
}

// DependencySource is this machine's toolchain program of a language and the worktree it runs in.
// A farm that lacks some of a run's dependencies is sent them from this machine's dependency cache of the language.
type DependencySource struct {
	Language farmwire.Language
	// Languages holds the facts of Language, which name its dependency kind.
	Languages farmlang.Table
	// Program is the toolchain program that fetches dependencies.
	// Empty means the language's program on PATH, or none for a kind that fetches without one.
	Program string
	// Dir is the worktree the program runs in.
	Dir string
	// Commands are those of the run the dependencies are for.
	// For a language whose lock files a command's directory picks, the directories name the lock files that hold for the run.
	// Nil then means the lock file at Dir.
	// For .NET, the words and directories tell which projects' restores name the packages.
	// Nil then means every project of the worktree below Dir.
	Commands []RunCommand
	// Env is the program's environment;
	// nil means this process's.
	Env []string
	// Toolchain returns the toolchain the caller resolves for the run.
	// A Python package's wheels must fit its CPython, and its SDK tells which .NET lock files name every package.
	// Nil names none.
	Toolchain ToolchainReader
	// Restored holds the .NET projects restored through it, which some projects need to count as restored.
	// Nil keeps none.
	Restored *RestoreRecord
	// FetchRoot is this machine's fetch root, which keeps the dependencies fetched for a farm.
	// A dependency kind keeps its fetched files in a directory of the root named after the kind.
	FetchRoot string
	// Client fetches the files a dependency kind fetches from the URLs a lock names;
	// nil means http.DefaultClient.
	Client *http.Client
}

// DependencyArchive is the tar stream of the dependency files a farm lacks, whose length is known before it is written.
type DependencyArchive struct {
	files []archivedFile
	size  int64
}

// archivedFile is one file of a DependencyArchive.
type archivedFile struct {
	// base is this machine's dependency file root the file is read from.
	base string
	// name is the file's slash path under base, and its name in the stream.
	name string
}

// add adds the files at the slash paths names under base, a dependency file root of this machine.
func (a *DependencyArchive) add(base string, names ...string) {
	for _, name := range names {
		a.files = append(a.files, archivedFile{base: base, name: name})
	}
}

// Archive returns the stream of the files of missing that travel and that this machine's dependency cache holds.
// A Go module whose needed files the module cache lacks is first downloaded with `go mod download`.
// A NuGet package travels with every file of its directory in a packages folder of the restore that names it.
// When no such folder holds the package, it comes from the folder the source's program names as its own.
// When that lacks it too, the worktree's projects are first restored.
// A Python package travels as its wheels that fit the farm.
// A wheel the wheel root lacks is fetched into it from the URL the uv.lock names, and checked against the lock's SHA-256.
// An npm package travels as its tarball, at the path an npm cache's content directory keeps it under.
// A tarball the npm-lock kind's directory lacks is fetched into it from the URL the package-lock.json names.
// It is checked against the lock's SHA-512.
// A Rust crate travels unpacked, every file of its directory, as a cargo directory source keeps it.
// A crate the cargo-lock kind's directory lacks is fetched into it from crates.io's download URL.
// It is checked against the lock's SHA-256 and unpacked there.
// The files that mark a dependency whole travel last.
func (s DependencySource) Archive(ctx context.Context, missing []farmwire.Dependency) (*DependencyArchive, error) {
	if len(missing) == 0 {
		return &DependencyArchive{}, nil
	}
	row, err := hubLanguageOf(s.Languages, s.Language)
	if err != nil {
		return nil, err
	}
	return row.dependencies.archive(ctx, s, missing)
}

// moduleArchive returns the stream of the module cache files of missing.
// A go.mod in the worktree makes it start no other Go release.
func (s DependencySource) moduleArchive(ctx context.Context, missing []farmwire.Dependency) (*DependencyArchive, error) {
	s.Env = pinLocalToolchain(s.Env)
	cache, err := s.run(ctx, "env", "GOMODCACHE")
	if err != nil {
		return nil, err
	}
	downloads := filepath.Join(strings.TrimSpace(cache), filepath.FromSlash(farmlang.ModuleDownloadDir))
	layout := farmlang.LayoutOf(farmlang.DependenciesGoSum)
	if lacking := lackingDependencies(layout, downloads, missing); len(lacking) > 0 {
		args := []string{"mod", "download"}
		for _, module := range lacking {
			args = append(args, module.Name+"@"+module.Version)
		}
		if _, err := s.run(ctx, args...); err != nil {
			return nil, err
		}
		if lacking := lackingDependencies(layout, downloads, missing); len(lacking) > 0 {
			return nil, fmt.Errorf("farmlisten: this machine's module cache %s lacks %s, which `go mod download` did not fetch",
				downloads, dependencyNames(lacking))
		}
	}
	archive := &DependencyArchive{}
	for _, module := range missing {
		for _, suffix := range farmlang.ModuleFileSuffixes() {
			name, _ := farmlang.ModuleCacheFile(module, suffix)
			if isRegularFile(filepath.Join(downloads, filepath.FromSlash(name))) {
				archive.add(downloads, name)
			}
		}
	}
	return archive.measured()
}

// packageArchive returns the stream of the global packages folder files of missing.
func (s DependencySource) packageArchive(ctx context.Context, missing []farmwire.Dependency) (*DependencyArchive, error) {
	folders, err := s.packageFolders(ctx, missing)
	if err != nil {
		return nil, err
	}
	archive := &DependencyArchive{}
	for i, pkg := range missing {
		if err := archive.addPackage(folders[i], pkg); err != nil {
			return nil, fmt.Errorf("farmlisten: read the package %s: %w", path.Join(pkg.Name, pkg.Version), err)
		}
	}
	return archive.measured()
}

// packageFolders returns, for each package of missing in order, the global packages folder it is read from.
// It is a folder a restore of the worktree read packages from, one that names the package first.
// It is otherwise the folder the toolchain program prints.
// When none of these holds a package, the projects are first restored again.
// A failed restore then gives an error that matches ErrPackagesLacking.
// A package still missing after one that succeeded gives an error that matches ErrOnlyHere.
func (s DependencySource) packageFolders(ctx context.Context, missing []farmwire.Dependency) ([]string, error) {
	folders, lacking, err := s.heldFolders(ctx, missing)
	if err != nil || len(lacking) == 0 {
		return folders, err
	}
	if err := s.restoreAll(ctx); err != nil {
		return nil, fmt.Errorf("%w: this machine lacks %s; "+
			"way forward: run `dotnet restore` in the worktree, which fetches them; a restore just now failed: %w",
			ErrPackagesLacking, dependencyNames(lacking), err)
	}
	folders, lacking, err = s.heldFolders(ctx, missing)
	if err != nil {
		return nil, err
	}
	if len(lacking) > 0 {
		return nil, fmt.Errorf("%w: a restore of the worktree succeeded, and this machine's packages folders still lack %s, "+
			"which a restore result or a lock file names; "+
			"way forward: remove the obj directory that still names them, or, when no package source holds them, "+
			"set RestorePackagesWithLockFile to true for the project that needs them and commit its lock file",
			ErrOnlyHere, dependencyNames(lacking))
	}
	return folders, nil
}

// heldFolders returns, for each package of missing in order, the folder of this machine that holds it.
// It also returns the packages no folder holds, whose folder is empty.
func (s DependencySource) heldFolders(ctx context.Context, missing []farmwire.Dependency) (folders []string, lacking []farmwire.Dependency, err error) {
	restored, err := readRestoredPackages(s.Dir, s.Commands, s.Toolchain, s.Restored)
	if err != nil {
		return nil, nil, err
	}
	folders = make([]string, len(missing))
	for i, pkg := range missing {
		folders[i], _ = restored.folderHolding(pkg)
	}
	if !slices.Contains(folders, "") {
		return folders, nil, nil
	}
	printed, err := s.printedPackagesFolder(ctx)
	if err != nil {
		return nil, nil, err
	}
	for i, pkg := range missing {
		if folders[i] != "" {
			continue
		}
		if folder, held := listFolders(printed).holding(pkg); held {
			folders[i] = folder
		} else {
			lacking = append(lacking, pkg)
		}
	}
	return folders, lacking, nil
}

// printedPackagesFolder returns the global packages folder that the toolchain program prints as its own.
func (s DependencySource) printedPackagesFolder(ctx context.Context) (string, error) {
	listed, err := s.run(ctx, "nuget", "locals", "global-packages", "--list")
	if err != nil {
		return "", err
	}
	folder, ok := strings.CutPrefix(strings.TrimSpace(listed), globalPackagesPrefix)
	if !ok {
		return "", fmt.Errorf("farmlisten: `dotnet nuget locals global-packages --list` printed %q, which names no folder", listed)
	}
	return strings.TrimSpace(folder), nil
}

// addPackage adds every file of the NuGet package pkg, which folder, a global packages folder, holds.
// The files that mark the package installed come last.
func (a *DependencyArchive) addPackage(folder string, pkg farmwire.Dependency) error {
	layout := farmlang.LayoutOf(farmlang.DependenciesNuGetLock)
	dir, _ := farmlang.NuGetPackageDir(pkg)
	var markers []string
	err := filepath.WalkDir(filepath.Join(folder, filepath.FromSlash(dir)), func(file string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		relative, err := filepath.Rel(folder, file)
		if err != nil {
			return err
		}
		name := filepath.ToSlash(relative)
		if layout.IsHeldMarker(name) {
			markers = append(markers, name)
			return nil
		}
		a.add(folder, name)
		return nil
	})
	if err != nil {
		return err
	}
	a.add(folder, markers...)
	return nil
}

// toolchainWaitDelay bounds how long a toolchain program's output is still read once the program exits or is killed.
// A child that inherited its pipes, such as a git that `go mod download` starts, would otherwise hold the read open.
const toolchainWaitDelay = 5 * time.Second

// run runs the toolchain program with args in the worktree and returns its standard output.
// Once ctx ends, it returns within a few seconds of the program's kill, even while a child of the program lives on.
func (s DependencySource) run(ctx context.Context, args ...string) (string, error) {
	program := s.Program
	if program == "" {
		program = string(s.Language)
	}
	cmd := spawn.Command(ctx, program, args...)
	cmd.Dir, cmd.Env, cmd.WaitDelay = s.Dir, s.Env, toolchainWaitDelay
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := spawn.Output(cmd, "toolchain program "+program+" "+strings.Join(args, " "))
	if errors.Is(err, exec.ErrWaitDelay) {
		// The program itself succeeded and its output is whole;
		// only a child of it still held the pipes.
		err = nil
	}
	if err != nil {
		return "", fmt.Errorf("farmlisten: run `%s %s`: %w: %s", s.Language, strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}

// measured returns the archive with its length, which a dry write measures.
func (a *DependencyArchive) measured() (*DependencyArchive, error) {
	measured := &countingWriter{writer: io.Discard}
	if err := a.write(measured); err != nil {
		return nil, err
	}
	a.size = measured.written
	return a, nil
}

// Size returns the length of the stream Write writes.
func (a *DependencyArchive) Size() int64 {
	return a.size
}

// Write writes the stream to w; an archive of no file writes nothing.
// It fails when a file changed since the archive was made, since the stream would no longer have its length.
func (a *DependencyArchive) Write(w io.Writer) error {
	if len(a.files) == 0 {
		return nil
	}
	counted := &countingWriter{writer: w}
	if err := a.write(counted); err != nil {
		return err
	}
	if counted.written != a.size {
		return fmt.Errorf("farmlisten: the dependency stream took %d bytes, not the %d it was measured at", counted.written, a.size)
	}
	return nil
}

// write writes the files to w as a tar stream of regular files, each under its slash path.
// The stream's length depends on the files alone.
func (a *DependencyArchive) write(w io.Writer) error {
	archive := tar.NewWriter(w)
	for _, file := range a.files {
		if err := writeDependencyFile(archive, filepath.Join(file.base, filepath.FromSlash(file.name)), file.name); err != nil {
			return err
		}
	}
	return archive.Close()
}

// writeDependencyFile writes the file at source to archive as name.
// It travels executable when its owner may execute it, so a package's tool keeps its mode.
func writeDependencyFile(archive *tar.Writer, source, name string) error {
	file, err := os.Open(source)
	if err != nil {
		return fmt.Errorf("farmlisten: open %s: %w", source, err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return fmt.Errorf("farmlisten: read %s: %w", source, err)
	}
	mode := int64(0o644)
	if info.Mode()&0o100 != 0 {
		mode = 0o755
	}
	header := &tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: mode, Size: info.Size(), ModTime: time.Unix(0, 0)}
	if err := archive.WriteHeader(header); err != nil {
		return err
	}
	if _, err := io.Copy(archive, file); err != nil {
		return fmt.Errorf("farmlisten: send %s: %w", source, err)
	}
	return nil
}

// lackingDependencies returns each dependency of wanted that lacks a needed file below base.
// base is a dependency file root laid out as layout.
// A dependency whose name or version names no file there lacks them.
func lackingDependencies(layout farmlang.DependencyLayout, base string, wanted []farmwire.Dependency) []farmwire.Dependency {
	var lacking []farmwire.Dependency
	for _, dep := range wanted {
		files, ok := layout.HeldFiles(dep)
		if !ok {
			lacking = append(lacking, dep)
			continue
		}
		for _, name := range files {
			if !isRegularFile(filepath.Join(base, filepath.FromSlash(name))) {
				lacking = append(lacking, dep)
				break
			}
		}
	}
	return lacking
}

// dependencyNames returns the dependencies as `name@version`, joined by commas.
func dependencyNames(deps []farmwire.Dependency) string {
	names := make([]string, len(deps))
	for i, dep := range deps {
		names[i] = dep.Name + "@" + dep.Version
	}
	return strings.Join(names, ", ")
}

// fileDigest is the digest a fetched file must have.
// It holds its algorithm's name and hash, its hex value and the lock that names it.
// The zero fileDigest checks nothing.
type fileDigest struct {
	algorithm string
	newHash   func() hash.Hash
	hex       string
	lock      string
}

// fetchStatusError is a fetch that the server answered with a status other than 200 OK.
type fetchStatusError struct {
	status string
	code   int
}

// Error implements error.
func (e *fetchStatusError) Error() string {
	return "the server answered " + e.status
}

// fetchFile fetches the URL source with client into the file target, which it writes whole or not at all.
// A nil client is http.DefaultClient,
// and what names the file in its log line and errors.
// A server's status other than 200 OK is a *fetchStatusError in the error's chain.
func fetchFile(ctx context.Context, client *http.Client, target, source, what string, digest fileDigest) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return fmt.Errorf("farmlisten: fetch %s: %w", what, err)
	}
	if client == nil {
		client = http.DefaultClient
	}
	netlog.Info("farmlisten: fetching a dependency file the farm lacks", "file", what, "url", source)
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("farmlisten: fetch %s from %s: %w", what, source, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("farmlisten: fetch %s from %s: %w", what, source, &fetchStatusError{status: response.Status, code: response.StatusCode})
	}
	if err := writeWhole(target, response.Body, digest); err != nil {
		return fmt.Errorf("farmlisten: fetch %s from %s: %w", what, source, err)
	}
	return nil
}

// writeWhole writes what source yields into the file target, which it writes whole or not at all.
// Content whose digest is not digest's leaves no file.
func writeWhole(target string, source io.Reader, digest fileDigest) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return fmt.Errorf("farmlisten: create the directory of %s: %w", target, err)
	}
	temporary := fmt.Sprintf("%s.part%d", target, rand.Uint64())
	file, err := os.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return fmt.Errorf("farmlisten: create %s: %w", temporary, err)
	}
	writer := io.Writer(file)
	var hasher hash.Hash
	if digest.newHash != nil {
		hasher = digest.newHash()
		writer = io.MultiWriter(file, hasher)
	}
	_, copyErr := io.Copy(writer, source)
	err = errors.Join(copyErr, file.Close())
	if err == nil && hasher != nil {
		if got := hex.EncodeToString(hasher.Sum(nil)); !strings.EqualFold(got, digest.hex) {
			err = fmt.Errorf("farmlisten: %s has the %s %s, not the %s the worktree's %s names",
				filepath.Base(target), digest.algorithm, got, digest.hex, digest.lock)
		}
	}
	if err == nil {
		err = os.Rename(temporary, target)
	}
	if err != nil {
		if removeErr := os.Remove(temporary); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
			err = errors.Join(err, removeErr)
		}
		return err
	}
	return nil
}

// isRegularFile reports whether path names a regular file, following a link.
func isRegularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// countingWriter counts what it writes to writer.
type countingWriter struct {
	writer  io.Writer
	written int64
}

// Write implements io.Writer.
func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.writer.Write(p)
	c.written += int64(n)
	return n, err
}
