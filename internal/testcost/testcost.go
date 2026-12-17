// Package testcost declares the cost line a Go test binary prints once its tests have run, and is its sole parser.
//
// The line reports what the binary's tests cost in terms that do not depend on the machine or its load:
// counts of the costly operations they made and the time they slept.
// It also reports the CPU time of the binary and of the children it waited for.
// That time depends on the machine but little on its load.
// The line is Prefix followed by a Cost encoded as one JSON object.
// The test kit that measures a binary writes it, and the gate's go-json counter reads it back through Parse.
//
// The package imports the standard library only, so the test kit and the gate both import it.
package testcost

import (
	"encoding/json"
	"strings"
)

// Prefix opens the cost line.
const Prefix = "lym test cost: "

// Counts are the costly operations of one test binary's run.
// Each is a count of work, so a rise names why a package got slower.
type Counts struct {
	// Processes counts the processes the binary's tests started that the test kits see:
	// every git process GitCalls counts, and every process a kit starts itself, such as a tmux server or a lym run.
	Processes int `json:"processes"`
	// GitCalls counts the git processes started anywhere in the binary's process tree.
	GitCalls int `json:"git_calls"`
	// TmuxServers counts the tmux servers the test kit started for the binary's tests.
	TmuxServers int `json:"tmux_servers"`
	// SleepSeconds is the time the binary's goroutines spent asleep, summed over goroutines and sampled.
	SleepSeconds float64 `json:"sleep_seconds"`
}

// Cost is what one test binary's run cost: its counts, and the CPU time of the binary and of every child it waited for.
type Cost struct {
	Counts
	UserSeconds   float64 `json:"user_seconds"`
	SystemSeconds float64 `json:"system_seconds"`
}

// CPUSeconds returns the user and system CPU time together.
func (c Cost) CPUSeconds() float64 {
	return c.UserSeconds + c.SystemSeconds
}

// Add returns the sum of c and other, field by field, for a package whose tests ran in more than one binary run.
func (c Cost) Add(other Cost) Cost {
	return Cost{
		Counts: Counts{
			Processes:    c.Processes + other.Processes,
			GitCalls:     c.GitCalls + other.GitCalls,
			TmuxServers:  c.TmuxServers + other.TmuxServers,
			SleepSeconds: c.SleepSeconds + other.SleepSeconds,
		},
		UserSeconds:   c.UserSeconds + other.UserSeconds,
		SystemSeconds: c.SystemSeconds + other.SystemSeconds,
	}
}

// Parse reads the cost line in line, which may carry surrounding whitespace.
// It reports false for a line that is no cost line or whose object does not decode.
func Parse(line string) (Cost, bool) {
	text, found := strings.CutPrefix(strings.TrimSpace(line), Prefix)
	if !found {
		return Cost{}, false
	}
	var cost Cost
	if err := json.Unmarshal([]byte(text), &cost); err != nil {
		return Cost{}, false
	}
	return cost, true
}
