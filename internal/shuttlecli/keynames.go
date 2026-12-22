// keynames.go renders the full names of the shuttle.yaml keys the package's help and messages cite.

package shuttlecli

import (
	"github.com/Knatte18/loomyard/internal/configengine"
)

// engineName returns the full name of the shuttle.yaml key choosing the default engine.
func engineName() string {
	return configengine.KeyName("shuttle", "engine")
}
