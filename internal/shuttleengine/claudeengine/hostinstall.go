// hostinstall.go tells where Claude Code is installed on the machine and where the user's own setup lies.

package claudeengine

import (
	"os/exec"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// The user's own Claude Code directory under the home directory, and the file in it that lists the plugin marketplaces.
const (
	userConfigDirName       = ".claude"
	pluginsDirName          = "plugins"
	marketplaceListFileName = "known_marketplaces.json"
)

// HostInstall answers Claude Code's installation for the user whose home directory is home.
// Its programs are the launcher found on PATH and the directory the launcher's target lies in.
// It answers none when PATH holds no launcher.
func HostInstall(home string) shuttleengine.HostInstall {
	configHome := filepath.Join(home, userConfigDirName)
	install := shuttleengine.HostInstall{
		ConfigHome:      configHome,
		MarketplaceList: filepath.Join(configHome, pluginsDirName, marketplaceListFileName),
	}
	launcher, err := exec.LookPath(engineName)
	if err != nil {
		return install
	}
	target, err := filepath.EvalSymlinks(launcher)
	if err != nil {
		return install
	}
	install.Programs = []string{launcher, filepath.Dir(target)}
	return install
}
