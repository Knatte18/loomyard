// mergetask.go recognizes the writer of a merge task by its strand name.
// A merge task is the darn task that brings a beam's parent branch into the beam.

package darnengine

import (
	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// IsMergeTaskWriter reports whether strand names the darn writer of a merge task.
// Such a session's work is a merge of the parent branch.
func IsMergeTaskWriter(strand agentname.Name) bool {
	return IsWriter(strand) && fabriclayout.IsMergeTaskSlug(strand.Slug)
}
