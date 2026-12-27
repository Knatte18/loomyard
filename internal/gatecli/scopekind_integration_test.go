// scopekind_integration_test.go derives the scope of hubs that hold a tier of every shipped row.
// Each shipped row is in turn the language of tier0, and the only language of a hub whose tiers count every row's tests.
// It is a Tier 1 test: it makes git repositories and spawns git and go.

package gatecli

import (
	"bytes"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// languageChange is one changed file of a repository that holds code of every language.
type languageChange struct {
	path string
	// owner names the row the file is source of; empty for a file of no row.
	owner string
	// input names the row whose tiers declare the file as a further input; empty for none.
	input string
	inert bool
}

// changesOfEveryLanguage returns an inert file, a file of no row, and two source files of every row that names some.
// The second of the two is a further input of the tiers of another row.
func changesOfEveryLanguage() []languageChange {
	rows := slices.DeleteFunc(langtable.Shipped().Rows(), func(row langtable.Row) bool { return len(row.Files.SourceExtensions) == 0 })
	changes := []languageChange{{path: "area/note.md", inert: true}, {path: "area/schema.sql"}}
	for i, row := range rows {
		file, reader := "/code"+row.Files.SourceExtensions[0], rows[(i+1)%len(rows)].Name
		changes = append(changes,
			languageChange{path: "area/" + row.Name + file, owner: row.Name},
			languageChange{path: "inputs/" + reader + file, owner: row.Name, input: reader})
	}
	return changes
}

func TestComputeScope_JudgesAChangePerLanguageInAHubOfEveryRow(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	var checks sync.WaitGroup
	defer checks.Wait()
	for _, change := range changesOfEveryLanguage() {
		root := plankit.Repo(t, map[string]string{"go.mod": "module example.com/m\n\ngo 1.21\n", "lib/lib.go": "package lib\n"})
		gitkit.Git(t, root, "init", "-q")
		gitkit.Git(t, root, "add", "-A")
		gitkit.Git(t, root, "commit", "-q", "-m", "seed the module")
		base := gitkit.RevParse(t, root, "HEAD")
		plankit.WriteTree(t, root, map[string]string{change.path: "package code\n"})
		checks.Go(func() {
			for _, hub := range langtable.Shipped().Names() {
				listed, others := hubBesideEveryRow(hub)
				checkChangePerLanguage(t, hub, listed, others, root, base, change)
				alone, counting := hubCountingEveryRow(hub)
				checkChangePerLanguage(t, hub, alone, counting, root, base, change)
			}
		})
	}
}

// checkChangePerLanguage checks the shares change gives tier0, of the row named hub, and the tiers others of cfg.
// The worktree at root holds the change since base.
// It may run on any goroutine of the test.
func checkChangePerLanguage(t *testing.T, hub string, cfg gateslot.Config, others []int, root, base string, change languageChange) {
	t.Helper()
	cfg.InertPaths = []string{"*.md"}
	for key, tier := range cfg.Tiers {
		tier.InputPaths = []string{"inputs/" + cfg.LanguageOf(tier).Name + "/*"}
		cfg.Tiers[key] = tier
	}
	var stderr bytes.Buffer
	request := testRequest{tiers: append([]int{0}, others...), base: base, stderr: &stderr}
	sc, err := computeScope(t.Context(), cfg, nil, root, request, nil)
	if err != nil {
		t.Errorf("computeScope(a %s hub, %s) error = %v; want nil", hub, change.path, err)
		return
	}
	for _, number := range request.tiers {
		tier, share := cfg.Tiers[tierName(number)], sc.forTier(number)
		row, miscounted := cfg.LanguageOf(tier), cfg.CountsAnotherLanguage(tier)
		runsNothing := !share.whole && len(share.modules) == 0
		switch {
		case change.inert:
			if !runsNothing {
				t.Errorf("a %s hub's %s of the %s row gets %+v for %s; want nothing to run for an inert file", hub, tierName(number), row.Name, share, change.path)
			}
		case miscounted, change.owner == "", change.input == row.Name, len(row.Files.SourceExtensions) == 0:
			if !share.whole {
				t.Errorf("a %s hub's %s of the %s row with counter %s gets %+v for %s; want it whole", hub, tierName(number), row.Name, tier.Counter, share, change.path)
			}
		case !slices.Contains(cfg.HubLanguages(), change.owner):
			// Each row places a file of a language the hub does not list by its own rules.
		case change.owner != row.Name:
			if !runsNothing {
				t.Errorf("a %s hub's %s of the %s row gets %+v for %s; want nothing to run for a %s file", hub, tierName(number), row.Name, share, change.path, change.owner)
			}
		default:
			if runsNothing && !share.noTests {
				t.Errorf("a %s hub's %s of the %s row gets %+v for %s; want its own file to select tests or say it selected none", hub, tierName(number), row.Name, share, change.path)
			}
		}
		if line := tierName(number) + " takes no targets of the " + hub + " row"; strings.Contains(stderr.String(), line) != miscounted {
			t.Errorf("a %s hub's stderr = %q; want it to hold %q: %t", hub, stderr.String(), line, miscounted)
		}
	}
}
