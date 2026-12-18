// farmlacking.go keeps the hub's lacking-package notice:
// the packages its farm machine lacked at the last pairing that reached it.
// A gate call that may send tier runs to the farm warns from it, so a background pairing's notice reaches the operator.

package gatecli

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/state"
)

// farmLackingNotice records which of the hub's packages its farm machine lacked when a pairing last asked it.
// A notice with no packages says the farm machine held them all.
type farmLackingNotice struct {
	// SSH is the farm machine's SSH destination.
	SSH string `json:"ssh"`
	// Packages are the lacking packages, in the order the hub names them.
	Packages []string `json:"packages"`
}

// farmLackingPath returns the path of the lacking-package notice in the farm directory of the hub of location.
func farmLackingPath(location *lymcwd.Location) string {
	return filepath.Join(filepath.Dir(farmPaths(location).Lock), lymdirs.FarmLackingName)
}

// recordFarmLacking writes notice to the lacking-package notice at path.
// A notice with no packages clears the warning a gate call prints.
func recordFarmLacking(path string, notice farmLackingNotice) error {
	return state.WriteJSON(path, path+".lock", notice)
}

// farmLackingWarning returns the line a gate call prints while the notice at path names a lacking package.
// The notice counts only when it is of the farm machine at currentSSH, the SSH destination the hub is paired with now.
// The line names the packages, the farm machine and the steps that get them installed there.
// It returns "" when no notice names one, and when the notice is of another farm machine.
// It also returns "" for a notice that cannot be read, which is only a cache.
func farmLackingWarning(path, currentSSH string) string {
	notice, _, err := state.ReadJSON[farmLackingNotice](path, path+".lock")
	if err != nil {
		logger.Debug("gate test: the farm's lacking-package notice cannot be read, so no warning is printed", "path", path, "err", err)
		return ""
	}
	if len(notice.Packages) == 0 || notice.SSH != currentSSH {
		return ""
	}
	return fmt.Sprintf("gate test: the farm machine at %s lacks %s, which this hub's runs need; "+
		"way forward: %s; then run `lym gate farm pair`, which clears this warning",
		notice.SSH, strings.Join(notice.Packages, ", "), farmInstallCommand())
}

// farmInstallCommand returns the way forward that gets a hub's lacking packages installed on a farm machine.
func farmInstallCommand() string {
	return "run `lym peer start` on the farm machine, which prints the peer setup script that installs them; " +
		"for a package a hub added after that machine approved it, first approve that hub again there, which records the package: " +
		"`lym peer approve <hub machine>` once discovery has recorded the hub machine's new offer, or, where no discovery runs, " +
		"`lym peer approve <hub machine> --offer <token> --hubs <every accepted origin> --slots <n>` " +
		"with the token of `lym peer offer <farm machine>` run afresh on the hub machine; " +
		"--hubs names every origin already accepted, since the approval replaces the hubs with those given"
}
