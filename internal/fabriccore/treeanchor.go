// treeanchor.go holds the rules that settle which anchor a committed tree carries and how a path moves between anchors.

package fabriccore

import (
	"path"
	"strings"
)

// BlankMarker reports whether the content of an anchor marker file holds no anchor, being empty or only white space.
func BlankMarker(content string) bool {
	return strings.TrimSpace(content) == ""
}

// TreeAnchorFacts is what is read to settle the anchor of one committed tree.
type TreeAnchorFacts struct {
	// MarkerFound reports whether the tree commits a marker file, and Marker is its trimmed content.
	MarkerFound bool
	Marker      string
	// MarkerAnchor and MarkerErr are the result of validating a non-blank Marker as an anchor.
	MarkerAnchor string
	MarkerErr    error
	// Dirs lists the tree's slash-separated directories, and Names the directory names that mark an anchor.
	Dirs  []string
	Names []string
	// Fallback is the anchor of a tree that records none and holds none of Names.
	Fallback string
}

// TreeAnchor settles the anchor of a committed tree.
// A marker that is not blank wins: its validated anchor is the answer, and its validation error is returned as it is.
// Without one, the answer is the shallowest directory that holds one of the names, "." for the root.
// A tree holding none of the names answers the fallback.
func TreeAnchor(facts TreeAnchorFacts) (string, error) {
	if facts.MarkerFound && !BlankMarker(facts.Marker) {
		if facts.MarkerErr != nil {
			return "", facts.MarkerErr
		}
		return facts.MarkerAnchor, nil
	}
	holder, held := ShallowestHolder(facts.Dirs, facts.Names)
	if !held {
		return facts.Fallback, nil
	}
	return holder, nil
}

// AnchorJoin returns the slash path of name under anchor, "." being the repository root.
func AnchorJoin(anchor, name string) string {
	if anchor == "." {
		return name
	}
	return path.Join(anchor, name)
}

// MoveUnderAnchor returns filePath moved from under the anchor from to under the anchor to.
// It moves a path only when it lies under one of names.
// The marker file markerName and every other path come back unmoved.
func MoveUnderAnchor(filePath, from, to string, names []string, markerName string) string {
	if from == to || filePath == markerName {
		return filePath
	}
	for _, name := range names {
		if rest, under := strings.CutPrefix(filePath, AnchorJoin(from, name)+"/"); under {
			return AnchorJoin(to, name) + "/" + rest
		}
	}
	return filePath
}
