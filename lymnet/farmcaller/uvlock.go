// uvlock.go holds the hub's uv-lock dependency kind:
// the registry packages of a run's uv.lock files that an install on a farm reaches, and their wheels that fit the farm,
// fetched from the URLs the lock names and sent from this machine's wheel root, the kind's directory of the fetch root.

package farmcaller

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/Knatte18/lymnet/farmlang"
	"github.com/Knatte18/lymnet/farmwire"
)

// uvLockName is the lock file uv writes at a project's root.
const uvLockName = "uv.lock"

// uvManifestName is the project file of a Python project or uv workspace.
const uvManifestName = "pyproject.toml"

// uvToolLock is the uv.lock uv takes in a directory.
var uvToolLock = toolLock{name: uvLockName, workspaceOf: uvWorkspaceOf}

// uvLockVersion is the one version of uv.lock's format this package reads.
const uvLockVersion = 1

// sha256Prefix opens a wheel's hash as a uv.lock spells it.
const sha256Prefix = "sha256:"

// uvLockDependencies is the dependency kind of the Python packages the uv.lock files of a run name.
type uvLockDependencies struct{}

// worktreeDependencies returns the registry packages of the uv.lock files of commands that an install on a farm reaches.
// A toolchain with no version names none.
func (uvLockDependencies) worktreeDependencies(root string, commands []RunCommand, toolchain ToolchainReader, _ *RestoreRecord) ([]farmwire.Dependency, error) {
	packages, err := readLockedPackages(root, commands, toolchain)
	if err != nil {
		return nil, err
	}
	dependencies := make([]farmwire.Dependency, len(packages))
	for i, pkg := range packages {
		dependencies[i] = pkg.dependency()
	}
	return dependencies, nil
}

// localCause returns why commands cannot install the packages of their uv.lock files on a farm, and "" when they can.
func (uvLockDependencies) localCause(root string, commands []RunCommand, toolchain ToolchainReader) string {
	packages, err := readLockedPackages(root, commands, toolchain)
	if err != nil {
		return err.Error()
	}
	if len(packages) == 0 {
		return ""
	}
	if sync := lockSyncCommand(commands); sync != "" {
		return fmt.Sprintf("its `%s` installs packages from the addresses %s names, which an offline run on the farm cannot reach; "+
			"way forward: install the lock's export with `uv pip sync` in the build step, and run the tests with the environment's own python or `uv run --no-sync`",
			sync, uvLockName)
	}
	return ""
}

// lockFiles returns the uv.lock files that hold for commands.
func (uvLockDependencies) lockFiles(root string, commands []RunCommand) ([]string, error) {
	return runLockFiles(root, commands, uvToolLock)
}

// archive returns the archive of the missing packages.
// Each missing package travels as its wheels that fit the farm, and then its marker.
// The wheels come from this machine's wheel root, and a wheel the root lacks is fetched into it.
func (uvLockDependencies) archive(ctx context.Context, source DependencySource, missing []farmwire.Dependency) (*DependencyArchive, error) {
	if source.FetchRoot == "" || source.Toolchain == nil {
		return nil, errors.New("farmlisten: no fetch root or toolchain on this machine is named, so no Python package can be sent")
	}
	wheelRoot := filepath.Join(source.FetchRoot, string(farmlang.DependenciesUVLock))
	packages, err := readLockedPackages(source.Dir, source.Commands, source.Toolchain)
	if err != nil {
		return nil, err
	}
	byDependency := map[farmwire.Dependency]lockedPackage{}
	for _, pkg := range packages {
		byDependency[pkg.key()] = pkg
	}
	archive := &DependencyArchive{}
	var markers []string
	for _, dep := range missing {
		pkg, ok := byDependency[farmwire.Dependency{Name: farmlang.NormalizePythonName(dep.Name), Version: dep.Version}]
		if !ok {
			return nil, fmt.Errorf("farmlisten: the worktree's %s names no package %s as %s that an install on the farm reaches", uvLockName, dep.Name, dep.Version)
		}
		marker, err := holdWheels(ctx, source.Client, wheelRoot, pkg)
		if err != nil {
			return nil, err
		}
		for _, wheel := range pkg.wheels {
			name, _ := farmlang.WheelFile(wheel.name)
			archive.add(wheelRoot, name)
		}
		markers = append(markers, marker)
	}
	archive.add(wheelRoot, markers...)
	return archive.measured()
}

// uvLock is the part of a uv.lock that names packages.
type uvLock struct {
	// path is the lock's slash path in the worktree, which names it in a cause.
	path     string
	Version  int         `toml:"version"`
	Packages []uvPackage `toml:"package"`
	Manifest struct {
		// DependencyGroups are the development groups of a workspace root that is no project itself.
		DependencyGroups map[string][]uvRequirement `toml:"dependency-groups"`
	} `toml:"manifest"`
}

// uvRequirement is one dependency a project file states, as a lock's manifest repeats it.
type uvRequirement struct {
	Name   string   `toml:"name"`
	Marker string   `toml:"marker"`
	Extras []string `toml:"extras"`
}

// edge returns the edge an install follows for the requirement.
func (r uvRequirement) edge() uvEdge {
	return uvEdge{Name: r.Name, Marker: r.Marker, Extra: r.Extras}
}

// uvPackage is one locked package version.
type uvPackage struct {
	Name    string   `toml:"name"`
	Version string   `toml:"version"`
	Source  uvSource `toml:"source"`
	// ResolutionMarkers tell the environments the version is for when the lock holds several of the name.
	// One of them holds there, and a package with none is for every environment.
	ResolutionMarkers []string `toml:"resolution-markers"`
	// Dependencies, OptionalDependencies and DevDependencies are the package's edges.
	// They are its own, those of each extra and those of each development group.
	Dependencies         []uvEdge            `toml:"dependencies"`
	OptionalDependencies map[string][]uvEdge `toml:"optional-dependencies"`
	DevDependencies      map[string][]uvEdge `toml:"dev-dependencies"`
	Wheels               []uvWheel           `toml:"wheels"`
}

// uvSource is where a package comes from; one of its fields is set.
type uvSource struct {
	Registry  string `toml:"registry"`
	Editable  string `toml:"editable"`
	Virtual   string `toml:"virtual"`
	Path      string `toml:"path"`
	Directory string `toml:"directory"`
	Git       string `toml:"git"`
	URL       string `toml:"url"`
}

// local returns the path of a source an install takes from the file system itself, and "" for any other.
// The path is relative to the lock's directory.
func (s uvSource) local() string {
	return cmp.Or(s.Editable, s.Virtual, s.Path, s.Directory)
}

// wheelFolder returns the folder of wheels that is the source's registry, and "" for a registry at any other URL.
func (s uvSource) wheelFolder() string {
	if scheme, _, isURL := strings.Cut(s.Registry, "://"); isURL && scheme != "file" {
		return ""
	}
	return s.Registry
}

// project reports whether the source is a project of the lock's own, which an install starts from.
func (s uvSource) project() bool {
	return s.Editable != "" || s.Virtual != ""
}

// remote returns where a source that is neither a registry nor local lies, and "" for any other.
func (s uvSource) remote() string {
	return cmp.Or(s.Git, s.URL)
}

// uvEdge is one dependency of a package: the name it needs, its marker and the extras it asks for.
// It names the version and source too when the lock holds several of the name.
type uvEdge struct {
	Name    string   `toml:"name"`
	Version string   `toml:"version"`
	Source  uvSource `toml:"source"`
	Marker  string   `toml:"marker"`
	// Extra names the extras of the package that the edge asks for.
	Extra []string `toml:"extra"`
}

// uvWheel is one wheel of a registry package.
type uvWheel struct {
	URL  string `toml:"url"`
	Hash string `toml:"hash"`
}

// lockedPackage is a registry package an install on the farm reaches, with its wheels that fit the farm.
type lockedPackage struct {
	name, version string
	// pythonTag is the CPython tag of the farm target the wheels fit, such as cp312.
	pythonTag string
	wheels    []lockedWheel
}

// dependency returns the dependency that names the package's wheels for the farm target's CPython.
func (p lockedPackage) dependency() farmwire.Dependency {
	return farmwire.Dependency{Name: p.name, Version: farmlang.WheelVersion(p.version, p.pythonTag)}
}

// key returns the package's dependency under its normalized name, which every spelling of the name shares.
func (p lockedPackage) key() farmwire.Dependency {
	dep := p.dependency()
	dep.Name = farmlang.NormalizePythonName(dep.Name)
	return dep
}

// lockedWheel is one wheel of a locked package: its file name, the URL it is fetched from and its SHA-256 in hex.
type lockedWheel struct {
	name, url, sha256 string
}

// readLockedPackages returns the registry packages of the uv.lock files of commands that an install on the farm reaches.
// Each is named once.
// The farm is a Linux machine of this machine's architecture, running the CPython of toolchain.
// A toolchain with no version names no package.
// An error names why the runs of commands stay on this machine.
func readLockedPackages(root string, commands []RunCommand, toolchain ToolchainReader) ([]lockedPackage, error) {
	own, err := toolchain()
	if err != nil {
		return nil, fmt.Errorf("this machine's toolchain for the run is unknown: %v", err)
	}
	if own.Version == "" {
		return nil, nil
	}
	target, err := farmTargetOf(own.Version, hubMachine())
	if err != nil {
		return nil, err
	}
	files, err := runLockFiles(root, commands, uvToolLock)
	if err != nil {
		return nil, err
	}
	return readEachLock(files, func(file string) ([]lockedPackage, error) {
		lock, err := readUVLock(root, file)
		if err != nil {
			return nil, err
		}
		return reachedPackages(lock, target)
	}, lockedPackage.key)
}

// readUVLock returns the uv.lock at the path file in the worktree at root.
func readUVLock(root, file string) (uvLock, error) {
	lock := uvLock{path: lockPathInWorktree(root, file)}
	data, err := os.ReadFile(file)
	if err != nil {
		return uvLock{}, fmt.Errorf("the worktree holds no readable %s (%v), so the Python packages its runs need are unknown", lock.path, err)
	}
	if _, err := toml.Decode(string(data), &lock); err != nil {
		return uvLock{}, fmt.Errorf("the worktree's %s does not parse: %v", lock.path, err)
	}
	if lock.Version != uvLockVersion {
		return uvLock{}, fmt.Errorf("the worktree's %s is of version %d, and lym reads version %d alone", lock.path, lock.Version, uvLockVersion)
	}
	return lock, nil
}

// farmTarget is what a marker and a wheel's tags are judged against: a Linux machine and a CPython version.
type farmTarget struct {
	// machine is the architecture as Python's platform_machine names it, such as x86_64.
	machine string
	// python is the CPython version, such as 3.12.7.
	python string
	// major and minor are the first two parts of python.
	major, minor int
}

// pythonTag returns the target's CPython tag, such as cp312, which a wheel's Python and ABI tags name.
func (t farmTarget) pythonTag() string {
	return fmt.Sprintf("cp%d%d", t.major, t.minor)
}

// farmTargetOf returns the target of a uv-python toolchain version on the architecture machine.
// A version reads like `3.12.7+uv0.13.9`.
func farmTargetOf(version, machine string) (farmTarget, error) {
	python, _, _ := strings.Cut(version, "+")
	parts := versionParts(python)
	if len(parts) < 2 {
		return farmTarget{}, fmt.Errorf("farmlisten: the toolchain version %q names no CPython major and minor version", version)
	}
	return farmTarget{machine: machine, python: python, major: parts[0], minor: parts[1]}, nil
}

// hubMachine returns this machine's architecture as Python's platform_machine names it.
// The farm machine shares it, since the toolchain sent from here runs there.
func hubMachine() string {
	switch runtime.GOARCH {
	case "amd64":
		return "x86_64"
	case "arm64":
		return "aarch64"
	case "386":
		return "i686"
	}
	return runtime.GOARCH
}

// uvVisit is a package's own edges, or the edges of one of its extras.
// pkg is the package's index in its lock.
type uvVisit struct {
	pkg   int
	extra string
}

// uvWalk is an install's way through the packages of a lock, for one target.
type uvWalk struct {
	lock   uvLock
	target farmTarget
	// byName holds the indexes of the lock's packages under their normalized names.
	byName map[string][]int
	// visited holds each visit made or waiting in queue.
	visited map[uvVisit]bool
	queue   []uvVisit
}

// visit adds next to the walk's queue, once.
func (w *uvWalk) visit(next uvVisit) {
	if !w.visited[next] {
		w.visited[next] = true
		w.queue = append(w.queue, next)
	}
}

// holds reports whether marker, one that name carries, holds for the walk's target.
func (w *uvWalk) holds(marker, name string) (bool, error) {
	holds, err := evalMarker(marker, w.target)
	if err != nil {
		return false, fmt.Errorf("the worktree's %s holds the marker %q of %s, which lym cannot read: %v", w.lock.path, marker, name, err)
	}
	return holds, nil
}

// follow visits the packages edges lead to, with the extras they ask for.
// An edge whose marker is false for the target leads nowhere.
func (w *uvWalk) follow(edges []uvEdge) error {
	for _, edge := range edges {
		if edge.Marker != "" {
			holds, err := w.holds(edge.Marker, edge.Name)
			if err != nil {
				return err
			}
			if !holds {
				continue
			}
		}
		packages, err := w.packagesOf(edge)
		if err != nil {
			return err
		}
		for _, i := range packages {
			w.visit(uvVisit{pkg: i})
			for _, extra := range edge.Extra {
				w.visit(uvVisit{pkg: i, extra: extra})
			}
		}
	}
	return nil
}

// packagesOf returns the indexes of the packages edge names.
// An edge with no version takes, of several versions, those whose environments hold the target.
func (w *uvWalk) packagesOf(edge uvEdge) ([]int, error) {
	named := w.byName[farmlang.NormalizePythonName(edge.Name)]
	if edge.Version == "" && len(named) < 2 {
		return named, nil
	}
	var packages []int
	for _, i := range named {
		pkg := w.lock.Packages[i]
		if edge.Version != "" {
			if pkg.Version == edge.Version {
				packages = append(packages, i)
			}
			continue
		}
		fits := len(pkg.ResolutionMarkers) == 0
		for _, marker := range pkg.ResolutionMarkers {
			holds, err := w.holds(marker, pkg.Name)
			if err != nil {
				return nil, err
			}
			fits = fits || holds
		}
		if fits {
			packages = append(packages, i)
		}
	}
	return packages, nil
}

// edgesOf returns the edges that visit follows.
// A lock's own project has those of every extra and development group too.
func (w *uvWalk) edgesOf(visit uvVisit) []uvEdge {
	pkg := w.lock.Packages[visit.pkg]
	if visit.extra != "" {
		return pkg.OptionalDependencies[visit.extra]
	}
	if !pkg.Source.project() {
		return pkg.Dependencies
	}
	groups := slices.Concat(mapValues(pkg.OptionalDependencies), mapValues(pkg.DevDependencies))
	return slices.Concat(pkg.Dependencies, slices.Concat(groups...))
}

// reachedPackages returns the registry packages of lock that an install for target reaches.
// They are ordered by name and version.
// The install starts from the lock's projects and from the development groups of a workspace root that is no project.
// An edge whose marker is false for target is not followed.
// A lock's own project is followed through every extra and development group.
// Any other package is followed through its own edges and those of the extras that a followed edge asks for.
// A local package is followed and is no dependency.
// One that leaves the worktree is an error.
func reachedPackages(lock uvLock, target farmTarget) ([]lockedPackage, error) {
	walk := &uvWalk{lock: lock, target: target, byName: map[string][]int{}, visited: map[uvVisit]bool{}}
	for i, pkg := range lock.Packages {
		name := farmlang.NormalizePythonName(pkg.Name)
		walk.byName[name] = append(walk.byName[name], i)
		if pkg.Source.project() {
			walk.visit(uvVisit{pkg: i})
		}
	}
	if len(walk.queue) == 0 && len(lock.Manifest.DependencyGroups) == 0 {
		return nil, fmt.Errorf("the worktree's %s names no project of its own, so no install starts from it", lock.path)
	}
	for _, requirements := range mapValues(lock.Manifest.DependencyGroups) {
		for _, requirement := range requirements {
			if err := walk.follow([]uvEdge{requirement.edge()}); err != nil {
				return nil, err
			}
		}
	}
	for len(walk.queue) > 0 {
		current := walk.queue[0]
		walk.queue = walk.queue[1:]
		if err := walk.follow(walk.edgesOf(current)); err != nil {
			return nil, err
		}
	}
	var packages []lockedPackage
	for i, pkg := range lock.Packages {
		if !walk.visited[uvVisit{pkg: i}] {
			continue
		}
		if local := pkg.Source.local(); local != "" {
			if leavesWorktree(lock.path, local) {
				return nil, outsideWorktreeError(lock.path, pkg.Name, local)
			}
			continue
		}
		locked, err := lockedPackageOf(lock, pkg, target)
		if err != nil {
			return nil, err
		}
		packages = append(packages, locked)
	}
	slices.SortFunc(packages, func(a, b lockedPackage) int {
		return cmp.Or(cmp.Compare(farmlang.NormalizePythonName(a.name), farmlang.NormalizePythonName(b.name)), cmp.Compare(a.version, b.version))
	})
	return packages, nil
}

// lockedPackageOf returns pkg, a package of lock that is not local, with its wheels that fit target.
// Its error names why a farm cannot be sent the package.
func lockedPackageOf(lock uvLock, pkg uvPackage, target farmTarget) (lockedPackage, error) {
	if remote := pkg.Source.remote(); remote != "" {
		return lockedPackage{}, fmt.Errorf("the worktree's %s takes %s %s from %s, which an offline install on the farm cannot reach",
			lock.path, pkg.Name, pkg.Version, remote)
	}
	if folder := pkg.Source.wheelFolder(); folder != "" {
		return lockedPackage{}, fmt.Errorf("the worktree's %s takes %s %s from the local folder %s, and lym sends a farm only packages it fetches from a registry",
			lock.path, pkg.Name, pkg.Version, folder)
	}
	locked := lockedPackage{name: pkg.Name, version: pkg.Version, pythonTag: target.pythonTag()}
	for _, wheel := range pkg.Wheels {
		if name, fits := fittingWheel(wheel, target); fits {
			locked.wheels = append(locked.wheels, lockedWheel{name: name, url: wheel.URL, sha256: strings.TrimPrefix(wheel.Hash, sha256Prefix)})
		}
	}
	if len(locked.wheels) == 0 {
		return lockedPackage{}, fmt.Errorf("the worktree's %s locks %s %s with no wheel for CPython %s on Linux %s, which the farm cannot build offline",
			lock.path, pkg.Name, pkg.Version, target.python, target.machine)
	}
	return locked, nil
}

// mapValues returns the values of groups, ordered by key.
func mapValues[T any](groups map[string][]T) [][]T {
	values := make([][]T, 0, len(groups))
	for _, key := range slices.Sorted(maps.Keys(groups)) {
		values = append(values, groups[key])
	}
	return values
}

// fittingWheel returns the file name of wheel, and whether the wheel fits target.
// A wheel fits when one combination of its Python, ABI and platform tags does.
// The Python tag is py3, a pyNM of the same major version no newer, or the toolchain's own cpXY.
// With the abi3 ABI tag it is also a cpNM of the same major version no newer.
// The ABI tag is none, abi3 or the toolchain's own cpXY.
// The platform tag is any, or a manylinux or linux tag of target's machine.
// A wheel with no hash of SHA-256, no URL or a name that is no wheel's never fits.
func fittingWheel(wheel uvWheel, target farmTarget) (string, bool) {
	parsed, err := url.Parse(wheel.URL)
	if err != nil || wheel.URL == "" || !strings.HasPrefix(wheel.Hash, sha256Prefix) {
		return "", false
	}
	name, err := url.PathUnescape(path.Base(parsed.Path))
	if err != nil {
		return "", false
	}
	if _, ok := farmlang.WheelFile(name); !ok {
		return "", false
	}
	fields := strings.Split(strings.TrimSuffix(name, ".whl"), "-")
	if len(fields) != 5 && len(fields) != 6 {
		return "", false
	}
	tags := fields[len(fields)-3:]
	own := target.pythonTag()
	for _, python := range strings.Split(tags[0], ".") {
		for _, abi := range strings.Split(tags[1], ".") {
			for _, platform := range strings.Split(tags[2], ".") {
				if pythonTagFits(python, abi, own, target) && (abi == "none" || abi == "abi3" || abi == own) && platformTagFits(platform, target.machine) {
					return name, true
				}
			}
		}
	}
	return name, false
}

// pythonTagFits reports whether the Python tag python fits a toolchain whose own CPython tag is own.
// A pyNM tag of the same major version no newer fits too, and so does a stable-ABI cpNM one.
func pythonTagFits(python, abi, own string, target farmTarget) bool {
	if python == "py3" || python == own {
		return true
	}
	if digits, ok := strings.CutPrefix(python, "py"); ok {
		return minorNoNewer(digits, target)
	}
	digits, ok := strings.CutPrefix(python, "cp")
	return ok && abi == "abi3" && minorNoNewer(digits, target)
}

// minorNoNewer reports whether digits name target's major version and a minor version no newer than target's.
// digits are a Python tag's major and minor version run together, such as 38.
func minorNoNewer(digits string, target farmTarget) bool {
	if len(digits) < 2 || digits[:1] != strconv.Itoa(target.major) {
		return false
	}
	minor, err := strconv.Atoi(digits[1:])
	return err == nil && minor <= target.minor
}

// platformTagFits reports whether the platform tag platform fits a Linux machine of the architecture machine.
func platformTagFits(platform, machine string) bool {
	if platform == "any" {
		return true
	}
	linux := strings.HasPrefix(platform, "manylinux") || strings.HasPrefix(platform, "linux_")
	return linux && strings.HasSuffix(platform, "_"+machine)
}

// holdWheels makes the wheel root at cache hold pkg's wheels and returns pkg's marker.
// It fetches each wheel the root lacks with client.
// The marker, written last, lists the wheels; a root whose marker and listed wheels are there already is left as it is.
func holdWheels(ctx context.Context, client *http.Client, cache string, pkg lockedPackage) (string, error) {
	marker, ok := farmlang.WheelHeldFile(pkg.dependency())
	if !ok {
		return "", fmt.Errorf("farmlisten: the package %s %s names no file of a wheel root", pkg.name, pkg.version)
	}
	var listing strings.Builder
	for _, wheel := range pkg.wheels {
		name, ok := farmlang.WheelFile(wheel.name)
		if !ok {
			return "", fmt.Errorf("farmlisten: %q is no wheel's file name", wheel.name)
		}
		listing.WriteString(wheel.name + "\n")
		if isRegularFile(filepath.Join(cache, filepath.FromSlash(name))) {
			continue
		}
		if err := fetchWheel(ctx, client, filepath.Join(cache, filepath.FromSlash(name)), wheel); err != nil {
			return "", err
		}
	}
	markerPath := filepath.Join(cache, filepath.FromSlash(marker))
	if held, err := os.ReadFile(markerPath); err == nil && string(held) == listing.String() {
		return marker, nil
	}
	if err := writeWhole(markerPath, strings.NewReader(listing.String()), fileDigest{}); err != nil {
		return "", err
	}
	return marker, nil
}

// fetchWheel fetches wheel from its URL with client into the file target, which it writes whole or not at all.
func fetchWheel(ctx context.Context, client *http.Client, target string, wheel lockedWheel) error {
	digest := fileDigest{algorithm: "SHA-256", newHash: sha256.New, hex: wheel.sha256, lock: uvLockName}
	return fetchFile(ctx, client, target, wheel.url, "the wheel "+wheel.name, digest)
}
