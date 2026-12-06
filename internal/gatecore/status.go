// status.go shapes the JSON objects `lym gate status` prints from the slot holders and wait records it read.

package gatecore

import "time"

// StatusHolder is one held gate slot as the pool records it.
type StatusHolder struct {
	Slot     int
	Worktree string
	Site     string
	Tier     string
	PID      int
	Started  time.Time
}

// StatusWait is one wait record of a run that waits for slots.
type StatusWait struct {
	// Host is the machine of a run queued on another machine; empty for a run on this one.
	Host    string
	Site    string
	PID     int
	Started time.Time
}

// StatusHeld returns the JSON objects of the held slots, each on the machine named machine.
func StatusHeld(holders []StatusHolder, machine string) []map[string]any {
	held := make([]map[string]any, len(holders))
	for i, holder := range holders {
		held[i] = map[string]any{
			"slot":     holder.Slot,
			"host":     machine,
			"worktree": holder.Worktree,
			"site":     holder.Site,
			"tier":     holder.Tier,
			"pid":      holder.PID,
			"started":  holder.Started.Format(time.RFC3339),
		}
	}
	return held
}

// StatusWaits returns the JSON objects of the wait records.
// A record with no host is a run on the machine named machine.
func StatusWaits(waits []StatusWait, machine string) []map[string]any {
	objects := make([]map[string]any, len(waits))
	for i, wait := range waits {
		host := wait.Host
		if host == "" {
			host = machine
		}
		objects[i] = map[string]any{
			"host":    host,
			"site":    wait.Site,
			"pid":     wait.PID,
			"started": wait.Started.Format(time.RFC3339),
		}
	}
	return objects
}

// StatusOutsideHub returns the envelope of a call from a directory no hub contains, whose tiers run unslotted.
func StatusOutsideHub() map[string]any {
	return map[string]any{
		"in_hub":  false,
		"held":    []map[string]any{},
		"message": "gate status: no hub contains this directory, so its tiers run unslotted",
	}
}

// StatusInHub returns the envelope of a call from inside a hub.
// farm is the farm listener's object, which the caller reads.
func StatusInHub(slots int, draining bool, held, waits []map[string]any, farm any) map[string]any {
	return map[string]any{"in_hub": true, "slots": slots, "draining": draining, "held": held, "waits": waits, "farm": farm}
}
