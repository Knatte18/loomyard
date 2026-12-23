// orchaway.go reads whether the operator is away from the orch a dobby serves.

package beamcli

import (
	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/slackengine"
)

// orchAway reports whether the operator is away from the orch of the beam slug, the hub's own for an empty slug.
func orchAway(prime *lymcwd.Location, slug string) (bool, error) {
	geometry, err := hubgeom.SlackGeometry(prime.HubPath)
	if err != nil {
		return false, err
	}
	orch, err := agentname.Format(geometry.Shortname, slug, agentname.RoleOrch)
	if err != nil {
		return false, err
	}
	away, err := slackengine.ReadAway(geometry.AwayPath, orch)
	return away.On, err
}
