// cleangate.go implements the clean gate:
// it holds a producing session at its turn end until its worktree has no uncommitted or untracked path.

package loomshed

import (
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

// NewCleanGate returns a must-pass shuttleengine.Gate.
// The gate fails while git reports an uncommitted or untracked path in worktreeRoot; ignored files do not count.
// It exists so a writing session cannot end with a stray file, such as a shell redirect's output.
// Such a file would halt a later row, such as Finalize.
// The findings name every path and ask the session to commit what belongs to its change and delete the rest.
// A failure to read git is a returned error, since it is no defect the session can fix.
func NewCleanGate(worktreeRoot string) shuttleengine.Gate {
	return func() (shuttleengine.GateResult, error) {
		dirty, err := verifytree.DirtyPaths(worktreeRoot)
		if err != nil {
			return shuttleengine.GateResult{}, fmt.Errorf("loomshed: clean gate: %w", err)
		}
		if len(dirty) == 0 {
			return shuttleengine.GateResult{Passed: true}, nil
		}
		return shuttleengine.GateResult{Findings: verifytree.UncommittedFindings(dirty)}, nil
	}
}

// NewUndoCleanGate returns a must-pass shuttleengine.Gate that fails on the same paths as NewCleanGate.
// It serves a session that must never commit, such as the Describe lead, whose edit would land after code review.
// The findings name every path.
// They ask the session to put each changed file back as the task branch holds it.
// They also ask it to delete each file it created, and never to commit.
func NewUndoCleanGate(worktreeRoot string) shuttleengine.Gate {
	clean := NewCleanGate(worktreeRoot)
	return func() (shuttleengine.GateResult, error) {
		result, err := clean()
		if err != nil || result.Passed {
			return result, err
		}
		dirty, err := verifytree.DirtyPaths(worktreeRoot)
		if err != nil {
			return shuttleengine.GateResult{}, fmt.Errorf("loomshed: undo clean gate: %w", err)
		}
		result.Findings = fmt.Sprintf("Your turn ended with uncommitted or untracked paths in the worktree: %s.\nNever commit: put each changed file back as the task branch holds it, delete each file you created, and end your turn again.", strings.Join(dirty, ", "))
		return result, nil
	}
}
