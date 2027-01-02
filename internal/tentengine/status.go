// status.go reads how a hub's camp stands and what waits for the operator's yes, and changes nothing.

package tentengine

import (
	"context"
	"strings"
)

// Status is how the tents of a hub stand on this machine.
type Status struct {
	Camp CampStatus `json:"camp"`
	// Waiting holds what waits for the operator's yes.
	// A login or a command outside the tents is listed once a start or a renewal of the camp has failed for it.
	// It stays listed after the yes until lym next starts a tent or keeps the camp, which reading the status does not.
	// One added to the policy of a running camp is not.
	Waiting []WaitingYes `json:"waiting"`
	// Problems says why a tent could not start now, or what could not be read, each with its way forward.
	// A fault in the policy is listed only while the hub has a camp that runs or has crashed.
	Problems []string `json:"problems"`
}

// CampStatus is how the hub's camp stands.
type CampStatus struct {
	// State is none, running, stopping or crashed, and unknown when it could not be read.
	State string `json:"state"`
	// Tents is how many tents run in the camp, nil when that is unknown.
	Tents *int `json:"tents,omitempty"`
	// Started is when the camp was started, nil when that is unknown.
	Started *string `json:"started,omitempty"`
	// Door is running or crashed, for the process that runs commands outside the tents.
	// It is nil for a camp whose policy lists no such command.
	Door *string `json:"door,omitempty"`
}

// WaitingYes is one thing that waits for the operator's yes.
type WaitingYes struct {
	What string `json:"what"`
	// Run is the command the operator runs, and In the directory to run it in.
	Run string `json:"run"`
	In  string `json:"in"`
	// Asked holds tenter's own words on what is asked for, agents' reasons included.
	// It is empty for a login and for a command outside the tents.
	Asked string `json:"asked,omitempty"`
}

// ReadStatus returns how the tents of the hub stand on this machine.
func ReadStatus(ctx context.Context, geometry Geometry) Status {
	status := Status{Camp: CampStatus{State: "unknown"}, Waiting: []WaitingYes{}, Problems: []string{}}
	problem := func(err error) { status.Problems = append(status.Problems, err.Error()) }
	tenter, err := tenterPath()
	if err != nil {
		problem(err)
		return status
	}
	policy, err := policyDir(geometry)
	if err != nil {
		problem(err)
		return status
	}
	found, state, err := readCamp(ctx, tenter, geometry.HubPath, policy)
	if err != nil {
		problem(err)
		return status
	}
	status.Camp = CampStatus{State: string(state), Tents: found.Tents, Started: found.Started, Door: found.Door}

	// A renewal that needs a yes leaves the old camp running, so the step counts in every state.
	step, err := readYesStep(geometry)
	if err != nil {
		problem(err)
	}
	if step.open() {
		status.Waiting = append(status.Waiting, WaitingYes{What: "a login the tents use, or a command they may have run outside", Run: upCommand(geometry), In: geometry.HubPath})
	}
	if state == campRunning || state == campCrashed {
		if err := checkPolicy(ctx, tenter, geometry, nil); err != nil {
			problem(err)
		}
	}
	if state != campRunning {
		return status
	}
	// With no number and no terminal, this command prints what waits and changes nothing.
	asked, err := readTenter(ctx, tenter, geometry.HubPath, "approve")
	if err != nil {
		problem(err)
	}
	if text := strings.TrimSpace(string(asked)); text != "" {
		status.Waiting = append(status.Waiting, WaitingYes{What: "changes of the policy that agents ask for", Run: "tenter approve", In: geometry.HubPath, Asked: text})
	}
	return status
}
