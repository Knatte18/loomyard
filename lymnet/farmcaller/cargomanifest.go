// cargomanifest.go reads from the Cargo.toml files of a workspace the directories its crates come from.
// Its Cargo.lock does not name them.

package farmcaller

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

// cargoManifest is the part of a Cargo.toml that names directories of crates.
type cargoManifest struct {
	cargoDependencyTables
	Target  map[string]cargoDependencyTables `toml:"target"`
	Package struct {
		// Workspace is the directory of the workspace the crate names as its own, empty when it names none.
		Workspace string `toml:"workspace"`
	} `toml:"package"`
	// Workspace is nil in a manifest with no workspace table.
	Workspace *cargoWorkspace `toml:"workspace"`
	// Patch holds per patched source the crates that replace those of it.
	Patch   map[string]map[string]cargoSource `toml:"patch"`
	Replace map[string]cargoSource            `toml:"replace"`
}

// cargoWorkspace is the workspace table of a Cargo.toml.
type cargoWorkspace struct {
	Members      []string               `toml:"members"`
	Exclude      []string               `toml:"exclude"`
	Dependencies map[string]cargoSource `toml:"dependencies"`
}

// cargoDependencyTables are the dependency tables of a crate, or of one target platform of it.
type cargoDependencyTables struct {
	Dependencies      map[string]cargoSource `toml:"dependencies"`
	DevDependencies   map[string]cargoSource `toml:"dev-dependencies"`
	BuildDependencies map[string]cargoSource `toml:"build-dependencies"`
}

// cargoSource is what an entry of a dependency table says of where its crate comes from.
type cargoSource struct {
	// path is the crate's directory, empty for a crate that comes from no path.
	path string
	// crate is the crate's name when the entry's key is another name for it.
	crate string
}

// UnmarshalTOML implements toml.Unmarshaler: an entry is a table, or a version alone.
func (s *cargoSource) UnmarshalTOML(value any) error {
	if table, ok := value.(map[string]any); ok {
		s.path, _ = table["path"].(string)
		s.crate, _ = table["package"].(string)
	}
	return nil
}

// cratePath is a crate and the directory a manifest takes it from.
type cratePath struct {
	name, dir string
}

// cratePaths returns the entries of tables that name a directory, ordered by name and directory.
func cratePaths(tables ...map[string]cargoSource) []cratePath {
	var paths []cratePath
	for _, table := range tables {
		for key, source := range table {
			if source.path != "" {
				paths = append(paths, cratePath{name: cmp.Or(source.crate, key), dir: source.path})
			}
		}
	}
	slices.SortFunc(paths, func(a, b cratePath) int { return cmp.Or(cmp.Compare(a.name, b.name), cmp.Compare(a.dir, b.dir)) })
	return paths
}

// dependencies returns the crates the manifest's dependency tables take from a directory.
// Those of each platform are included.
func (m cargoManifest) dependencies() []cratePath {
	tables := []map[string]cargoSource{m.Dependencies, m.DevDependencies, m.BuildDependencies}
	if m.Workspace != nil {
		tables = append(tables, m.Workspace.Dependencies)
	}
	for _, target := range m.Target {
		tables = append(tables, target.Dependencies, target.DevDependencies, target.BuildDependencies)
	}
	return cratePaths(tables...)
}

// replacements returns the crates the manifest puts in the place of others and takes from a directory.
func (m cargoManifest) replacements() []cratePath {
	tables := []map[string]cargoSource{m.Replace}
	for _, patched := range m.Patch {
		tables = append(tables, patched)
	}
	return cratePaths(tables...)
}

// checkCratePaths returns an error naming a crate that a build takes from a directory that leaves the worktree at root.
// lock is the slash path of the build's Cargo.lock in the worktree.
// fromPath holds the names of the lock's packages with no source.
// A dependency whose crate is not in fromPath takes no part in the build.
// What a crate of another workspace in the worktree inherits from that workspace counts too.
func checkCratePaths(root, lock string, fromPath map[string]bool) error {
	top := path.Join(path.Dir(lock), cargoManifestName)
	pending := []string{top}
	read := map[string]bool{}
	for len(pending) > 0 {
		file := pending[0]
		pending = pending[1:]
		if read[file] {
			continue
		}
		read[file] = true
		manifest, err := readCargoManifest(root, file)
		if err != nil {
			return err
		}
		taken := slices.DeleteFunc(manifest.dependencies(), func(crate cratePath) bool { return !fromPath[crate.name] })
		// Cargo reads replacements and members from the workspace's own manifest alone.
		if file == top {
			members, err := workspaceMembers(root, file, manifest)
			if err != nil {
				return err
			}
			taken = slices.Concat(taken, manifest.replacements(), members)
		} else if manifest.Package.Workspace != "" {
			taken = append(taken, cratePath{name: "its workspace", dir: manifest.Package.Workspace})
		} else if manifest.Workspace == nil {
			above, err := enclosingWorkspace(root, file)
			if err != nil {
				return err
			}
			if above != "" {
				pending = append(pending, above)
			}
		}
		for _, crate := range taken {
			if leavesWorktree(file, crate.dir) {
				return outsideWorktreeError(file, crate.name, crate.dir)
			}
			pending = append(pending, path.Join(path.Dir(file), filepath.ToSlash(crate.dir), cargoManifestName))
		}
	}
	return nil
}

// cargoWorkspaceOf returns the folder of the workspace that cargo takes a command run in folder to be of.
// Both are slash paths in the worktree at root, and "" stands for a folder of no workspace.
func cargoWorkspaceOf(root, folder string) (string, error) {
	for _, dir := range foldersUp(folder) {
		file := path.Join(dir, cargoManifestName)
		if !isRegularFile(filepath.Join(root, filepath.FromSlash(file))) {
			continue
		}
		manifest, err := readCargoManifest(root, file)
		if err != nil {
			return "", err
		}
		if manifest.Workspace != nil {
			return dir, nil
		}
		if named := manifest.Package.Workspace; named != "" {
			if leavesWorktree(file, named) {
				return "", outsideWorktreeError(file, "its workspace", named)
			}
			return path.Join(dir, filepath.ToSlash(named)), nil
		}
		above, err := enclosingWorkspace(root, file)
		if err != nil || above == "" {
			return "", err
		}
		return path.Dir(above), nil
	}
	return "", nil
}

// enclosingWorkspace looks in the directories above that of file, a slash path in the worktree at root.
// It returns the slash path of the nearest Cargo.toml there that holds a workspace table and does not exclude the crate.
// It returns "" when there is none.
func enclosingWorkspace(root, file string) (string, error) {
	crate := path.Dir(file)
	for _, dir := range foldersUp(crate)[1:] {
		above := path.Join(dir, cargoManifestName)
		manifest, err := readCargoManifest(root, above)
		if err != nil {
			return "", err
		}
		if manifest.Workspace != nil && !manifest.Workspace.excludes(folderBelow(dir, crate)) {
			return above, nil
		}
	}
	return "", nil
}

// excludes reports whether the workspace leaves out the crate in folder, a slash path below the workspace's own.
// A member listed by a path that holds the crate stays in.
func (w *cargoWorkspace) excludes(folder string) bool {
	holds := func(entry string) bool {
		entry = path.Clean(filepath.ToSlash(entry))
		return folder == entry || strings.HasPrefix(folder, entry+"/")
	}
	return slices.ContainsFunc(w.Exclude, holds) && !slices.ContainsFunc(w.Members, holds)
}

// readCargoManifest returns the manifest at the slash path file of the worktree at root, an empty one when there is none.
func readCargoManifest(root, file string) (cargoManifest, error) {
	var manifest cargoManifest
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file)))
	if errors.Is(err, fs.ErrNotExist) {
		return manifest, nil
	}
	if err != nil {
		return manifest, fmt.Errorf("the worktree holds no readable %s (%v), so where its crates come from is unknown", file, err)
	}
	if _, err := toml.Decode(string(data), &manifest); err != nil {
		return manifest, fmt.Errorf("the worktree's %s does not parse: %v", file, err)
	}
	return manifest, nil
}

// workspaceMembers returns the member crates that manifest, at the slash path file of the worktree at root, lists.
// Each is named by its directory, relative to the manifest's.
// A member that leaves the worktree is returned as it is written.
func workspaceMembers(root, file string, manifest cargoManifest) ([]cratePath, error) {
	if manifest.Workspace == nil {
		return nil, nil
	}
	dir := path.Dir(file)
	worktree := os.DirFS(root)
	excluded := func(member string) bool {
		return slices.ContainsFunc(manifest.Workspace.Exclude, func(exclude string) bool {
			exclude = path.Join(dir, exclude)
			return member == exclude || strings.HasPrefix(member, exclude+"/")
		})
	}
	var members []cratePath
	for _, pattern := range manifest.Workspace.Members {
		if leavesWorktree(file, pattern) {
			members = append(members, cratePath{name: "the member " + pattern, dir: pattern})
			continue
		}
		matches, err := fs.Glob(worktree, path.Join(dir, pattern))
		if err != nil {
			return nil, fmt.Errorf("the worktree's %s names the members %q, which is no pattern: %w", file, pattern, err)
		}
		for _, match := range matches {
			// A pattern also matches files, such as a README beside the crates.
			if info, err := fs.Stat(worktree, match); err != nil || !info.IsDir() || excluded(match) {
				continue
			}
			relative, err := filepath.Rel(filepath.FromSlash(dir), filepath.FromSlash(match))
			if err != nil {
				return nil, err
			}
			members = append(members, cratePath{name: "the member " + match, dir: filepath.ToSlash(relative)})
		}
	}
	return members, nil
}
