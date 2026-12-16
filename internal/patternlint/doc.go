// Package patternlint finds growth of the PATTERN overview past its headroom line.
//
// Lint is told the worktree, its anchor and the base and resolves no cwd.
// It compares the working tree's overview with the base commit's, or with HEAD's when the base is empty.
// Each side reads the overview at the anchor, and at the worktree root when the anchor holds none,
// so a branch that moves the overview from the root to the anchor is measured across the move.
// An overview absent at a side counts as zero bytes there.
// CRLF line endings are read as LF, so a checkout under `core.autocrlf` never counts as growth.
//
// The bound is the one `pattern.Headroom` states: only growth above the line is a finding.
// An overview that stays above the line, or shrinks, passes.
//
// # Merges of the parent
//
// Two branches that each stay under the line can pass it together once one merges the other.
// That growth is neither branch's own, so the size the latest merge of the parent left is no finding up to the hard cap.
// Growth after the merge is a finding.
// So are the bytes the branch was over its limit before it, as far as the merge still holds them.
// A merge counts as one of the parent when the base holds the commit it merged.
// Bound: text a merge's own resolution adds is read as the merge's, not the branch's.
// Bound: a task that merges its parent branch's own parent must cut the combined growth past its limit itself.
// Its base lies on the parent branch and lacks the merged commit, so that merge raises no limit.
//
// Lint writes nothing.
package patternlint
