// relay.go wires the supervisor's Slack relay to the hub's Slack records.
// It also tells whether a process is the relay a supervisor started.

package areacli

import (
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/slackengine"
)

// AreaSupervisedFlag is the name of the flag by which a supervisor tells the relay it starts that it is that relay.
const AreaSupervisedFlag = "area-supervised"

// SupervisedRelay reports whether this process is a child of the supervisor of the area of the hub at hubPath.
// The hubPath is a canonical path.
// The supervisor is the one its record names, which no process inside the area writes.
// A record that cannot be read reports false.
func SupervisedRelay(hubPath string) bool {
	p, err := placesOf(hubPath)
	if err != nil {
		return false
	}
	record, found, err := areaengine.ReadRecord(p.stateDir)
	return err == nil && found && record.PID == os.Getppid()
}

// wireSlackRelay fills cfg's Slack relay command and functions for the area hub of cfg under shortname.
// The binary is the lym that runs the relay.
// Each function builds the hub's Slack geometry anew, so a machine that cannot build one fails the call alone.
func wireSlackRelay(cfg *areaengine.SuperviseConfig, binary, shortname string) {
	hubPath := cfg.HubRoot
	geometry := func() (slackengine.Geometry, error) {
		return hubgeom.SlackGeometryOf(areaengine.HostProc().NewAreaJudge(), hubPath, shortname)
	}
	cfg.RelayArgv = []string{binary, "slack", "relay", "--hub-path", hubPath, "--" + AreaSupervisedFlag}
	cfg.RelayStatus = func() (string, error) {
		geom, err := geometry()
		if err != nil {
			return "", err
		}
		status, err := slackengine.ReadAreaStatus(geom)
		if err != nil {
			return "", err
		}
		encoded, err := json.Marshal(status)
		if err != nil {
			return "", fmt.Errorf("area: encode the Slack relay's status: %w", err)
		}
		return string(encoded), nil
	}
	cfg.SetPresence = func(presence string) (bool, error) {
		geom, err := geometry()
		if err != nil {
			return false, err
		}
		return slackengine.SetAreaPresence(geom, slackengine.Presence(presence), time.Now())
	}
	cfg.RelayConfigured = func() error {
		geom, err := geometry()
		if err != nil {
			return err
		}
		return slackengine.RequireAreaConfigured(geom)
	}
}
