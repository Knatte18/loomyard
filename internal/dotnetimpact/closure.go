// closure.go finds the files a change reaches:
// those that name a changed type, directly or through the types and links of other files.

package dotnetimpact

import "slices"

// linkIndex answers which scanned files use a name.
// Files are given by their position among the sources.
type linkIndex struct {
	sources []sourceFile
	// owners holds the projects of each source.
	owners [][]string
	// types are the names of the types the sources declare.
	types map[string]bool
	// users maps a name to the files whose code holds it.
	users map[string][]int
	// globalUsers maps a name to the files whose `global using` directives name it.
	globalUsers map[string][]int
	// compiled maps a project to the files it compiles.
	compiled map[string][]int
	// discovered are the bases of the types an app discovers by scanning.
	discovered discoveredBaseNames
}

// newLinkIndex returns the index of sources, whose projects are owners.
// It answers for the names the sources declare and for those in seeded.
func newLinkIndex(sources []sourceFile, owners [][]string, seeded map[string]bool) linkIndex {
	index := linkIndex{
		sources: sources, owners: owners,
		types: map[string]bool{}, users: map[string][]int{}, globalUsers: map[string][]int{}, compiled: map[string][]int{},
		discovered: newDiscoveredBaseNames(sources),
	}
	known := map[string]bool{}
	for name := range seeded {
		known[name] = true
	}
	for _, source := range sources {
		for _, name := range source.linkedNames() {
			known[name] = true
		}
		for _, decl := range source.Types {
			index.types[decl.Name] = true
		}
	}
	for i, source := range sources {
		for name := range source.Identifiers {
			if known[name] {
				index.users[name] = append(index.users[name], i)
			}
		}
		for name := range source.GlobalUsings {
			index.globalUsers[name] = append(index.globalUsers[name], i)
		}
		for _, project := range owners[i] {
			index.compiled[project] = append(index.compiled[project], i)
		}
	}
	return index
}

// reachedBy marks the files that s reaches, by their position among the sources.
// They are the files of s and those that use a name s seeds.
// Transitively, they are also those that use a name a reached file declares.
// A reached file also passes on the types of the sources that its generic interfaces are declared for.
// A type that an app discovers by scanning, declared by s or in a reached file, reaches the files that name `Program`.
// A `global using` of a reached name makes every file of its project one that uses the name.
func (index linkIndex) reachedBy(s seed) []bool {
	files := make([]bool, len(index.sources))
	named, projects := map[string]bool{}, map[string]bool{}
	var names []string
	reachName := func(name string) {
		if !named[name] {
			named[name] = true
			names = append(names, name)
		}
	}
	reachAppsOf := func(types []typeDecl) {
		if slices.ContainsFunc(types, index.discovered.isDiscovered) {
			reachName(programName)
		}
	}
	reachFile := func(i int) {
		if files[i] {
			return
		}
		files[i] = true
		reachAppsOf(index.sources[i].Types)
		for _, name := range index.sources[i].linkedNames() {
			reachName(name)
		}
		for _, name := range index.sources[i].Served {
			if index.types[name] {
				reachName(name)
			}
		}
	}

	for _, types := range s.Declared {
		reachAppsOf(types)
	}
	for name := range s.Types {
		reachName(name)
	}
	for name := range s.Served {
		if index.types[name] {
			reachName(name)
		}
	}
	for i, source := range index.sources {
		if s.Files[source.Rel] {
			reachFile(i)
		}
	}
	for len(names) > 0 {
		name := names[0]
		names = names[1:]
		for _, i := range index.users[name] {
			reachFile(i)
		}
		for _, i := range index.globalUsers[name] {
			for _, project := range index.owners[i] {
				if projects[project] {
					continue
				}
				projects[project] = true
				for _, compiled := range index.compiled[project] {
					reachFile(compiled)
				}
			}
		}
	}
	return files
}

// linkedNames returns the names by which another file uses what the file declares, its test collections included.
func (s sourceFile) linkedNames() []string {
	return slices.Concat(s.declaredNames(), s.Collections)
}
