// anchor.go holds the rules of the anchor marker, of the anchor stop, of an anchor target and of the move record.

package fabriccore

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

const (
	// FieldAnchorTaken is how many upstream commits the head lacks.
	FieldAnchorTaken Field = "anchor_taken"
	// FieldAnchorBase is the anchor at the merge base of the head and the upstream.
	FieldAnchorBase Field = "anchor_base"
)

// EmptyMarkerMessage words the refusal of a blank marker file at markerPath in the worktree at weftPath.
// The way forward restores a committed marker that holds an anchor.
// Without one, it writes the anchor into the file and commits it.
func EmptyMarkerMessage(markerName, markerPath, weftPath string, committedHoldsAnchor bool) string {
	if committedHoldsAnchor {
		return fmt.Sprintf("%s at %s is empty, so its anchor is unreadable; run `git -C %s restore %s` to bring back the committed anchor, then re-run this verb",
			markerName, markerPath, weftPath, markerName)
	}
	return fmt.Sprintf("%s at %s is empty, so its anchor is unreadable; write the anchor (or \".\" for the repo root) into it and commit it there with `git -C %s`, then re-run this verb",
		markerName, markerPath, weftPath)
}

// ShallowestHolder returns the shallowest directory that holds one of names, given a tree's slash-separated directories.
// The root is ".", and a tie at one depth goes to the byte-wise smaller path.
// found is false when no directory holds any of names.
func ShallowestHolder(dirs, names []string) (holder string, found bool) {
	holderDepth := 0
	for _, dir := range dirs {
		if dir == "" || !slices.Contains(names, path.Base(dir)) {
			continue
		}
		parent, depth := path.Dir(dir), 0
		if parent != "." {
			depth = strings.Count(parent, "/") + 1
		}
		if !found || depth < holderDepth || (depth == holderDepth && parent < holder) {
			holder, holderDepth, found = parent, depth, true
		}
	}
	return holder, found
}

// AnchorStopFacts is what is read to decide whether taking an upstream in would cross an anchor change.
type AnchorStopFacts struct {
	HeadAnchor     string
	UpstreamAnchor string
	// Reset marks a caller that replaces the checked-out tree with the upstream's.
	Reset bool

	TakenRead bool
	// Taken is how many upstream commits the head lacks.
	Taken int

	BaseRead   bool
	BaseAnchor string
}

// WeftAnchorStop decides whether the anchors of a head and its upstream stop the upstream from being taken in.
// A non-empty next names the fact to read before it is asked again, and stop is then false.
// Equal anchors never stop, and with Reset any difference stops.
// Otherwise a head lacking no upstream commit does not stop.
// wantAnchor is the anchor that settles a stop:
// the upstream's with Reset or when only the upstream moved it from the merge base, and the head's otherwise.
func WeftAnchorStop(facts AnchorStopFacts) (wantAnchor string, stop bool, next Field) {
	switch {
	case facts.HeadAnchor == facts.UpstreamAnchor:
		return "", false, ""
	case facts.Reset:
		return facts.UpstreamAnchor, true, ""
	case !facts.TakenRead:
		return "", false, FieldAnchorTaken
	case facts.Taken == 0:
		return "", false, ""
	case !facts.BaseRead:
		return "", false, FieldAnchorBase
	case facts.HeadAnchor == facts.BaseAnchor:
		return facts.UpstreamAnchor, true, ""
	}
	return facts.HeadAnchor, true, ""
}

// DropLocalAnchorChangeMessage words the refusal to move the records of slug onto origin's tip.
// want is that tip's anchor, which differs from the local one.
func DropLocalAnchorChangeMessage(slug, want string) string {
	return fmt.Sprintf("the weft of %s and origin's tip carry different anchors, origin's being %q, so moving it to origin's tip would cross an anchor change; run `lym fabric anchor %s --set %s`, then re-run the same `lym adopt`",
		slug, want, slug, want)
}

// UpstreamAnchorStopWords words the stop of an upstream that cannot be taken in without crossing an anchor change.
// want is the anchor that settles it, and verbDir the directory the way forward runs in.
func UpstreamAnchorStopWords(slug, want, verbDir string) (reason, wayForward string) {
	return "origin's weft branch carries another anchor marker than this checkout, so its commits cannot be taken in without crossing an anchor change",
		fmt.Sprintf("run `lym fabric anchor %s --set %s` in %s, which integrates the other marker, then re-run this command",
			slug, want, verbDir)
}

// AnchorSegmentRefusal judges one segment of a requested anchor, where prefix is the path up to that segment.
// It words the refusal of a reserved segment, and then of a segment that is a link.
// It returns the empty string for a segment that is neither.
func AnchorSegmentRefusal(anchor, segment, prefix string, reserved []string, isLink bool) string {
	switch {
	case slices.Contains(reserved, segment):
		return fmt.Sprintf("the anchor %s has the segment %q, which fabric reserves; choose another directory of the warp checkout", anchor, segment)
	case isLink:
		return fmt.Sprintf("the anchor %s passes through the link %s; choose another directory of the warp checkout", anchor, prefix)
	}
	return ""
}

// UnsettledMoveSource splits the changed paths of a status listing into the marker and the other paths.
// markerChanged reports whether the file markerName is listed.
func UnsettledMoveSource(changedPaths []string, markerName string) (contentPaths []string, markerChanged bool) {
	for _, changed := range changedPaths {
		if changed == markerName {
			markerChanged = true
			continue
		}
		contentPaths = append(contentPaths, changed)
	}
	return contentPaths, markerChanged
}

// UnsettledMoveSourceMessage words the refusal of an anchor change over uncommitted changes, content before the marker.
// It returns the empty string when neither changed.
func UnsettledMoveSourceMessage(slug, anchor, weftPath, markerName string, contentPaths []string, markerChanged bool) string {
	switch {
	case len(contentPaths) > 0:
		return fmt.Sprintf("the weft of %s holds uncommitted or untracked changes under %s (%s); commit them with `lym fabric commit` or remove the files, then run the verb again",
			slug, anchor, strings.Join(contentPaths, ", "))
	case markerChanged:
		return fmt.Sprintf("the weft of %s holds an uncommitted change of %s; drop it with `git -C %s restore %s`, then run the verb again",
			slug, markerName, weftPath, markerName)
	}
	return ""
}

// MoveChange is one changed path of a status read of a weft, under the paths an anchor move rewrites.
type MoveChange struct {
	// Index and Worktree are git's two status letters for the path.
	Index, Worktree byte
	// Path is the slash path relative to the weft root, and From the source of a rename.
	Path, From string
	// SameAsSource reports that the file at Path holds what HEAD holds at the path the move takes it from.
	SameAsSource bool
}

// UnaccountedMoveChanges returns the changed paths that an interrupted move from anchor from to anchor to did not make.
// changes are the changes under both anchors' wired names, names, and in the marker file markerName.
// The move starts on a clean source.
// It renames tracked files from under from to the same paths under to, and it rewrites the marker.
// A kill or a failed undo can leave those renames staged or unstaged, and undone in part.
// So a change of the marker is its own, as is a copy under to that holds its source's content.
// So is a deletion under from, staged or not, whose copy is listed.
// Any other change came from a writer after the move, and restoring the move's paths would discard it.
func UnaccountedMoveChanges(changes []MoveChange, from, to string, names []string, markerName string) []string {
	copies := map[string]bool{}
	for _, change := range changes {
		if isUnchangedMoveCopy(change, from, to, names, markerName) {
			copies[change.Path] = true
		}
	}
	var unaccounted []string
	for _, change := range changes {
		status := string([]byte{change.Index, change.Worktree})
		movedSource := (status == "D " || status == " D") && underAnchorNames(change.Path, from, names) &&
			copies[MoveUnderAnchor(change.Path, from, to, names, markerName)]
		if change.Path != markerName && !copies[change.Path] && !movedSource {
			unaccounted = append(unaccounted, change.Path)
		}
	}
	return unaccounted
}

// isUnchangedMoveCopy reports whether change is a file the move put under to that still holds its source's content.
func isUnchangedMoveCopy(change MoveChange, from, to string, names []string, markerName string) bool {
	if !change.SameAsSource || !underAnchorNames(change.Path, to, names) {
		return false
	}
	switch string([]byte{change.Index, change.Worktree}) {
	case "A ", "??":
		return true
	case "R ":
		return underAnchorNames(change.From, from, names) &&
			MoveUnderAnchor(change.From, from, to, names, markerName) == change.Path
	}
	return false
}

// underAnchorNames reports whether the slash path filePath is one of names under anchor, or lies below one.
func underAnchorNames(filePath, anchor string, names []string) bool {
	for _, name := range names {
		root := AnchorJoin(anchor, name)
		if filePath == root || strings.HasPrefix(filePath, root+"/") {
			return true
		}
	}
	return false
}

// UnaccountedMoveChangesMessage words the refusal to finish an interrupted anchor change of slug.
// The weft at weftPath holds the changes paths, which the change did not make, and rerun is the command that finishes it.
// It returns the empty string when paths is empty.
func UnaccountedMoveChangesMessage(slug, weftPath, rerun string, paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	return fmt.Sprintf("the weft of %s at %s holds changes the interrupted anchor change did not make (%s), which finishing the change would discard; save them outside the weft and undo them in it, then run %s",
		slug, weftPath, strings.Join(paths, ", "), rerun)
}

// MoveRecordWayForward words the way forward of a standing move record of slug.
// A held move lock with a live holder is a change in progress, and one without is a change still starting.
// A free lock is an interrupted change, which a re-run finishes.
func MoveRecordWayForward(slug string, record fabriclayout.MoveRecord, lockHeld, holderLive bool) string {
	rerun := fmt.Sprintf("`lym fabric anchor %s --set %s`", slug, record.B)
	switch {
	case lockHeld && holderLive:
		return fmt.Sprintf("a change of the anchor of %s from %s to %s is in progress in process %d; wait for it to end, then run %s",
			slug, record.A, record.B, record.PID, rerun)
	case lockHeld:
		return StartingMoveStop(slug) + ", then run the verb again"
	}
	return fmt.Sprintf("a change of the anchor of %s from %s to %s was interrupted; run %s to finish it",
		slug, record.A, record.B, rerun)
}

// StartingMoveStop words the stop for a move lock held by a change that has not yet written its record.
// The holder's target is unknown, so the stop names no re-run.
func StartingMoveStop(slug string) string {
	return fmt.Sprintf("a change of the anchor of %s is starting in another process; wait for it to end", slug)
}
