// nugetclosure.go gathers the packages of a worktree's NuGet restores, per global packages folder a restore used.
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

// restoredPackages holds the packages of restores, per global packages folder a restore used.
// The folder is empty for a restore whose result names none.
type restoredPackages map[string]packageSet

// in returns the packages of the restores that used folder, to which the caller may add.
func (r restoredPackages) in(folder string) packageSet {
	if r[folder] == nil {
		r[folder] = packageSet{}
	}
	return r[folder]
}

// folders returns the folders the restores used, ordered by path.
func (r restoredPackages) folders() []string {
	return slices.Sorted(maps.Keys(r))
}

// folderHolding returns a folder that holds pkg and that a restore naming pkg used.
// It is the first by path of several, and the result is false when there is none.
func (r restoredPackages) folderHolding(pkg farmwire.Dependency) (string, bool) {
	layout := farmlang.LayoutOf(farmlang.DependenciesNuGetLock)
	for _, folder := range r.folders() {
		if folder == "" {
			continue
		}
		_, named := r[folder][packageKey(pkg.Name, pkg.Version)]
		if named && len(lackingDependencies(layout, folder, []farmwire.Dependency{pkg})) == 0 {
			return folder, true
		}
	}
	return "", false
}

// addAssets adds the packages that assets, the result of a restore that used folder, names.
// The lowest version each package range of its targets admits is among them.
func (r restoredPackages) addAssets(assets projectAssets, folder string) {
	packages := r.in(folder)
	packages.addResolved(assets)
	packages.addLowerBounds(assets)
}

// addClosedTo adds every package to found, with the packages these depend on, directly or through another.
// Of a dependency it takes the lowest version, and only when the global packages folder holds it.
// Each package keeps the folder of its restore.
func (r restoredPackages) addClosedTo(found restoredPackages) {
	for folder, packages := range r {
		if folder != "" {
			packages.addHeldDependencies(folder)
		}
		for _, pkg := range packages {
			found.in(folder).add(pkg.Name, pkg.Version)
		}
	}
}

// addHeldDependencies adds the lowest version of each dependency of each package of the set, those it adds included.
// A version that folder, a global packages folder, lacks is left out.
func (s packageSet) addHeldDependencies(folder string) {
	layout := farmlang.LayoutOf(farmlang.DependenciesNuGetLock)
	pending := slices.Collect(maps.Values(s))
	for len(pending) > 0 {
		pkg := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		for _, dep := range declaredDependencies(folder, pkg) {
			if _, named := s[packageKey(dep.Name, dep.Version)]; named {
				continue
			}
			// The restore on this machine did without a package its folder lacks, so the farm's does too.
			if len(lackingDependencies(layout, folder, []farmwire.Dependency{dep})) > 0 {
				continue
			}
			s.add(dep.Name, dep.Version)
			pending = append(pending, dep)
		}
	}
}

// declaredDependencies returns the lowest version of each dependency that the manifest of pkg in folder names.
// The dependencies of every target framework count.
// It returns none for a package whose manifest folder lacks or whose manifest cannot be read.
func declaredDependencies(folder string, pkg farmwire.Dependency) []farmwire.Dependency {
	dir, ok := farmlang.NuGetPackageDir(pkg)
	if !ok {
		return nil
	}
	manifest := filepath.Join(folder, filepath.FromSlash(dir), strings.ToLower(pkg.Name)+nuspecSuffix)
	data, err := os.ReadFile(manifest)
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
