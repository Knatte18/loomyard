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

// UnsettledMoveSource splits a NUL-separated porcelain status listing into the marker and the other changed paths.
// markerChanged reports whether the file markerName is listed.
// A rename or copy counts by its new path.
func UnsettledMoveSource(porcelain, markerName string) (contentPaths []string, markerChanged bool) {
	records := strings.Split(porcelain, "\x00")
	for i := 0; i < len(records); i++ {
		record := records[i]
		if len(record) < 4 {
			continue
		}
		// The source path of a rename or copy follows in a record of its own, which carries no status.
		if strings.ContainsAny(record[:2], "RC") {
			i++
		}
		if record[3:] == markerName {
			markerChanged = true
			continue
		}
		contentPaths = append(contentPaths, record[3:])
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
