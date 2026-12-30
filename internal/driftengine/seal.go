// seal.go — the expectation's seal and the baseline's digest:
// the two checks that compare them with the commits that hold their trailers.

package driftengine

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// The commit trailer keys and the defer halt prefix.
const (
	// SealTrailerKey carries the sha256 of the expectation file as it was sealed.
	SealTrailerKey = "Drift-Seal"
	// BaselineTrailerKey carries the digest of the baseline directory as it was when its capture counted.
	BaselineTrailerKey = "Drift-Baseline"
	// DeferHaltPrefix marks a halt reason whose way forward is `lym drift defer`.
	DeferHaltPrefix = "drift defer halt: "
)

// expectRow is the recipe row that seals the expectation.
const expectRow = "Drift-Expect"

// amendmentKindDiscard is the Kind of an amendment that drops the expectation.
const amendmentKindDiscard = "discard"

// PastRow reports whether current comes after row in rows, the run's recipe row order.
// A row absent from rows, or an absent current, is not past.
func PastRow(rows []string, current, row string) bool {
	currentIndex, rowIndex := slices.Index(rows, current), slices.Index(rows, row)
	return currentIndex >= 0 && rowIndex >= 0 && currentIndex > rowIndex
}

// BaselineDigest returns the hex sha256 of the regular files under dir.
// The hash covers each file's slash-separated relative path and its content, in path order.
func BaselineDigest(dir string) (string, error) {
	var names []string
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		relative, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		names = append(names, filepath.ToSlash(relative))
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("drift: digest the baseline directory %s: %w", dir, err)
	}
	sort.Strings(names)

	hash := sha256.New()
	for _, name := range names {
		content, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil {
			return "", fmt.Errorf("drift: digest the baseline file %s: %w", name, err)
		}
		fmt.Fprintf(hash, "%d:%s\n%d:", len(name), name, len(content))
		hash.Write(content)
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// BaselineState reports whether the baseline directory can be trusted.
// It also reports whether the capture recorded a digest to compare against.
type BaselineState struct {
	// Fault is the reason the baseline cannot be trusted, or empty when the baseline holds.
	// It opens with the defer halt prefix and names `lym drift defer` as the way forward.
	Fault string
	// Unguarded is true when no commit recorded a digest,
	// so only the digest compare is skipped.
	Unguarded bool
}

// CheckBaseline returns the state of the baseline directory.
// Fault is set when the directory is missing, whether or not a digest was recorded,
// or when it differs from the digest the oldest commit that recorded one holds.
// Unguarded is set when no commit recorded a digest,
// and then only the compare is skipped.
func CheckBaseline(d Deps) (BaselineState, error) {
	if err := requireSeams("the baseline check", seam{"TrailerCommit", d.TrailerCommit != nil}); err != nil {
		return BaselineState{}, err
	}
	commit, found, err := d.TrailerCommit(BaselineTrailerKey, false)
	if err != nil {
		return BaselineState{}, fmt.Errorf("drift: find the oldest %s commit: %w", BaselineTrailerKey, err)
	}
	state := BaselineState{Unguarded: !found}

	digest, err := BaselineDigest(d.Paths.BaselineDir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		state.Fault = DeferHaltPrefix + fmt.Sprintf("the baseline directory %s is missing, so the counted capture cannot be compared; way forward: the parent runs lym drift defer, then lym loom resume", d.Paths.BaselineDir)
	case err != nil:
		return BaselineState{}, err
	case found && digest != commit.Value:
		state.Fault = DeferHaltPrefix + fmt.Sprintf("the baseline under %s no longer matches the digest recorded when its capture counted; way forward: the parent runs lym drift defer, then lym loom resume", d.Paths.BaselineDir)
	}
	return state, nil
}

// sealDigest returns the hex sha256 of an expectation file's bytes, in the form the seal trailer carries.
func sealDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// SealExpectation commits the expectation file alone.
// The commit carries the seal trailer with the file's sha256, then the extra trailers, for example `Drift-Baseline`.
func SealExpectation(d Deps, extra ...fabriclayout.Trailer) error {
	if err := requireSeams("the seal", seam{"CommitWithTrailers", d.CommitWithTrailers != nil}); err != nil {
		return err
	}
	data, err := os.ReadFile(d.Paths.Expected)
	if err != nil {
		return fmt.Errorf("drift: read the expectation to seal it: %w", err)
	}
	trailers := append([]fabriclayout.Trailer{{Key: SealTrailerKey, Value: sealDigest(data)}}, extra...)
	if err := d.CommitWithTrailers([]string{expectedRel()}, trailers); err != nil {
		return fmt.Errorf("drift: commit the sealed expectation: %w", err)
	}
	return nil
}

// SealState is the seal check's result for the expectation.
// Exactly one of Sealed, Empty, NotYet and Fault is the verdict;
// a Fault after an edit is the exception, and it keeps the seal's copy in Sealed.
type SealState struct {
	// Sealed is the expectation's bytes as the seal commit holds them.
	Sealed []byte
	// Empty is true when no expectation exists:
	// nothing was written, it was discarded,
	// or the run passed the expectation row unsealed.
	Empty bool
	// NotYet is true when the run has not yet passed the expectation row, so no expectation exists to check.
	NotYet bool
	// Fault names the failed check and its way forward.
	Fault string
}

// CheckSeal returns the state of the expectation's seal.
// The seal must have been made at `baselineHead`, the code head of the baseline.
// The state is `Empty` when no expectation exists, `NotYet` when the run has not yet passed the expectation row,
// `Sealed` when the expectation still matches its seal, and `Fault` otherwise.
// After the expectation changes following its seal, `Sealed` still holds the seal's copy.
func CheckSeal(d Deps, rec Records, baselineHead string) (SealState, error) {
	if err := requireSeams("the seal check", seam{"Status", d.Status != nil}, seam{"TrailerCommit", d.TrailerCommit != nil}, seam{"FileAt", d.FileAt != nil}); err != nil {
		return SealState{}, err
	}
	for _, amendment := range rec.Scope.Amendments {
		if amendment.Kind == amendmentKindDiscard {
			return SealState{Empty: true}, nil
		}
	}
	if rec.Scope.Unsealed {
		return SealState{Empty: true}, nil
	}
	status, err := d.Status()
	if err != nil {
		return SealState{}, fmt.Errorf("drift: read the run status for the seal check: %w", err)
	}
	if !PastRow(d.Rows, status.CurrentProducer, expectRow) {
		return SealState{NotYet: true}, nil
	}

	current, fileFound, err := readRecordFile(d.Paths.Expected)
	if err != nil {
		return SealState{}, err
	}
	seal, sealFound, err := d.TrailerCommit(SealTrailerKey, false)
	if err != nil {
		return SealState{}, fmt.Errorf("drift: find the oldest %s commit: %w", SealTrailerKey, err)
	}
	if !sealFound {
		if !fileFound {
			return SealState{Empty: true}, nil
		}
		return SealState{Fault: "expected.yaml exists but no commit sealed it; way forward: the parent runs lym drift amend <slug> --discard"}, nil
	}

	sealed, copyFound, err := d.FileAt(seal.SHA, expectedRel())
	if err == nil && !copyFound {
		// A seal that an earlier build made holds the expectation directly in the drift directory.
		sealed, copyFound, err = d.FileAt(seal.SHA, durableRel(expectedFileName))
	}
	if err != nil {
		return SealState{}, fmt.Errorf("drift: read the sealed expectation at %s: %w", seal.SHA, err)
	}
	if !copyFound || sealDigest(sealed) != seal.Value {
		return SealState{Fault: "the sealed copy of expected.yaml fails its own seal hash; way forward: the parent runs lym drift amend <slug> --discard"}, nil
	}
	if seal.CodeHead != baselineHead {
		return SealState{Fault: fmt.Sprintf("the seal was made at code head %s, not at the baseline's %s; way forward: the parent runs lym drift amend <slug> --discard", seal.CodeHead, baselineHead)}, nil
	}
	if !fileFound || sealDigest(current) != seal.Value {
		return SealState{Sealed: sealed, Fault: "expected.yaml was changed after Drift-Expect sealed it; way forward: the parent runs lym drift amend <slug> --restore"}, nil
	}
	return SealState{Sealed: sealed}, nil
}
