// nugetclosure.go gathers the packages of a worktree's NuGet restores, per list of the folders a restore read.
// A restore no lock file held also reads package versions that lose to higher ones, and what those versions depend on.

package farmcaller

import (
	"encoding/xml"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/lymnet/farmlang"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netlog"
)

// nuspecSuffix ends the name of the manifest in a package's directory, which names the package's dependencies.
const nuspecSuffix = ".nuspec"

// dependencyElement is the element of a package's manifest that names one dependency.
const dependencyElement = "dependency"

// folderList names the folders one restore read packages from, one per line:
// its global packages folder, then its fallback folders.
// It is empty for a restore whose result names none.
type folderList string

// listFolders returns the list of those of folders that are not empty, in order.
func listFolders(folders ...string) folderList {
	named := slices.DeleteFunc(slices.Clone(folders), func(folder string) bool { return folder == "" })
	return folderList(strings.Join(named, "\n"))
}

// folders returns the folders l names, in order.
func (l folderList) folders() []string {
	return strings.FieldsFunc(string(l), func(r rune) bool { return r == '\n' })
}

// holding returns the first folder of l that holds pkg, and false when none does.
func (l folderList) holding(pkg farmwire.Dependency) (string, bool) {
	layout := farmlang.LayoutOf(farmlang.DependenciesNuGetLock)
	for _, folder := range l.folders() {
		if len(lackingDependencies(layout, folder, []farmwire.Dependency{pkg})) == 0 {
			return folder, true
		}
	}
	return "", false
}

// restoredPackages holds the packages of restores, per list of the folders a restore read them from.
type restoredPackages map[folderList]packageSet

// in returns the packages of the restores that read list, to which the caller may add.
func (r restoredPackages) in(list folderList) packageSet {
	if r[list] == nil {
		r[list] = packageSet{}
	}
	return r[list]
}

// lists returns the folder lists of the restores, in the order of their text.
func (r restoredPackages) lists() []folderList {
	return slices.Sorted(maps.Keys(r))
}

// folderHolding returns a folder that holds pkg and that a restore read.
// Those of a restore that names pkg come first, and the result is false when there is none.
func (r restoredPackages) folderHolding(pkg farmwire.Dependency) (string, bool) {
	var others []folderList
	for _, list := range r.lists() {
		if _, named := r[list][packageKey(pkg.Name, pkg.Version)]; !named {
			others = append(others, list)
			continue
		}
		if folder, held := list.holding(pkg); held {
			return folder, true
		}
	}
	for _, list := range others {
		if folder, held := list.holding(pkg); held {
			return folder, true
		}
	}
	return "", false
}

// addHeld adds pkg to the packages of the first of lists that holds it, and nothing when none does.
func (r restoredPackages) addHeld(pkg farmwire.Dependency, lists []folderList) {
	for _, list := range lists {
		if _, held := list.holding(pkg); held {
			r.in(list).add(pkg.Name, pkg.Version)
			return
		}
	}
}

// addAssets adds the packages that assets, the result of a restore that read list, names.
// The lowest version each package range of its targets admits is among them.
func (r restoredPackages) addAssets(assets projectAssets, list folderList) {
	packages := r.in(list)
	packages.addResolved(assets)
	packages.addLowerBounds(assets)
}

// addClosedTo adds every package to found, with the packages these depend on, directly or through another.
// Of a dependency it takes the lowest version, and only when a folder of the restore holds it.
// Each package keeps the folders of its restore.
func (r restoredPackages) addClosedTo(found restoredPackages) {
	for list, packages := range r {
		packages.addHeldDependencies(list)
		for _, pkg := range packages {
			found.in(list).add(pkg.Name, pkg.Version)
		}
	}
}

// addHeldDependencies adds the lowest version of each dependency of each package of the set, those it adds included.
// A version that no folder of list holds is left out.
func (s packageSet) addHeldDependencies(list folderList) {
	pending := slices.Collect(maps.Values(s))
	for len(pending) > 0 {
		pkg := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		for _, dep := range declaredDependencies(list, pkg) {
			if _, named := s[packageKey(dep.Name, dep.Version)]; named {
				continue
			}
			// The restore on this machine did without a package its folders lack, so the farm's does too.
			if _, held := list.holding(dep); !held {
				continue
			}
			s.add(dep.Name, dep.Version)
			pending = append(pending, dep)
		}
	}
}

// declaredDependencies returns the lowest version of each dependency that the manifest of pkg names.
// The manifest is the one in the first folder of list that has it.
// The dependencies of every target framework count.
// It returns none for a package whose manifest every folder lacks or whose manifest cannot be read.
func declaredDependencies(list folderList, pkg farmwire.Dependency) []farmwire.Dependency {
	dir, ok := farmlang.NuGetPackageDir(pkg)
	if !ok {
		return nil
	}
	var manifest string
	var data []byte
	err := fs.ErrNotExist
	for _, folder := range list.folders() {
		manifest = filepath.Join(folder, filepath.FromSlash(dir), strings.ToLower(pkg.Name)+nuspecSuffix)
		if data, err = os.ReadFile(manifest); !errors.Is(err, fs.ErrNotExist) {
			break
		}
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	var declared []farmwire.Dependency
	if err == nil {
		err = eachElement(data, func(_ *xml.Decoder, start xml.StartElement) error {
			if start.Name.Local != dependencyElement {
				return nil
			}
			var id, versionRange string
			for _, attribute := range start.Attr {
				switch attribute.Name.Local {
				case "id":
					id = strings.TrimSpace(attribute.Value)
				case "version":
					versionRange = attribute.Value
				}
			}
			if version, ok := minimumVersion(versionRange); ok {
				declared = append(declared, farmwire.Dependency{Name: id, Version: normalizedVersion(version)})
			}
			return nil
		})
	}
	if err != nil {
		netlog.Warn("farmlisten: the dependencies of a NuGet package are not read", "manifest", manifest, "err", err)
		return nil
	}
	return declared
}
