// farmlease.go declares the lease of farm slots a tier run goes under, and the lease a follow-up run reuses.

package gatecli

import (
	"context"
	"io"
	"slices"

	"github.com/Knatte18/lymnet/farmwire"
)

// farmLease is a grant of slots on the farm that runs a tree and its commands, and then any follow-up run.
type farmLease interface {
	// Run starts request under the lease with the tree that tree writes, and copies the run's output to output.
	// It reports false with no error for a run that ended with no result.
	// A run that ended with a result leaves the lease held for a follow-up Run.
	Run(ctx context.Context, request farmwire.RunRequest, tree func(io.Writer) error, output io.Writer) (farmwire.RunResult, bool, error)
	// Answer returns the grant: the slots, the farm's machine name and the directory on it the tree is unpacked into.
	Answer() farmwire.LeaseAnswer
	// Release gives the lease up, which ends a run still under it.
	Release() error
}

// followUpLease is a farmLease whose answer says what its earlier run left on the farm.
// The farm kept the dependencies and data files that run sent, and it lists the tree of that run as held.
type followUpLease struct {
	farmLease
	// sentBase is the base tree the earlier run sent; empty when it sent the whole tree.
	sentBase string
}

// Answer implements farmLease with the lease's first answer, changed in two ways.
// It names no missing dependency or data file, and it lists sentBase as held.
func (l followUpLease) Answer() farmwire.LeaseAnswer {
	answer := l.farmLease.Answer()
	answer.MissingDependencies, answer.MissingData = nil, nil
	if l.sentBase != "" {
		trees := slices.DeleteFunc(slices.Clone(answer.Trees), func(tree string) bool { return tree == l.sentBase })
		answer.Trees = slices.Insert(trees, 0, l.sentBase)
	}
	return answer
}
