// paths.go resolves traced paths to absolute form, names the study's own directories and collapses paths for aggregation.

package areatrace

import (
	"path"
	"regexp"
	"strings"
)

// unknownCwdPrefix starts a relative path whose working directory the trace never revealed.
const unknownCwdPrefix = "<cwd>/"

// namedPath is a directory of the study with the name its paths are written under.
type namedPath struct {
	name string
	dir  string
}

// namedPaths holds the directories listed in paths.tsv.
// entries is ordered longest directory first, so that the most specific name wins.
type namedPaths struct {
	entries []namedPath
}

// within reports whether p is dir itself or lies under it.
func within(p, dir string) bool {
	trimmed := strings.TrimSuffix(dir, "/")
	return p == trimmed || strings.HasPrefix(p, trimmed+"/")
}

// replace writes p with its listed directory replaced by $NAME.
// It returns p unchanged when no listed directory holds it.
func (n namedPaths) replace(p string) string {
	for _, entry := range n.entries {
		if within(p, entry.dir) {
			return "$" + entry.name + p[len(strings.TrimSuffix(entry.dir, "/")):]
		}
	}
	return p
}

// dirOf returns the directory listed under name, and whether the name is listed.
func (n namedPaths) dirOf(name string) (string, bool) {
	for _, entry := range n.entries {
		if entry.name == name {
			return entry.dir, true
		}
	}
	return "", false
}

// isOutsideHubAndAreas reports whether p lies under neither $HUB nor $AREAROOT.
// A name that paths.tsv does not list excludes nothing.
func (n namedPaths) isOutsideHubAndAreas(p string) bool {
	for _, name := range []string{"HUB", "AREAROOT"} {
		if dir, listed := n.dirOf(name); listed && within(p, dir) {
			return false
		}
	}
	return true
}

// display writes the absolute path p as it appears in the tables: named, digit-collapsed and trimmed for aggregation.
// A path that ends in an executable keeps all its elements when keepWhole is set.
func (n namedPaths) display(p string, keepWhole bool) string {
	return collapsePath(n.replace(p), keepWhole)
}

// resolvePath makes the path argument of a call absolute and clean.
// dir is the directory the call's descriptor names and cwd the thread group's tracked working directory.
// A relative path with neither known is prefixed with unknownCwdPrefix.
func resolvePath(raw, dir, cwd string) string {
	switch {
	case path.IsAbs(raw):
		return path.Clean(raw)
	case dir != "":
		return path.Join(dir, raw)
	case cwd != "":
		return path.Join(cwd, raw)
	}
	return path.Clean(unknownCwdPrefix + raw)
}

// nextCwd returns the working directory after a successful chdir to raw.
// It stays unknown when raw is relative and the previous directory is unknown.
func nextCwd(previous, raw string) string {
	switch {
	case path.IsAbs(raw):
		return path.Clean(raw)
	case previous != "":
		return path.Join(previous, raw)
	}
	return ""
}

var (
	digitsElement   = regexp.MustCompile(`^[0-9]+$`)
	bracketedNumber = regexp.MustCompile(`\[[0-9]+\]`)
)

// elementLimits maps the first path element to how many leading elements an aggregated path keeps.
var elementLimits = map[string]int{
	"usr":   2,
	"lib":   2,
	"lib64": 2,
	"bin":   2,
	"sbin":  2,
	"opt":   2,
	"snap":  2,
	"proc":  3,
	"sys":   4,
}

// collapseDigits replaces every path element made only of digits with <n>, and every bracketed number with [<n>].
func collapseDigits(p string) string {
	elements := strings.Split(p, "/")
	for i, element := range elements {
		if digitsElement.MatchString(element) {
			elements[i] = "<n>"
		}
	}
	return bracketedNumber.ReplaceAllString(strings.Join(elements, "/"), "[<n>]")
}

// collapsePath collapses an absolute path, or one already written with a $NAME, for aggregation.
// Digit-only elements become <n>.
// Unless keepWhole is set, a path under the system directories is cut to its first two elements.
// One under /proc is then cut to three, and one under /sys to four.
// Every other path is kept whole.
func collapsePath(p string, keepWhole bool) string {
	collapsed := collapseDigits(p)
	if keepWhole || !strings.HasPrefix(collapsed, "/") {
		return collapsed
	}
	elements := strings.Split(collapsed[1:], "/")
	limit, limited := elementLimits[elements[0]]
	if !limited && len(elements) > 1 && elements[0] == "var" && elements[1] == "lib" {
		limit, limited = 2, true
	}
	if limited && len(elements) > limit {
		elements = elements[:limit]
	}
	return "/" + strings.Join(elements, "/")
}
