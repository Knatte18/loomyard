// hostinstall.go tells where Codex is installed on the machine and where the user's own setup lies.

package codexengine

import (
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// The user's own Codex directory under the home directory, the launcher's link there,
// and the name of the directory that holds the installed releases.
const (
	userConfigDirName = ".codex"
	launcherLinkPath  = ".local/bin/codex"
	releasesDirName   = "releases"
)

// HostInstall answers Codex's installation for the user whose home directory is home.
// Its programs are the launcher's link and the releases directory the link's target lies in.
// It answers none when the link does not resolve.
// The user's own Codex directory is never among them, since it holds the login.
func HostInstall(home string) shuttleengine.HostInstall {
	install := shuttleengine.HostInstall{ConfigHome: filepath.Join(home, userConfigDirName)}
	link := filepath.Join(home, filepath.FromSlash(launcherLinkPath))
	target, err := filepath.EvalSymlinks(link)
	if err != nil {
		return install
	}
	install.Programs = []string{link}
	releases := releasesDirOf(target)
	// A target directly in the setup directory, or above it, would grant the login with the directory.
	relative, err := filepath.Rel(releases, install.ConfigHome)
	if err == nil && (relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator))) {
		install.Programs = append(install.Programs, releases)
		return install
	}
	install.Programs = append(install.Programs, target)
	return install
}

// releasesDirOf answers the nearest ancestor of target named as the releases directory, else target's own directory.
func releasesDirOf(target string) string {
	for dir := filepath.Dir(target); dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		if filepath.Base(dir) == releasesDirName {
			return dir
		}
	}
	return filepath.Dir(target)
}
