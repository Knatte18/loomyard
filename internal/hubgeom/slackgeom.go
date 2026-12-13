// slackgeom.go builds the geometry the Slack engine is told for one hub, and the paths of the machine's own Slack files.

package hubgeom

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/githubclient"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/slackengine"
	"github.com/Knatte18/loomyard/internal/standalonestate"
)

// SlackMachine returns the paths of the machine's own Slack files.
// The token file lies in lym's per-user credential directory, which no tent may read.
// The socket lock, the presence and the peers files lie in the per-user config directory.
// An orch's turn hooks inside a tent read and write the presence there.
// A machine where either directory does not resolve is an error naming the environment variables that decide it.
// A failed move of an older token file into the credential directory is logged, and the paths come back all the same.
func SlackMachine() (slackengine.MachinePaths, error) {
	configDir, ok := standalonestate.UserConfigDir()
	if !ok {
		return slackengine.MachinePaths{}, errors.New("slack: no per-user directory for the machine's Slack files; way forward: set HOME, XDG_CONFIG_HOME or LOCALAPPDATA")
	}
	credentialDir, err := githubclient.CredentialDir()
	if credentialDir == "" {
		return slackengine.MachinePaths{}, fmt.Errorf("slack: %w", err)
	}
	if err != nil {
		logger.Warn("slack: the Slack token file an older lym left in lym's config directory did not move to the credential directory", "error", err)
	}
	return slackengine.MachinePaths{
		TokenPath:      filepath.Join(credentialDir, slackengine.TokenFileName),
		SocketLockPath: filepath.Join(configDir, slackengine.SocketLockFileName),
		PresencePath:   filepath.Join(configDir, slackengine.PresenceFileName),
		PeersPath:      filepath.Join(configDir, slackengine.PeersFileName),
	}, nil
}

// SlackGeometry builds the slackengine.Geometry of the hub at hubPath, a canonical path.
// The shortname is the one the hub's Bolt record holds.
// A hub with no recorded shortname is an error.
// The machine's own files come from SlackMachine, and its errors are returned as they are.
// A machine whose name cannot be read is an error, which is machinename.Name's own.
func SlackGeometry(hubPath string) (slackengine.Geometry, error) {
	// Asked first, so a machine with no per-user directory is refused as that.
	if _, err := SlackMachine(); err != nil {
		return slackengine.Geometry{}, err
	}
	creel, err := CreelGeometry(hubPath, "")
	if err != nil {
		return slackengine.Geometry{}, err
	}
	return SlackGeometryOf(hubPath, creel.Shortname)
}

// SlackGeometryOf builds the slackengine.Geometry of the hub at hubPath, a canonical path, under shortname.
// The caller took the shortname from a record, and no Bolt record is read.
// The machine's own files come from SlackMachine, and its errors are returned as they are.
// A machine whose name cannot be read is an error, which is machinename.Name's own.
func SlackGeometryOf(hubPath, shortname string) (slackengine.Geometry, error) {
	machinePaths, err := SlackMachine()
	if err != nil {
		return slackengine.Geometry{}, err
	}
	executable, err := os.Executable()
	if err != nil {
		return slackengine.Geometry{}, fmt.Errorf("slack: find the running lym binary: %w", err)
	}
	machine, err := machinename.Name()
	if err != nil {
		return slackengine.Geometry{}, err
	}
	hubDir := filepath.Join(fabriclayout.HubScratchDir(hubPath), lymdirs.SlackDirName)
	return slackengine.Geometry{
		HubPath:        hubPath,
		Shortname:      shortname,
		Machine:        machine,
		Dir:            hubDir,
		TokenPath:      machinePaths.TokenPath,
		ChannelMapPath: filepath.Join(hubDir, slackengine.ChannelMapFileName),
		InboxDir:       filepath.Join(hubDir, slackengine.InboxDirName),
		SocketLockPath: machinePaths.SocketLockPath,
		SetupPath:      filepath.Join(hubDir, slackengine.SetupFileName),
		PresencePath:   machinePaths.PresencePath,
		PeersPath:      machinePaths.PeersPath,
		ForwardingPath: filepath.Join(hubDir, slackengine.ForwardingFileName),
		OutboxPath:     filepath.Join(hubDir, slackengine.OutboxFileName),
		RelayStatePath: filepath.Join(hubDir, slackengine.RelayStateFileName),
		LockPath:       filepath.Join(hubDir, slackengine.RelayLockFileName),
		LogPath:        filepath.Join(hubDir, slackengine.RelayLogFileName),
		RunProcDir:     fabriclayout.RunProcDir(hubPath),
		LymExecutable:  executable,

		BridgeMapPath:     filepath.Join(hubDir, slackengine.BridgeMapFileName),
		BridgeNoticesPath: filepath.Join(hubDir, slackengine.BridgeNoticesFileName),
		BridgePostsPath:   filepath.Join(hubDir, slackengine.BridgePostsFileName),
	}, nil
}
