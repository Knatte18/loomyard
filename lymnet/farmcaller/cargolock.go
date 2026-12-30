// cargolock.go holds the hub's cargo-lock dependency kind: the crates.io crates of a run's Cargo.lock files.
// They are sent to a farm unpacked, as a cargo directory source keeps a crate.

package farmcaller

import (
	"archive/tar"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/Knatte18/lymnet/farmlang"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/internal/tempdir"
)

// cargoLockName is the lock file cargo writes at a workspace's root.
const cargoLockName = "Cargo.lock"

// cargoManifestName is the manifest of a crate or a cargo workspace.
const cargoManifestName = "Cargo.toml"

// cargoToolLock is the Cargo.lock cargo takes in a directory.
var cargoToolLock = toolLock{name: cargoLockName, workspaceOf: cargoWorkspaceOf}

// cratesIOSources are the sources by which a Cargo.lock names crates.io: its git index and its sparse index.
var cratesIOSources = []string{"registry+https://github.com/rust-lang/crates.io-index", "sparse+https://index.crates.io/"}

// crateDownloadURL is crates.io's download URL of a crate's archive, given the crate's name and version.
const crateDownloadURL = "https://static.crates.io/crates/%[1]s/%[1]s-%[2]s.crate"

// unpackedCratesDirName names the directory of the unpacked crates, laid out as a cargo directory source.
// It lies in the cargo-lock kind's directory of the fetch root.
const unpackedCratesDirName = "crates"

// sha256HexPattern is the form of a SHA-256 digest in lower-case hex, as a Cargo.lock's checksum spells it.
var sha256HexPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// cargoLockDependencies is the dependency kind of the crates.io crates the Cargo.lock files of a run name.
type cargoLockDependencies struct{}

// worktreeDependencies implements hubDependencies: the crates.io crates of the locks of commands.
func (cargoLockDependencies) worktreeDependencies(root string, commands []RunCommand, _ ToolchainReader, _ *RestoreRecord) ([]farmwire.Dependency, error) {
	crates, err := readLockedCrates(root, commands)
	if err != nil {
		return nil, err
	}
	dependencies := make([]farmwire.Dependency, len(crates))
	for i, crate := range crates {
		dependencies[i] = crate.dependency()
	}
	return dependencies, nil
}

// localCause implements hubDependencies: why the locks of commands cannot be sent.
func (cargoLockDependencies) localCause(root string, commands []RunCommand, _ ToolchainReader) string {
	if _, err := readLockedCrates(root, commands); err != nil {
		return err.Error()
	}
	return ""
}

// lockFiles implements hubDependencies.
func (cargoLockDependencies) lockFiles(root string, commands []RunCommand) ([]string, error) {
	return runLockFiles(root, commands, cargoToolLock)
}

// archive implements hubDependencies.
// Each missing crate travels unpacked, every file of its directory, at the path a cargo directory source keeps it under.
// A crate not yet unpacked in the kind's directory of the fetch root is fetched and unpacked there.
// The checksum files that mark the crates whole travel last.
func (cargoLockDependencies) archive(ctx context.Context, source DependencySource, missing []farmwire.Dependency) (*DependencyArchive, error) {
	if source.FetchRoot == "" {
		return nil, errors.New("farmlisten: no fetch root on this machine is named, so no crate can be sent")
	}
	crates, err := readLockedCrates(source.Dir, source.Commands)
	if err != nil {
		return nil, err
	}
	byDependency := map[farmwire.Dependency]lockedCrate{}
	for _, crate := range crates {
		byDependency[crate.dependency()] = crate
	}
	dir := filepath.Join(source.FetchRoot, string(farmlang.DependenciesCargoLock))
	unpacked := filepath.Join(dir, unpackedCratesDirName)
	archive := &DependencyArchive{}
	var markers []string
	for _, dep := range missing {
		crate, ok := byDependency[farmwire.Dependency{Name: dep.Name, Version: dep.Version}]
		if !ok {
			return nil, fmt.Errorf("farmlisten: the worktree's %s names no crates.io crate %s %s", cargoLockName, dep.Name, dep.Version)
		}
		crateDir, ok := farmlang.CrateDir(dep)
		if !ok {
			return nil, fmt.Errorf("farmlisten: the crate %s %s names no directory of a cargo directory source", dep.Name, dep.Version)
		}
		if !isRegularFile(filepath.Join(unpacked, crateDir, farmlang.CrateChecksumName)) {
			if err := fetchCrate(ctx, source.Client, dir, crate); err != nil {
				return nil, err
			}
		}
		files, err := crateFiles(unpacked, crateDir)
		if err != nil {
			return nil, err
		}
		archive.add(unpacked, files...)
		markers = append(markers, crateDir+"/"+farmlang.CrateChecksumName)
	}
	archive.add(unpacked, markers...)
	return archive.measured()
}

// cargoLock is the part of a Cargo.lock that names locked packages.
type cargoLock struct {
	Packages []cargoLockPackage `toml:"package"`
}

// cargoLockPackage is one package of a Cargo.lock.
type cargoLockPackage struct {
	Name    string `toml:"name"`
	Version string `toml:"version"`
	// Source is empty for a workspace member or a path dependency, whose directory the lock does not name.
	Source string `toml:"source"`
	// Checksum is the SHA-256 of a registry crate's archive, in lower-case hex.
	Checksum string `toml:"checksum"`
}

// lockedCrate is one crates.io crate a run's cargo reads.
type lockedCrate struct {
	name, version string
	// checksum is the SHA-256 of the crate's archive in lower-case hex.
	checksum string
}

// dependency returns the dependency that names the crate.
func (c lockedCrate) dependency() farmwire.Dependency {
	return farmwire.Dependency{Name: c.name, Version: c.version}
}

// url returns where crates.io serves the crate's archive.
func (c lockedCrate) url() string {
	return fmt.Sprintf(crateDownloadURL, c.name, c.version)
}

// readLockedCrates returns the crates.io crates of the Cargo.lock files of commands in the worktree at root, each once.
func readLockedCrates(root string, commands []RunCommand) ([]lockedCrate, error) {
	files, err := runLockFiles(root, commands, cargoToolLock)
	if err != nil {
		return nil, err
	}
	return readEachLock(files, func(file string) ([]lockedCrate, error) {
		return readCargoLock(root, file)
	}, lockedCrate.dependency)
}

// readCargoLock returns the crates.io crates of the Cargo.lock at the path file in the worktree at root.
// They are ordered by name and version, each once.
// A package with no source, a workspace member or a path dependency, names none.
// One whose directory leaves the worktree is an error.
func readCargoLock(root, file string) ([]lockedCrate, error) {
	path := lockPathInWorktree(root, file)
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("the worktree holds no readable %s (%v), so the crates its runs need are unknown", path, err)
	}
	var lock cargoLock
	if _, err := toml.Decode(string(data), &lock); err != nil {
		return nil, fmt.Errorf("the worktree's %s does not parse: %v", path, err)
	}
	seen, fromPath := map[farmwire.Dependency]bool{}, map[string]bool{}
	var crates []lockedCrate
	for _, pkg := range lock.Packages {
		if pkg.Source == "" {
			fromPath[pkg.Name] = true
			continue
		}
		if !slices.Contains(cratesIOSources, pkg.Source) {
			return nil, fmt.Errorf("the worktree's %s takes %s %s from %s, which is no crates.io crate a farm can be sent",
				path, pkg.Name, pkg.Version, pkg.Source)
		}
		if !sha256HexPattern.MatchString(pkg.Checksum) {
			return nil, fmt.Errorf("the worktree's %s names no SHA-256 checksum of %s %s; "+
				"way forward: let cargo rewrite the lock, as `cargo update --workspace` does", path, pkg.Name, pkg.Version)
		}
		crate := lockedCrate{name: pkg.Name, version: pkg.Version, checksum: pkg.Checksum}
		if _, ok := farmlang.CrateDir(crate.dependency()); !ok {
			return nil, fmt.Errorf("the worktree's %s names the crate %q of version %q, which a cargo directory source cannot hold",
				path, pkg.Name, pkg.Version)
		}
		if dep := crate.dependency(); !seen[dep] {
			seen[dep] = true
			crates = append(crates, crate)
		}
	}
	if err := checkCratePaths(root, path, fromPath); err != nil {
		return nil, err
	}
	slices.SortFunc(crates, func(a, b lockedCrate) int {
		return cmp.Or(cmp.Compare(a.name, b.name), cmp.Compare(a.version, b.version))
	})
	return crates, nil
}

// fetchCrate fetches crate's archive with client and leaves the crate unpacked from it,
// if the archive has the lock's checksum, in the unpacked crates' directory under dir,
// the cargo-lock kind's directory of the fetch root.
// The unpacked crate takes its place whole, its checksum file in it, or not at all.
// A crate another call unpacked meanwhile stays as that call left it.
func fetchCrate(ctx context.Context, client *http.Client, dir string, crate lockedCrate) error {
	crateDir, _ := farmlang.CrateDir(crate.dependency())
	unpacked := filepath.Join(dir, unpackedCratesDirName)
	if err := os.MkdirAll(unpacked, 0o755); err != nil {
		return fmt.Errorf("farmlisten: create %s: %w", unpacked, err)
	}
	staging, err := tempdir.Make(dir, "unpack-")
	if err != nil {
		return fmt.Errorf("farmlisten: create a directory to unpack the crate %s %s in: %w", crate.name, crate.version, err)
	}
	defer os.RemoveAll(staging)
	// The archive is this call's own, so another call fetching the same crate cannot remove it.
	archivePath := filepath.Join(staging, crateDir+".crate")
	digest := fileDigest{algorithm: "SHA-256", newHash: sha256.New, hex: crate.checksum, lock: cargoLockName}
	if err := fetchFile(ctx, client, archivePath, crate.url(), "the crate "+crate.name+" "+crate.version, digest); err != nil {
		return err
	}
	if err := unpackCrate(archivePath, staging, crateDir); err != nil {
		return fmt.Errorf("farmlisten: unpack the crate %s %s: %w", crate.name, crate.version, err)
	}
	// An empty file list makes cargo check the archive's checksum against the lock's alone.
	marker := `{"files":{},"package":"` + crate.checksum + `"}`
	if err := os.WriteFile(filepath.Join(staging, crateDir, farmlang.CrateChecksumName), []byte(marker), 0o644); err != nil {
		return fmt.Errorf("farmlisten: mark the crate %s %s unpacked: %w", crate.name, crate.version, err)
	}
	if err := os.Rename(filepath.Join(staging, crateDir), filepath.Join(unpacked, crateDir)); err != nil {
		if isRegularFile(filepath.Join(unpacked, crateDir, farmlang.CrateChecksumName)) {
			return nil
		}
		return fmt.Errorf("farmlisten: put the unpacked crate %s %s in place: %w", crate.name, crate.version, err)
	}
	return nil
}

// unpackCrate unpacks the gzipped tar archive at archivePath under staging.
// Every entry must lie below top, the crate's directory, which the unpack creates.
// Its directories and regular files are unpacked, and a file executable by its owner stays so.
// A repeated file takes its last copy.
// A checksum file of the crate's own at its top is left out.
func unpackCrate(archivePath, staging, top string) error {
	file, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer file.Close()
	unzipped, err := gzip.NewReader(file)
	if err != nil {
		return err
	}
	defer unzipped.Close()
	if err := os.Mkdir(filepath.Join(staging, top), 0o755); err != nil {
		return err
	}
	reader := tar.NewReader(unzipped)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		name := strings.TrimSuffix(header.Name, "/")
		if !fs.ValidPath(name) || name != top && !strings.HasPrefix(name, top+"/") {
			return fmt.Errorf("the entry %q lies outside the crate's directory %s", header.Name, top)
		}
		if name == top+"/"+farmlang.CrateChecksumName {
			continue
		}
		target := filepath.Join(staging, filepath.FromSlash(name))
		// The entry's type decides, since a hard link's file mode reads as a regular file's.
		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeGNUSparse:
			if err := writeCrateFile(reader, target, header.FileInfo().Mode()); err != nil {
				return err
			}
		default:
			return fmt.Errorf("the entry %q is no directory or regular file", header.Name)
		}
	}
}

// writeCrateFile writes what reader yields to the file at target, replacing its content and creating its directory.
// A new file is executable by every user when mode is executable by its owner.
func writeCrateFile(reader io.Reader, target string, mode fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	perm := fs.FileMode(0o644)
	if mode&0o100 != 0 {
		perm = 0o755
	}
	file, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(file, reader)
	return errors.Join(copyErr, file.Close())
}

// crateFiles returns the slash paths, below unpacked, of the regular files of the crate directory crateDir there.
// The crate's checksum file is left out.
func crateFiles(unpacked, crateDir string) ([]string, error) {
	var files []string
	marker := crateDir + "/" + farmlang.CrateChecksumName
	err := filepath.WalkDir(filepath.Join(unpacked, crateDir), func(file string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		relative, err := filepath.Rel(unpacked, file)
		if err != nil {
			return err
		}
		if name := filepath.ToSlash(relative); name != marker {
			files = append(files, name)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("farmlisten: read the unpacked crate %s: %w", crateDir, err)
	}
	return files, nil
}
