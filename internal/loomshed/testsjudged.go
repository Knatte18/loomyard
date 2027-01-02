// testsjudged.go defines the gate that holds an approval of a code change to a finished test call on its tree.

package loomshed

import (
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

// testsJudgedFindings is what a reviewer is told when it approves a tree whose tests no finished call judged.
const testsJudgedFindings = "The review approves the change, but no finished `lym gate test` call judged the committed tree, and an approval needs one.\n\n" +
	"Run `lym gate test` with no other words, in a clean worktree, and write the review again from its result.\n" +
	"`lym gate tests-judged` answers whether a call has judged the tree.\n" +
	"A call that does not run the tests is handled by the rule under `## Running the tests` in your rubric.\n"

// uncommittedPathsFindings precedes the uncommitted paths in the findings.
const uncommittedPathsFindings = "\nNo call records the tree while the worktree has these uncommitted paths.\n" +
	"Remove the ones you made, and ask your parent to remove any you may not remove:\n"

// NewTestsJudgedGate returns a gate that passes when judged reports that the tests of the committed tree are settled.
// When they are not, the findings name the uncommitted paths judged reports.
// An error of judged is the gate's own error.
func NewTestsJudgedGate(judged func() (bool, []string, error)) shuttleengine.Gate {
	return func() (shuttleengine.GateResult, error) {
		settled, uncommitted, err := judged()
		if err != nil {
			return shuttleengine.GateResult{}, err
		}
		if settled {
			return shuttleengine.GateResult{Passed: true}, nil
		}
		findings := testsJudgedFindings
		if len(uncommitted) > 0 {
			findings += uncommittedPathsFindings + verifytree.NamePaths(uncommitted) + "\n"
		}
		return shuttleengine.GateResult{Findings: findings}, nil
	}
}
