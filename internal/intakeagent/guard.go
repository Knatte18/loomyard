// guard.go tells the board which sessions are the intake agent's and how the record bounds their writes.

package intakeagent

import (
	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardengine"
)

// IsStrand reports whether strandName is a session of the intake agent's role.
func IsStrand(strandName string) bool {
	name, err := agentname.Parse(strandName)
	return err == nil && agentname.MatchesRole(name.Role, Role)
}

// BoardListing returns the reader a board judges an intake strand's writes by.
// Each call reads the record at recordPath, reporting false when none stands.
func BoardListing(recordPath string) func() (boardengine.IntakeListing, bool, error) {
	return func() (boardengine.IntakeListing, bool, error) {
		record, found, err := ReadRecord(recordPath)
		if err != nil || !found {
			return boardengine.IntakeListing{}, found, err
		}
		return boardengine.IntakeListing{AgentName: record.AgentName, Untrusted: record.Untrusted()}, true, nil
	}
}
