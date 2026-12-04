// hostinstalls.go gathers every registered engine's installation on the machine.

package shuttleengines

import (
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine/claudeengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine/codexengine"
)

// HostInstalls answers the installation of each engine for the user whose home directory is home.
func HostInstalls(home string) []shuttleengine.HostInstall {
	return []shuttleengine.HostInstall{claudeengine.HostInstall(home), codexengine.HostInstall(home)}
}
