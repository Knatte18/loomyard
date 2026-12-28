// calls.go lists the calls the orch recorded in a stretch.

package stretchengine

import (
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/reportengine"
)

// Call is one choice an orch recorded: when, the kind of event, and the entry it concerned, if any.
// It never holds what was chosen or why, which can be a person's text.
type Call struct {
	Time time.Time `json:"time"`
	Kind string    `json:"kind"`
	Slug string    `json:"slug,omitempty"`
}

// orchCalls returns the choices of digest that an orch made, oldest first.
func orchCalls(digest reportengine.Digest) []Call {
	calls := []Call{}
	for _, group := range append([]reportengine.DigestGroup{digest.NoEntry}, digest.Entries...) {
		for _, event := range group.Chosen {
			strand, err := agentname.Parse(event.Actor)
			if err == nil && agentname.MatchesRole(strand.Role, agentname.RoleOrch) {
				calls = append(calls, Call{Time: event.Time, Kind: event.Kind, Slug: group.Slug})
			}
		}
	}
	slices.SortStableFunc(calls, func(a, b Call) int { return a.Time.Compare(b.Time) })
	return calls
}
