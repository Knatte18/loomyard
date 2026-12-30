// camp.go refuses to move a hub whose tent camp stands, and names the camp a hub moved by hand left at its old path.
// The next start of a tent makes a camp for the new path by itself.

package hubmove

import (
	"context"
	"fmt"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/tentengine"
)

// refuseStandingCamp refuses to rename the folder of a hub whose camp still stands, since the camp keeps the old path.
// A hub that holds neither the policy of tents nor their records is not asked about a camp.
func refuseStandingCamp(r route) error {
	if !r.moves() || !tentengine.HasCampTraces(r.standing) {
		return nil
	}
	stands, err := tentengine.CampStands(context.Background(), r.standing)
	if err != nil {
		return fmt.Errorf("whether the hub's tent camp stands cannot be told: %w", err)
	}
	if stands {
		return fmt.Errorf("the hub's tent camp still stands; way forward: run `tenter down` in %s, then run this command again", r.standing)
	}
	return nil
}

// findLeftCamp reports the camp that still stands for the folder a hub moved by hand has left.
func findLeftCamp(hub MovedHub) (Outcome, error) {
	former := hub.Former[0]
	stands, err := tentengine.LeftCampStands(context.Background(), hub.Path, former)
	if err != nil || !stands {
		return Outcome{}, err
	}
	return Outcome{Left: []Unmended{{
		What:       "the tent camp of " + former,
		Cause:      "it was not stopped before the hub's folder was moved, and no tent uses it any more",
		WayForward: fmt.Sprintf("make the folder %s again, run `tenter down` in it, then delete the folder", fabriclayout.CommandPath(former)),
	}}}, nil
}
