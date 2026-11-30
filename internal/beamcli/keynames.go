// keynames.go renders the full names of the beam.yaml keys the package's texts cite.

package beamcli

import (
	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
)

// pullRequestName returns the full name of the beam key that decides how a landing goes.
func pullRequestName() string {
	return configengine.KeyName(beamsetting.Module, beamsetting.PullRequestKey)
}

// autonomyName returns the full name of the beam key that decides how far the orch settles a run's halts.
func autonomyName() string {
	return configengine.KeyName(beamsetting.Module, beamsetting.AutonomyKey)
}

// maxRunsName returns the full name of the beam key bounding the runs a dobby drives at once.
func maxRunsName() string {
	return configengine.KeyName(beamsetting.Module, "max_runs")
}

// hubMaxRunsName returns the full name of the beam key bounding the runs every dobby of the hub drives at once.
func hubMaxRunsName() string {
	return configengine.KeyName(beamsetting.Module, dobbyengine.HubMaxRunsKey)
}
