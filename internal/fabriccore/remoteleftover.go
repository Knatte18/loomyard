// remoteleftover.go holds the rules that judge what an origin branch of a new pair's slug is:
// the branch of a live pair, or the leftover of a removed one.

package fabriccore

import (
	"maps"
	"slices"
)

// WeftLeftoverFact names one ancestry answer a records branch judgement still needs read.
type WeftLeftoverFact string

// The ancestry answers a records branch judgement can ask for.
const (
	// WeftFactOriginBehindLocal asks whether origin's tip equals or is an ancestor of the local branch's tip.
	WeftFactOriginBehindLocal WeftLeftoverFact = "origin_behind_local"
	// WeftFactLocalBehindOrigin asks whether the local branch's tip is an ancestor of origin's tip.
	WeftFactLocalBehindOrigin WeftLeftoverFact = "local_behind_origin"
	// WeftFactTagCovers asks whether origin's tip equals or is an ancestor of one archive tag's target.
	WeftFactTagCovers WeftLeftoverFact = "tag_covers"
)

// WeftLeftoverFacts is what has been read about a slug's records branch.
// An ancestry answer is nil while unread, since it is read only once the earlier facts ask for it.
type WeftLeftoverFacts struct {
	// LocalExists reports whether the records branch exists locally.
	LocalExists bool
	// OriginTip is the branch's tip on origin, empty when origin lacks it.
	OriginTip string
	// Tags maps each of the slug's archive tags on origin to its commit.
	// It is read only for a branch that origin holds and the local store lacks.
	Tags map[string]string
	// OriginBehindLocal answers WeftFactOriginBehindLocal.
	OriginBehindLocal *bool
	// LocalBehindOrigin answers WeftFactLocalBehindOrigin.
	LocalBehindOrigin *bool
	// TagCovers answers WeftFactTagCovers per tag name; a tag with no entry or a nil one is unread.
	TagCovers map[string]*bool
}

// WeftLeftoverVerdict is the judgement of a records branch, or the fact to read before there is one.
type WeftLeftoverVerdict struct {
	// Next names the ancestry answer to read; it is empty on a final verdict.
	Next WeftLeftoverFact
	// NextTag names the tag whose cover answer to read, set with WeftFactTagCovers.
	NextTag string
	// Live reports that the pair is live, so its records branch is taken from the local copy or from origin.
	Live bool
	// OriginAbsent reports that origin holds no such branch.
	OriginAbsent bool
	// FastForwardTo is the origin tip a live pair's local branch advances to, empty when no advance is needed.
	FastForwardTo string
	// Tip and Tag are the origin tip and the archive tag covering it, set only for a replaceable leftover.
	Tip string
	Tag string
	// Diverged reports a local and an origin tip that neither descends from the other, which is refused.
	Diverged bool
}

// JudgeWeftLeftover judges a slug's records branch from the facts read so far.
// An origin tip that no local branch holds is a replaceable leftover when an archive tag covers it.
// A tag covers the tip when its target equals or descends from it.
// Any other such tip makes the pair live.
func JudgeWeftLeftover(facts WeftLeftoverFacts) WeftLeftoverVerdict {
	if facts.OriginTip == "" {
		return WeftLeftoverVerdict{Live: facts.LocalExists, OriginAbsent: true}
	}
	if facts.LocalExists {
		return judgeLiveLocalWeft(facts)
	}

	names := slices.Sorted(maps.Keys(facts.Tags))
	// A tag on the tip itself covers it with no ancestry read.
	for _, name := range names {
		if facts.Tags[name] == facts.OriginTip {
			return WeftLeftoverVerdict{Tip: facts.OriginTip, Tag: name}
		}
	}
	for _, name := range names {
		covers := facts.TagCovers[name]
		if covers == nil {
			return WeftLeftoverVerdict{Next: WeftFactTagCovers, NextTag: name}
		}
		if *covers {
			return WeftLeftoverVerdict{Tip: facts.OriginTip, Tag: name}
		}
	}
	return WeftLeftoverVerdict{Live: true}
}

// judgeLiveLocalWeft judges, from the facts read so far, a records branch that exists locally and on origin.
// Its pair is live unless the two tips have diverged.
func judgeLiveLocalWeft(facts WeftLeftoverFacts) WeftLeftoverVerdict {
	switch {
	case facts.OriginBehindLocal == nil:
		return WeftLeftoverVerdict{Next: WeftFactOriginBehindLocal}
	case *facts.OriginBehindLocal:
		return WeftLeftoverVerdict{Live: true}
	case facts.LocalBehindOrigin == nil:
		return WeftLeftoverVerdict{Next: WeftFactLocalBehindOrigin}
	case *facts.LocalBehindOrigin:
		return WeftLeftoverVerdict{Live: true, FastForwardTo: facts.OriginTip}
	}
	return WeftLeftoverVerdict{Diverged: true}
}

// JudgeWarpLeftover judges tip, the code branch's tip on origin, empty when origin lacks the branch.
// ancestorOfHead reports whether tip equals or is an ancestor of the new branch's base.
// It is read only for a pair that is not live.
// adoptTip is the origin tip to adopt, and an empty one means a fork from the base.
// A refused branch is the leftover of a removed pair.
// A branch named to be taken from origin is adopted at its tip, as a live pair's is.
func JudgeWarpLeftover(tip string, live, fromOrigin, ancestorOfHead bool) (adoptTip string, onOrigin, refused bool) {
	switch {
	case tip == "":
		return "", false, false
	case live || fromOrigin:
		return tip, true, false
	}
	return "", true, !ancestorOfHead
}
