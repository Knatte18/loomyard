// recordsprobe.go implements the pre-hub weft probe: a shallow, throwaway clone of the weft candidate.
// The clone is read to tell a real weft from an accidental warp before any hub directory exists.
// It also holds the weft-branch fetch,
// and the probe of a code origin's default branch root for a one-repository clone.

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
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// warpProbeDirPrefix prefixes the throwaway clone directories of the probes.
// It is not a path token, so the geometry-literal checks do not match it.
const warpProbeDirPrefix = ".lym-clone-probe-"

// cloneProbeDir shallow-clones url into a new throwaway directory under cwd and returns its path.
// The caller removes the returned directory.
// The probe lives in cwd, never os.TempDir(), since cwd is writable and avoids system-temp variance across platforms.
func cloneProbeDir(workdir *gitrepo.Repo, cwd, url string) (string, error) {
	probeDir, err := os.MkdirTemp(cwd, warpProbeDirPrefix)
	if err != nil {
		return "", fmt.Errorf("create probe directory in %s: %w", cwd, err)
	}

	// Against a local bare repo path, git ignores the minimal clone's filter and depth;
	// it performs an ordinary hardlinked clone and emits warnings on stderr.
	// Those warnings are not a failure; only a nonzero exit or a failure to run git at all is.
	err = workdir.Clone(filepath.ToSlash(url), filepath.ToSlash(filepath.Base(probeDir)), gitrepo.CloneQuery{Shallow: true, NoTrees: true})
	if err != nil {
		_ = os.RemoveAll(probeDir)
		return "", wrapProbeError(url, err)
	}
	return probeDir, nil
}

// probeWeftBinding shallow-clones weftURL into a throwaway directory under cwd.
// It reads the warp-binding and anchor evidence in the clone's HEAD commit, only as the judgment asks for it.
// It removes the clone before returning.
func probeWeftBinding(reader *snapshotReader, cwd, weftURL string) (fabriccore.WeftProbeFacts, error) {
	probeDir, err := cloneProbeDir(reader.repo(cwd), cwd, weftURL)
	if err != nil {
		return fabriccore.WeftProbeFacts{}, err
	}
	defer func() { _ = os.RemoveAll(probeDir) }()

	probe := reader.repo(probeDir)
	var facts fabriccore.WeftProbeFacts
	for {
		verdict, next := fabriccore.WeftProbeVerdict(facts)
		if next == "" {
			return verdict, nil
		}
		if err := readWeftProbeField(weftURL, probe, next, &facts); err != nil {
			return fabriccore.WeftProbeFacts{}, err
		}
	}
}

// readWeftProbeField reads field from probe into facts and marks it read.
// probe is a clone of weftURL, and field is a weft probe field.
func readWeftProbeField(weftURL string, probe *gitrepo.Repo, field fabriccore.Field, facts *fabriccore.WeftProbeFacts) (err error) {
	switch field {
	case fabriccore.FieldProbeUnborn:
		_, err = probe.CurrentSHA()
		facts.UnbornRead, facts.Unborn = true, errors.Is(err, gitrepo.ErrNoCommits)
		if err != nil && !facts.Unborn {
			return wrapProbeError(weftURL, err)
		}
		return nil
	case fabriccore.FieldProbeShortname:
		facts.ShortnameRead = true
		value, present, err := probeFileAtHead(weftURL, probe, fabriclayout.ShortnameFileName)
		if present {
			facts.Shortname, facts.ShortnameFound = usableShortname(value, weftURL)
		}
		return err
	case fabriccore.FieldProbeAnchor:
		facts.AnchorRead = true
		facts.AnchorAtHead, err = probeTreeHasPath(weftURL, probe, "HEAD", lymcwd.AnchorFileName)
		return err
	case fabriccore.FieldProbeMainAnchor:
		facts.MainAnchorRead = true
		facts.AnchorOnMain, err = probeMainWeftHasPath(weftURL, probe, lymcwd.AnchorFileName)
		return err
	case fabriccore.FieldProbeBinding:
		facts.BindingRead = true
		facts.Binding, _, err = probeFileAtHead(weftURL, probe, fabriclayout.WarpBindingFileName)
		return err
	case fabriccore.FieldProbeSuperseded:
		// Recognising the superseded marker keeps the stale-marker refusal, which names the marker rename, reachable.
		facts.SupersededRead = true
		facts.Superseded, err = probeTreeHasPath(weftURL, probe, "HEAD", staleFabricAnchorName)
		return err
	}
	return fmt.Errorf("fabricengine: a weft probe has no field %q", field)
}

// probeFileAtHead returns the content of path in the HEAD commit of probe, a clone of weftURL.
// present is false, and content empty, when that commit has no such file.
func probeFileAtHead(weftURL string, probe *gitrepo.Repo, path string) (content string, present bool, err error) {
	data, present, err := probe.FileAt("HEAD", path)
	if err != nil {
		return "", false, wrapProbeError(weftURL, err)
	}
	if !present {
		return "", false, nil
	}
	return string(data), true, nil
}

// probeTreeHasPath reports whether path is present in the tree of rev in probe, a clone of weftURL.
func probeTreeHasPath(weftURL string, probe *gitrepo.Repo, rev, path string) (bool, error) {
	present, err := probe.TreeHasPath(rev, path)
	if err != nil {
		return false, wrapProbeError(weftURL, err)
	}
	return present, nil
}

// probeMainWeftHasPath reports whether path is present at the root of the candidate's main-weft branch.
// A hub's prime weft carries its anchor marker on that branch, while the candidate's HEAD may name another.
// A candidate without the branch answers false.
func probeMainWeftHasPath(weftURL string, probe *gitrepo.Repo, path string) (bool, error) {
	present, err := fetchWeftBranchTip(weftURL, probe, fabriclayout.RecordsBranchName("main"), gitrepo.RefNamespace{})
	if err != nil || !present {
		return false, err
	}
	return probeTreeHasPath(weftURL, probe, "FETCH_HEAD", path)
}

// probeCodeOriginRoot reports what the root of the default branch of the repository at url holds.
// bindingFound is true when the root holds the warp binding record, which marks a records repository.
// recordsFound is true when it holds the anchor marker or the tracked lym directory, which mark an earlier layout.
// An origin with no commits holds neither.
func probeCodeOriginRoot(reader *snapshotReader, cwd, url string) (bindingFound, recordsFound bool, err error) {
	probeDir, err := cloneProbeDir(reader.repo(cwd), cwd, url)
	if err != nil {
		return false, false, err
	}
	defer func() { _ = os.RemoveAll(probeDir) }()

	probe := reader.repo(probeDir)
	_, err = probe.CurrentSHA()
	if errors.Is(err, gitrepo.ErrNoCommits) {
		return false, false, nil
	}
	if err != nil {
		return false, false, wrapProbeError(url, err)
	}

	bindingFound, err = probeTreeHasPath(url, probe, "HEAD", fabriclayout.WarpBindingFileName)
	if err != nil {
		return false, false, err
	}
	for _, path := range []string{lymcwd.AnchorFileName, lymdirs.LymDirName} {
		present, err := probeTreeHasPath(url, probe, "HEAD", path)
		if err != nil {
			return false, false, err
		}
		recordsFound = recordsFound || present
	}
	return bindingFound, recordsFound, nil
}

// fetchWeftBranchTip reports whether origin carries branch under ns, the origin ref namespace of the branch.
// When it does, it fetches the tip of branch into FETCH_HEAD of clone, one commit deep.
// A remote without the branch answers false with nothing fetched.
func fetchWeftBranchTip(weftURL string, clone *gitrepo.Repo, branch string, ns gitrepo.RefNamespace) (bool, error) {
	branchRef := ns.Branch(branch)
	listing, err := clone.ListRemote("origin", gitrepo.RemoteQuery{Patterns: []string{branchRef}})
	if err != nil {
		return false, wrapProbeError(weftURL, err)
	}
	// ls-remote matches a pattern by its tail, so only an entry naming exactly this branch is its tip.
	if _, onRemote := listing.Tip(branchRef); !onRemote {
		return false, nil
	}
	if _, err := clone.FetchUnderHeldRemoteRefs("--depth", "1", "origin", branchRef); err != nil {
		return false, wrapProbeError(weftURL, err)
	}
	return true, nil
}

// wrapProbeError formats a probe-phase failure as "probe weft <url>: <cause>"; cause must be non-nil.
func wrapProbeError(weftURL string, cause error) error {
	return fmt.Errorf("probe weft %s: %w", weftURL, cause)
}
