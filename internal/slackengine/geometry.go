// geometry.go declares the Geometry the Slack engine is told and the names of the files it holds.

package slackengine

import (
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// The names of the files the engine holds.
// The token lives in lym's per-user credential directory, which no tent may read.
// The socket lock and the presence live in the per-user config directory.
// Every hub of the machine shares them.
// The rest live in the hub's Slack directory.
// A hub that runs in a closed area keeps only the forwarding file and the turn-end files there,
// and its other files in directories of its area state directory.
const (
	// TokenFileName is the machine's credential file: the bot token, the app-level token and the app id.
	TokenFileName = lymdirs.SlackTokenFileName
	// SocketLockFileName is the lock the holder of the machine's one Socket Mode connection holds.
	SocketLockFileName = "slack-socket.lock"
	// PresenceFileName is the machine's presence record.
	PresenceFileName = "slack-presence.json"
	// ForwardingFileName is the hub's record of whether each orch's slack button is on.
	ForwardingFileName = "forwarding.json"
	// ChannelMapFileName is the hub's record of the Slack channel of each orch.
	ChannelMapFileName = "orch-channels.json"
	// InboxDirName is the directory where the socket holder drops a wake hint for the hub's relay.
	InboxDirName = "inbox"
	// SetupFileName is the hub's operator record.
	SetupFileName = "setup.json"
	// OutboxFileName is the record of the mail the relay has read and not yet finished posting.
	OutboxFileName = "outbox.json"
	// TurnEndsDirName is the directory beside the forwarding file that holds the time of each orch strand's last turn end.
	TurnEndsDirName = "turn-ends"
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
)

// privateDirMode is the mode of a directory the engine creates, readable by its user alone.
const privateDirMode = 0o700

// MachinePaths are the paths of the machine's own Slack files, which every hub of the machine shares.
type MachinePaths struct {
	// TokenPath is the machine's credential file.
	TokenPath string
	// SocketLockPath is the lock the holder of the machine's one Socket Mode connection holds.
	SocketLockPath string
	// PresencePath is the machine's presence record.
	PresencePath string
	// PeersPath is the machine's record of the approved machines, which every hub of the machine shares.
	PeersPath string
}

// Geometry is every path and fact the engine is told about one hub.
type Geometry struct {
	// HubPath is the hub's directory.
	HubPath string
	// AreaHub is true for a hub that runs in a closed area, whose agents write what lies under HubPath.
	// The forwarding file is then read with no symbolic link followed, and the relay never writes it.
	AreaHub bool
	// Shortname is the hub's recorded shortname, the prefix of the relay's creel program name.
	Shortname string
	// Machine is this machine's name, which is part of every channel name.
	Machine string
	// Dir is the directory on the inbox's filesystem where a hint is written before it is renamed into the inbox.
	Dir string
	// TokenPath is the machine's bot token file.
	TokenPath string
	// ChannelMapPath is the hub's record of the Slack channel of each orch.
	ChannelMapPath string
	// InboxDir is the directory where the socket holder drops a wake hint for the hub's relay.
	InboxDir string
	// SocketLockPath is the lock the holder of the machine's one Socket Mode connection holds.
	SocketLockPath string
	// SetupPath is the hub's operator record.
	SetupPath string
	// PresencePath is the machine's presence record, which every hub of the machine shares.
	PresencePath string
	// PeersPath is the machine's record of the approved machines, which every hub of the machine shares.
	PeersPath string
	// BridgeMapPath is the hub's record of the bridge channel of each pair of orchs.
	BridgeMapPath string
	// BridgeNoticesPath is the hub's record of the bridge notices already sent.
	BridgeNoticesPath string
	// BridgePostsPath is the hub's record of the machine mail the relay has posted to bridge channels.
	BridgePostsPath string
	// ForwardingPath is the hub's record of whether each orch's slack button is on.
	ForwardingPath string
	// OutboxPath is the record of the mail the relay has read and not yet finished posting.
	OutboxPath string
	// RelayStatePath is the relay's state record.
	RelayStatePath string
	// LockPath is the lock the live relay holds.
	LockPath string
	// LogPath is the relay's log.
	LogPath string
	// RunProcDir is the directory of the hub's process owner records.
	RunProcDir string
	// LymExecutable is the path of the running `lym` binary, which the relay's start re-executes.
	LymExecutable string
}

// MachinePaths returns the paths of the machine's own Slack files that the geometry carries.
func (geom Geometry) MachinePaths() MachinePaths {
	return MachinePaths{TokenPath: geom.TokenPath, SocketLockPath: geom.SocketLockPath, PresencePath: geom.PresencePath, PeersPath: geom.PeersPath}
}

// LiveHubs lists the Slack geometries of the machine's live hubs.
// A failed read is the returned error, which a caller quotes as it is.
type LiveHubs func() ([]Geometry, error)

// recordLockPath returns the lock path of the record at path: a file in a locks directory beside the record.
func recordLockPath(path string) string {
	return filepath.Join(filepath.Dir(path), lymdirs.LocksDirName, filepath.Base(path)+".lock")
}
