// resetsubpathcheck.go implements the --subpath check a --reset clone runs while the existing hub is still intact.
// It stages shallow clones of the weft and warp remotes in throwaway directories.
// It applies the anchor rules CloneHub applies after its own clone,
// so a refused --subpath never costs the hub being replaced.

package fabricengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// checkSubpathBeforeReset refuses a requested --subpath that the clone would refuse, without touching any existing hub.
// A subpath that disagrees with the anchor recorded on the weft is refused with the adopt-path error;
// when the weft records none, a subpath must name a directory in the warp's checked-out tree,
// or it is refused with the create-path error.
// The staged clones live under cwd and are removed before it returns.
// requestedAnchor is the validated form of the explicit --subpath.
// ns is the origin ref namespace of the records branches, the zero value for a two-repository hub.
// The staged clones are read through reader.
func checkSubpathBeforeReset(reader *snapshotReader, cwd, weftURL, warpURL, requestedAnchor string, ns gitrepo.RefNamespace) error {
	stageDir, err := os.MkdirTemp(cwd, warpProbeDirPrefix)
	if err != nil {
		return fmt.Errorf("create staging directory in %s: %w", cwd, err)
	}
	defer func() { _ = os.RemoveAll(stageDir) }()

	warpStage := filepath.Join(stageDir, "warp")
	weftStage := filepath.Join(stageDir, "weft")
	for _, stage := range []struct{ url, dir string }{{warpURL, warpStage}, {weftURL, weftStage}} {
		if err := reader.repo(stageDir).Clone(filepath.ToSlash(stage.url), filepath.Base(stage.dir), gitrepo.CloneQuery{Shallow: true}); err != nil {
			return fmt.Errorf("stage %s to check --subpath: %w", stage.url, err)
		}
	}

	warpBranch, err := checkedOutBranch(reader.repo(warpStage), warpStage, "warp prime")
	if err != nil {
		return err
	}

	markerData, source, found, err := recordedAnchorOnWeft(reader, weftURL, weftStage, warpBranch, ns)
	if err != nil {
		return err
	}
	var recorded string
	var isDir bool
	if found {
		recorded, err = validatedRecordedAnchor(markerData, source)
	} else {
		isDir, err = warpHasDirectory(reader.repo(warpStage), requestedAnchor)
	}
	if err != nil {
		return err
	}
	if refusal := fabriccore.SubpathBeforeReset(found, recorded, source, requestedAnchor, isDir); refusal != nil {
		return refusal
	}
	return nil
}

// recordedAnchorOnWeft reads the anchor marker the hub clone would adopt, from the staged weft clone at weftStage.
// The prime's weft branch, RecordsBranchName(warpBranch), supplies it when the remote carries that branch;
// otherwise the weft's default HEAD supplies it, matching how the clone creates that branch.
// A marker found on neither reports not found.
// source names where the marker was read, as "on <branch>".
// Under a non-identity ns the staged clone is the code repository, whose HEAD is the code default branch.
// The records branch is then read from the namespace alone, and an absent branch records no marker.
// The staged clone is fetched into through reader.
func recordedAnchorOnWeft(reader *snapshotReader, weftURL, weftStage, warpBranch string, ns gitrepo.RefNamespace) (data []byte, source string, found bool, err error) {
	primeBranch := fabriclayout.RecordsBranchName(warpBranch)
	primeRef := "HEAD"
	onRemote, err := fetchWeftBranchTip(weftURL, reader.repo(weftStage), primeBranch, ns)
	if err != nil {
		return nil, "", false, err
	}
	if onRemote {
		primeRef = "FETCH_HEAD"
	}
	if ns != (gitrepo.RefNamespace{}) && !onRemote {
		return nil, "", false, nil
	}
	data, found, err = readAnchorMarkerAt(reader.repo(weftStage), weftURL, primeRef)
	return data, "on " + primeBranch, found, err
}

// readAnchorMarkerAt returns the anchor marker's content at the root of ref in the staged clone stage.
// It reports whether the marker is present.
// An unborn HEAD carries no marker.
func readAnchorMarkerAt(stage *gitrepo.Repo, weftURL, ref string) ([]byte, bool, error) {
	if ref == "HEAD" {
		_, err := stage.CurrentSHA()
		if errors.Is(err, gitrepo.ErrNoCommits) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, wrapProbeError(weftURL, err)
		}
	}
	content, found, err := stage.FileAt(ref, lymcwd.AnchorFileName)
	if err != nil {
		return nil, false, wrapProbeError(weftURL, err)
	}
	return content, found, nil
}

// warpHasDirectory reports whether anchor names a directory in the HEAD tree of the staged warp clone warpStage.
// "." is always a directory, and an unborn warp has no other.
func warpHasDirectory(warpStage *gitrepo.Repo, anchor string) (bool, error) {
	if anchor == "." {
		return true, nil
	}
	_, err := warpStage.CurrentSHA()
	if errors.Is(err, gitrepo.ErrNoCommits) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("stage warp to check --subpath: rev-parse HEAD: %w", err)
	}
	isDir, err := warpStage.TreeHasDir("HEAD", filepath.ToSlash(anchor))
	if err != nil {
		return false, fmt.Errorf("stage warp to check --subpath: ls-tree: %w", err)
	}
	return isDir, nil
}
