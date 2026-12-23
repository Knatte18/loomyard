// setuprecord.go reads the records the root steps leave and decides from them which parked ports a boot has freed.

package peerengine

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/lymnet/netdirs"
)

const (
	// PeerSetupRevision is the revision the peer setup script carries.
	// It rises only when the script itself changes, never for a link, a block, a keep-off or a role.
	PeerSetupRevision = 3
	// WindowsSetupRevision is the revision the Windows script carries.
	// It rises only when the script itself changes, never for a link, a block, a keep-off or a role.
	WindowsSetupRevision = 4
	// statusFeedRevision is the Windows script revision at which the script first registers the status feed.
	statusFeedRevision = 4
	// KeysDropInRevision is the peer setup script revision at which the script first writes the keys-command drop-in.
	// From it on, sshd no longer reads the key lines an earlier script wrote.
	// A boot after that ends every connection of a revoked key.
	KeysDropInRevision = 1
)

// SetupRecord is what one root step recorded of its last run.
type SetupRecord struct {
	// Revision is the revision of the script that ran.
	Revision int `json:"revision"`
	// Boot is the boot id of the boot the script ran in, empty when the script could not read it.
	Boot string `json:"boot"`
	// Port is the SSH port the script set.
	Port string `json:"port"`
	// RAMRootMB is the size in MB of the RAM root the Windows script mounted, 0 in the peer setup script's record.
	RAMRootMB int64 `json:"ram_root_mb,omitempty"`
	// ReleaseKey is the release key, in standard base64, that the peer setup script wrote into the farm user's login.
	// It is empty when the script carried none, and in the Windows script's record.
	ReleaseKey string `json:"release_key,omitempty"`
	// Farm says the Windows script readied the machine as a farm.
	// It is false in a record of the script that only feeds the tailnet status, and in the peer setup script's record.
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

// FeedsStatus reports whether the Windows script on record registered the feed of the host's tailnet status.
func (s SetupRecords) FeedsStatus() bool {
	return s.Windows != nil && s.Windows.Revision >= statusFeedRevision
}

// ReadSetupRecords reads the root steps' records under dirs.SetupRecordDir.
// A missing file reads as a nil record, and so does every record while SetupRecordDir is empty.
// An unreadable or malformed file is an error.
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

// readBoot returns the id of the current boot, and false when it is unknown.
func readBoot(dirs Dirs) (string, bool) {
	if dirs.BootIDFile == "" {
		return "", false
	}
	content, err := os.ReadFile(dirs.BootIDFile)
	if err != nil {
		return "", false
	}
	boot := strings.TrimSpace(string(content))
	return boot, boot != ""
}

// parkFreed reports whether a boot has freed the ports of a revoked entry.
// The peer setup script must have reached KeysDropInRevision, so a boot ends every connection of the revoked key,
// and the current boot must differ from the boot the script last ran in and from the boot the entry was made in.
// An entry with no boot, which an earlier build wrote, needs only the first difference.
func parkFreed(entry RevokedPeer, setup SetupRecords, boot string) bool {
	if setup.Peer == nil || setup.Peer.Revision < KeysDropInRevision || boot == "" || boot == setup.Peer.Boot {
		return false
	}
	return entry.Boot == "" || boot != entry.Boot
}

// dropFreedParks returns record without the revoked entries a boot has freed.
// Unreadable setup records or an unknown boot free nothing.
func dropFreedParks(dirs Dirs, record Record) Record {
	if len(record.Revoked) == 0 {
		return record
	}
	setup, err := ReadSetupRecords(dirs)
	if err != nil {
		return record
	}
	boot, _ := readBoot(dirs)
	var kept []RevokedPeer
	for _, entry := range record.Revoked {
		if !parkFreed(entry, setup, boot) {
			kept = append(kept, entry)
		}
	}
	record.Revoked = kept
	return record
}

// parkedWayForward returns the steps that free parked ports, as the refusal of a port that no longer fits words them.
func parkedWayForward(setup SetupRecords) string {
	if setup.Peer == nil || setup.Peer.Revision < KeysDropInRevision {
		return "run `lym peer start` and the root step it prints, then reboot the farm machine, " +
			"since only a boot after that root step frees a dropped peer's ports"
	}
	return "reboot the farm machine, or on the Windows host of a WSL farm run `wsl --shutdown` and then " +
		"`schtasks /run /tn \"" + FarmLogonTask + "\"`, which starts the farm again, " +
		"since only a boot frees a dropped peer's ports"
}
