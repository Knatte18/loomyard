// keynames.go renders the full names of shuttle.yaml keys for help and message text.

package shuttlecli

import (
	"github.com/Knatte18/loomyard/internal/configengine"
)

// engineName returns the full name of the shuttle.yaml key choosing the default engine.
func engineName() string {
	return configengine.KeyName("shuttle", "engine")
}
