// fingerprint.go computes the plan-identity hash a run records at first init, for the crash/resume guard on a stale plan.
// It also re-baselines the hash after the run's own plan rewrites.

package runplan

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Knatte18/loomyard/internal/planparser"
)

// PlanOverviewFile is the plan's overview file, which carries the integration verify.
// Once a batch has begun, only its Card Index may change.
const PlanOverviewFile = "00-overview.md"

// Fingerprint returns the hex SHA-256 digest over the name and contents of each plan file in planDir.
// It does not restamp the state, so a plan rewritten after the call leaves the recorded fingerprint stale.
func Fingerprint(planDir string) (string, error) {
	names, err := planFileNames(planDir)
	if err != nil {
		return "", err
	}

	h := sha256.New()
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(planDir, name))
		if err != nil {
			return "", fmt.Errorf("runplan: fingerprint %s: read %s: %w", planDir, name, err)
		}
		// Trailing NUL separates name and contents to prevent concatenation collisions.
		h.Write([]byte(name))
		h.Write([]byte{0})
		h.Write(data)
		h.Write([]byte{0})
	}

	return hex.EncodeToString(h.Sum(nil)), nil
}

// planFileNames lists the ".md" files in planDir that are plan content, sorted.
// The pipeline's own records are left out: the amendment log, the lens review, and the lens reports saved beside it.
// They record changes to the plan rather than plan content.
// Including them would make the run's own drift repair invalidate the plan it had just repaired.
func planFileNames(planDir string) ([]string, error) {
	entries, err := os.ReadDir(planDir)
	if err != nil {
		return nil, fmt.Errorf("runplan: plan files %s: %w", planDir, err)
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") || e.Name() == planparser.AmendmentsFileName || e.Name() == planparser.LensReviewFileName || planparser.IsLensReportFileName(e.Name()) {
			continue
		}
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names, nil
}

// PlanFileHashes returns the hex SHA-256 of each plan file in planDir, keyed by file name.
func PlanFileHashes(planDir string) (map[string]string, error) {
	names, err := planFileNames(planDir)
	if err != nil {
		return nil, err
	}
	hashes := make(map[string]string, len(names))
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(planDir, name))
		if err != nil {
			return nil, fmt.Errorf("runplan: plan file hashes %s: read %s: %w", planDir, name, err)
		}
		sum := sha256.Sum256(data)
		hashes[name] = hex.EncodeToString(sum[:])
	}
	return hashes, nil
}

// OverviewFrameHash returns the hex SHA-256 of planDir's overview with its Card Index section cut out.
// It is the frame hash a run's state records.
// A plan directory without an overview has no frame and hashes to "".
func OverviewFrameHash(planDir string) (string, error) {
	data, err := os.ReadFile(filepath.Join(planDir, PlanOverviewFile))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("runplan: overview frame hash %s: read %s: %w", planDir, PlanOverviewFile, err)
	}
	frame, err := planparser.OverviewWithoutCardIndex(data)
	if err != nil {
		return "", fmt.Errorf("runplan: overview frame hash %s: %w", planDir, err)
	}
	sum := sha256.Sum256(frame)
	return hex.EncodeToString(sum[:]), nil
}

// RestampFingerprint re-baselines planDir's fingerprint into st.PlanFingerprint.
// It sets st.PlanFileHashes to the per-file hashes of planDir too,
// and st.PlanOverviewFrameHash to the overview frame hash.
//
// Call it after any pass that may have rewritten the plan on disk:
// without the re-baseline, the run's own rewrite would read as an outside edit from then on.
// An edit that lands between this call and the next dispatch is still caught.
//
// It moves each begun batch's recorded CardHashes entry along with the rewrite,
// so a card that the run's own rewrite changed is not later refused as an operator edit.
// The move is bounded: only a card whose recorded hash equals the pre-rewrite PlanFileHashes entry for its file moves.
// Run a foreign-edit check first, so an edit already on disk is refused rather than adopted;
// an edit that lands between that check and this restamp is adopted with the rewrite.
func RestampFingerprint(st *State, planDir string) error {
	before := st.PlanFileHashes
	if err := RestampBaseline(st, planDir); err != nil {
		return err
	}
	moveBegunCardHashes(st, before, st.PlanFileHashes)
	return nil
}

// RestampBaseline records planDir's fingerprint, per-file hashes and overview frame hash into st.
// It touches no batch record.
func RestampBaseline(st *State, planDir string) error {
	fp, err := Fingerprint(planDir)
	if err != nil {
		return err
	}
	hashes, err := PlanFileHashes(planDir)
	if err != nil {
		return err
	}
	frame, err := OverviewFrameHash(planDir)
	if err != nil {
		return fmt.Errorf("%w; way forward: transient, re-run the verb", err)
	}
	st.PlanFingerprint = fp
	st.PlanFileHashes = hashes
	st.PlanOverviewFrameHash = frame
	return nil
}

// moveBegunCardHashes moves each batch record's CardHashes entry for a card to that card's hash in after.
// It moves only an entry equal to the card's hash in before,
// so a card an earlier untracked rewrite already moved stays refused.
// A file absent from either map is left alone, and so is every record when before is empty.
func moveBegunCardHashes(st *State, before, after map[string]string) {
	if len(before) == 0 {
		return
	}
	for _, bs := range st.Batches {
		if bs == nil {
			continue
		}
		for id, recorded := range bs.CardHashes {
			file := id + ".md"
			old, okBefore := before[file]
			now, okAfter := after[file]
			if okBefore && okAfter && recorded == old {
				bs.CardHashes[id] = now
			}
		}
	}
}
