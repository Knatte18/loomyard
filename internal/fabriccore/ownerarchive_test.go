// ownerarchive_test.go tests the rules of the owner archive.

package fabriccore_test

import (
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestOwnerArchiveRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("ATipIsArchivedUnlessOriginHoldsIt", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name  string
			facts fabriccore.OwnerTipFacts
			want  bool
		}{
			{"OriginHoldsTheTip", fabriccore.OwnerTipFacts{Tip: "local", OriginTip: "local"}, false},
			{"OriginIsAhead", fabriccore.OwnerTipFacts{Tip: "local", OriginTip: "ahead", OriginContains: true}, false},
			{"OriginDiverged", fabriccore.OwnerTipFacts{Tip: "local", OriginTip: "other"}, true},
			{"OriginLacksTheBranch", fabriccore.OwnerTipFacts{Tip: "local"}, true},
		}
		for _, tt := range tests {
			if got := fabriccore.OwnerTipToArchive(tt.facts); got != tt.want {
				t.Errorf("OwnerTipToArchive(%s) = %t; want %t", tt.name, got, tt.want)
			}
		}
	})

	t.Run("ATagNameCarriesItsSlug", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			tag, want string
			named     bool
		}{
			{"archive-owner/root/0123456789ab", "root", true},
			{"archive-owner/0123456789ab", "", false},
			{"archive-owner//0123456789ab", "", false},
			{"archive/root/0123456789ab", "", false},
		}
		for _, tt := range tests {
			if got, named := fabriccore.OwnerArchiveSlug(tt.tag); got != tt.want || named != tt.named {
				t.Errorf("OwnerArchiveSlug(%q) = %q, %t; want %q, %t", tt.tag, got, named, tt.want, tt.named)
			}
		}
	})

	t.Run("ATagIsCreatedUnlessItStands", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name    string
			facts   fabriccore.ArchiveTagFacts
			want    fabriccore.ArchiveTagAction
			refusal string
		}{
			{"Absent", fabriccore.ArchiveTagFacts{Tag: "t", Tip: "tip", Side: "code"}, fabriccore.ArchiveTagCreate, ""},
			{"AtTheTip", fabriccore.ArchiveTagFacts{Tag: "t", Tip: "tip", Side: "code", Found: true, Existing: "tip"},
				fabriccore.ArchiveTagKeep, ""},
			{"Elsewhere", fabriccore.ArchiveTagFacts{Tag: "t", Tip: "tip", Side: "code", Found: true, Existing: "other"},
				fabriccore.ArchiveTagRefuse, `archive tag "t" already exists at other, not the code tip tip`},
		}
		for _, tt := range tests {
			if got, refusal := fabriccore.ArchiveTagChoice(tt.facts); got != tt.want || refusal != tt.refusal {
				t.Errorf("ArchiveTagChoice(%s) = %d, %q; want %d, %q", tt.name, got, refusal, tt.want, tt.refusal)
			}
		}
	})

	t.Run("TheTagNamespaceFollowsTheStores", func(t *testing.T) {
		t.Parallel()

		yes, no := true, false
		tests := []struct {
			name  string
			facts fabriccore.ArchiveTagNamespaceFacts
			want  fabriccore.ArchiveTagNamespaceSource
		}{
			{"StoreNamespaced", fabriccore.ArchiveTagNamespaceFacts{StoreNamespaced: true}, fabriccore.ArchiveNamespaceStore},
			{"RepositoryUnread", fabriccore.ArchiveTagNamespaceFacts{}, fabriccore.ArchiveNamespaceReadRepository},
			{"NoRepository", fabriccore.ArchiveTagNamespaceFacts{HasRepository: &no}, fabriccore.ArchiveNamespaceIdentity},
			{"CommonDirUnread", fabriccore.ArchiveTagNamespaceFacts{HasRepository: &yes}, fabriccore.ArchiveNamespaceReadCommonDir},
			{"BareCommonDir", fabriccore.ArchiveTagNamespaceFacts{HasRepository: &yes, CommonDirName: "repo.git"},
				fabriccore.ArchiveNamespaceIdentity},
			{"RecordsUnread", fabriccore.ArchiveTagNamespaceFacts{HasRepository: &yes, CommonDirName: ".git"},
				fabriccore.ArchiveNamespaceReadRecords},
			{"PlainRecords", fabriccore.ArchiveTagNamespaceFacts{HasRepository: &yes, CommonDirName: ".git", RecordsNamespaced: &no},
				fabriccore.ArchiveNamespaceIdentity},
			{"NamespacedRecords", fabriccore.ArchiveTagNamespaceFacts{HasRepository: &yes, CommonDirName: ".git", RecordsNamespaced: &yes},
				fabriccore.ArchiveNamespaceCodeTags},
		}
		for _, tt := range tests {
			if got := fabriccore.ArchiveTagNamespace(tt.facts); got != tt.want {
				t.Errorf("ArchiveTagNamespace(%s) = %d; want %d", tt.name, got, tt.want)
			}
		}
	})

	t.Run("ATagIsListedUnlessTheBranchOnOriginContainsIt", func(t *testing.T) {
		t.Parallel()

		tests := []struct{ contained, branchOnOrigin, want bool }{
			{contained: false, branchOnOrigin: true, want: true},
			{contained: true, branchOnOrigin: true, want: false},
			{contained: false, branchOnOrigin: false, want: true},
		}
		for _, tt := range tests {
			if got := fabriccore.OwnerArchiveListed(tt.contained, tt.branchOnOrigin); got != tt.want {
				t.Errorf("OwnerArchiveListed(%t, %t) = %t; want %t", tt.contained, tt.branchOnOrigin, got, tt.want)
			}
		}
	})

	t.Run("ArchivesSortBySlugSideAndTag", func(t *testing.T) {
		t.Parallel()

		code, records := fabriclayout.OwnerArchiveSideCode, fabriclayout.OwnerArchiveSideRecords
		got := []fabriclayout.OwnerArchive{
			{Slug: "root", Side: records, Tag: "a"}, {Slug: "root", Side: code, Tag: "b"},
			{Slug: "root", Side: code, Tag: "a"}, {Slug: "b", Side: records, Tag: "z"},
		}

		fabriccore.SortOwnerArchives(got)

		want := []fabriclayout.OwnerArchive{
			{Slug: "b", Side: records, Tag: "z"}, {Slug: "root", Side: code, Tag: "a"},
			{Slug: "root", Side: code, Tag: "b"}, {Slug: "root", Side: records, Tag: "a"},
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("SortOwnerArchives() = %+v; want %+v", got, want)
		}
	})
}
