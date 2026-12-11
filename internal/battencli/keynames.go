// keynames.go renders the full names of the config keys the package's texts cite.

package battencli

import (
	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
)

// maxRunsName returns the full name of the beam key bounding the runs a dobby drives at once.
func maxRunsName() string {
	return configengine.KeyName(beamsetting.Module, "max_runs")
}

// hubMaxRunsName returns the full name of the beam key bounding the runs every dobby of the hub drives at once.
func hubMaxRunsName() string {
	return configengine.KeyName(beamsetting.Module, dobbyengine.HubMaxRunsKey)
}

// battenKeyName returns the full name of the batten.yaml key at path.
func battenKeyName(path string) string {
	return configengine.KeyName("batten", path)
}

// frictionModelName returns the full name of the loom key whose set value turns the friction reflection on.
func frictionModelName() string {
	return configengine.KeyName("loom", "friction.model")
}

// childDriverFallback names, for a text, the settings a child run's driver comes from when no flag sets it.
func childDriverFallback() string {
	return "the child recipe's driver_kind, then " + configengine.KeyName("shed", "driver_kind")
}
