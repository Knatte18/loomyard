// ownerarchive.go holds the rules of the archive tags.
// They decide which local tips the owner archives.
// They decide which tags on origin are listed and in what order.
// They also decide whether a tag is created and which namespace a repository's tags live under.

package fabriccore

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// ArchiveTagFacts is what is read of an archive tag before it is created.
type ArchiveTagFacts struct {
	Tag string
	// Tip is the commit the tag is to name, and Side the branch's side.
	Tip  string
	Side string
	// Found reports that a tag of that name exists, at Existing.
	Found    bool
	Existing string
}

// ArchiveTagAction is what is done for an archive tag.
type ArchiveTagAction int

// The actions of an archive tag.
const (
	// ArchiveTagCreate creates the tag at the tip.
	ArchiveTagCreate ArchiveTagAction = iota
	// ArchiveTagKeep reuses the tag, which names the tip already.
	ArchiveTagKeep
	// ArchiveTagRefuse refuses, the tag naming another commit.
	ArchiveTagRefuse
)

// ArchiveTagChoice returns what is done for an archive tag, and with ArchiveTagRefuse the refusal.
func ArchiveTagChoice(f ArchiveTagFacts) (ArchiveTagAction, string) {
	switch {
	case !f.Found:
		return ArchiveTagCreate, ""
	case f.Existing != f.Tip:
		return ArchiveTagRefuse, fmt.Sprintf("archive tag %q already exists at %s, not the %s tip %s", f.Tag, f.Existing, f.Side, f.Tip)
	}
	return ArchiveTagKeep, ""
}

// ArchiveTagNamespaceFacts is what is read so far of where a repository's archive tags live.
type ArchiveTagNamespaceFacts struct {
	// StoreNamespaced reports that the repository's own store reads the one-repository namespace.
	StoreNamespaced bool
	// HasRepository reports whether the directory holds a repository, nil while unread.
	HasRepository *bool
	// CommonDirName is the base name of the repository's common git directory, empty while unread.
	CommonDirName string
	// RecordsNamespaced reports whether the hub's records store reads the one-repository namespace, nil while unread.
	RecordsNamespaced *bool
}

// ArchiveTagNamespaceSource names the namespace of a repository's archive tags, or the read that is due first.
type ArchiveTagNamespaceSource int

// The namespaces and the reads.
const (
	// ArchiveNamespaceStore is the namespace the repository's own store reads.
	ArchiveNamespaceStore ArchiveTagNamespaceSource = iota
	// ArchiveNamespaceIdentity is origin's plain tags.
	ArchiveNamespaceIdentity
	// ArchiveNamespaceCodeTags is the code store's own prefix below the records namespace.
	ArchiveNamespaceCodeTags
	// ArchiveNamespaceReadRepository asks whether the directory holds a repository.
	ArchiveNamespaceReadRepository
	// ArchiveNamespaceReadCommonDir asks for the repository's common git directory.
	ArchiveNamespaceReadCommonDir
	// ArchiveNamespaceReadRecords asks for the namespace of the hub's records store.
	ArchiveNamespaceReadRecords
)

// ArchiveTagNamespace returns where a repository's archive tags live, or the read that is due next.
// A store that reads the one-repository namespace keeps its tags there.
// A code store whose hub's records store reads it has a prefix of its own below that namespace's root,
// so no archive tag of a one-repository hub lands under origin's plain tags.
// Any other repository, and a directory that holds none, keeps its tags under the plain ones.
func ArchiveTagNamespace(f ArchiveTagNamespaceFacts) ArchiveTagNamespaceSource {
	switch {
	case f.StoreNamespaced:
		return ArchiveNamespaceStore
	case f.HasRepository == nil:
		return ArchiveNamespaceReadRepository
	case !*f.HasRepository:
		return ArchiveNamespaceIdentity
	case f.CommonDirName == "":
		return ArchiveNamespaceReadCommonDir
	case f.CommonDirName != ".git":
		return ArchiveNamespaceIdentity
	case f.RecordsNamespaced == nil:
		return ArchiveNamespaceReadRecords
	case !*f.RecordsNamespaced:
		return ArchiveNamespaceIdentity
	}
	return ArchiveNamespaceCodeTags
}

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
