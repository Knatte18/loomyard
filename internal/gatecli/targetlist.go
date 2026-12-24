// targetlist.go renders a list of targets for a stderr line or slot label.
// A short list stays whole,
// and a long one is counted by directory.

package gatecli

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// targetListWholeLimit is the most targets a stderr line or slot label names one by one,
// and the most directories a longer list's summary names.
const targetListWholeLimit = 8

// renderTargetList returns targets as a stderr line or slot label names them, with a long list shortened.
// A short list is joined whole by separator.
// A longer list reads as its count and noun, followed by how many targets lie in each directory,
// one level below their common directory, sorted, such as `47 targets (6 under ./cmd, 41 under ./internal)`.
// A target that names the common directory counts under it.
// When there are too many such directories, it reads as the count and noun under the common directory,
// such as `47 targets under ./internal`, or as the count and noun alone when there is no common directory.
// A target is a slash-separated path such as `./internal/x`, `./internal/...` or an import path.
func renderTargetList(targets []string, separator, noun string) string {
	if len(targets) <= targetListWholeLimit {
		return strings.Join(targets, separator)
	}
	split := make([][]string, len(targets))
	for i, target := range targets {
		split[i] = strings.Split(target, "/")
	}
	common := split[0]
	for _, elements := range split[1:] {
		shared := 0
		for shared < len(common) && shared < len(elements) && common[shared] == elements[shared] {
			shared++
		}
		common = common[:shared]
	}
	counts := map[string]int{}
	for _, elements := range split {
		counts[strings.Join(elements[:min(len(common)+1, len(elements))], "/")]++
	}
	if len(counts) > targetListWholeLimit {
		commonDir := strings.Join(common, "/")
		if commonDir == "" {
			return fmt.Sprintf("%d %s", len(targets), noun)
		}
		return fmt.Sprintf("%d %s under %s", len(targets), noun, commonDir)
	}
	groups := make([]string, 0, len(counts))
	for _, dir := range slices.Sorted(maps.Keys(counts)) {
		groups = append(groups, fmt.Sprintf("%d under %s", counts[dir], dir))
	}
	return fmt.Sprintf("%d %s (%s)", len(targets), noun, strings.Join(groups, ", "))
}
