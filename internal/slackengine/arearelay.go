// arearelay.go holds what a closed area withholds of Slack's records.
// Its supervisor answers the status of the hub's relay and stores the presence, and a process inside asks it for both.

package slackengine

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/standalonestate"
)

// AreaStatus is what an area's supervisor tells of its hub's relay and of the machine's presence.
// It holds no token.
type AreaStatus struct {
	// Configured reports whether the machine holds both tokens and the hub names an operator.
	Configured bool `json:"configured"`
	// Refusal says what is missing when Configured is false, and names the way forward.
	Refusal string `json:"refusal"`
	// Presence is the machine's presence.
	Presence Presence `json:"presence"`
	// Live reports whether a relay runs for the hub.
	Live bool `json:"live"`
	// Connected reports whether some relay of the machine holds the connection to Slack.
	Connected bool `json:"connected"`
	// FirstRead reports whether the running relay has made its first creel read.
	FirstRead bool `json:"first_read"`
	// FirstReadRefusal is the refusal the running relay's first creel read met, empty when it met none.
	FirstReadRefusal string `json:"first_read_refusal"`
	// LastHealthy is the relay's last-healthy time, zero when none is recorded.
	LastHealthy time.Time `json:"last_healthy"`
	// Machines names, sorted, the machines whose Slack app the operator approved, which the hub bridges to.
	Machines []string `json:"machines"`
}

// areaUnconfigured says what the machine or the area hub in geom lacks for a relay, empty when it lacks nothing.
func areaUnconfigured(geom Geometry) (string, error) {
	credentials, err := ReadCredentials(geom.TokenPath)
	if err != nil {
		return "", err
	}
	if missing := credentials.Missing(); len(missing) > 0 {
		return fmt.Sprintf("slack: this machine lacks the %s; way forward: run `lym slack login` from a host shell outside every area hub and give both tokens in one run",
			strings.Join(missing, " and the ")), nil
	}
	_, found, err := ReadSetup(geom.SetupPath)
	if err != nil {
		return "", err
	}
	if !found {
		return "slack: the hub's Slack operator is not set; way forward: run `lym area slack-setup --operator <user-id>` from a host shell", nil
	}
	return "", nil
}

// RequireAreaConfigured fails when the machine lacks a token or the area hub in geom names no operator.
// The error names the way forward.
// It runs outside the area.
func RequireAreaConfigured(geom Geometry) error {
	refusal, err := areaUnconfigured(geom)
	if err != nil || refusal == "" {
		return err
	}
	return errors.New(refusal)
}

// ReadAreaStatus reads the status of the relay of the area hub in geom and of the machine's presence.
// It runs outside the area.
func ReadAreaStatus(geom Geometry) (AreaStatus, error) {
	refusal, err := areaUnconfigured(geom)
	if err != nil {
		return AreaStatus{}, err
	}
	presence, err := ReadPresence(geom.PresencePath)
	if err != nil {
		return AreaStatus{}, err
	}
	live, err := RelayLive(geom)
	if err != nil {
		return AreaStatus{}, err
	}
	connected, err := Connected(geom.MachinePaths())
	if err != nil {
		return AreaStatus{}, err
	}
	relayState, found, err := ReadRelayState(geom)
	if err != nil {
		return AreaStatus{}, err
	}
	peers, err := ReadPeers(geom.PeersPath)
	if err != nil {
		return AreaStatus{}, err
	}
	status := firstReadStatus(relayState, found)
	status.Configured, status.Refusal = refusal == "", refusal
	status.Presence, status.Live, status.Connected = presence, live, connected
	status.LastHealthy = relayState.LastSlackOK
	for machine := range peers.Machines {
		status.Machines = append(status.Machines, machine)
	}
	slices.Sort(status.Machines)
	return status, nil
}

// SetAreaPresence stores presence as the machine's with now as its change time, on behalf of the area hub in geom.
// It reports whether the stored value changed.
// It refuses a value that is neither presence, since a process inside the area chose it.
// It runs outside the area.
func SetAreaPresence(geom Geometry, presence Presence, now time.Time) (bool, error) {
	if !presence.valid() {
		return false, fmt.Errorf("slack: %q is no presence; way forward: run `lym slack away` or `lym slack back`", presence)
	}
	return WritePresence(geom.PresencePath, presence, now)
}

// StatusFromArea asks the supervisor of the area this process runs inside for its relay's status.
// Outside every area it asks nothing and reports inside false.
func StatusFromArea() (status AreaStatus, inside bool, err error) {
	if inside, err = insideArea(); err != nil || !inside {
		return AreaStatus{}, inside, err
	}
	answer, err := askAreaSupervisor(areaengine.RelayActionStatus, "")
	if err != nil {
		return AreaStatus{}, true, err
	}
	if err := json.Unmarshal([]byte(answer), &status); err != nil {
		return AreaStatus{}, true, fmt.Errorf("slack: decode the relay status the area's supervisor answered: %w", err)
	}
	return status, true, nil
}

// CurrentPresence returns the machine's presence.
// Inside an area its supervisor answers it, and outside every area it is the one stored at path.
func CurrentPresence(path string) (Presence, error) {
	status, inside, err := StatusFromArea()
	if err != nil || inside {
		return status.Presence, err
	}
	return ReadPresence(path)
}

// SetPresenceThroughArea has the supervisor of the area this process runs inside store presence as the machine's.
// It reports whether the stored value changed.
func SetPresenceThroughArea(presence Presence) (bool, error) {
	answer, err := askAreaSupervisor(areaengine.RelayActionPresence, string(presence))
	if err != nil {
		return false, err
	}
	changed, err := strconv.ParseBool(answer)
	if err != nil {
		return false, fmt.Errorf("slack: decode the presence answer of the area's supervisor: %w", err)
	}
	return changed, nil
}

// insideArea reports whether this process runs inside a closed area.
func insideArea() (bool, error) {
	_, inside, err := areaengine.HostProc().Self()
	if err != nil {
		return false, fmt.Errorf("slack: tell whether this process runs inside an area: %w", err)
	}
	return inside, nil
}

// askAreaSupervisor sends the supervisor of the area this process runs inside one request on its Slack relay.
// It answers the relay status the answer carries.
// A refused request is the error of the supervisor's refusal.
func askAreaSupervisor(action, argument string) (string, error) {
	hubKey, inside, err := areaengine.HostProc().Self()
	if err != nil {
		return "", fmt.Errorf("slack: tell whether this process runs inside an area: %w", err)
	}
	if !inside {
		return "", errors.New("slack: only a process inside an area asks its supervisor for the relay; way forward: run it from a pane of the hub's server")
	}
	userStateDir, err := standalonestate.UserStateDir()
	if err != nil {
		return "", fmt.Errorf("slack: the per-user lym state directory does not resolve: %w; way forward: set HOME to an absolute path", err)
	}
	client, err := areaengine.DialInside(areaengine.StateDir(userStateDir, hubKey))
	if err != nil {
		return "", err
	}
	defer client.Close()
	answer, err := client.Call(areaengine.Request{Verb: areaengine.VerbSlackRelay, Action: action, Argument: argument})
	if err != nil {
		return "", err
	}
	if !answer.OK {
		return "", errors.New(answer.Refusal)
	}
	return answer.RelayStatus, nil
}
