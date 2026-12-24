// mergeguards.go holds the shared merge precondition helpers: guard evaluation and per-side merge-source resolution.
// It also covers the attached-HEAD and upstream-sync checks, and the reads of the lost-recorded-merge check.
// Helpers change no worktree, index, branch tip or fabric record, except remote-tracking state through a fetch.

package fabricengine

import (
	"fmt"
	"path/filepath"
	"sort"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/logger"
)

// mergeSources holds, per side, the SHA a merge merges.
type mergeSources struct {
	warpSHA string
	weftSHA string
}

// resolveMergeSources resolves the SHA each side of f merges, applying the freshness rule per side.
// Both sides run a best-effort fetch first; a failure is logged and never fatal.
// sourceFound is false when the warp source resolves on neither its local branch nor its remote-tracking ref.
// The weft SHA may be empty; it never refuses the merge.
func resolveMergeSources(f *Fabric, source string) (sources mergeSources, sourceFound bool, err error) {
	// A store that lost its fetch refspecs fetches no tracking ref, so its weft SHA would come from stale ones.
	if _, err := originNamespaceAt(f.records, f.weftPath); err != nil {
		return mergeSources{}, false, err
	}
	weftBranch := fabriclayout.RecordsBranchName(source)

	if err := f.code.Fetch(); err != nil {
		logger.Warn("fabricengine: best-effort fetch before merge source resolution failed", "side", "warp", "error", err)
	}
	warpLocalSHA, warpLocalErr := f.code.ResolveSHA(source)
	warpRemoteSHA, warpRemoteErr := f.code.ResolveSHA("origin/" + source)
	warpSHA, warpFound := pickMergeSourceSHA(f.code, warpLocalSHA, warpLocalErr == nil, warpRemoteSHA, warpRemoteErr == nil)

	if err := f.records.Fetch(); err != nil {
		logger.Warn("fabricengine: best-effort fetch before merge source resolution failed", "side", "weft", "error", err)
	}
	weftLocalSHA, weftLocalErr := f.records.ResolveSHA(weftBranch)
	weftRemoteSHA, weftRemoteErr := f.records.ResolveSHA("origin/" + weftBranch)
	weftSHA, _ := pickMergeSourceSHA(f.records, weftLocalSHA, weftLocalErr == nil, weftRemoteSHA, weftRemoteErr == nil)

	return mergeSources{warpSHA: warpSHA, weftSHA: weftSHA}, warpFound, nil
}

// pickMergeSourceSHA picks one side's source commit by the freshness rule.
// An ancestry probe failure falls back to the local SHA and is logged, so a possibly-stale pick always leaves a trace.
func pickMergeSourceSHA(repo *gitrepo.Repo, localSHA string, localFound bool, remoteSHA string, remoteFound bool) (sha string, found bool) {
	facts := fabriccore.MergeSourceFacts{LocalSHA: localSHA, LocalFound: localFound, RemoteSHA: remoteSHA, RemoteFound: remoteFound}
	for {
		sha, found, ask := fabriccore.PickMergeSource(facts)
		if ask == fabriccore.MergeAskNone {
			return sha, found
		}
		isAncestor, err := repo.IsAncestor(localSHA, remoteSHA)
		if err != nil {
			logger.Warn("fabricengine: freshness-rule ancestry probe failed; merging the local tip", "local", localSHA, "remote", remoteSHA, "error", err)
			facts.AncestryFailed = true
			continue
		}
		facts.LocalInRemote = &isAncestor
	}
}

// pairDirtyReason returns the dirty-worktree reasons and the sorted tracked dirty paths of f's warp checkout.
// The weft side is not evaluated: it is no merge participant, so checking it could only refuse a correct merge.
func pairDirtyReason(f *Fabric) ([]string, []string, error) {
	return pairDirtyReasonThrough(newSnapshotReader("", nil), f)
}

// pairDirtyReasonThrough returns the dirty-worktree reasons and the sorted tracked dirty paths of f's warp checkout,
// read through reader.
func pairDirtyReasonThrough(reader *snapshotReader, f *Fabric) ([]string, []string, error) {
	paths, err := codeDirtyPathsThrough(reader, f)
	if err != nil {
		return nil, nil, fmt.Errorf("fabricengine: check checkout dirtiness: %w", err)
	}

	if len(paths) > 0 {
		return []string{fabriccore.MergeReasonWorktreeDirty}, paths, nil
	}
	return nil, nil, nil
}

// codeDirtyPaths returns the tracked uncommitted paths of f's code checkout, relative to it, slash-separated and sorted.
func codeDirtyPaths(f *Fabric) ([]string, error) {
	return codeDirtyPathsThrough(newSnapshotReader("", nil), f)
}

// codeDirtyPathsThrough returns the tracked uncommitted paths of f's code checkout,
// relative to it, slash-separated and sorted, read through reader.
func codeDirtyPathsThrough(reader *snapshotReader, f *Fabric) ([]string, error) {
	entries, err := reader.status(f.warpPath, gitrepo.StatusQuery{Untracked: gitrepo.UntrackedNone})
	if err != nil {
		return nil, fmt.Errorf("check for uncommitted changes in %s: %w", f.warpPath, err)
	}
	paths := make([]string, 0, len(entries))
	for _, entry := range entries {
		absolute := filepath.Join(f.warpPath, filepath.FromSlash(entry.Path))
		rel, err := filepath.Rel(f.warpPath, absolute)
		if err != nil {
			return nil, fmt.Errorf("relativize %s to %s: %w", absolute, f.warpPath, err)
		}
		paths = append(paths, filepath.ToSlash(rel))
	}
	sort.Strings(paths)
	return paths, nil
}

// upstreamSHAAt resolves dir's checked-out branch's upstream tracking ref to a plain SHA.
// No configured upstream, a missing upstream ref and a detached HEAD all report hasUpstream=false, not an error.
func upstreamSHAAt(repo *gitrepo.Repo, dir string) (sha string, hasUpstream bool, err error) {
	branch, detached, err := repo.HeadRef()
	if err != nil {
		return "", false, fmt.Errorf("fabricengine: resolve upstream in %s: %w", dir, err)
	}
	if detached {
		return "", false, nil
	}
	sha, hasUpstream, err = repo.Upstream(branch)
	if err != nil {
		return "", false, fmt.Errorf("fabricengine: resolve upstream in %s: %w", dir, err)
	}
	return sha, hasUpstream, nil
}

// detachedHeadReason returns the detached-head reason when f's warp checkout has a detached HEAD.
// A merge concluded on a detached HEAD lands a commit no ref reaches.
// Refusing before the attempt starts is the only point where that loss is avoided.
// The weft side is not evaluated, since it is no merge participant.
func detachedHeadReason(f *Fabric) ([]string, error) {
	return detachedHeadReasonThrough(newSnapshotReader("", nil), f)
}

// detachedHeadReasonThrough returns the detached-head reason when f's warp checkout has a detached HEAD,
// read through reader.
func detachedHeadReasonThrough(reader *snapshotReader, f *Fabric) ([]string, error) {
	_, warpDetached, err := reader.headRef(f.warpPath)
	if err != nil {
		return nil, fmt.Errorf("fabricengine: check checkout head attachment: %w", err)
	}

	if warpDetached {
		return []string{fabriccore.MergeReasonDetachedHead}, nil
	}
	return nil, nil
}

// sideNotSyncedToUpstream reports whether the HEAD of the checkout at dir has diverged from its upstream.
// A HEAD that is only behind has not diverged, since the fast-forward before the merge advances it.
// It fetches nothing, so a divergence pushed by someone else and not yet fetched reads as ahead and passes.
// Only the code side is judged: a locally diverged weft is routine, and refusing on it would block every later landing.
func sideNotSyncedToUpstream(reader *snapshotReader, dir string) (bool, error) {
	upstreamSHA, hasUpstream, err := reader.upstream(dir)
	if err != nil {
		return false, err
	}
	class, err := readSyncClass(reader.repo(dir), dir, fabriccore.SyncFacts{HasUpstream: hasUpstream, Upstream: upstreamSHA})
	if err != nil {
		return false, err
	}
	return class == fabriccore.SyncDiverged, nil
}

// readSyncClass returns how the checkout at dir stands against its upstream,
// reading from repo what facts still lacks.
func readSyncClass(repo *gitrepo.Repo, dir string, facts fabriccore.SyncFacts) (fabriccore.SyncClass, error) {
	for {
		class, ask := fabriccore.JudgeSync(facts)
		switch ask {
		case fabriccore.MergeAskNone:
			return class, nil
		case fabriccore.MergeAskHead:
			head, err := repo.CurrentSHA()
			if err != nil {
				return "", fmt.Errorf("fabricengine: resolve HEAD in %s: %w", dir, err)
			}
			facts.Head = head
		case fabriccore.MergeAskUpstreamInHead, fabriccore.MergeAskHeadInUpstream:
			counts, err := repo.AheadBehind(facts.Head, facts.Upstream)
			if err != nil {
				return "", fmt.Errorf("fabricengine: classify sync state in %s: %w", dir, err)
			}
			upstreamInHead, headInUpstream := counts.Behind == 0, counts.Ahead == 0
			facts.UpstreamInHead, facts.HeadInUpstream = &upstreamInHead, &headInUpstream
		default:
			return "", fmt.Errorf("fabricengine: classify sync state in %s: unknown read %q", dir, ask)
		}
	}
}

// readRecordedMergeAnswer reads into facts the one answer that the lost-recorded-merge check asked for.
func readRecordedMergeAnswer(reader *snapshotReader, checkoutPath string, ask fabriccore.MergeAsk, facts *fabriccore.ConcludeSideFacts) error {
	repo := reader.repo(checkoutPath)
	switch ask {
	case fabriccore.MergeAskMergeHeads:
		heads, err := repo.MergeHeads()
		if err != nil {
			return err
		}
		facts.MergeHeadsRead, facts.MergeHeads = true, heads
	case fabriccore.MergeAskHead:
		head, err := reader.headCommit(checkoutPath)
		if err != nil {
			return fmt.Errorf("fabricengine: resolve HEAD to classify recorded merge state: %w", err)
		}
		facts.Head = head
	case fabriccore.MergeAskSourceInHead:
		landed, err := repo.IsAncestor(facts.Source, facts.Head)
		if err != nil {
			return fmt.Errorf("fabricengine: classify recorded merge state: %w", err)
		}
		facts.SourceInHead = &landed
	case fabriccore.MergeAskTrackedDirty:
		dirty, _, err := reader.dirty(scopeTracked, checkoutPath)
		if err != nil {
			return fmt.Errorf("fabricengine: check checkout dirtiness to classify recorded merge state: %w", err)
		}
		facts.TrackedDirty = &dirty
	default:
		return fmt.Errorf("fabricengine: classify recorded merge state: unknown read %q", ask)
	}
	return nil
}
