// hub.go finds the area hub a directory lies in and names the places an area keeps outside its hub.

package areacli

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/githubclient"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/standalonestate"
)

// places are the names and directories of one hub's area that lie outside the hub.
type places struct {
	// hubKey is the key the hub's area is named by.
	hubKey string
	// configDir is the user's lym config directory, which holds the area file and the grant list file.
	configDir string
	// credentialDir is lym's per-user credential directory, which holds the area's token directory.
	credentialDir string
	// userStateDir is the per-user lym state directory.
	userStateDir string
	// stateDir is the area state directory.
	stateDir string
}

// areaFile is the path of the hub's area file.
func (p places) areaFile() string {
	return areaengine.AreaFilePath(p.configDir, p.hubKey)
}

// grantsFile is the path of the hub's grant list file.
func (p places) grantsFile() string {
	return areaengine.GrantsFilePath(p.configDir, p.hubKey)
}

// tokenDir is the area's token directory.
func (p places) tokenDir() string {
	return filepath.Dir(areaengine.TokenFile(p.credentialDir, p.hubKey))
}

// placesOf answers the places of the area of the hub at hubPath, a canonical path.
func placesOf(hubPath string) (places, error) {
	configDir, err := lymConfigDir()
	if err != nil {
		return places{}, err
	}
	credentialDir, err := lymCredentialDir()
	if err != nil {
		return places{}, err
	}
	userStateDir, err := standalonestate.UserStateDir()
	if err != nil {
		return places{}, fmt.Errorf("area: the per-user lym state directory does not resolve: %w; way forward: set HOME or XDG_STATE_HOME to an absolute path", err)
	}
	hubKey := areaengine.HubKey(hubPath)
	return places{hubKey: hubKey, configDir: configDir, credentialDir: credentialDir, userStateDir: userStateDir, stateDir: areaengine.StateDir(userStateDir, hubKey)}, nil
}

// lymCredentialDir answers lym's per-user credential directory, which holds each area's token directory.
// A failed move of an older token file into it is logged, and the directory comes back all the same:
// a token left at the old place is out of the area's reach, and the area's GitHub calls name the token file to write.
func lymCredentialDir() (string, error) {
	dir, err := githubclient.CredentialDir()
	if dir == "" {
		return "", fmt.Errorf("area: %w", err)
	}
	if err != nil {
		logger.Warn("area: a token file an older lym left in lym's config directory did not move to the credential directory", "error", err)
	}
	return dir, nil
}

// lymConfigDir answers the user's lym config directory as an absolute path.
func lymConfigDir() (string, error) {
	dir, ok, err := standalonestate.AbsoluteUserConfigDir()
	if err != nil {
		return "", fmt.Errorf("area: the user's lym config directory does not resolve: %w; way forward: set that variable to an absolute path", err)
	}
	if !ok {
		return "", errors.New("area: the user's lym config directory does not resolve; way forward: set HOME or XDG_CONFIG_HOME")
	}
	return dir, nil
}

// FindAreaHub answers the nearest directory at or above canonicalCwd that is an area hub:
// its area file exists and its area.enabled is on, or a scope of its area holds a process.
// Under a directory with an area file it reads only that switch, following no symbolic link.
// A switch it cannot read counts as on.
// It answers false when no ancestor is an area hub.
func FindAreaHub(canonicalCwd string) (hubPath string, found bool, err error) {
	return findAreaHub(canonicalCwd, "")
}

// findAreaHub answers the nearest area hub at or above canonicalPath, passing over the hub keyed skipKey.
func findAreaHub(canonicalPath, skipKey string) (string, bool, error) {
	configDir, err := lymConfigDir()
	if err != nil {
		return "", false, err
	}
	// One judge for the whole walk reads the processes once, however many ancestors leave the answer open.
	judge := areaengine.HostProc().NewAreaJudge()
	for dir := filepath.Clean(canonicalPath); ; dir = filepath.Dir(dir) {
		isHub, err := judge.IsAreaHub(configDir, dir)
		if err != nil {
			return "", false, err
		}
		if isHub && areaengine.HubKey(dir) != skipKey {
			return dir, true, nil
		}
		if dir == filepath.Dir(dir) {
			return "", false, nil
		}
	}
}

// hubOfWorktree answers the hub of the worktree whose anchored directory is cwd, and refuses any other directory.
func hubOfWorktree(cwd string) (string, error) {
	location, err := lymcwd.Resolve(cwd)
	// The anchor gate's refusal names its own way forward, the anchored directory.
	var gateRefusal *lymcwd.AnchorGateError
	if errors.As(err, &gateRefusal) {
		return "", fmt.Errorf("area: %w", err)
	}
	if err != nil {
		return "", fmt.Errorf("area: %w; way forward: run it from a worktree of the hub", err)
	}
	return location.HubPath, nil
}

// canonicalDir answers dir with its links resolved.
func canonicalDir(dir string) (string, error) {
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", fmt.Errorf("area: the directory %s does not resolve: %w", dir, err)
	}
	return resolved, nil
}

// isWithin reports whether path is dir or lies under dir, comparing whole elements of cleaned paths.
func isWithin(path, dir string) bool {
	relative, err := filepath.Rel(filepath.Clean(dir), filepath.Clean(path))
	if err != nil {
		return false
	}
	return relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}
