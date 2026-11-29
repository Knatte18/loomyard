// mergeguards.go holds the shared merge precondition helpers: guard evaluation and per-side merge-source resolution.
// It also covers the attached-HEAD and upstream-sync checks, and the reads of the lost-recorded-merge check.
// Every helper returns reasons for aggregation via newMergeGuardError.
// Helpers change no worktree, index, branch tip or fabric record.
// The one exception is remote-tracking state: resolveMergeSources runs a best-effort Fetch() on both sides.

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

// mergeSources holds, per side, the SHA a merge actually merges.
// The freshness rule has already picked it between a local branch and its remote-tracking counterpart.
type mergeSources struct {
	warpSHA string
	weftSHA string
}

// resolveMergeSources resolves the SHA each side of f merges, applying the freshness rule independently per side.
// The warp side resolves source itself.
// The weft side resolves RecordsBranchName(source), the sole "-weft" composition (branchname.go).
// It first reads the records store's origin layout, and a layout it cannot read is the returned error:
// a records store that lost its fetch refspecs fetches no tracking ref, so its weft SHA would come from stale ones.
// Both sides run a best-effort Fetch first; a fetch failure is logged via logger.Warn and is never fatal.
// Each side then resolves its local branch and its origin/<branch> remote-tracking ref via gitrepo.ResolveSHA.
// A warp source resolvable on neither local nor remote appends the source-not-found reason.
// That is the only reason this function returns.
//
// The weft SHA is still resolved and returned, best-effort and possibly empty.
// The record's WeftSource needs a value even then.
// This function never refuses on the weft's behalf.
// An unresolvable weft counterpart leaves weftSHA empty and appends no reason.
// It never appends the not-fabric-managed reason.
// Its constant stays only because TestMergeReasons pins the closed reason set.
//
// Every reason is collected rather than returned early, so each guard runs regardless of an earlier failure.
// newMergeGuardError deduplicates, so a source missing on both sides reports one source-not-found reason.
// It does not disclose that both sides were checked.
func resolveMergeSources(f *Fabric, source string) (mergeSources, []string, error) {
	if _, err := originNamespaceAt(f.weftPath); err != nil {
		return mergeSources{}, nil, err
	}
	var reasons []string
	weftBranch := fabriclayout.RecordsBranchName(source)

	if err := f.code.Fetch(); err != nil {
		logger.Warn("fabricengine: best-effort fetch before merge source resolution failed", "side", "warp", "error", err)
	}
	warpLocalSHA, warpLocalErr := f.code.ResolveSHA(source)
	warpRemoteSHA, warpRemoteErr := f.code.ResolveSHA("origin/" + source)
	warpSHA, warpFound := pickMergeSourceSHA(f.code, warpLocalSHA, warpLocalErr == nil, warpRemoteSHA, warpRemoteErr == nil)
	if !warpFound {
		reasons = append(reasons, fabriccore.MergeReasonSourceNotFound)
	}

	if err := f.records.Fetch(); err != nil {
		logger.Warn("fabricengine: best-effort fetch before merge source resolution failed", "side", "weft", "error", err)
	}
	weftLocalSHA, weftLocalErr := f.records.ResolveSHA(weftBranch)
	weftRemoteSHA, weftRemoteErr := f.records.ResolveSHA("origin/" + weftBranch)
	weftSHA, _ := pickMergeSourceSHA(f.records, weftLocalSHA, weftLocalErr == nil, weftRemoteSHA, weftRemoteErr == nil)

	return mergeSources{warpSHA: warpSHA, weftSHA: weftSHA}, reasons, nil
}

// pickMergeSourceSHA picks one side's source commit by the freshness rule, reading the ancestry when the rule asks.
// The ancestry probe is best-effort: an IsAncestor failure falls back to the local SHA and is logged via logger.Warn.
// A degraded pick, merging a possibly-stale local tip, therefore always leaves a trace.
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

// pairDirtyReason reports the dirty-worktree reason when f's warp checkout carries uncommitted tracked changes.
// The weft side is not evaluated.
// It is not a merge participant, so its dirtiness cannot affect a warp-only merge's correctness.
// Checking it could only refuse a merge that would have been right.
// The returned paths are the checkout's worktree-relative, sorted tracked dirty paths, so a guard error can carry them.
func pairDirtyReason(f *Fabric) ([]string, []string, error) {
	paths, err := codeDirtyPaths(f)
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
	absolute, err := trackedDirtyPaths(f.warpPath)
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(absolute))
	for _, p := range absolute {
		rel, err := filepath.Rel(f.warpPath, p)
		if err != nil {
			return nil, fmt.Errorf("relativize %s to %s: %w", p, f.warpPath, err)
		}
		paths = append(paths, filepath.ToSlash(rel))
	}
	sort.Strings(paths)
	return paths, nil
}

// upstreamSHAAt resolves dir's checked-out branch's upstream tracking ref to a plain SHA.
// No configured upstream, a missing upstream ref and a detached HEAD all report hasUpstream=false, not an error.
func upstreamSHAAt(dir string) (sha string, hasUpstream bool, err error) {
	repo := gitrepo.New(dir)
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

// detachedHeadReason reports the detached-head reason when f's warp checkout has a detached HEAD.
// A merge concluded on a detached HEAD lands a commit no ref reaches, so the next checkout discards it silently.
// Refusing before the attempt starts is the only point where that loss is avoided.
// The weft side is not evaluated.
// It is not a merge participant, so its head attachment cannot affect a warp-only merge's correctness.
// Checking it could only refuse a merge that would have been right.
func detachedHeadReason(f *Fabric) ([]string, error) {
	warpDetached, err := f.code.HeadDetached()
	if err != nil {
		return nil, fmt.Errorf("fabricengine: check checkout head attachment: %w", err)
	}

	if warpDetached {
		return []string{fabriccore.MergeReasonDetachedHead}, nil
	}
	return nil, nil
}

// syncedToUpstreamReason reports the not-synced reason when f's warp side is diverged from its own upstream.
// A checkout with no upstream passes.
// An upstream passes when the tip is not diverged from it.
// An upstream that is an ancestor of HEAD (in sync or ahead) passes.
// So does HEAD being an ancestor of the upstream (behind), since the pre-merge sync step advances it.
// Only a divergence, where neither is an ancestor of the other, fails.
// The weft side is not evaluated.
// Per-transition status pushes warn and continue on a rejected push, so a locally diverged weft is routine.
// Refusing on it would block every later landing.
//
// This is a pre-fetch fast path, not the whole not-synced precondition.
// Every helper in this file reads @{u} from remote-tracking state the checkout already carries.
// Nothing before this runs fetches.
// A divergence someone else pushed, which this checkout has not fetched, therefore reads as ahead and passes.
// fabriccore.MergeRule's post-fetch sync read re-decides the same predicate after a fetch.
// It refuses with the same reason, so the promise holds even when this fast path cannot see the divergence.
// Anything that must hold post-fetch belongs there too.
func syncedToUpstreamReason(f *Fabric) ([]string, error) {
	warpNotSynced, err := sideNotSyncedToUpstream(f.code, f.warpPath)
	if err != nil {
		return nil, err
	}
	if warpNotSynced {
		return []string{fabriccore.MergeReasonNotSynced}, nil
	}
	return nil, nil
}

// sideNotSyncedToUpstream reports whether dir's HEAD has diverged from its upstream, as the checkout knows it.
// A side with no upstream, or one level with, ahead of or behind it, has not.
func sideNotSyncedToUpstream(repo *gitrepo.Repo, dir string) (bool, error) {
	upstreamSHA, hasUpstream, err := upstreamSHAAt(dir)
	if err != nil {
		return false, err
	}
	class, err := readSyncClass(repo, dir, fabriccore.SyncFacts{HasUpstream: hasUpstream, Upstream: upstreamSHA})
	if err != nil {
		return false, err
	}
	return class == fabriccore.SyncDiverged, nil
}

// readSyncClass classes the checkout at dir against the upstream that facts names.
// It reads each answer the classification asks for.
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
		case fabriccore.MergeAskUpstreamInHead:
			isAncestor, err := repo.IsAncestor(facts.Upstream, facts.Head)
			if err != nil {
				return "", fmt.Errorf("fabricengine: classify sync state in %s: %w", dir, err)
			}
			facts.UpstreamInHead = &isAncestor
		case fabriccore.MergeAskHeadInUpstream:
			isAncestor, err := repo.IsAncestor(facts.Head, facts.Upstream)
			if err != nil {
				return "", fmt.Errorf("fabricengine: classify sync state in %s: %w", dir, err)
			}
			facts.HeadInUpstream = &isAncestor
		default:
			return "", fmt.Errorf("fabricengine: classify sync state in %s: unknown read %q", dir, ask)
		}
	}
}

// readRecordedMergeAnswer reads into facts the one answer that the lost-recorded-merge check asked for.
// It reads from repo and the checkout at checkoutPath.
func readRecordedMergeAnswer(repo *gitrepo.Repo, checkoutPath string, ask fabriccore.MergeAsk, facts *fabriccore.ConcludeSideFacts) error {
	switch ask {
	case fabriccore.MergeAskMergeHeads:
		heads, err := repo.MergeHeads()
		if err != nil {
			return err
		}
		facts.MergeHeadsRead, facts.MergeHeads = true, heads
	case fabriccore.MergeAskHead:
		head, err := repo.CurrentSHA()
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
		dirty, _, err := worktreeDirty(scopeTracked, checkoutPath)
		if err != nil {
			return fmt.Errorf("fabricengine: check checkout dirtiness to classify recorded merge state: %w", err)
		}
		facts.TrackedDirty = &dirty
	default:
		return fmt.Errorf("fabricengine: classify recorded merge state: unknown read %q", ask)
	}
	return nil
}
