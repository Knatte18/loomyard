// mergetask.go holds the slug form of a merge task, the task that brings a beam's parent branch into the beam.

package fabriclayout

import "regexp"

// MergeTaskSuffix ends the slug of every merge task, before the optional number a later one takes.
const MergeTaskSuffix = "-merge-in"

// mergeTaskSlugPattern matches the slug of a merge task: the suffix, then an optional number.
var mergeTaskSlugPattern = regexp.MustCompile(regexp.QuoteMeta(MergeTaskSuffix) + `(-[0-9]+)?$`)

// IsMergeTaskSlug reports whether slug ends in MergeTaskSuffix, optionally followed by a number.
func IsMergeTaskSlug(slug string) bool {
	return mergeTaskSlugPattern.MatchString(slug)
}
