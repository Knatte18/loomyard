// triagelisting.go — recognises a triage-role session and reads the triage record its board consults.

package boardcli

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/triageagent"
)

// triageStrandSlug reports whether strandName is a session of the triage agent's role.
// It returns the slug of the worktree whose dobby started the strand, empty for the prime's.
func triageStrandSlug(strandName string) (string, bool) {
	name, err := agentname.Parse(strandName)
	if err != nil || !agentname.MatchesRole(name.Role, agentname.RoleTriage) {
		return "", false
	}
	return name.Slug, true
}

// triageListing returns the reader of the triage record a triage-role session's board judges its writes by,
// or nil when strandName is no triage-role session.
// The reader fails when location is nil, since only a hub worktree locates the record.
func triageListing(strandName string, location *lymcwd.Location) func() (boardengine.TriageRecord, bool, error) {
	slug, isTriage := triageStrandSlug(strandName)
	if !isTriage {
		return nil
	}
	return func() (boardengine.TriageRecord, bool, error) {
		if location == nil {
			return boardengine.TriageRecord{}, false, fmt.Errorf("the triage record is resolved only from a hub worktree, not under --board-path: run the verb from a worktree of the hub")
		}
		recordPath, err := hubgeom.TriageRecordPath(location, slug)
		if err != nil {
			return boardengine.TriageRecord{}, false, err
		}
		return triageagent.BoardListing(recordPath)()
	}
}
