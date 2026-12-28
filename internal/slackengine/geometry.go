// geometry.go declares the Geometry the Slack engine is told and the names of the files it holds.

package slackengine

import (
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// The names of the files the engine holds.
// The token lives in the per-user credential directory.
// The socket lock and the peers record live in the per-user config directory.
// Every hub of the machine shares them.
// The rest live in the hub's Slack directory.
const (
	// TokenFileName is the machine's credential file: the bot token, the app-level token and the app id.
	TokenFileName = lymdirs.SlackTokenFileName
	// SocketLockFileName is the lock on the machine's one Socket Mode connection.
	SocketLockFileName = "slack-socket.lock"
	// AwayFileName is the hub's record of whether the operator is away from each orch.
	AwayFileName = "away.json"
	// ForwardingFileName is the hub's record of whether each orch's slack button is on.
	ForwardingFileName = "forwarding.json"
	// ChannelMapFileName is the hub's record of the Slack channel of each orch.
	ChannelMapFileName = "orch-channels.json"
	// InboxDirName is the name of the directory that holds wake hints for the hub's relay.
	InboxDirName = "inbox"
	// SetupFileName is the hub's operator record.
	SetupFileName = "setup.json"
	// OutboxFileName is the record of the mail the relay has read and not yet finished posting.
	OutboxFileName = "outbox.json"
	// RelayStateFileName is the relay's state record.
	RelayStateFileName = "relay.json"
	// RelayLockFileName is the lock the live relay holds.
	RelayLockFileName = "relay.lock"
	// RelayLogFileName is the relay's log.
	RelayLogFileName = "relay.log"
	// PeersFileName is the machine's record of the machines whose Slack app the operator approved.
	// It sits beside the credentials and is shared by every hub of the machine.
	PeersFileName = "slack-peers.json"
	// BridgeMapFileName is the hub's record of the bridge channel of each pair of orchs.
	BridgeMapFileName = "bridge-channels.json"
	// BridgeNoticesFileName is the hub's record of the bridge notices already sent.
	BridgeNoticesFileName = "bridge-notices.json"
	// BridgePostsFileName is the hub's record of the machine mail the relay has posted to bridge channels.
	BridgePostsFileName = "bridge-posts.json"
	// DeployFileName is the hub's record of the operator's deploys from Slack.
	DeployFileName = "deploy.json"
)

// privateDirMode is the mode of a directory the engine creates, readable by its user alone.
const privateDirMode = 0o700

// MachinePaths are the paths of the machine's own Slack files, which every hub of the machine shares.
type MachinePaths struct {
	// TokenPath is the machine's credential file.
	TokenPath string
	// SocketLockPath is the lock on the machine's one Socket Mode connection.
	SocketLockPath string
	// PeersPath is the machine's record of the approved machines, which every hub of the machine shares.
	PeersPath string
}

// Geometry is every path and fact the engine is told about one hub.
type Geometry struct {
	HubPath string
	// Shortname is the hub's recorded shortname, the prefix of the relay's creel program name.
	Shortname string
	// Machine is this machine's name, which is part of every channel name.
	Machine string
	// Dir is the staging directory on the inbox's filesystem, for hints not yet in the inbox.
	Dir string
	// TokenPath is the machine's bot token file.
	TokenPath string
	// ChannelMapPath is the hub's record of the Slack channel of each orch.
	ChannelMapPath string
	// InboxDir is the directory that holds wake hints for the hub's relay.
	InboxDir string
	// SocketLockPath is the lock on the machine's one Socket Mode connection.
	SocketLockPath string
	// SetupPath is the hub's operator record.
	SetupPath string
	// Away is the hub's record of whether the operator is away from each orch.
	Away AwayRecord
	// PeersPath is the machine's record of the approved machines, which every hub of the machine shares.
	PeersPath string
	// BridgeMapPath is the hub's record of the bridge channel of each pair of orchs.
	BridgeMapPath string
	// BridgeNoticesPath is the hub's record of the bridge notices already sent.
	BridgeNoticesPath string
	// BridgePostsPath is the hub's record of the machine mail the relay has posted to bridge channels.
	BridgePostsPath string
	// DeployPath is the hub's record of the operator's deploys from Slack.
	DeployPath string
	// ForwardingPath is the hub's record of whether each orch's slack button is on.
	ForwardingPath string
	// OutboxPath is the record of the mail the relay has read and not yet finished posting.
	OutboxPath     string
	RelayStatePath string
	// LockPath is the lock the live relay holds.
	LockPath string
	// LogPath is the relay's log.
	LogPath string
	// RunProcDir is the directory of the hub's process owner records.
	RunProcDir string
	// LymExecutable is the path of the running `lym` binary.
	LymExecutable string
}

// MachinePaths returns the paths of the machine's own Slack files that the geometry carries.
func (geom Geometry) MachinePaths() MachinePaths {
	return MachinePaths{TokenPath: geom.TokenPath, SocketLockPath: geom.SocketLockPath, PeersPath: geom.PeersPath}
}

// LiveHubs lists the Slack geometries of the machine's live hubs.
type LiveHubs func() ([]Geometry, error)

// recordLockPath returns the lock path of the record at path: a file in a locks directory beside the record.
func recordLockPath(path string) string {
	return filepath.Join(filepath.Dir(path), lymdirs.LocksDirName, filepath.Base(path)+".lock")
}
