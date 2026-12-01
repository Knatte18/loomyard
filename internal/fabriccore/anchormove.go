// anchormove.go holds the rules of a move of records content between anchors:
// which names move, which occupied destination refuses it, and what its commit spans and says.

package fabriccore

import (
	"fmt"
	"slices"
	"strings"
)

// AnchorMoveNames returns the wired names whose records content a move looks at, in their order.
// The never-tracked directory lymDirName is not one of them.
func AnchorMoveNames(names []string, lymDirName string) []string {
	return slices.DeleteFunc(slices.Clone(names), func(name string) bool { return name == lymDirName })
}

// AnchorMoveSource is what a records move has read about one wired name under the old anchor.
type AnchorMoveSource struct {
	// Tracked reports that the name holds tracked content.
	Tracked bool
	// StagedRead reports that the staged paths under the name were read, and Staged holds them.
	StagedRead bool
	Staged     string
}

// AnchorMoveStep is what a records move does next with one wired name.
type AnchorMoveStep string

const (
	// AnchorMoveRename moves the name's content, once its destination is judged free.
	AnchorMoveRename AnchorMoveStep = "rename"
	// AnchorMoveReadStaged reads the staged paths under the name.
	AnchorMoveReadStaged AnchorMoveStep = "read_staged"
	// AnchorMoveCommitOnly moves nothing, and the old path still belongs to the commit.
	AnchorMoveCommitOnly AnchorMoveStep = "commit_only"
	// AnchorMoveSkip leaves the name alone.
	AnchorMoveSkip AnchorMoveStep = "skip"
)

// NextAnchorMoveStep decides what a records move does with a wired name.
// Tracked content moves.
// A name with no tracked content stays in the commit only when paths are staged under it.
// Its last tracked files staged for deletion are such paths.
func NextAnchorMoveStep(source AnchorMoveSource) AnchorMoveStep {
	switch {
	case source.Tracked:
		return AnchorMoveRename
	case !source.StagedRead:
		return AnchorMoveReadStaged
	case strings.TrimSpace(source.Staged) != "":
		return AnchorMoveCommitOnly
	}
	return AnchorMoveSkip
}

// AnchorMoveDestinationRefusal words the refusal of a move whose destination path is occupied.
// It returns empty when nothing stands there.
func AnchorMoveDestinationRefusal(destination string, occupied bool) string {
	if !occupied {
		return ""
	}
	return fmt.Sprintf("fabricengine: %s already exists in the weft, so the content cannot move there; move it out of the way and run the verb again", destination)
}

// AnchorMoveRenaming is one path a records move renames, from Source to Destination.
type AnchorMoveRenaming struct {
	Source      string
	Destination string
}

// AnchorMoveCommitPaths returns the paths the commit of a records move spans:
// the anchor marker, the old paths that only left the index, and both ends of every renaming.
func AnchorMoveCommitPaths(marker string, commitOnly []string, renamings []AnchorMoveRenaming) []string {
	paths := append([]string{marker}, commitOnly...)
	for _, renaming := range renamings {
		paths = append(paths, renaming.Source, renaming.Destination)
	}
	return paths
}

// AnchorMoveCommitMessage is the message of the commit that moves records content from the anchor from to the anchor to.
func AnchorMoveCommitMessage(from, to string) string {
	return fmt.Sprintf("fabric anchor: move the weft from %s to %s", from, to)
}
