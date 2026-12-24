// scratchlink.go holds the rules of the anchor's `.scratch` link and the words of what is left as found.

package fabriccore

import (
	"fmt"
	"path/filepath"
)

// ScratchReconcileHint is the closing way forward every scratch report shares.
const ScratchReconcileHint = "then rerun `lym fabric reconcile`"

// ScratchFacts is the anchor's `.scratch` link and what was read of it.
type ScratchFacts struct {
	// Link is the `.scratch` path and Target the directory it is to point at.
	Link, Target string
	// RelLink is Link relative to its worktree root, slash-separated.
	RelLink string
	// ExcludeFailed reports whether the exclude line could not be written to ExcludePath, for the reason ExcludeDetail.
	ExcludeFailed              bool
	ExcludeDetail, ExcludePath string
	// Tracked reports whether the index tracks the link.
	Tracked bool
	// EntryPresent reports whether anything stands at Link.
	EntryPresent bool
	// IsLink reports whether the entry is a link,
	// and RawTarget is what it names.
	IsLink    bool
	RawTarget string
	// IsDir reports whether the entry is a directory.
	IsDir bool
	// TargetExists reports whether anything stands at Target.
	TargetExists bool
	// WeftPresent reports whether the pair's weft worktree is there.
	WeftPresent bool
}

// ScratchStep is what the `.scratch` entry needs.
type ScratchStep string

// The steps of the `.scratch` entry.
const (
	// ScratchNone changes nothing and reports nothing.
	ScratchNone ScratchStep = "none"
	// ScratchLink creates the target and links an absent entry.
	ScratchLink ScratchStep = "link"
	// ScratchRestoreTarget recreates the missing target of a correct link.
	ScratchRestoreTarget ScratchStep = "restore_target"
	// ScratchAdoptDirectory moves a real directory into the absent target and links it.
	ScratchAdoptDirectory ScratchStep = "adopt_directory"
	// ScratchLeave leaves the entry as found and reports why.
	ScratchLeave ScratchStep = "leave"
)

// JudgeScratchLink says what the `.scratch` entry needs;
// the text is non-empty only for ScratchLeave.
// The facts are weighed in the order they are listed, so a caller may stop reading at a leave.
// TargetExists matters only to an entry that is a link to Target or a directory.
// Nothing is created while the weft worktree is absent.
func JudgeScratchLink(facts ScratchFacts) (ScratchStep, string) {
	switch {
	case facts.ExcludeFailed:
		return ScratchLeave, fmt.Sprintf("scratch exclude not written at %s: %s; clear what blocks writing the exclude file, %s",
			facts.ExcludePath, facts.ExcludeDetail, ScratchReconcileHint)
	case facts.Tracked:
		return ScratchLeave, fmt.Sprintf(
			"scratch left as found at %s: tracked by git; stop tracking %s on the warp branch, move the untracked content into the target %s and remove %s, %s",
			facts.Link, facts.RelLink, facts.Target, facts.Link, ScratchReconcileHint)
	case !facts.EntryPresent:
		if !facts.WeftPresent {
			return ScratchNone, ""
		}
		return ScratchLink, ""
	case facts.IsLink:
		if filepath.Clean(facts.RawTarget) != filepath.Clean(facts.Target) {
			return ScratchLeave, ScratchLeaveText(facts.Link, facts.Target, "a link to another target")
		}
		if facts.TargetExists || !facts.WeftPresent {
			return ScratchNone, ""
		}
		return ScratchRestoreTarget, ""
	case !facts.IsDir:
		return ScratchLeave, ScratchLeaveText(facts.Link, facts.Target, "a regular file")
	case facts.TargetExists:
		return ScratchLeave, ScratchLeaveText(facts.Link, facts.Target,
			fmt.Sprintf("a real directory while the target %s already exists", facts.Target))
	case !facts.WeftPresent:
		return ScratchNone, ""
	}
	return ScratchAdoptDirectory, ""
}

// ScratchLeaveText reports a `.scratch` entry left as found because of its shape.
func ScratchLeaveText(link, target, shape string) string {
	return fmt.Sprintf(
		"scratch left as found at %s: %s; move its content into the target %s and remove %s, %s",
		link, shape, target, link, ScratchReconcileHint)
}

// ScratchFailureText reports a step that failed on failedPath, with the `.scratch` entry left as found.
func ScratchFailureText(link, target, failedPath, detail string) string {
	return fmt.Sprintf(
		"scratch link not created at %s: %s: %s; clear what the error names, moving any content under a real %s into the target %s before removing it, %s",
		link, failedPath, detail, link, target, ScratchReconcileHint)
}
