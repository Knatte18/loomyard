// uvlock.go holds the hub's code for the uv-lock dependency kind.
// It reads the registry packages of a worktree's uv.lock that an install on a farm reaches.
// It also reads their wheels that fit the farm.
// It fetches those wheels from the URLs the lock names into this machine's wheel root, from which they travel.
// The wheel root is the uv-lock kind's directory of the fetch root.

package farmlisten

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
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

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
)

// uvLockName is the lock file uv writes at a project's root.
const uvLockName = "uv.lock"

// uvLockVersion is the one version of uv.lock's format this package reads.
const uvLockVersion = 1

// sha256Prefix opens a wheel's hash as a uv.lock spells it.
const sha256Prefix = "sha256:"

// uvLockDependencies is the dependency kind of the Python packages a worktree's uv.lock names.
type uvLockDependencies struct{}

// worktreeDependencies implements hubDependencies: the uv.lock's registry packages an install on a farm reaches.
// A toolchain with no version names none, so the language's runs beside another hub's get its toolchain alone.
func (uvLockDependencies) worktreeDependencies(root string, toolchain ToolchainReader) ([]farmwire.Dependency, error) {
	packages, err := readLockedPackages(root, toolchain)
	if err != nil {
		return nil, err
	}
	dependencies := make([]farmwire.Dependency, len(packages))
	for i, pkg := range packages {
		dependencies[i] = pkg.dependency()
	}
	return dependencies, nil
}

// localCause implements hubDependencies: why the worktree's uv.lock cannot be sent, as readLockedPackages names it.
func (uvLockDependencies) localCause(root string, toolchain ToolchainReader) string {
	if _, err := readLockedPackages(root, toolchain); err != nil {
		return err.Error()
	}
	return ""
}

// archive implements hubDependencies.
// Each missing package travels as its wheels that fit the farm, and then its marker.
// This machine's wheel root holds the wheels, or fetches them.
func (uvLockDependencies) archive(ctx context.Context, source DependencySource, missing []farmwire.Dependency) (*DependencyArchive, error) {
	if source.FetchRoot == "" || source.Toolchain == nil {
		return nil, errors.New("farmlisten: no fetch root or toolchain on this machine is named, so no Python package can be sent")
	}
	wheelRoot := filepath.Join(source.FetchRoot, langtable.DependenciesUVLock.String())
	packages, err := readLockedPackages(source.Dir, source.Toolchain)
	if err != nil {
		return nil, err
	}
	byDependency := map[farmwire.Dependency]lockedPackage{}
	for _, pkg := range packages {
		dep := pkg.dependency()
		byDependency[farmwire.Dependency{Name: farmwire.NormalizePythonName(dep.Name), Version: dep.Version}] = pkg
	}
	archive := &DependencyArchive{base: wheelRoot}
	var markers []string
	for _, dep := range missing {
		pkg, ok := byDependency[farmwire.Dependency{Name: farmwire.NormalizePythonName(dep.Name), Version: dep.Version}]
		if !ok {
			return nil, fmt.Errorf("farmlisten: the worktree's %s names no package %s as %s that an install on the farm reaches", uvLockName, dep.Name, dep.Version)
		}
		marker, err := holdWheels(ctx, wheelRoot, pkg)
		if err != nil {
			return nil, err
		}
		for _, wheel := range pkg.wheels {
			name, _ := farmwire.WheelFile(wheel.name)
			archive.files = append(archive.files, name)
		}
		markers = append(markers, marker)
	}
	archive.files = append(archive.files, markers...)
	return archive.measured()
}

// uvLock is the part of a uv.lock that names packages.
type uvLock struct {
	Version  int         `toml:"version"`
	Packages []uvPackage `toml:"package"`
}

// uvPackage is one locked package version.
type uvPackage struct {
	Name    string   `toml:"name"`
	Version string   `toml:"version"`
	Source  uvSource `toml:"source"`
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

// local reports whether the source is part of the worktree, which an install takes from the tree itself.
func (s uvSource) local() bool {
	return s.Editable != "" || s.Virtual != "" || s.Path != "" || s.Directory != ""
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
	return farmwire.Dependency{Name: p.name, Version: farmwire.WheelVersion(p.version, p.pythonTag)}
}

// lockedWheel is one wheel of a locked package: its file name, the URL it is fetched from and its SHA-256 in hex.
type lockedWheel struct {
	name, url, sha256 string
}

// readLockedPackages returns the registry packages of the worktree root's uv.lock that an install on the farm reaches.
// The farm is a Linux machine of this machine's architecture, running the CPython of the worktree's toolchain.
// A toolchain with no version names no package.
// It returns an error for a lock that cannot be read or is of another version than 1.
// It also returns one for a reached package an offline install cannot take.
// The error names why the worktree's runs stay on this machine.
func readLockedPackages(root string, toolchain ToolchainReader) ([]lockedPackage, error) {
	own, err := toolchain()
	if err != nil {
		return nil, fmt.Errorf("this machine's toolchain for the worktree is unknown: %v", err)
	}
	if own.Version == "" {
		return nil, nil
	}
	lock, err := readUVLock(root)
	if err != nil {
		return nil, err
	}
	target, err := farmTargetOf(own.Version, hubMachine())
	if err != nil {
		return nil, err
	}
	return reachedPackages(lock, target)
}

// readUVLock returns the uv.lock at the worktree root's root.
// It returns an error, naming why the worktree's runs stay on this machine, for a lock that cannot be read or parsed,
// or that is of another version than 1.
func readUVLock(root string) (uvLock, error) {
	data, err := os.ReadFile(filepath.Join(root, uvLockName))
	if err != nil {
		return uvLock{}, fmt.Errorf("the worktree holds no readable %s (%v), so the Python packages its runs need are unknown", uvLockName, err)
	}
	var lock uvLock
	if _, err := toml.Decode(string(data), &lock); err != nil {
		return uvLock{}, fmt.Errorf("the worktree's %s does not parse: %v", uvLockName, err)
	}
	if lock.Version != uvLockVersion {
		return uvLock{}, fmt.Errorf("the worktree's %s is of version %d, and lym reads version %d alone", uvLockName, lock.Version, uvLockVersion)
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

// reachedPackages returns the registry packages of lock that an install for target reaches from the lock's projects.
// They are ordered by name and version.
// An edge whose marker is false for target is not followed.
// A lock's own project is followed through every extra and development group.
// Any other package is followed through its own edges and those of the extras that a followed edge asks for.
// A local package is followed and is no dependency.
// It returns an error for a reached package from git or a URL, and for a reached one with no wheel that fits target.
// It also returns one for a marker it cannot read and for a lock with no project.
func reachedPackages(lock uvLock, target farmTarget) ([]lockedPackage, error) {
	// A visit is a package's own edges, or the edges of one of its extras.
	type visit struct {
		pkg   int
		extra string
	}
	byName := map[string][]int{}
	var queue []visit
	for i, pkg := range lock.Packages {
		name := farmwire.NormalizePythonName(pkg.Name)
		byName[name] = append(byName[name], i)
		if pkg.Source.project() {
			queue = append(queue, visit{pkg: i})
		}
	}
	if len(queue) == 0 {
		return nil, fmt.Errorf("the worktree's %s names no project of its own, so no install starts from it", uvLockName)
	}
	reached := map[int]bool{}
	visited := map[visit]bool{}
	for _, start := range queue {
		reached[start.pkg] = true
		visited[start] = true
	}
	enqueue := func(next visit) {
		if !visited[next] {
			visited[next] = true
			queue = append(queue, next)
		}
	}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		pkg := lock.Packages[current.pkg]
		var edges []uvEdge
		switch {
		case current.extra != "":
			edges = pkg.OptionalDependencies[current.extra]
		case pkg.Source.project():
			edges = slices.Clone(pkg.Dependencies)
			for _, group := range slices.Concat(mapValues(pkg.OptionalDependencies), mapValues(pkg.DevDependencies)) {
				edges = append(edges, group...)
			}
		default:
			edges = pkg.Dependencies
		}
		for _, edge := range edges {
			if edge.Marker != "" {
				holds, err := evalMarker(edge.Marker, target)
				if err != nil {
					return nil, fmt.Errorf("the worktree's %s holds the marker %q of %s, which lym cannot read: %v", uvLockName, edge.Marker, edge.Name, err)
				}
				if !holds {
					continue
				}
			}
			for _, i := range byName[farmwire.NormalizePythonName(edge.Name)] {
				if edge.Version != "" && lock.Packages[i].Version != edge.Version {
					continue
				}
				reached[i] = true
				enqueue(visit{pkg: i})
				for _, extra := range edge.Extra {
					enqueue(visit{pkg: i, extra: extra})
				}
			}
		}
	}
	var packages []lockedPackage
	for i := range lock.Packages {
		if !reached[i] {
			continue
		}
		pkg := lock.Packages[i]
		switch {
		case pkg.Source.local():
			continue
		case pkg.Source.remote() != "":
			return nil, fmt.Errorf("the worktree's %s takes %s %s from %s, which an offline install on the farm cannot reach",
				uvLockName, pkg.Name, pkg.Version, pkg.Source.remote())
		}
		locked := lockedPackage{name: pkg.Name, version: pkg.Version, pythonTag: target.pythonTag()}
		for _, wheel := range pkg.Wheels {
			name, fits := fittingWheel(wheel, target)
			if fits {
				locked.wheels = append(locked.wheels, lockedWheel{name: name, url: wheel.URL, sha256: strings.TrimPrefix(wheel.Hash, sha256Prefix)})
			}
		}
		if len(locked.wheels) == 0 {
			return nil, fmt.Errorf("the worktree's %s locks %s %s with no wheel for CPython %s on Linux %s, which the farm cannot build offline",
				uvLockName, pkg.Name, pkg.Version, target.python, target.machine)
		}
		packages = append(packages, locked)
	}
	slices.SortFunc(packages, func(a, b lockedPackage) int {
		return cmp.Or(cmp.Compare(farmwire.NormalizePythonName(a.name), farmwire.NormalizePythonName(b.name)), cmp.Compare(a.version, b.version))
	})
	return packages, nil
}

// mapValues returns the values of groups, ordered by key.
func mapValues(groups map[string][]uvEdge) [][]uvEdge {
	keys := slices.Sorted(func(yield func(string) bool) {
		for key := range groups {
			if !yield(key) {
				return
			}
		}
	})
	values := make([][]uvEdge, len(keys))
	for i, key := range keys {
		values[i] = groups[key]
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
	if _, ok := farmwire.WheelFile(name); !ok {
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

// holdWheels makes the wheel root at cache hold pkg's wheels, fetching each it lacks, and returns pkg's marker.
// The marker, written last, lists the wheels; a root whose marker and listed wheels are there already is left as it is.
func holdWheels(ctx context.Context, cache string, pkg lockedPackage) (string, error) {
	marker, ok := farmwire.WheelHeldFile(pkg.dependency())
	if !ok {
		return "", fmt.Errorf("farmlisten: the package %s %s names no file of a wheel root", pkg.name, pkg.version)
	}
	var listing strings.Builder
	for _, wheel := range pkg.wheels {
		name, ok := farmwire.WheelFile(wheel.name)
		if !ok {
			return "", fmt.Errorf("farmlisten: %q is no wheel's file name", wheel.name)
		}
		listing.WriteString(wheel.name + "\n")
		if isRegularFile(filepath.Join(cache, filepath.FromSlash(name))) {
			continue
		}
		if err := fetchWheel(ctx, filepath.Join(cache, filepath.FromSlash(name)), wheel); err != nil {
			return "", err
		}
	}
	markerPath := filepath.Join(cache, filepath.FromSlash(marker))
	if held, err := os.ReadFile(markerPath); err == nil && string(held) == listing.String() {
		return marker, nil
	}
	if err := writeWhole(markerPath, strings.NewReader(listing.String()), ""); err != nil {
		return "", err
	}
	return marker, nil
}

// fetchWheel fetches wheel from its URL into the file target, which it writes whole or not at all.
// It returns an error for a fetch that fails or a file whose SHA-256 is not the lock's.
func fetchWheel(ctx context.Context, target string, wheel lockedWheel) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, wheel.url, nil)
	if err != nil {
		return fmt.Errorf("farmlisten: fetch the wheel %s: %w", wheel.name, err)
	}
	logger.Info("farmlisten: fetching a wheel the farm lacks", "wheel", wheel.name, "url", wheel.url)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return fmt.Errorf("farmlisten: fetch the wheel %s from %s: %w", wheel.name, wheel.url, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("farmlisten: fetch the wheel %s from %s: the server answered %s", wheel.name, wheel.url, response.Status)
	}
	return writeWhole(target, response.Body, wheel.sha256)
}

// writeWhole writes what source yields into the file target, under a temporary name it then renames into place.
// A non-empty sha256 is the hex SHA-256 the content must have; content of another leaves no file.
func writeWhole(target string, source io.Reader, sha256Hex string) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return fmt.Errorf("farmlisten: create the directory of %s: %w", target, err)
	}
	temporary := fmt.Sprintf("%s.part%d", target, rand.Uint64())
	file, err := os.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return fmt.Errorf("farmlisten: create %s: %w", temporary, err)
	}
	digest := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(file, digest), source)
	err = errors.Join(copyErr, file.Close())
	if got := hex.EncodeToString(digest.Sum(nil)); err == nil && sha256Hex != "" && !strings.EqualFold(got, sha256Hex) {
		err = fmt.Errorf("farmlisten: %s has the SHA-256 %s, not the %s the worktree's %s names", filepath.Base(target), got, sha256Hex, uvLockName)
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
