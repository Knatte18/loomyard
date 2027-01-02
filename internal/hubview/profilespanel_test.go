// profilespanel_test.go covers the profiles panel over a hub's own profiles and the shipped rules.

package hubview

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/contracts/specs"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestProfilesPanel_ShowsTheHubsOwnProfilesAndTheRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	hubPath := t.TempDir()
	board := fabriclayout.BoardDir(hubPath)
	profiles := `
defaults: {darn: usual, tapestry: usual}
usual:
  darn:
    loom: {code: {max_bounces: 2, reviewer_model: "opus[medium]"}}
  tapestry:
    motif: {discussion: {max_bounces: 1}}
    arras: {plan: {max_bounces: 0}}
mine:
  darn:
    darn: {writer: "sonnet[low]", report_dir: docs/studies}
    loom: {code: {max_bounces: 1, reviewer_fan: ""}}
shared:
  darn:
    loom: {review: {reviewer_model: "opus[high]"}}
`
	for path, content := range map[string]string{
		configengine.ConfigFile(board, "profiles"): profiles,
		// The code rounds of the tapestry block are the hub's own.
		configengine.ConfigFile(board, "loom"):                                           "code: {max_bounces: 3}\n",
		stencilstore.Path(fabriclayout.SpecsDir(hubPath), specs.BoardEntryTypesSpecName): string(specs.BoardEntryTypesSpec),
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	var page strings.Builder
	hub := Hub{Shortname: "aa", Path: hubPath, ConfigDirs: configengine.Dirs{Board: board}}
	if err := (profilesPanel{}).Render(&page, PanelRequest{Hub: hub, Layout: "profiles", Size: Size{Width: 12, Height: 11}}); err != nil {
		t.Fatalf("Render() error = %v", err)
	}
	table, rules, found := strings.Cut(page.String(), "</table>")
	if !found {
		t.Fatalf("Render() = %s; want a table", page.String())
	}

	// Each row's cells stand in the order darn, motif, arras, tapestry.
	want := map[string][]string{
		"usual": {
			"default|Code review: up to 2 rounds, with extra checkers|Reviewer: opus (medium effort)", "", "",
			"default|Discussion review: 1 round|Plan review: none|Code review: up to 3 rounds, with extra checkers",
		},
		"mine": {
			"Code review: 1 round, without extra checkers|Writer: sonnet (low effort)|Commits a report under docs/studies", "", "", "",
		},
		// The perch's own reviewer list is set, so a run never takes the shared one.
		"shared": {"Code review: up to 3 rounds, with extra checkers", "", "", ""},
	}
	plain := strings.NewReplacer(`<span class="tag">default</span>`, "default|", "</div><div>", "|", "<div>", "", "</div>", "")
	rows := strings.Split(table, "<tr><th>")
	for name, wantCells := range want {
		shown := false
		for _, row := range rows {
			cells, isRow := strings.CutPrefix(row, name+"</th>")
			if !isRow {
				continue
			}
			shown = true
			for index, cell := range strings.Split(cells, "<td>")[1:] {
				cell, _, _ = strings.Cut(cell, "</td>")
				if got := plain.Replace(cell); got != wantCells[index] {
					t.Errorf("profile %s, column %d = %q; want %q", name, index, got, wantCells[index])
				}
			}
		}
		if !shown {
			t.Errorf("table = %s; want a row for %s", table, name)
		}
	}
	if strings.Contains(table, "speed") {
		t.Errorf("table = %s; want no profile the hub does not hold", table)
	}

	// The rules are the Profiles section alone: they name a shipped profile, and no section follows.
	if !strings.Contains(rules, "<code>groundwork</code>") || strings.Contains(rules, "<h2") || strings.Contains(rules, "depends_on") {
		t.Errorf("rules = %s; want the section on profiles and no other", rules)
	}
	if !strings.Contains(rules, `id="darn"`) {
		t.Errorf("rules = %s; want a heading that the link to darn names", rules)
	}
}
