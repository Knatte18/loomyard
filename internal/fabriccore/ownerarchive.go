// ownerarchive.go holds the rules of the owner archive:
// which local tips are archived, which tags on origin are listed and in what order.

package fabriccore

import (
	"cmp"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// OwnerTipFacts is what is read of one local tip before it is archived.
type OwnerTipFacts struct {
	// Tip is the local tip.
	Tip string
	// OriginTip is origin's tip of the branch, empty when origin lacks the branch.
	OriginTip string
	// OriginContains reports that origin's tip contains the local tip.
	OriginContains bool
}

// OwnerTipToArchive reports whether the local tip is archived:
// origin lacks the branch, or its tip neither equals nor descends from the local tip.
func OwnerTipToArchive(facts OwnerTipFacts) bool {
	return facts.OriginTip == "" || (facts.OriginTip != facts.Tip && !facts.OriginContains)
}

// OwnerArchiveSlug returns the slug an owner archive tag name carries, reporting false for a name of another shape.
func OwnerArchiveSlug(tag string) (string, bool) {
	rest, prefixed := strings.CutPrefix(tag, fabriclayout.OwnerArchiveTagPrefix)
	if !prefixed {
		return "", false
	}
	cut := strings.LastIndex(rest, "/")
	if cut <= 0 {
		return "", false
	}
	return rest[:cut], true
}

// OwnerArchiveListed reports whether a tag read from origin is listed:
// origin lacks the slug's branch, or the branch's tip does not contain the tag's commit.
func OwnerArchiveListed(contained bool, branchOnOrigin bool) bool {
	return !branchOnOrigin || !contained
}

// SortOwnerArchives sorts the archives by slug, side and tag.
func SortOwnerArchives(archives []fabriclayout.OwnerArchive) {
	slices.SortFunc(archives, func(a, b fabriclayout.OwnerArchive) int {
		return cmp.Or(strings.Compare(a.Slug, b.Slug), strings.Compare(a.Side, b.Side), strings.Compare(a.Tag, b.Tag))
	})
}
