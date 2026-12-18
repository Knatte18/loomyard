// cardpackages_test.go covers CardPackages: the Go packages a set of cards' targets live in, grouped per module.

package planparser_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestCardPackages(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	worktree := t.TempDir()
	for name, content := range map[string]string{
		"tools/go.mod":                  "module example.com/tools\n",
		"internal/disk/disk.go":         "package disk\n",
		"stencils/x.md":                 "x\n",
		"internal/disk/record":          "x\n",
		"internal/disk/testdata/record": "x\n",
	} {
		path := filepath.Join(worktree, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	plan := &planparser.Plan{Language: "go"}
	card := func(number int, groups ...planparser.TargetGroup) planparser.Card {
		return planparser.Card{Number: number, TargetGroups: groups}
	}
	edit := func(refs ...string) planparser.TargetGroup {
		return planparser.TargetGroup{Type: planparser.CardTypeEdit, Refs: refs}
	}
	deleted := func(refs ...string) planparser.TargetGroup {
		return planparser.TargetGroup{Type: planparser.CardTypeDelete, Refs: refs}
	}
	moved := func(refs ...string) planparser.TargetGroup {
		return planparser.TargetGroup{Type: planparser.CardTypeMove, Refs: refs}
	}

	tests := []struct {
		name  string
		cards []planparser.Card
		want  []planparser.ModulePackages
	}{
		{
			name:  "a root-module package",
			cards: []planparser.Card{card(1, edit("internal/a/a.go"))},
			want:  []planparser.ModulePackages{{Dir: ".", Packages: []string{"./internal/a"}}},
		},
		{
			name:  "a nested module's package is module-relative and follows the root module",
			cards: []planparser.Card{card(1, edit("tools/x/x.go", "internal/a/a.go"))},
			want: []planparser.ModulePackages{
				{Dir: ".", Packages: []string{"./internal/a"}},
				{Dir: "tools", Packages: []string{"./x"}},
			},
		},
		{
			name:  "a Delete-only directory and a stencil-only directory drop out",
			cards: []planparser.Card{card(1, deleted("internal/old/old.go"), edit("stencils/x.md"))},
			want:  nil,
		},
		{
			name:  "a package the cards delete and move out of is dropped once its directory is gone",
			cards: []planparser.Card{card(1, deleted("internal/gone/gone.go"), moved("internal/gone/gone_test.go"))},
			want:  nil,
		},
		{
			name: "a package the cards delete from and write a new file into is kept",
			cards: []planparser.Card{card(1, deleted("internal/redo/old.go"),
				planparser.TargetGroup{Type: planparser.CardTypeCreate, Refs: []string{"internal/redo/new.go"}})},
			want: []planparser.ModulePackages{{Dir: ".", Packages: []string{"./internal/redo"}}},
		},
		{
			name:  "a package the cards move out of is kept while its directory stays",
			cards: []planparser.Card{card(1, moved("internal/disk/disk_test.go"))},
			want:  []planparser.ModulePackages{{Dir: ".", Packages: []string{"./internal/disk"}}},
		},
		{
			name:  "a directory holding a Go file on disk is kept without naming Go",
			cards: []planparser.Card{card(1, edit("internal/disk"))},
			want:  []planparser.ModulePackages{{Dir: ".", Packages: []string{"./internal/disk"}}},
		},
		{
			name:  "a file with no extension counts for the directory above it",
			cards: []planparser.Card{card(1, edit("internal/disk/record#", "internal/disk/testdata/record#"))},
			want:  []planparser.ModulePackages{{Dir: ".", Packages: []string{"./internal/disk"}}},
		},
		{
			name: "a file with no extension that a Rename writes counts for the directory above it",
			cards: []planparser.Card{card(1, planparser.TargetGroup{
				Type: planparser.CardTypeRename,
				Refs: []string{"internal/disk/old-record#", "internal/disk/record#", "internal/disk/testdata/old-record#", "internal/disk/testdata/record#"},
				Pairs: []planparser.MovePair{
					{Old: "internal/disk/old-record#", New: "internal/disk/record#"},
					{Old: "internal/disk/testdata/old-record#", New: "internal/disk/testdata/record#"},
				},
			})},
			want: []planparser.ModulePackages{{Dir: ".", Packages: []string{"./internal/disk"}}},
		},
		{
			name: "a file with no extension and a Go directory one card writes and a later card removes are dropped once gone",
			cards: []planparser.Card{
				card(1, edit("internal/gone/record#", "internal/gonedir/gone.go")),
				card(2, deleted("internal/gone/record#"), moved("internal/gonedir")),
			},
			want: nil,
		},
		{
			name:  "a Go directory a later card deletes is kept while it is still on disk",
			cards: []planparser.Card{card(1, edit("internal/disk/disk.go")), card(2, deleted("internal/disk"))},
			want:  []planparser.ModulePackages{{Dir: ".", Packages: []string{"./internal/disk"}}},
		},
		{
			name:  "a repeated directory is listed once",
			cards: []planparser.Card{card(1, edit("internal/a/a.go")), card(2, edit("internal/a/b.go", "internal/b/b.go"))},
			want:  []planparser.ModulePackages{{Dir: ".", Packages: []string{"./internal/a", "./internal/b"}}},
		},
		{
			name:  "no cards",
			cards: nil,
			want:  nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := planparser.CardPackages(plan, tt.cards, worktree); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("CardPackages() = %+v; want %+v", got, tt.want)
			}
		})
	}
}
