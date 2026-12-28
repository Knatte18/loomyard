// slackgeom.go builds the geometry the Slack engine is told for one hub, and the paths of the machine's own Slack files.

package hubgeom

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/githubclient"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/slackengine"
	"github.com/Knatte18/loomyard/internal/standalonestate"
)

// SlackMachine returns the paths of the machine's own Slack files.
// The token file lies in lym's per-user credential directory.
// The socket lock and the peers file lie in the per-user config directory.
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
		PeersPath:      filepath.Join(configDir, slackengine.PeersFileName),
	}, nil
}

// SlackGeometry builds the slackengine.Geometry of the hub at hubPath, a canonical path.
// The shortname is the one the hub's Bolt record holds.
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
		PeersPath:      machinePaths.PeersPath,
		Away: slackengine.AwayRecord{
			Path:  filepath.Join(hubDir, slackengine.AwayFileName),
			Above: func() (map[string]string, error) { return orchsAbove(hubPath, shortname) },
		},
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
		DeployPath:        filepath.Join(hubDir, slackengine.DeployFileName),
	}, nil
}

// OrchAway returns the away record of the hub at hubPath, and the creel name of the orch of the beam slug.
// An empty slug is the hub's own orch.
func OrchAway(hubPath, slug string) (slackengine.AwayRecord, string, error) {
	geometry, err := SlackGeometry(hubPath)
	if err != nil {
		return slackengine.AwayRecord{}, "", err
	}
	orch, err := agentname.Format(geometry.Shortname, slug, agentname.RoleOrch)
	if err != nil {
		return slackengine.AwayRecord{}, "", fmt.Errorf("hubgeom: form the orch name of the beam %q: %w", slug, err)
	}
	return geometry.Away, orch, nil
}

// orchsAbove maps the orch of each beam on this machine to the nearest orch above it, by creel name.
// The hub at hubPath has shortname as its shortname, and its own orch stands above every other.
// The beams follow the board's project links, and a beam the board lacks follows its recorded parents.
// A beam in a loop of either stands right below the hub's own orch.
// A pair whose origin record does not read is logged and left out.
func orchsAbove(hubPath, shortname string) (map[string]string, error) {
	prime, err := PrimeOfHub(hubPath)
	if err != nil {
		return nil, err
	}
	slugs, err := markedBeamSlugs(prime)
	if err != nil {
		return nil, err
	}
	tasks, err := boardengine.ReadTasks(fabriclayout.BoardDir(hubPath))
	if err != nil {
		return nil, fmt.Errorf("hubgeom: read the board for the orchs above each beam's: %w", err)
	}
	projects := make(map[string]string, len(tasks))
	for _, task := range tasks {
		projects[task.Slug] = task.Project
	}
	orchs := make(map[string]string, len(slugs))
	for _, slug := range slugs {
		if orchs[slug], err = agentname.Format(shortname, slug, agentname.RoleOrch); err != nil {
			return nil, fmt.Errorf("hubgeom: form the orch name of the beam %q: %w", slug, err)
		}
	}
	hubOrch, err := agentname.Format(shortname, "", agentname.RoleOrch)
	if err != nil {
		return nil, fmt.Errorf("hubgeom: form the name of the hub's own orch: %w", err)
	}
	above := make(map[string]string, len(orchs))
	for slug, orch := range orchs {
		above[orch] = hubOrch
		links := projects
		if _, onBoard := projects[slug]; !onBoard {
			links = recordedParents(prime, slug)
		}
		if higher := nearestLinkedAmong(orchs, links, slug); higher != "" {
			above[orch] = orchs[higher]
		}
	}
	return above, nil
}

// markedBeamSlugs lists the slugs of the pairs on this machine whose origin record carries the beam mark.
// A pair whose record does not read is logged and left out.
func markedBeamSlugs(prime *lymcwd.Location) ([]string, error) {
	entries, err := fabricengine.List(prime.AnchorPath())
	if err != nil {
		return nil, err
	}
	var slugs []string
	for _, entry := range entries {
		if entry.Main || entry.Prunable {
			continue
		}
		slug := filepath.Base(filepath.Clean(filepath.FromSlash(entry.Path)))
		origin, found, err := fabricengine.ReadOriginFor(prime, slug)
		if err != nil {
			logger.Warn("hubgeom: a pair's origin record does not read, so its orch stands in no order", "slug", slug, "error", err)
			continue
		}
		if found && origin.Beam {
			slugs = append(slugs, slug)
		}
	}
	return slugs, nil
}

// recordedParents maps slug, and each recorded parent above it, to its own parent.
// A parent that does not read is logged and ends the chain.
func recordedParents(prime *lymcwd.Location, slug string) map[string]string {
	parents := map[string]string{}
	for slug != "" {
		if _, seen := parents[slug]; seen {
			break
		}
		parent, err := ParentOf(prime, slug)
		if err != nil {
			logger.Warn("hubgeom: a parent does not read, so the orchs above it are not followed", "slug", slug, "error", err)
			break
		}
		parents[slug] = parent
		slug = parent
	}
	return parents
}

// nearestLinkedAmong returns the nearest entry above slug that is a key of among, empty when there is none.
// links maps each entry to the one above it, and a loop above slug gives the empty string.
func nearestLinkedAmong(among, links map[string]string, slug string) string {
	nearest := ""
	visited := map[string]bool{slug: true}
	for higher := links[slug]; higher != ""; higher = links[higher] {
		if visited[higher] {
			return ""
		}
		visited[higher] = true
		if _, held := among[higher]; held && nearest == "" {
			nearest = higher
		}
	}
	return nearest
}
