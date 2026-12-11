// slackgeom.go builds the geometry the Slack engine is told for one hub, and the paths of the machine's own Slack files.

package hubgeom

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/githubclient"
	"github.com/Knatte18/loomyard/internal/hubregistry"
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
// For a hub that runs in a closed area it is the one its area-registry entry holds.
// A hub with no recorded shortname is an error.
// The machine's own files come from SlackMachine, and its errors are returned as they are.
// A machine whose name cannot be read is an error, which is machinename.Name's own.
func SlackGeometry(hubPath string) (slackengine.Geometry, error) {
	// Asked first, so a machine with no per-user directory is refused as that.
	if _, err := SlackMachine(); err != nil {
		return slackengine.Geometry{}, err
	}
	inside, outside, err := areaStanding(areaengine.HostProc().NewAreaJudge(), hubPath)
	if err != nil {
		return slackengine.Geometry{}, err
	}
	if inside || outside {
		shortname, err := areaShortname(hubPath)
		if err != nil {
			return slackengine.Geometry{}, err
		}
		return slackGeometry(hubPath, shortname, true)
	}
	creel, err := CreelGeometry(hubPath, "")
	if err != nil {
		return slackengine.Geometry{}, err
	}
	return slackGeometry(hubPath, creel.Shortname, false)
}

// SlackGeometryOf builds the slackengine.Geometry of the hub at hubPath, a canonical path, under shortname.
// The caller took the shortname from a record.
// It reads no Bolt record.
// The machine's own files come from SlackMachine, and its errors are returned as they are.
// A machine whose name cannot be read is an error, which is machinename.Name's own.
// It fails when it cannot tell whether the hub runs in a closed area, which judge settles.
// A caller that builds several hubs' geometries at one moment passes them all one judge, so the processes are read once.
func SlackGeometryOf(judge *areaengine.AreaJudge, hubPath, shortname string) (slackengine.Geometry, error) {
	inside, outside, err := areaStanding(judge, hubPath)
	if err != nil {
		return slackengine.Geometry{}, err
	}
	return slackGeometry(hubPath, shortname, inside || outside)
}

// areaShortname answers the shortname the area-registry entry of the area hub at hubPath holds.
func areaShortname(hubPath string) (string, error) {
	userStateDir, err := standalonestate.UserStateDir()
	if err != nil {
		return "", fmt.Errorf("slack: find the directory of the records of hubs: %w", err)
	}
	records, err := hubregistry.Open(userStateDir)
	if err != nil {
		return "", fmt.Errorf("slack: %w", err)
	}
	entry, found, err := records.Find(hubPath)
	if err != nil {
		return "", fmt.Errorf("slack: read the records of hubs: %w", err)
	}
	if !found || !entry.Area {
		return "", fmt.Errorf("slack: the hub at %s runs in an area, and the area registry lists no shortname for it; way forward: run `lym area start` from a host shell", hubPath)
	}
	return entry.Shortname, nil
}

// slackGeometry builds the geometry of the hub at hubPath under shortname, whose area standing is areaHub.
func slackGeometry(hubPath, shortname string, areaHub bool) (slackengine.Geometry, error) {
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
	// setupDir holds the setup file and the maps, and relayDir the relay's own files.
	setupDir, relayDir := hubDir, hubDir
	if areaHub {
		userStateDir, err := standalonestate.UserStateDir()
		if err != nil {
			return slackengine.Geometry{}, fmt.Errorf("slack: find the area state directory: %w", err)
		}
		stateDir := areaengine.StateDir(userStateDir, areaengine.HubKey(hubPath))
		setupDir = filepath.Join(stateDir, lymdirs.SlackDirName)
		relayDir = filepath.Join(stateDir, lymdirs.SlackRelayDirName)
	}
	return slackengine.Geometry{
		HubPath:        hubPath,
		AreaHub:        areaHub,
		Shortname:      shortname,
		Machine:        machine,
		Dir:            relayDir,
		TokenPath:      machinePaths.TokenPath,
		ChannelMapPath: filepath.Join(setupDir, slackengine.ChannelMapFileName),
		InboxDir:       filepath.Join(relayDir, slackengine.InboxDirName),
		SocketLockPath: machinePaths.SocketLockPath,
		SetupPath:      filepath.Join(setupDir, slackengine.SetupFileName),
		PresencePath:   machinePaths.PresencePath,
		PeersPath:      machinePaths.PeersPath,
		ForwardingPath: filepath.Join(hubDir, slackengine.ForwardingFileName),
		OutboxPath:     filepath.Join(relayDir, slackengine.OutboxFileName),
		RelayStatePath: filepath.Join(relayDir, slackengine.RelayStateFileName),
		LockPath:       filepath.Join(relayDir, slackengine.RelayLockFileName),
		LogPath:        filepath.Join(relayDir, slackengine.RelayLogFileName),
		RunProcDir:     fabriclayout.RunProcDir(hubPath),
		LymExecutable:  executable,

		BridgeMapPath:     filepath.Join(setupDir, slackengine.BridgeMapFileName),
		BridgeNoticesPath: filepath.Join(relayDir, slackengine.BridgeNoticesFileName),
		BridgePostsPath:   filepath.Join(relayDir, slackengine.BridgePostsFileName),
	}, nil
}
