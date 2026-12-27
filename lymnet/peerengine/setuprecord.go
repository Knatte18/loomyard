// setuprecord.go reads the records the root steps leave.

package peerengine

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Knatte18/lymnet/netdirs"
)

const (
	// PeerSetupRevision is the revision the peer setup script carries.
	// It rises only when the script itself changes, never for a link, a block, a keep-off or a role.
	PeerSetupRevision = 5
	// WindowsSetupRevision is the revision the Windows script carries.
	// It rises only when the script changes so that a machine it has set up must run it again.
	// It never rises for a link, a block, a keep-off or a role.
	WindowsSetupRevision = 12
	// statusFeedRevision is the Windows script revision at which the script first sets up the status feed.
	statusFeedRevision = 4
)

// SetupRecord is what one root step recorded of its last run.
type SetupRecord struct {
	// Revision is the revision of the script that ran.
	Revision int `json:"revision"`
	// Port is the SSH port the script set.
	Port string `json:"port"`
	// RAMRootMB is the size in MB of the RAM root the Windows script mounted, 0 in the peer setup script's record.
	RAMRootMB int64 `json:"ram_root_mb,omitempty"`
	// ReleaseKey is the release key, in standard base64, that the peer setup script wrote into the farm user's login.
	// It is empty when the script carried none, and in the Windows script's record.
	ReleaseKey string `json:"release_key,omitempty"`
	// Farm says the Windows script readied the machine as a farm.
	// It is false in a record of the script that sets up the feed task alone, and in the peer setup script's record.
	Farm bool `json:"farm,omitempty"`
}

// SetupRecords holds the records of the two root steps.
// A record is nil when its file does not exist, which is the machine whose root step never ran.
type SetupRecords struct {
	// Peer is the peer setup script's record.
	Peer *SetupRecord
	// Windows is the Windows host script's record.
	Windows *SetupRecord
}

// FeedsStatus reports whether the Windows script on record set up the feed of the host's tailnet status.
func (s SetupRecords) FeedsStatus() bool {
	return s.Windows != nil && s.Windows.Revision >= statusFeedRevision
}

// ReadSetupRecords reads the root steps' records under dirs.SetupRecordDir.
// A missing file reads as a nil record, and so does every record while SetupRecordDir is empty.
func ReadSetupRecords(dirs Dirs) (SetupRecords, error) {
	if dirs.SetupRecordDir == "" {
		return SetupRecords{}, nil
	}
	peer, err := readSetupRecord(filepath.Join(dirs.SetupRecordDir, netdirs.PeerSetupRecordName))
	if err != nil {
		return SetupRecords{}, err
	}
	windows, err := readSetupRecord(filepath.Join(dirs.SetupRecordDir, netdirs.WindowsSetupRecordName))
	if err != nil {
		return SetupRecords{}, err
	}
	return SetupRecords{Peer: peer, Windows: windows}, nil
}

// readSetupRecord reads one record file, and returns nil with no error when the file does not exist.
func readSetupRecord(file string) (*SetupRecord, error) {
	content, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read setup record: %w", err)
	}
	var record SetupRecord
	if err := json.Unmarshal(content, &record); err != nil {
		return nil, fmt.Errorf("parse setup record %s: %w", file, err)
	}
	return &record, nil
}
