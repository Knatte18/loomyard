// remoteleftover.go holds the read-only probes that Add runs against both origins before its first mutation.
// It also holds RecordsBranchLive, which answers Add's weft liveness test alone for a caller that creates no pair.
// A branch on the weft or warp origin either makes the pair live or is the leftover of a removed pair.
// A live pair's branch is adopted;
// a leftover is proven replaceable or refused before the first mutation,
// so the refusal never arrives later as a rejected push of the new pair.
// Every probe is read-only git.
// The fetches write FETCH_HEAD only and create no branch, remote-tracking ref or tag.

package fabricengine

import (
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// leftoverKind is the closed set of reasons a remote branch is refused as a leftover.
// A remote weft branch that no archive tag covers is not one of them: it makes the pair live,
// and Add adopts it.
type leftoverKind int

const (
	// leftoverDivergedAdoptedWeft is a remote weft branch that diverges from the local one Add would adopt.
	leftoverDivergedAdoptedWeft leftoverKind = iota
	// leftoverDivergedWarp is a remote warp branch that is neither the new branch's base nor an ancestor of it, on a pair that is not live.
	leftoverDivergedWarp
)

// ErrRemoteLeftover is the refusal of Add when a remote branch can be neither adopted nor proven replaceable.
// It covers a remote weft branch that diverges from the local one, and a remote warp branch left by a removed pair.
type ErrRemoteLeftover struct {
	// Slug is the slug Add was asked to create.
	Slug string
	// Branch is the leftover remote branch, prefix and suffix included.
	Branch string
	// RemoteTip is the full SHA the leftover branch sits at on origin.
	RemoteTip string

	kind leftoverKind
	// originRef is the full origin ref name of a leftover weft branch.
	// A delete by the short name cannot reach it in a namespaced store.
	originRef string
}

// Error implements the error interface, naming the branch, its remote tip and the remedies for the kind.
func (e *ErrRemoteLeftover) Error() string {
	switch e.kind {
	case leftoverDivergedAdoptedWeft:
		return fmt.Sprintf(
			"weft branch %q on origin (at %s) diverges from the local %q this add would adopt; delete it with \"git push origin --delete %s\" once its content is disposable, or use a different slug",
			e.Branch, e.RemoteTip, e.Branch, e.originRef)
	default:
		return fmt.Sprintf(
			"warp branch %q already exists on origin at %s and is not an ancestor of this worktree's HEAD; delete it with \"git push origin --delete %s\" once its work is landed, or use a different slug",
			e.Branch, e.RemoteTip, e.Branch)
	}
}

// weftLeftover is the outcome of probing the weft origin for a slug's branch.
// live is true when the pair is live: the weft branch is then taken from the local copy or from origin, not forked.
// fastForwardTo is the origin tip that a live pair's local weft branch advances to;
// it is empty when no advance is needed.
// tip and tag are the remote weft tip and the archive tag covering it, set only for a replaceable archived leftover.
// originAbsent is true when origin holds no such weft branch, whether or not a local copy makes the pair live.
// When no probe runs, only live is set from the local branch, so originAbsent stays false and nothing is dropped.
type weftLeftover struct {
	live          bool
	fastForwardTo string
	tip           string
	tag           string
	originAbsent  bool
}

// RecordsBranchLive reports whether slug's weft branch is live by the test Add adopts a pair's weft branch by.
// The branch is live when it exists locally.
// It is also live when it exists on origin with no archive/<slug>/* tag whose target equals or descends from its tip.
// A local branch decides alone, with no origin read.
// Without one, origin is probed read-only only when Add would probe it:
// under opts.SkipGit or opts.SkipPush nothing is probed and the branch reads not live.
// A failed origin read is returned as the error.
func (t *Topology) RecordsBranchLive(l *lymcwd.Location, slug string, opts AddOptions) (bool, error) {
	weftBranch := fabriclayout.RecordsBranchName(t.cfg.BranchPrefix + slug)
	if weftBranchExists(newSnapshotReader(l.HubPath, nil), l, weftBranch) {
		return true, nil
	}
	answer, err := weftLiveness(l, slug, weftBranch, false, opts)
	return answer.live, err
}

// weftLiveness answers whether weftBranch is live as Add judges it, with localExists the local branch check's answer.
// When opts consult no origin, the local branch alone decides and nothing is probed.
// Otherwise it returns probeWeftLeftover's answer, its fast-forward target and replaceable leftover included.
func weftLiveness(l *lymcwd.Location, slug, weftBranch string, localExists bool, opts AddOptions) (weftLeftover, error) {
	if !opts.probesOrigins() {
		return weftLeftover{live: localExists}, nil
	}
	return probeWeftLeftover(l, slug, weftBranch, localExists)
}

// probeWeftLeftover inspects the weft origin for weftBranch, run in the weft repo against originRemoteName.
// With localExists the pair is live:
// an origin tip that equals or is an ancestor of the local tip needs nothing,
// a local tip that is a strict ancestor of the origin tip becomes fastForwardTo,
// and a true divergence is refused.
// Without localExists, an absent remote branch returns the answer with only originAbsent set.
// An origin tip is a replaceable leftover when an archive/<slug>/* tag's target equals or descends from it.
// Such a leftover is reported with tip and tag set.
// Any other origin tip makes the pair live.
func probeWeftLeftover(l *lymcwd.Location, slug, weftBranch string, localExists bool) (weftLeftover, error) {
	weftRoot, err := RecordsRepoRoot(l)
	if err != nil {
		return weftLeftover{}, fmt.Errorf("resolve weft repo root: %w", err)
	}
	tip, err := remoteHeadTip(weftRoot, weftBranch)
	if err != nil {
		return weftLeftover{}, err
	}
	if tip == "" {
		return weftLeftoverOf(fabriccore.JudgeWeftLeftover(fabriccore.WeftLeftoverFacts{LocalExists: localExists})), nil
	}

	if localExists {
		return probeLiveLocalWeft(weftRoot, slug, weftBranch, tip)
	}

	tags, err := remoteArchiveTags(weftRoot, slug)
	if err != nil {
		return weftLeftover{}, err
	}
	facts := fabriccore.WeftLeftoverFacts{OriginTip: tip, Tags: tags, TagCovers: map[string]*bool{}}
	fetched := false
	for {
		verdict := fabriccore.JudgeWeftLeftover(facts)
		if verdict.Next == "" {
			return weftLeftoverOf(verdict), nil
		}
		if !fetched {
			ns, err := originNamespaceAt(weftRoot)
			if err != nil {
				return weftLeftover{}, err
			}
			// FETCH_HEAD only: no local branch, remote-tracking ref or tag is created.
			args := []string{"fetch", "--no-tags", "--refmap=", originRemoteName, ns.Branch(weftBranch)}
			for name := range tags {
				args = append(args, ns.Tag(name))
			}
			if _, err := gitexec.Run(args, weftRoot); err != nil {
				return weftLeftover{}, fmt.Errorf("fetch weft branch %q and its archive tags from %q: %w", weftBranch, originRemoteName, err)
			}
			fetched = true
		}
		covers, err := isAncestorOrEqual(weftRoot, tip, tags[verdict.NextTag])
		if err != nil {
			return weftLeftover{}, err
		}
		facts.TagCovers[verdict.NextTag] = &covers
	}
}

// probeLiveLocalWeft decides what a live pair's existing local weftBranch needs given the origin tip it found there.
// The origin tip is fetched into FETCH_HEAD only when it is not already an ancestor of the local tip.
func probeLiveLocalWeft(weftRoot, slug, weftBranch, originTip string) (weftLeftover, error) {
	facts := fabriccore.WeftLeftoverFacts{LocalExists: true, OriginTip: originTip}
	originRef := ""
	for {
		verdict := fabriccore.JudgeWeftLeftover(facts)
		switch verdict.Next {
		case fabriccore.WeftFactOriginBehindLocal:
			behind, err := isAncestorOrEqual(weftRoot, originTip, "refs/heads/"+weftBranch)
			if err != nil {
				return weftLeftover{}, err
			}
			facts.OriginBehindLocal = &behind
		case fabriccore.WeftFactLocalBehindOrigin:
			ns, err := originNamespaceAt(weftRoot)
			if err != nil {
				return weftLeftover{}, err
			}
			originRef = ns.Branch(weftBranch)
			if _, err := gitexec.Run([]string{"fetch", "--no-tags", "--refmap=", originRemoteName, originRef}, weftRoot); err != nil {
				return weftLeftover{}, fmt.Errorf("fetch weft branch %q from %q: %w", weftBranch, originRemoteName, err)
			}
			localTip, err := newSnapshotReader("", nil).branchTip(weftRoot, weftBranch)
			if err == nil && localTip == "" {
				err = fmt.Errorf("%w: refs/heads/%s", gitrepo.ErrRefNotFound, weftBranch)
			}
			if err != nil {
				return weftLeftover{}, fmt.Errorf("resolve local weft branch %q: %w", weftBranch, err)
			}
			behind, err := isAncestorOrEqual(weftRoot, localTip, originTip)
			if err != nil {
				return weftLeftover{}, err
			}
			facts.LocalBehindOrigin = &behind
		default:
			// A divergence is only judged after the origin ref was resolved for the fetch.
			if verdict.Diverged {
				return weftLeftover{}, &ErrRemoteLeftover{Slug: slug, Branch: weftBranch, RemoteTip: originTip, kind: leftoverDivergedAdoptedWeft, originRef: originRef}
			}
			return weftLeftoverOf(verdict), nil
		}
	}
}

// weftLeftoverOf is the probe's answer for a final verdict that refuses nothing.
func weftLeftoverOf(verdict fabriccore.WeftLeftoverVerdict) weftLeftover {
	return weftLeftover{
		live:          verdict.Live,
		fastForwardTo: verdict.FastForwardTo,
		tip:           verdict.Tip,
		tag:           verdict.Tag,
		originAbsent:  verdict.OriginAbsent,
	}
}

// judgeWarpLeftover judges tip, the origin tip of warpBranch as the caller read it; "" means origin lacks the branch.
// It returns the origin tip to adopt, or "" to fork from HEAD, and onOrigin, whether origin holds the branch at all.
// A live pair's present origin branch is adopted whatever its relation to HEAD.
// So is a branch named to be taken from origin.
// For any other pair it returns "" when the branch is absent or its tip equals or is an ancestor of HEAD;
// otherwise it refuses.
// It touches no remote.
func judgeWarpLeftover(l *lymcwd.Location, slug, warpBranch, tip string, live, fromOrigin bool) (adoptTip string, onOrigin bool, err error) {
	ancestorOfHead := false
	if tip != "" && !live && !fromOrigin {
		ancestorOfHead, err = isAncestorOrEqual(l.WorktreePath(), tip, "HEAD")
		if err != nil {
			return "", true, err
		}
	}
	adoptTip, onOrigin, refused := fabriccore.JudgeWarpLeftover(tip, live, fromOrigin, ancestorOfHead)
	if refused {
		return "", onOrigin, &ErrRemoteLeftover{Slug: slug, Branch: warpBranch, RemoteTip: tip, kind: leftoverDivergedWarp}
	}
	return adoptTip, onOrigin, nil
}

// dropStaleOriginTracking drops the remote-tracking ref and upstream setting of the weft branch when weftAbsent;
// it does the same for the warp branch when warpAbsent.
// Each drop runs in its own repository; each flag is a probe's answer that origin holds no such branch.
// A removed pair can leave such a ref behind for a branch that origin lacks.
// Kept, it would make a later reconcile read the new pair's unpushed branch as gone from origin.
// A failed drop is returned naming the branch.
func dropStaleOriginTracking(l *lymcwd.Location, weftBranch string, weftAbsent bool, warpBranch string, warpAbsent bool) error {
	if weftAbsent {
		weftRoot, err := RecordsRepoRoot(l)
		if err != nil {
			return fmt.Errorf("resolve weft repo root: %w", err)
		}
		if err := gitrepo.New(weftRoot).DropRemoteTracking(originRemoteName, weftBranch); err != nil {
			return fmt.Errorf("drop the stale remote-tracking ref of weft branch %q: %w", weftBranch, err)
		}
	}
	if warpAbsent {
		if err := gitrepo.New(l.WorktreePath()).DropRemoteTracking(originRemoteName, warpBranch); err != nil {
			return fmt.Errorf("drop the stale remote-tracking ref of warp branch %q: %w", warpBranch, err)
		}
	}
	return nil
}

// remoteHeadTip returns the SHA of branch on originRemoteName as seen from dir, or "" when it is absent.
func remoteHeadTip(dir, branch string) (string, error) {
	ns, err := originNamespaceAt(dir)
	if err != nil {
		return "", err
	}
	wanted := ns.Branch(branch)
	listing, err := gitrepo.New(dir).ListRemote(originRemoteName, gitrepo.RemoteQuery{Patterns: []string{wanted}})
	if err != nil {
		return "", fmt.Errorf("look up branch %q on %q: %w", branch, originRemoteName, err)
	}
	tip, _ := listing.Tip(wanted)
	return tip, nil
}

// remoteArchiveTags maps each archive/<slug>/* tag name on origin to its commit target, preferring a peeled ^{} line.
func remoteArchiveTags(weftRoot, slug string) (map[string]string, error) {
	tags, err := remoteTagsUnder(weftRoot, fabriclayout.ArchiveTagPrefix+slug+"/")
	if err != nil {
		return nil, fmt.Errorf("list archive tags of %q on %q: %w", slug, originRemoteName, err)
	}
	return tags, nil
}

// remoteTagsUnder maps each archive tag on dir's origin whose name starts with namePrefix to its commit.
// It reads the store's own archive prefix on origin:
// a one-repository hub gives each of its stores one below the records namespace root;
// any other repository reads refs/tags/.
// It prefers a peeled ^{} line, so an annotated tag maps to the commit it names.
func remoteTagsUnder(dir, namePrefix string) (map[string]string, error) {
	ns, err := archiveTagNamespaceAt(dir)
	if err != nil {
		return nil, err
	}
	localPrefix := "refs/tags/" + namePrefix
	listing, err := gitrepo.New(dir).ListRemote(originRemoteName, gitrepo.RemoteQuery{Patterns: []string{ns.Tag(namePrefix) + "*"}})
	if err != nil {
		return nil, err
	}
	plain := map[string]string{}
	peeled := map[string]string{}
	for _, advertised := range listing.Refs {
		local, mapped := ns.LocalRef(advertised.Name)
		if !mapped || !strings.HasPrefix(local, localPrefix) {
			continue
		}
		if advertised.Peeled {
			peeled[strings.TrimPrefix(local, "refs/tags/")] = advertised.SHA
		} else {
			plain[strings.TrimPrefix(local, "refs/tags/")] = advertised.SHA
		}
	}
	for name, sha := range peeled {
		plain[name] = sha
	}
	return plain, nil
}

// isAncestorOrEqual reports whether sha equals or is an ancestor of ref in the repo at dir.
// A commit missing locally counts as not an ancestor.
func isAncestorOrEqual(dir, sha, ref string) (bool, error) {
	repo := gitrepo.New(dir)
	present, err := repo.HasCommit(sha)
	if err != nil || !present {
		return false, err
	}
	return repo.IsAncestor(sha, ref)
}

// ancestryBothWays reports whether a equals or is an ancestor of b, and whether b equals or is an ancestor of a.
// Each answer is the one isAncestorOrEqual gives for that direction.
// Two commits present locally are compared with one count of the commits that separate them;
// a missing commit is read direction by direction, so each direction fails or answers as it would alone.
func ancestryBothWays(dir, a, b string) (aInB, bInA bool, err error) {
	repo := gitrepo.New(dir)
	aPresent, err := repo.HasCommit(a)
	if err != nil {
		return false, false, err
	}
	bPresent, err := repo.HasCommit(b)
	if err != nil {
		return false, false, err
	}
	if !aPresent || !bPresent {
		if aInB, err = isAncestorOrEqual(dir, a, b); err != nil {
			return false, false, err
		}
		bInA, err = isAncestorOrEqual(dir, b, a)
		return aInB, bInA, err
	}
	counts, err := repo.AheadBehind(a, b)
	if err != nil {
		return false, false, err
	}
	return counts.Ahead == 0, counts.Behind == 0, nil
}
