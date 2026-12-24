// remoteleftover.go holds the read-only probes that Add runs against both origins before its first mutation.
// It also holds RecordsBranchLive, which answers Add's weft liveness test alone.
// Every probe is read-only git: the fetches write FETCH_HEAD only.

package fabricengine

import (
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// leftoverKind is the closed set of reasons a remote branch is refused as a leftover.
type leftoverKind int

const (
	// leftoverDivergedAdoptedWeft is a remote weft branch that diverges from the local one Add would adopt.
	leftoverDivergedAdoptedWeft leftoverKind = iota
	// leftoverDivergedWarp is a remote warp branch of a pair that is not live.
	// The branch is neither the new branch's base nor an ancestor of it.
	leftoverDivergedWarp
)

// ErrRemoteLeftover is the refusal of Add when a remote branch can be neither adopted nor proven replaceable.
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
			"weft branch %q on origin (at %s) diverges from the local %q this add would adopt; delete it with \"git push origin --delete %s\"%s once its content is disposable, or use a different slug",
			e.Branch, e.RemoteTip, e.Branch, e.originRef, fabriclayout.RawPushOwner)
	default:
		return fmt.Sprintf(
			"warp branch %q already exists on origin at %s and is not an ancestor of this worktree's HEAD; once its work is landed, run \"lym fabric cleanup --apply --remote\" from the prime, which deletes landed leftover task branches on origin and also sweeps the rest of the hub's leftover branches, so read the dry run \"lym fabric cleanup --remote\" first; delete a landed branch that sweep keeps with \"git push origin --delete %s\"%s; or use a different slug",
			e.Branch, e.RemoteTip, e.Branch, fabriclayout.RawPushOwner)
	}
}

// weftLeftover is the outcome of probing the weft origin for a slug's branch.
// fastForwardTo is the origin tip a live pair's local weft branch advances to, empty when no advance is needed.
// tip and tag are the remote weft tip and the archive tag covering it, set only for a replaceable archived leftover.
// originAbsent is true when origin holds no such weft branch.
// When no probe runs, only live is set, so originAbsent stays false and nothing is dropped.
type weftLeftover struct {
	live          bool
	fastForwardTo string
	tip           string
	tag           string
	originAbsent  bool
}

// RecordsBranchLive reports whether slug's weft branch is live by the test Add adopts a pair's weft branch by.
// A local branch decides alone, with no origin read.
// Under opts.SkipGit or opts.SkipPush nothing is probed and an absent local branch reads not live.
// A failed origin read is returned as the error.
func (t *Topology) RecordsBranchLive(l *lymcwd.Location, slug string, opts AddOptions) (bool, error) {
	weftBranch := fabriclayout.RecordsBranchName(t.cfg.BranchPrefix + slug)
	reader := newSnapshotReader(l.HubPath, nil)
	if weftBranchExists(reader, l, weftBranch) {
		return true, nil
	}
	answer, err := weftLiveness(reader, l, slug, weftBranch, false, opts)
	return answer.live, err
}

// weftLiveness answers whether weftBranch is live as Add judges it, with localExists the local branch check's answer.
func weftLiveness(reader *snapshotReader, l *lymcwd.Location, slug, weftBranch string, localExists bool, opts AddOptions) (weftLeftover, error) {
	if !opts.probesOrigins() {
		return weftLeftover{live: localExists}, nil
	}
	return probeWeftLeftover(reader, l, slug, weftBranch, localExists)
}

// probeWeftLeftover inspects the weft origin for weftBranch.
// A true divergence from a local branch is refused with *ErrRemoteLeftover.
// A replaceable archived leftover is reported with tip and tag set.
func probeWeftLeftover(reader *snapshotReader, l *lymcwd.Location, slug, weftBranch string, localExists bool) (weftLeftover, error) {
	weftRoot, err := RecordsRepoRoot(l)
	if err != nil {
		return weftLeftover{}, fmt.Errorf("resolve weft repo root: %w", err)
	}
	weft := reader.repo(weftRoot)
	tip, err := remoteHeadTip(weft, weftRoot, weftBranch)
	if err != nil {
		return weftLeftover{}, err
	}
	if tip == "" {
		return weftLeftoverOf(fabriccore.JudgeWeftLeftover(fabriccore.WeftLeftoverFacts{LocalExists: localExists})), nil
	}

	if localExists {
		return probeLiveLocalWeft(reader, weftRoot, slug, weftBranch, tip)
	}

	tags, err := remoteArchiveTags(reader, weftRoot, slug)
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
			ns, err := originNamespaceAt(weft, weftRoot)
			if err != nil {
				return weftLeftover{}, err
			}
			args := []string{"--no-tags", "--refmap=", originRemoteName, ns.Branch(weftBranch)}
			for name := range tags {
				args = append(args, ns.Tag(name))
			}
			if _, err := weft.FetchUnderHeldRemoteRefs(args...); err != nil {
				return weftLeftover{}, fmt.Errorf("fetch weft branch %q and its archive tags from %q: %w", weftBranch, originRemoteName, err)
			}
			fetched = true
		}
		covers, err := isAncestorOrEqual(weft, tip, tags[verdict.NextTag])
		if err != nil {
			return weftLeftover{}, err
		}
		facts.TagCovers[verdict.NextTag] = &covers
	}
}

// probeLiveLocalWeft decides what a live pair's existing local weftBranch needs given the origin tip it found there.
// The origin tip is fetched into FETCH_HEAD only when it is not already an ancestor of the local tip.
func probeLiveLocalWeft(reader *snapshotReader, weftRoot, slug, weftBranch, originTip string) (weftLeftover, error) {
	weft := reader.repo(weftRoot)
	facts := fabriccore.WeftLeftoverFacts{LocalExists: true, OriginTip: originTip}
	originRef := ""
	for {
		verdict := fabriccore.JudgeWeftLeftover(facts)
		switch verdict.Next {
		case fabriccore.WeftFactOriginBehindLocal:
			behind, err := isAncestorOrEqual(weft, originTip, "refs/heads/"+weftBranch)
			if err != nil {
				return weftLeftover{}, err
			}
			facts.OriginBehindLocal = &behind
		case fabriccore.WeftFactLocalBehindOrigin:
			ns, err := originNamespaceAt(weft, weftRoot)
			if err != nil {
				return weftLeftover{}, err
			}
			originRef = ns.Branch(weftBranch)
			if _, err := weft.FetchUnderHeldRemoteRefs("--no-tags", "--refmap=", originRemoteName, originRef); err != nil {
				return weftLeftover{}, fmt.Errorf("fetch weft branch %q from %q: %w", weftBranch, originRemoteName, err)
			}
			localTip, err := reader.branchTip(weftRoot, weftBranch)
			if err == nil && localTip == "" {
				err = fmt.Errorf("%w: refs/heads/%s", gitrepo.ErrRefNotFound, weftBranch)
			}
			if err != nil {
				return weftLeftover{}, fmt.Errorf("resolve local weft branch %q: %w", weftBranch, err)
			}
			behind, err := isAncestorOrEqual(weft, localTip, originTip)
			if err != nil {
				return weftLeftover{}, err
			}
			facts.LocalBehindOrigin = &behind
		default:
			if verdict.Diverged {
				return weftLeftover{}, &ErrRemoteLeftover{Slug: slug, Branch: weftBranch, RemoteTip: originTip, kind: leftoverDivergedAdoptedWeft, originRef: originRef}
			}
			return weftLeftoverOf(verdict), nil
		}
	}
}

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
// It refuses with *ErrRemoteLeftover a tip that cannot be adopted or replaced.
// It touches no remote; code is the handle on the worktree whose HEAD the tip is judged against.
func judgeWarpLeftover(code *gitrepo.Repo, slug, warpBranch, tip string, live, fromOrigin bool) (adoptTip string, onOrigin bool, err error) {
	ancestorOfHead := false
	if tip != "" && !live && !fromOrigin {
		ancestorOfHead, err = isAncestorOrEqual(code, tip, "HEAD")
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

// remoteHeadTip returns the SHA of branch on originRemoteName as seen from dir, or "" when it is absent.
func remoteHeadTip(repo *gitrepo.Repo, dir, branch string) (string, error) {
	ns, err := originNamespaceAt(repo, dir)
	if err != nil {
		return "", err
	}
	wanted := ns.Branch(branch)
	listing, err := repo.ListRemote(originRemoteName, gitrepo.RemoteQuery{Patterns: []string{wanted}})
	if err != nil {
		return "", fmt.Errorf("look up branch %q on %q: %w", branch, originRemoteName, err)
	}
	tip, _ := listing.Tip(wanted)
	return tip, nil
}

// remoteArchiveTags maps each archive/<slug>/* tag name on origin to its commit target.
func remoteArchiveTags(reader *snapshotReader, weftRoot, slug string) (map[string]string, error) {
	tags, err := remoteTagsUnder(reader, weftRoot, fabriclayout.ArchiveTagPrefix+slug+"/", 0)
	if err != nil {
		return nil, fmt.Errorf("list archive tags of %q on %q: %w", slug, originRemoteName, err)
	}
	return tags, nil
}

// remoteTagsUnder maps each archive tag on dir's origin whose name starts with namePrefix to its commit.
// It prefers a peeled ^{} line, so an annotated tag maps to the commit it names.
// A positive deadline bounds the read of origin; zero leaves git's usual remote bound.
func remoteTagsUnder(reader *snapshotReader, dir, namePrefix string, deadline time.Duration) (map[string]string, error) {
	_, commits, err := remoteTagRefsUnder(reader, dir, namePrefix, deadline)
	return commits, err
}

// remoteTagRefsUnder reads each archive tag on dir's origin whose name starts with namePrefix, by name.
// refs holds the object each tag's ref names, and commits the commit the tag names;
// the two differ for an annotated tag, whose ref names the tag object.
// A positive deadline bounds the read of origin; zero leaves git's usual remote bound.
func remoteTagRefsUnder(reader *snapshotReader, dir, namePrefix string, deadline time.Duration) (refs, commits map[string]string, err error) {
	repo := reader.repo(dir)
	ns, err := archiveTagNamespaceAt(reader, dir)
	if err != nil {
		return nil, nil, err
	}
	localPrefix := "refs/tags/" + namePrefix
	listing, err := repo.ListRemote(originRemoteName, gitrepo.RemoteQuery{Patterns: []string{ns.Tag(namePrefix) + "*"}, Deadline: deadline})
	if err != nil {
		return nil, nil, err
	}
	refs = map[string]string{}
	peeled := map[string]string{}
	for _, advertised := range listing.Refs {
		local, mapped := ns.LocalRef(advertised.Name)
		if !mapped || !strings.HasPrefix(local, localPrefix) {
			continue
		}
		if advertised.Peeled {
			peeled[strings.TrimPrefix(local, "refs/tags/")] = advertised.SHA
		} else {
			refs[strings.TrimPrefix(local, "refs/tags/")] = advertised.SHA
		}
	}
	commits = maps.Clone(refs)
	maps.Copy(commits, peeled)
	return refs, commits, nil
}

// isAncestorOrEqual reports whether sha equals or is an ancestor of ref in repo.
// A commit missing locally counts as not an ancestor.
func isAncestorOrEqual(repo *gitrepo.Repo, sha, ref string) (bool, error) {
	present, err := repo.HasCommit(sha)
	if err != nil || !present {
		return false, err
	}
	return repo.IsAncestor(sha, ref)
}

// ancestryBothWays reports whether a equals or is an ancestor of b, and whether b equals or is an ancestor of a.
// A missing commit counts as not an ancestor.
func ancestryBothWays(repo *gitrepo.Repo, a, b string) (aInB, bInA bool, err error) {
	aPresent, err := repo.HasCommit(a)
	if err != nil {
		return false, false, err
	}
	bPresent, err := repo.HasCommit(b)
	if err != nil {
		return false, false, err
	}
	if !aPresent || !bPresent {
		if aInB, err = isAncestorOrEqual(repo, a, b); err != nil {
			return false, false, err
		}
		bInA, err = isAncestorOrEqual(repo, b, a)
		return aInB, bInA, err
	}
	counts, err := repo.AheadBehind(a, b)
	if err != nil {
		return false, false, err
	}
	return counts.Ahead == 0, counts.Behind == 0, nil
}
