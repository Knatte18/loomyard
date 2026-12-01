// recordsprobe.go implements the pre-hub weft probe.
// The probe is a shallow, throwaway clone of the weft candidate;
// it reads the recorded warp binding and tells a real weft from an accidental warp before any hub directory exists.
//
// The hub is named after the warp repo.
// In the one-argument clone form there is therefore no hub path, and no board worktree, until the warp URL is known.
// Git offers no porcelain that reads a single file from a remote without first materializing a local repo directory.
// This file does that: it makes a temporary clone, reads it, and removes it before CloneHub commits to a hub layout.
// It also holds the weft-branch fetch helper that the --reset subpath check shares with the probe,
// and the probe of a code origin's default branch root that a one-repository clone makes.

package fabricengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// warpProbeDirPrefix prefixes the throwaway clone directories of the pre-hub probe and of the --reset subpath check.
// It is not a path token, so the geometry-literal checks do not match it.
const warpProbeDirPrefix = ".lym-clone-probe-"

// cloneProbeDir shallow-clones url into a new throwaway directory under cwd and returns its path.
// The caller removes the directory; a failed clone removes it here.
//
// The probe lives in cwd, never os.TempDir(): cwd is writable because the hub is about to be created there,
// and this avoids system-temp variance across platforms.
func cloneProbeDir(cwd, url string) (string, error) {
	probeDir, err := os.MkdirTemp(cwd, warpProbeDirPrefix)
	if err != nil {
		return "", fmt.Errorf("create probe directory in %s: %w", cwd, err)
	}

	// --depth 1 --filter=tree:0 --no-checkout --single-branch asks for a minimal clone.
	// Against a local bare repo path, git ignores --filter and --depth;
	// it performs an ordinary hardlinked clone and emits warnings on stderr.
	// Those warnings are not a failure; only a nonzero exit or a failure to run git at all is.
	_, err = gitexec.Run([]string{
		"clone", "--depth", "1", "--filter=tree:0", "--no-checkout", "--single-branch",
		filepath.ToSlash(url), filepath.ToSlash(filepath.Base(probeDir)),
	}, cwd)
	if err != nil {
		_ = os.RemoveAll(probeDir)
		return "", wrapProbeError(url, err)
	}
	return probeDir, nil
}

// probeWeftBinding shallow-clones weftURL into a throwaway directory under cwd.
// It reads the warp-binding and anchor evidence in the clone's HEAD commit, then removes the clone before returning.
// It reads only what the judgment of the candidate asks for next.
// The verdict it returns reports what the candidate shows, before any hub directory exists.
func probeWeftBinding(cwd, weftURL string) (fabriccore.WeftProbeFacts, error) {
	probeDir, err := cloneProbeDir(cwd, weftURL)
	if err != nil {
		return fabriccore.WeftProbeFacts{}, err
	}
	defer func() { _ = os.RemoveAll(probeDir) }()

	var facts fabriccore.WeftProbeFacts
	for {
		verdict, next := fabriccore.WeftProbeVerdict(facts)
		if next == "" {
			return verdict, nil
		}
		if err := readWeftProbeField(weftURL, probeDir, next, &facts); err != nil {
			return fabriccore.WeftProbeFacts{}, err
		}
	}
}

// readWeftProbeField reads one field of the facts from the probe clone at probeDir.
func readWeftProbeField(weftURL, probeDir string, field fabriccore.Field, facts *fabriccore.WeftProbeFacts) (err error) {
	switch field {
	case fabriccore.FieldProbeUnborn:
		// ErrNoCommits means the weft candidate has no commits at all, a genuinely empty weft remote.
		_, err = gitrepo.New(probeDir).CurrentSHA()
		facts.UnbornRead, facts.Unborn = true, errors.Is(err, gitrepo.ErrNoCommits)
		if err != nil && !facts.Unborn {
			return wrapProbeError(weftURL, err)
		}
		return nil
	case fabriccore.FieldProbeShortname:
		facts.ShortnameRead = true
		value, present, err := probeFileAtHead(weftURL, probeDir, fabriclayout.ShortnameFileName)
		if present {
			facts.Shortname, facts.ShortnameFound = usableShortname(value, weftURL)
		}
		return err
	case fabriccore.FieldProbeAnchor:
		facts.AnchorRead = true
		facts.AnchorAtHead, err = probeTreeHasPath(weftURL, probeDir, "HEAD", lymcwd.AnchorFileName)
		return err
	case fabriccore.FieldProbeMainAnchor:
		facts.MainAnchorRead = true
		facts.AnchorOnMain, err = probeMainWeftHasPath(weftURL, probeDir, lymcwd.AnchorFileName)
		return err
	case fabriccore.FieldProbeBinding:
		facts.BindingRead = true
		facts.Binding, _, err = probeFileAtHead(weftURL, probeDir, fabriclayout.WarpBindingFileName)
		return err
	case fabriccore.FieldProbeSuperseded:
		// Recognising the superseded marker keeps the stale-marker refusal, which names the marker rename, reachable.
		facts.SupersededRead = true
		facts.Superseded, err = probeTreeHasPath(weftURL, probeDir, "HEAD", staleFabricAnchorName)
		return err
	}
	return fmt.Errorf("fabricengine: a weft probe has no field %q", field)
}

// probeFileAtHead returns the content of path in the HEAD commit of the clone at probeDir, when the commit holds it.
func probeFileAtHead(weftURL, probeDir, path string) (content string, present bool, err error) {
	present, err = probeTreeHasPath(weftURL, probeDir, "HEAD", path)
	if err != nil || !present {
		return "", false, err
	}
	content, err = gitexec.Run([]string{"show", "HEAD:" + path}, probeDir)
	if err != nil {
		return "", false, wrapProbeError(weftURL, err)
	}
	return content, true, nil
}

// probeTreeHasPath reports whether path is present in the commit rev of the clone at probeDir.
// It runs `git ls-tree <rev> --name-only -- <path>`: empty output means absent, and a path echoed back means present.
// A nonzero exit or a failure to run git is an error.
func probeTreeHasPath(weftURL, probeDir, rev, path string) (bool, error) {
	stdout, err := gitexec.Run([]string{"ls-tree", rev, "--name-only", "--", path}, probeDir)
	if err != nil {
		return false, wrapProbeError(weftURL, err)
	}
	return strings.TrimSpace(stdout) != "", nil
}

// probeMainWeftHasPath reports whether path is present at the root of the candidate's main-weft branch.
// A hub's prime weft carries its anchor marker on that branch, while the candidate's HEAD may name another.
// It fetches the branch into the probe clone.
// A candidate without the branch answers false, and any other git failure is an error.
func probeMainWeftHasPath(weftURL, probeDir, path string) (bool, error) {
	present, err := fetchWeftBranchTip(weftURL, probeDir, fabriclayout.RecordsBranchName("main"), gitrepo.RefNamespace{})
	if err != nil || !present {
		return false, err
	}
	return probeTreeHasPath(weftURL, probeDir, "FETCH_HEAD", path)
}

// probeCodeOriginRoot reports what the root of the default branch of the repository at url holds.
// bindingFound is true when the root holds the warp binding record, which marks a records repository.
// recordsFound is true when it holds the anchor marker or the tracked lym directory, which mark an earlier layout.
// It shallow-clones url into a throwaway directory under cwd and removes it before returning.
// An origin with no commits holds neither.
func probeCodeOriginRoot(cwd, url string) (bindingFound, recordsFound bool, err error) {
	probeDir, err := cloneProbeDir(cwd, url)
	if err != nil {
		return false, false, err
	}
	defer func() { _ = os.RemoveAll(probeDir) }()

	_, err = gitrepo.New(probeDir).CurrentSHA()
	if errors.Is(err, gitrepo.ErrNoCommits) {
		return false, false, nil
	}
	if err != nil {
		return false, false, wrapProbeError(url, err)
	}

	bindingFound, err = probeTreeHasPath(url, probeDir, "HEAD", fabriclayout.WarpBindingFileName)
	if err != nil {
		return false, false, err
	}
	for _, path := range []string{lymcwd.AnchorFileName, lymdirs.LymDirName} {
		present, err := probeTreeHasPath(url, probeDir, "HEAD", path)
		if err != nil {
			return false, false, err
		}
		recordsFound = recordsFound || present
	}
	return bindingFound, recordsFound, nil
}

// fetchWeftBranchTip reports whether origin carries branch under ns, the origin ref namespace of the branch.
// When it does, it fetches the tip of branch into FETCH_HEAD of the clone at dir, one commit deep.
// A remote without the branch answers false with nothing fetched, and any git failure is an error.
func fetchWeftBranchTip(weftURL, dir, branch string, ns gitrepo.RefNamespace) (bool, error) {
	branchRef := ns.Branch(branch)
	listed, err := gitexec.Run([]string{"ls-remote", "origin", branchRef}, dir)
	if err != nil {
		return false, wrapProbeError(weftURL, err)
	}
	// ls-remote matches a pattern by its tail, so only the line naming exactly this branch is its tip.
	onRemote := false
	for _, line := range strings.Split(listed, "\n") {
		if _, ref, found := strings.Cut(strings.TrimSpace(line), "\t"); found && ref == branchRef {
			onRemote = true
		}
	}
	if !onRemote {
		return false, nil
	}
	if _, err := gitexec.Run([]string{"fetch", "--depth", "1", "origin", branchRef}, dir); err != nil {
		return false, wrapProbeError(weftURL, err)
	}
	return true, nil
}

// wrapProbeError formats a probe-phase failure as "probe weft <url>: <detail>".
// The detail is cause's message, which must be non-nil.
func wrapProbeError(weftURL string, cause error) error {
	return fmt.Errorf("probe weft %s: %w", weftURL, cause)
}
