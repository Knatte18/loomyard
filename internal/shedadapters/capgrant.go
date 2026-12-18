// capgrant.go defines a review segment's hard-cap grant: the record of its one extra round past its perch's hard cap.
// The grant raises the segment's effective hard cap,
// so the round after the granted one runs in the generation that granted it,
// and every reader of the cap applies it.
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
	// Generation is the review generation the grant was recorded in, 0 when the run directory held no generation record.
	Generation int `yaml:"generation,omitempty"`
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

// GrantedHardCap returns hardCap as the segment's grant raises it, where 0 means no cap and stays 0.
// Without a grant it returns hardCap.
// A grant recorded in this generation raises the cap to one past the later of hardCap and the granted round.
// The round after the granted one then runs even where the granted round was already past hardCap.
// A round reviewing an amendment can be.
// A grant carried from an earlier generation raises hardCap by one.
// Such a grant records a generation other than the run directory's,
// or its escalation digest matches no escalation record this run directory holds at the granted round.
func GrantedHardCap(runDir string, hardCap int) (int, error) {
	grant, found, err := ReadHardCapGrant(runDir)
	if err != nil || !found || hardCap == 0 {
		return hardCap, err
	}
	carried, err := grantFromOtherGeneration(runDir, grant)
	if err != nil {
		return hardCap, err
	}
	if carried {
		return hardCap + 1, nil
	}
	digest, err := escalationDigest(escalationPath(runDir, grant.Round))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return hardCap + 1, nil
	case err != nil:
		return hardCap, err
	case digest != grant.Escalation:
		return hardCap + 1, nil
	}
	return max(hardCap, grant.Round) + 1, nil
}

// grantFromOtherGeneration reports whether grant was recorded in a review generation other than runDir's current one.
// A grant or run directory without a generation reports false, which leaves the escalation digest to decide.
func grantFromOtherGeneration(runDir string, grant HardCapGrant) (bool, error) {
	current, found, err := readGenerationRecord(runDir)
	if err != nil {
		return false, err
	}
	return found && grant.Generation > 0 && current.Number != grant.Generation, nil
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
	generation, generationFound, err := readGenerationRecord(runDir)
	if err != nil {
		return 0, err
	}
	grant := HardCapGrant{Round: round, At: now.UTC(), Escalation: digest}
	if generationFound {
		grant.Generation = generation.Number
	}
	content, err := yaml.Marshal(grant)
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

// grantedHardCap returns hardCap as the segment's grant raises it, for a cap reader that returns no error.
// A grant that does not read raises nothing, after a Warn, so the cap stays where the perch sets it.
func grantedHardCap(runDir string, hardCap int) int {
	granted, err := GrantedHardCap(runDir, hardCap)
	if err != nil {
		logger.Warn("shedadapters: the hard-cap grant is unreadable; reading the perch's hard cap unraised", "runDir", runDir, "cause", err)
	}
	return granted
}
