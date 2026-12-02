// livestrands.go looks up the live strands of one run by agent role in reed's status.

package shuttleengine

import (
	"errors"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/reedengine"
)

// LiveStrandsOf returns the names of the live strands reed reports for the run slug.
// An empty slug selects the strands of the prime's own session, whose names carry no run.
// A strand counts when its agent name has role as its role, plain or numbered.
// A caller reads it to learn whether an agent of a role still works for a run whose record does not name its strand.
// A strand whose name does not parse as an agent name belongs to no run.
// An absent reed session has no strand; any other status error is returned.
func LiveStrandsOf(reed ReedOps, slug, role string) ([]string, error) {
	status, err := reed.Status()
	if errors.Is(err, reedengine.ErrNoSession) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var live []string
	for _, strand := range status.Strands {
		name, err := agentname.Parse(strand.Name)
		if err != nil || !strand.Live || name.Slug != slug || !agentname.MatchesRole(name.Role, role) {
			continue
		}
		live = append(live, strand.Name)
	}
	return live, nil
}
