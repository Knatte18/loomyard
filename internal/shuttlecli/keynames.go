// keynames.go renders the full names of the shuttle.yaml keys the package's help and messages cite.

package shuttlecli

import (
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// engineName returns the full name of the shuttle.yaml key choosing the default engine.
func engineName() string {
	return configengine.KeyName("shuttle", "engine")
}

// tentingName returns the full name of the shuttle.yaml key that switches tenting on and off.
func tentingName() string {
	return configengine.KeyName(shuttleengine.ConfigSpec().Name, shuttleengine.TentingKey)
}
