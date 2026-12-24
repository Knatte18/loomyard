// namesets.go holds the rules of the wired and pathspec name sets built from the configured directory names.

package fabriccore

import "github.com/Knatte18/loomyard/internal/fabriclayout"

// DedupUnion concatenates groups, keeping only the first occurrence of each name, in first-occurrence order.
func DedupUnion(groups ...[]string) []string {
	seen := make(map[string]bool)
	var out []string
	for _, group := range groups {
		for _, name := range group {
			if seen[name] {
				continue
			}
			seen[name] = true
			out = append(out, name)
		}
	}
	return out
}

// FilterHubReserved drops every hub-reserved name from names and keeps the order of the rest.
// A hub-level name wired as a per-worktree junction would collide with the hub path of the same name.
func FilterHubReserved(names []string) []string {
	reserved := make(map[string]bool)
	for _, name := range fabriclayout.HubReservedNames() {
		reserved[name] = true
	}

	kept := make([]string, 0, len(names))
	for _, name := range names {
		if !reserved[name] {
			kept = append(kept, name)
		}
	}
	return kept
}

// PathspecNames returns the pathspec and commit-routing name set for the configured directory names dirs:
// the structural committed directories and then dirs without the hub-reserved names.
// It adds no never-committed directory, since a commit of one would be a defect.
// A name arriving from both sides appears once.
func PathspecNames(dirs []string) []string {
	return DedupUnion(fabriclayout.StructuralCommittedDirs(), FilterHubReserved(dirs))
}

// JunctionNames returns the wired name set for the configured directory names dirs:
// the structural committed and never-committed directories, then dirs without the hub-reserved names.
// The structural names are never filtered,
// and a name arriving from both sides appears once.
func JunctionNames(dirs []string) []string {
	return DedupUnion(fabriclayout.StructuralCommittedDirs(), fabriclayout.StructuralNeverCommittedDirs(), FilterHubReserved(dirs))
}
