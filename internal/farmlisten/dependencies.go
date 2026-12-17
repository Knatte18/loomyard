// dependencies.go reads the dependencies a worktree names, per language.
// It gathers those a farm lacks from this machine's dependency cache.
// It writes them as the stream that opens a run's data.

package farmlisten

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

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gocmdenv"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
)

// goSumName is the file of a Go module that names the module versions its builds may need.
const goSumName = "go.sum"

// goModSuffix ends the version of a go.sum line that names a module version's go.mod alone.
const goModSuffix = "/go.mod"

// The files of a .NET worktree that name the NuGet packages its builds need.
const (
	// packagesLockName is a project's lock file, which names the version a restore resolved for each package.
	packagesLockName = "packages.lock.json"
	// assetsFileName is the file a restore writes into a project's obj directory, naming every package it resolved.
	assetsFileName = "project.assets.json"
	// objDirName is the directory of a project that holds its assets file.
	objDirName = "obj"
)

// ErrPackagesLacking marks the failure to send NuGet packages that this machine's global packages folder lacks.
// A caller matches it with errors.Is to tell that failure, which a restore in the worktree clears, from any other.
var ErrPackagesLacking = errors.New("farmlisten: packages are missing on this machine")

// skippedDirNames are the directories a walk of a .NET worktree does not enter, since none holds a project's own files.
// A testdata directory holds fixtures, which no build of the worktree restores.
var skippedDirNames = []string{".git", "node_modules", "bin", "testdata"}

// projectFileSuffixes end the name of a .NET project file.
var projectFileSuffixes = []string{".csproj", ".fsproj", ".vbproj"}

// globalPackagesPrefix opens the line `dotnet nuget locals global-packages --list` prints.
const globalPackagesPrefix = "global-packages:"

// WorktreeDependencies returns the dependencies of language that the worktree at root names.
// language is a farm language of languages, whose dependency kind decides how.
// A Go worktree names the module versions of the go.sum of each module of the worktree:
// its root, then each nested module the root's go.mod replaces.
// Each version is named once, in the order first read.
// One whose every line in every file names its go.mod alone is MetadataOnly, and a module with no go.sum names none.
// It returns an error for a go.mod at the root that does not parse.
// A .NET worktree names the packages in its lock files and assets files.
// Those are every packages.lock.json in it and every project.assets.json in an obj directory.
// An assets file of a project with no lock file beside it also names the lowest version each package dependency admits.
// A restore with no lock file reads that version while it resolves, even when a higher one wins.
// It names each package once, ordered by id and version.
// It returns an error for a .NET project with neither a lock file nor an assets file as new as the project file.
// The packages that project needs are then unknown.
// A Python worktree names the registry packages of its uv.lock that an install on the farm reaches.
// That install runs on Linux, on this machine's architecture, with the CPython of the worktree's toolchain.
// toolchain returns that toolchain, and one with no version names no package.
// A TypeScript worktree names the registry tarballs of its package-lock.json that an install on the farm takes.
// That install runs on Linux with glibc, on this machine's architecture.
// It returns an error for a uv.lock or package-lock.json that the farm cannot be sent, as LocalCause names it.
func WorktreeDependencies(languages langtable.Table, language farmwire.Language, root string, toolchain ToolchainReader) ([]farmwire.Dependency, error) {
	row, err := hubLanguageOf(languages, language)
	if err != nil {
		return nil, err
	}
	return row.dependencies.worktreeDependencies(root, toolchain)
}

// LocalCause returns why the dependencies of language that the worktree at root names cannot be sent to a farm.
// It returns "" when they can, and when a failed read of them shows only once the farm asks for them.
// language is a farm language of languages, and toolchain returns the worktree's toolchain.
// A Python worktree's cannot be sent when its uv.lock cannot be read or is of another version than 1.
// Nor can they when an install on the farm reaches a package from git or a URL, or one with no wheel that fits the farm.
// A TypeScript worktree's cannot be sent when its package-lock.json cannot be read or is of another version than 2 or 3.
// Nor can they when an install on the farm takes an entry with no https source or no SHA-512 integrity.
func LocalCause(languages langtable.Table, language farmwire.Language, root string, toolchain ToolchainReader) string {
	row, err := hubLanguageOf(languages, language)
	if err != nil {
		return ""
	}
	return row.dependencies.localCause(root, toolchain)
}

// worktreeModules returns the module versions that the go.sum of each module of the worktree at root names.
func worktreeModules(root string) ([]farmwire.Dependency, error) {
	nested, err := impactset.NestedModules(root)
	if err != nil {
		return nil, fmt.Errorf("farmlisten: read the worktree's nested modules: %w", err)
	}
	var modules []farmwire.Dependency
	at := map[[2]string]int{}
	for _, dir := range append([]string{"."}, nested...) {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(dir), goSumName))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("farmlisten: read the worktree's go.sum: %w", err)
		}
		for line := range strings.Lines(string(data)) {
			// A go.sum line is a module path, a version and a hash; any other line names nothing.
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
		// Type is Direct, Transitive, CentralTransitive or Project; a project names no package.
		Type     string `json:"type"`
		Resolved string `json:"resolved"`
	} `json:"dependencies"`
}

// projectAssets is the part of a project.assets.json that names packages:
// its libraries, keyed `<id>/<version>`, the dependencies of each library per target,
// and each framework's download dependencies, such as a targeting pack.
type projectAssets struct {
	Libraries map[string]struct {
		// Type is package or project; a project names no package.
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
		Frameworks map[string]struct {
			DownloadDependencies []struct {
				Name string `json:"name"`
				// Version is a range, which names one version as `[<version>, <version>]`.
				Version string `json:"version"`
			} `json:"downloadDependencies"`
		} `json:"frameworks"`
	} `json:"project"`
}

// worktreePackages returns the NuGet packages the lock and assets files of the worktree at root name.
// An assets file names its package libraries.
// With no lock file beside its project, it also names the lowest version each package range of its targets admits.
// Two names of one package that differ in case only are one package.
// A directory the walk may not read is left out.
// It returns an error naming a project that has no lock file beside it and no assets file as new as the project file.
func worktreePackages(root string) ([]farmwire.Dependency, error) {
	found := map[[2]string]farmwire.Dependency{}
	add := func(name, version string) {
		if name == "" || version == "" {
			return
		}
		key := [2]string{strings.ToLower(name), strings.ToLower(version)}
		if _, seen := found[key]; !seen {
			found[key] = farmwire.Dependency{Name: name, Version: version}
		}
	}
	var projects []string
	err := filepath.WalkDir(root, func(file string, entry fs.DirEntry, err error) error {
		if err != nil {
			if file != root && entry != nil && entry.IsDir() && errors.Is(err, fs.ErrPermission) {
				logger.Debug("farmlisten: a directory of the worktree is not read for NuGet packages", "dir", file, "err", err)
				return filepath.SkipDir
			}
			return err
		}
		if entry.IsDir() {
			if file != root && slices.Contains(skippedDirNames, entry.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if slices.ContainsFunc(projectFileSuffixes, func(suffix string) bool { return strings.HasSuffix(entry.Name(), suffix) }) {
			projects = append(projects, file)
		}
		switch {
		case entry.Name() == packagesLockName:
			var lock packagesLock
			if err := readJSON(file, &lock); err != nil {
				return err
			}
			for _, framework := range lock.Dependencies {
				for name, dep := range framework {
					if dep.Type != "Project" {
						add(name, dep.Resolved)
					}
				}
			}
		case entry.Name() == assetsFileName && filepath.Base(filepath.Dir(file)) == objDirName:
			var assets projectAssets
			if err := readJSON(file, &assets); err != nil {
				return err
			}
			for key, library := range assets.Libraries {
				if name, version, ok := strings.Cut(key, "/"); ok && library.Type == "package" {
					add(name, version)
				}
			}
			// A restore from a lock file takes the locked versions, so the cache may never have held a lower bound.
			targets := assets.Targets
			if isRegularFile(filepath.Join(filepath.Dir(filepath.Dir(file)), packagesLockName)) {
				targets = nil
			}
			for _, target := range targets {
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
							add(name, version)
						}
					}
				}
			}
			for _, framework := range assets.Project.Frameworks {
				for _, download := range framework.DownloadDependencies {
					if version, ok := exactVersion(download.Version); ok {
						add(download.Name, version)
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("farmlisten: read the worktree's NuGet packages: %w", err)
	}
	for _, project := range projects {
		if !hasCurrentRestore(project) {
			return nil, fmt.Errorf("farmlisten: the project %s has no lock file and no restore result as new as itself, "+
				"so the packages it needs are unknown; way forward: run `dotnet restore` in the worktree", project)
		}
	}
	packages := slices.SortedFunc(maps.Values(found), func(a, b farmwire.Dependency) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)),
			cmp.Compare(strings.ToLower(a.Version), strings.ToLower(b.Version)))
	})
	return packages, nil
}

// hasCurrentRestore reports whether the packages of the .NET project file at project are named:
// by a lock file beside it, or by an assets file in its obj directory that is not older than the project file.
func hasCurrentRestore(project string) bool {
	dir := filepath.Dir(project)
	if isRegularFile(filepath.Join(dir, packagesLockName)) {
		return true
	}
	projectInfo, err := os.Stat(project)
	if err != nil {
		return false
	}
	assetsInfo, err := os.Stat(filepath.Join(dir, objDirName, assetsFileName))
	return err == nil && !assetsInfo.ModTime().Before(projectInfo.ModTime())
}

// readJSON decodes the JSON file at file into value.
func readJSON(file string, value any) error {
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, value); err != nil {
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
	// Languages is the language table whose farm block of Language names its dependency kind.
	Languages langtable.Table
	// Program is the toolchain program that fetches dependencies.
	// Empty means the language's program on PATH, or none for a kind that fetches without one.
	Program string
	// Dir is the worktree the program runs in.
	Dir string
	// Env is the program's environment; nil means this process's.
	Env []string
	// Toolchain returns the worktree's toolchain, whose CPython a Python package's wheels must fit; nil names none.
	Toolchain ToolchainReader
	// FetchRoot is this machine's fetch root, which keeps the dependencies fetched for a farm.
	// A dependency kind keeps its fetched files in a directory of the root named after the kind.
	FetchRoot string
	// Client fetches the files a dependency kind fetches from the URLs a lock names; nil means http.DefaultClient.
	Client *http.Client
}

// DependencyArchive is the tar stream of the dependency files a farm lacks, whose length is known before it is written.
type DependencyArchive struct {
	// base is this machine's dependency file root the files are read from.
	base string
	// files are the slash paths of the files under base.
	files []string
	size  int64
}

// Archive returns the stream of the files of missing that travel and that this machine's dependency cache holds.
// A Go module whose needed files the module cache lacks is first downloaded with `go mod download`.
// A NuGet package travels with every file of its directory in the global packages folder.
// A Python package travels as its wheels that fit the farm.
// A wheel the wheel root lacks is fetched into it from the URL the uv.lock names, and checked against the lock's SHA-256.
// An npm package travels as its tarball, at the path an npm cache's content directory keeps it under.
// A tarball the npm-lock kind's directory lacks is fetched into it from the URL the package-lock.json names.
// It is checked against the lock's SHA-512.
// A registry that refuses that fetch as unauthorized or forbidden gets an error naming the lock entry and its host.
// A Rust crate travels unpacked, every file of its directory, as a cargo directory source keeps it.
// A crate the cargo-lock kind's directory lacks is fetched into it from crates.io's download URL.
// It is checked against the lock's SHA-256 and unpacked there.
// The files that mark a dependency whole travel last.
// It returns an error naming the dependencies whose needed files the cache still lacks, or the command that failed.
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
// Its go runs set `GOTOOLCHAIN=local`, so a go.mod in the worktree makes go start no other release.
func (s DependencySource) moduleArchive(ctx context.Context, missing []farmwire.Dependency) (*DependencyArchive, error) {
	s.Env = gocmdenv.Local(s.Env)
	cache, err := s.run(ctx, "env", "GOMODCACHE")
	if err != nil {
		return nil, err
	}
	downloads := filepath.Join(strings.TrimSpace(cache), filepath.FromSlash(farmwire.ModuleDownloadDir))
	if lacking := lackingDependencies(farmwire.LayoutOf(langtable.DependenciesGoSum), downloads, missing); len(lacking) > 0 {
		args := []string{"mod", "download"}
		for _, module := range lacking {
			args = append(args, module.Name+"@"+module.Version)
		}
		if _, err := s.run(ctx, args...); err != nil {
			return nil, err
		}
		if lacking := lackingDependencies(farmwire.LayoutOf(langtable.DependenciesGoSum), downloads, missing); len(lacking) > 0 {
			return nil, fmt.Errorf("farmlisten: this machine's module cache %s lacks %s, which `go mod download` did not fetch",
				downloads, dependencyNames(lacking))
		}
	}
	archive := &DependencyArchive{base: downloads}
	for _, module := range missing {
		for _, suffix := range farmwire.ModuleFileSuffixes() {
			name, _ := farmwire.ModuleCacheFile(module, suffix)
			if isRegularFile(filepath.Join(downloads, filepath.FromSlash(name))) {
				archive.files = append(archive.files, name)
			}
		}
	}
	return archive.measured()
}

// packageArchive returns the stream of the global packages folder files of missing.
func (s DependencySource) packageArchive(ctx context.Context, missing []farmwire.Dependency) (*DependencyArchive, error) {
	listed, err := s.run(ctx, "nuget", "locals", "global-packages", "--list")
	if err != nil {
		return nil, err
	}
	folder, ok := strings.CutPrefix(strings.TrimSpace(listed), globalPackagesPrefix)
	if !ok {
		return nil, fmt.Errorf("farmlisten: `dotnet nuget locals global-packages --list` printed %q, which names no folder", listed)
	}
	folder = strings.TrimSpace(folder)
	layout := farmwire.LayoutOf(langtable.DependenciesNuGetLock)
	if lacking := lackingDependencies(layout, folder, missing); len(lacking) > 0 {
		return nil, fmt.Errorf("%w: its NuGet global packages folder %s lacks %s; "+
			"way forward: run `dotnet restore` in the worktree, which fetches them", ErrPackagesLacking, folder, dependencyNames(lacking))
	}
	archive := &DependencyArchive{base: folder}
	for _, pkg := range missing {
		dir, _ := farmwire.NuGetPackageDir(pkg)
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
			archive.files = append(archive.files, name)
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("farmlisten: read the package %s: %w", path.Join(pkg.Name, pkg.Version), err)
		}
		archive.files = append(archive.files, markers...)
	}
	return archive.measured()
}

// toolchainWaitDelay bounds how long a toolchain program's output is still read once the program exits or is killed.
// A child that inherited its pipes, such as a git that `go mod download` starts, would otherwise hold the read open.
const toolchainWaitDelay = 5 * time.Second

// run runs the toolchain program with args in the worktree and returns its standard output.
// A command that fails returns an error carrying its standard error.
// Once ctx ends, it returns within a few seconds of the program's kill, even while a child of the program lives on.
func (s DependencySource) run(ctx context.Context, args ...string) (string, error) {
	program := s.Program
	if program == "" {
		program = string(s.Language)
	}
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir, cmd.Env, cmd.WaitDelay = s.Dir, s.Env, toolchainWaitDelay
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	logger.Info("farmlisten: spawn toolchain program", "program", program, "args", strings.Join(args, " "))
	out, err := cmd.Output()
	if errors.Is(err, exec.ErrWaitDelay) {
		// The program itself succeeded and its output is whole; only a child of it still held the pipes.
		err = nil
	}
	logger.Info("farmlisten: toolchain program ended", "program", program, "args", strings.Join(args, " "), "err", err)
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
// Every header holds the same fields on every call, so the stream's length depends on the files alone.
func (a *DependencyArchive) write(w io.Writer) error {
	archive := tar.NewWriter(w)
	for _, name := range a.files {
		if err := writeDependencyFile(archive, filepath.Join(a.base, filepath.FromSlash(name)), name); err != nil {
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
func lackingDependencies(layout farmwire.DependencyLayout, base string, wanted []farmwire.Dependency) []farmwire.Dependency {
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
// A nil client is http.DefaultClient, and what names the file in its log line and errors.
// It returns an error for a fetch that fails or a file whose digest is not digest's.
// A server's status other than 200 OK is a *fetchStatusError in the error's chain.
func fetchFile(ctx context.Context, client *http.Client, target, source, what string, digest fileDigest) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return fmt.Errorf("farmlisten: fetch %s: %w", what, err)
	}
	if client == nil {
		client = http.DefaultClient
	}
	logger.Info("farmlisten: fetching a dependency file the farm lacks", "file", what, "url", source)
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

// writeWhole writes what source yields into the file target, under a temporary name it then renames into place.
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
