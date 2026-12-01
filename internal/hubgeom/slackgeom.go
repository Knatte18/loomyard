// slackgeom.go builds the geometry the Slack engine is told for one hub, and the paths of the machine's own Slack files.

package hubgeom

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/githubclient"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/slackengine"
)

// SlackMachine returns the paths of the machine's own Slack files, which lie in the per-user credential directory.
// A machine where that directory does not resolve is an error naming the environment variables that decide it.
func SlackMachine() (slackengine.MachinePaths, error) {
	credentialDir, ok := githubclient.CredentialDir()
	if !ok {
		return slackengine.MachinePaths{}, errors.New("slack: no per-user directory for the machine's Slack files; way forward: set HOME, XDG_CONFIG_HOME or LOCALAPPDATA")
	}
	return slackengine.MachinePaths{
		TokenPath:      filepath.Join(credentialDir, slackengine.TokenFileName),
		SocketLockPath: filepath.Join(credentialDir, slackengine.SocketLockFileName),
		PresencePath:   filepath.Join(credentialDir, slackengine.PresenceFileName),
		PeersPath:      filepath.Join(credentialDir, slackengine.PeersFileName),
	}, nil
}

// SlackGeometry builds the slackengine.Geometry of the hub at hubPath under the shortname its Bolt record holds.
// A hub with no recorded shortname is an error.
// The machine's own files come from SlackMachine, and its errors are returned as they are.
// A machine whose name cannot be read is an error, which is machinename.Name's own.
func SlackGeometry(hubPath string) (slackengine.Geometry, error) {
	creel, err := CreelGeometry(hubPath, "")
	if err != nil {
		return slackengine.Geometry{}, err
	}
	return SlackGeometryOf(hubPath, creel.Shortname)
}

// SlackGeometryOf builds the slackengine.Geometry of the hub at hubPath under shortname.
// The caller took the shortname from a record.
// It reads no Bolt record.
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
	dir := filepath.Join(fabriclayout.HubScratchDir(hubPath), lymdirs.SlackDirName)
	return slackengine.Geometry{
		HubPath:        hubPath,
		Shortname:      shortname,
		Machine:        machine,
		Dir:            dir,
		TokenPath:      machinePaths.TokenPath,
		ChannelMapPath: filepath.Join(dir, slackengine.ChannelMapFileName),
		InboxDir:       filepath.Join(dir, slackengine.InboxDirName),
		SocketLockPath: machinePaths.SocketLockPath,
		SetupPath:      filepath.Join(dir, slackengine.SetupFileName),
		PresencePath:   machinePaths.PresencePath,
		PeersPath:      machinePaths.PeersPath,
		ForwardingPath: filepath.Join(dir, slackengine.ForwardingFileName),
		OutboxPath:     filepath.Join(dir, slackengine.OutboxFileName),
		RelayStatePath: filepath.Join(dir, slackengine.RelayStateFileName),
		LockPath:       filepath.Join(dir, slackengine.RelayLockFileName),
		LogPath:        filepath.Join(dir, slackengine.RelayLogFileName),
		RunProcDir:     fabriclayout.RunProcDir(hubPath),
		LymExecutable:  executable,

		BridgeMapPath:     filepath.Join(dir, slackengine.BridgeMapFileName),
		BridgeNoticesPath: filepath.Join(dir, slackengine.BridgeNoticesFileName),
		BridgePostsPath:   filepath.Join(dir, slackengine.BridgePostsFileName),
	}, nil
}
