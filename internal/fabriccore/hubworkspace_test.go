// hubworkspace_test.go tests the layout of the hub workspace files and which beam files are stale.

package fabriccore_test

import (
	"reflect"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestHubWorkspaceLayout(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	folder := func(name string) fabriclayout.WorkspaceFolder {
		return fabriclayout.WorkspaceFolder{Name: name, Path: "dir-" + name}
	}
	folders := func(names ...string) []fabriclayout.WorkspaceFolder {
		var all []fabriclayout.WorkspaceFolder
		for _, name := range names {
			all = append(all, folder(name))
		}
		return all
	}
	prime, bolt := folder("main"), folder("Bolt")
	pair := func(slug, parent string) fabriccore.WorkspacePair {
		return fabriccore.WorkspacePair{Slug: slug, Folder: folder(slug), ParentWorktree: parent}
	}
	beam := func(slug, parent string) fabriccore.WorkspacePair {
		p := pair(slug, parent)
		p.Beam = true
		return p
	}
	file := func(slug string, names ...string) fabriccore.BeamWorkspaceLayout {
		return fabriccore.BeamWorkspaceLayout{Slug: slug, Folders: folders(names...)}
	}

	tests := []struct {
		name  string
		facts fabriccore.HubWorkspaceFacts
		want  fabriccore.HubWorkspaceLayout
	}{
		{
			"PrimeBoltAndPairsInSlugOrder",
			fabriccore.HubWorkspaceFacts{Prime: &prime, Bolt: &bolt, Pairs: []fabriccore.WorkspacePair{pair("b", ""), pair("B", ""), pair("a", "")}},
			fabriccore.HubWorkspaceLayout{Hub: folders("main", "Bolt", "B", "a", "b")},
		},
		{
			"NoPrimeFolder",
			fabriccore.HubWorkspaceFacts{Bolt: &bolt, Pairs: []fabriccore.WorkspacePair{pair("a", "")}},
			fabriccore.HubWorkspaceLayout{Hub: folders("Bolt", "a")},
		},
		{
			"NoBoard",
			fabriccore.HubWorkspaceFacts{Prime: &prime, Pairs: []fabriccore.WorkspacePair{beam("a", "")}},
			fabriccore.HubWorkspaceLayout{Hub: folders("main", "a"), Beams: []fabriccore.BeamWorkspaceLayout{file("a", "a", "main")}},
		},
		{
			"ANamerNameRenamesInTheHubFileOnlyAndAnEmptyOneDoesNot",
			fabriccore.HubWorkspaceFacts{
				Prime: &prime,
				Names: map[string]string{"m": "P1: m", "plain": ""},
				Pairs: []fabriccore.WorkspacePair{beam("b", ""), pair("m", "b"), pair("plain", "")},
			},
			fabriccore.HubWorkspaceLayout{
				Hub:   []fabriclayout.WorkspaceFolder{prime, folder("b"), {Name: "P1: m", Path: "dir-m"}, folder("plain")},
				Beams: []fabriccore.BeamWorkspaceLayout{file("b", "b", "main", "m")},
			},
		},
		{
			"ABeamsSecondFolderIsItsParentPairElseThePrime",
			fabriccore.HubWorkspaceFacts{Prime: &prime, Bolt: &bolt, Pairs: []fabriccore.WorkspacePair{beam("child", "p"), pair("p", ""), beam("q", "")}},
			fabriccore.HubWorkspaceLayout{
				Hub:   folders("main", "Bolt", "child", "p", "q"),
				Beams: []fabriccore.BeamWorkspaceLayout{file("child", "child", "p", "Bolt"), file("q", "q", "main", "Bolt")},
			},
		},
		{
			"ABeamOfAnAbsentPrimeListsNoSecondFolder",
			fabriccore.HubWorkspaceFacts{Bolt: &bolt, Pairs: []fabriccore.WorkspacePair{beam("q", "")}},
			fabriccore.HubWorkspaceLayout{Hub: folders("Bolt", "q"), Beams: []fabriccore.BeamWorkspaceLayout{file("q", "q", "Bolt")}},
		},
		{
			"ASubBeamsMembersAreListedInItsFileAloneAndInTheHubFile",
			fabriccore.HubWorkspaceFacts{Prime: &prime, Bolt: &bolt, Pairs: []fabriccore.WorkspacePair{
				beam("b", ""), beam("c", "b"), pair("m", "b"), pair("n", "c"),
			}},
			fabriccore.HubWorkspaceLayout{
				Hub:   folders("main", "Bolt", "b", "c", "m", "n"),
				Beams: []fabriccore.BeamWorkspaceLayout{file("b", "b", "main", "Bolt", "c", "m"), file("c", "c", "b", "Bolt", "n")},
			},
		},
		{
			"AParentThatIsThePrimeUnlistedOrThePairItselfMakesThePrimesPair",
			fabriccore.HubWorkspaceFacts{Prime: &prime, Pairs: []fabriccore.WorkspacePair{
				beam("a", "main"), beam("g", "gone"), beam("s", "s"),
			}},
			fabriccore.HubWorkspaceLayout{
				Hub:   folders("main", "a", "g", "s"),
				Beams: []fabriccore.BeamWorkspaceLayout{file("a", "a", "main"), file("g", "g", "main"), file("s", "s", "main")},
			},
		},
		{
			"AnUnreadableRecordIsThePrimesPairAndNamedUnrecorded",
			fabriccore.HubWorkspaceFacts{Prime: &prime, Pairs: []fabriccore.WorkspacePair{
				beam("b", ""), {Slug: "u", Folder: folder("u"), Unrecorded: true},
			}},
			fabriccore.HubWorkspaceLayout{
				Hub:        folders("main", "b", "u"),
				Beams:      []fabriccore.BeamWorkspaceLayout{file("b", "b", "main")},
				Unrecorded: []string{"u"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.LayOutHubWorkspace(tt.facts); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("LayOutHubWorkspace() = %+v; want %+v", got, tt.want)
			}
		})
	}

	t.Run("OnlyAMarkedFileOfASlugNotKeptIsStale", func(t *testing.T) {
		t.Parallel()
		files := []fabriccore.BeamWorkspaceFile{
			{Slug: "gone", Marked: true},
			{Slug: "operators", Marked: false},
			{Slug: "kept", Marked: true},
		}
		got := fabriccore.StaleBeamWorkspaces(files, map[string]bool{"kept": true})
		if want := []string{"gone"}; !slices.Equal(got, want) {
			t.Errorf("StaleBeamWorkspaces() = %q; want %q", got, want)
		}
	})
}
