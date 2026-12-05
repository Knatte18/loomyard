// capgrant.go defines a review segment's hard-cap grant: the record of its one extra round past its perch's hard cap.
// The grant raises the segment's effective hard cap by one, and every reader of the cap adds it.
// The record lives in the segment's run directory and is carried into each new generation,
// so a segment holds at most one grant per run.

package shedadapters

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/logger"
)

// hardCapGrantFile is the name of a segment's grant record in its run directory.
const hardCapGrantFile = "hard-cap-grant.yaml"

// ErrHardCapGranted reports that the segment already holds its one extra round past the hard cap.
var ErrHardCapGranted = errors.New("shedadapters: the segment's extra round past its hard cap is already granted")

// HardCapGrant is a review segment's grant of one extra round past its perch's hard cap.
type HardCapGrant struct {
	// Round is the escalated round the grant was recorded at, the round the extra round follows.
	Round int `yaml:"round"`
	// At is when the grant was recorded, in UTC.
	At time.Time `yaml:"at"`
	// Escalation is the hex SHA-256 of the escalation record the grant was recorded over.
	// A later generation's escalation at the same round number differs, which tells a carried grant from a fresh one.
	Escalation string `yaml:"escalation"`
}

// escalationDigest returns the hex SHA-256 of the escalation record at path.
func escalationDigest(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("shedadapters: read escalation %s: %w", path, err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

// hardCapGrantPath returns the grant record's path in runDir.
func hardCapGrantPath(runDir string) string {
	return filepath.Join(runDir, hardCapGrantFile)
}

// ReadHardCapGrant reads the grant of the segment whose run directory is runDir; found is false when it holds none.
// A record that does not parse, or names no positive round, is an error naming its path.
func ReadHardCapGrant(runDir string) (grant HardCapGrant, found bool, err error) {
	path := hardCapGrantPath(runDir)
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return HardCapGrant{}, false, nil
	}
	if err != nil {
		return HardCapGrant{}, false, fmt.Errorf("shedadapters: read hard-cap grant %s: %w", path, err)
	}
	if err := yaml.Unmarshal(raw, &grant); err != nil {
		return HardCapGrant{}, false, fmt.Errorf("shedadapters: hard-cap grant %s is not valid YAML: %w", path, err)
	}
	if grant.Round < 1 {
		return HardCapGrant{}, false, fmt.Errorf("shedadapters: hard-cap grant %s names round %d; want a positive round", path, grant.Round)
	}
	return grant, true, nil
}

// GrantedRounds returns how many rounds the segment's grant adds to its perch's hard cap: 1 with a grant, 0 without.
func GrantedRounds(runDir string) (int, error) {
	_, found, err := ReadHardCapGrant(runDir)
	if err != nil || !found {
		return 0, err
	}
	return 1, nil
}

// RecordHardCapGrant records the segment's grant at the run directory's latest round, stamped now.
// It returns that round.
// It returns ErrNotEscalated unless that round is escalated and awaits a circling decision.
// It returns ErrHardCapGranted when the segment already holds a grant, which is left untouched.
func RecordHardCapGrant(runDir string, now time.Time) (int, error) {
	round, _, _, pending, err := pendingEscalation(runDir)
	if err != nil {
		return 0, err
	}
	if !pending {
		return 0, ErrNotEscalated
	}
	digest, err := escalationDigest(escalationPath(runDir, round))
	if err != nil {
		return 0, err
	}
	content, err := yaml.Marshal(HardCapGrant{Round: round, At: now.UTC(), Escalation: digest})
	if err != nil {
		return 0, fmt.Errorf("shedadapters: render hard-cap grant: %w", err)
	}
	path := hardCapGrantPath(runDir)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return 0, ErrHardCapGranted
	}
	if err != nil {
		return 0, fmt.Errorf("shedadapters: create hard-cap grant %s: %w", path, err)
	}
	_, err = f.Write(content)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		// A partial record fails every later read of the segment, so a failed write leaves no file and a retry can grant.
		_ = os.Remove(path)
		return 0, fmt.Errorf("shedadapters: write hard-cap grant %s: %w", path, err)
	}
	return round, nil
}

// grantedRounds returns the rounds the segment's grant adds to its hard cap, for a cap reader that returns no error.
// A grant that does not read adds none, after a Warn, so the cap stays where the perch sets it.
func grantedRounds(runDir string) int {
	granted, err := GrantedRounds(runDir)
	if err != nil {
		logger.Warn("shedadapters: the hard-cap grant is unreadable; reading the perch's hard cap unraised", "runDir", runDir, "cause", err)
	}
	return granted
}
