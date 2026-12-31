// untestedchanges.go names the changed source files of a language that no tier run of a passing call tests.

package gatecli

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// untestedChangeLines returns the lines naming the changed source files that no tier run of plan is there to test.
// The change is the diff from the request's base, or else from the merge base with the parent branch.
// In a worktree with no parent branch, a call with no base takes the diff from HEAD.
// It returns none for a call that names plan cards or words for a tier's command, and none for one of marked tests.
// A call in a checkout of another tree gets none either.
func untestedChangeLines(ctx context.Context, cfg gateslot.Config, location *lymcwd.Location, request testRequest, sc scope, plan []tierRun) []string {
	if sc.form == scopeCard || sc.form == scopeMarked || len(request.args) > 0 || request.checkoutRoot != "" {
		return nil
	}
	ran := ranTiers(cfg, plan)
	rows := partlyRunRows(cfg, request.root, ran)
	if len(rows) == 0 {
		return nil
	}
	base, err := changeStart(location, request)
	if err != nil {
		return []string{unreadChangeLine(err)}
	}
	paths, err := impactset.ChangedPaths(ctx, request.root, base)
	if err != nil {
		return []string{unreadChangeLine(err)}
	}
	var lines []string
	for _, row := range rows {
		lines = append(lines, untestedLinesOf(cfg, request.root, row, ran, paths, sc.form)...)
	}
	return lines
}

// unreadChangeLine returns the line saying that cause keeps a call from telling which changed files it left untested.
func unreadChangeLine(cause error) string {
	return fmt.Sprintf("gate test: cannot read the change, so the call cannot tell which changed files no test ran for: %v; way forward: re-run the same command", cause)
}

// ranTiers returns the declared tiers that a listed run of plan is or covers, ascending.
func ranTiers(cfg gateslot.Config, plan []tierRun) []int {
	notRun := notRunTiers(cfg, plan)
	return slices.DeleteFunc(cfg.TierNumbers(), func(number int) bool { return slices.Contains(notRun, number) })
}

// partlyRunRows returns the rows of the hub's languages, listed or tested, that ran leaves untested in some folder.
// A language no tier tests is one.
// It returns none when ran holds a tier whose row names no source file, since such a tier may test any file.
func partlyRunRows(cfg gateslot.Config, root string, ran []int) []langtable.Row {
	rows := cfg.HubLanguageRows()
	for _, tested := range testedRows(cfg) {
		if !slices.ContainsFunc(rows, func(row langtable.Row) bool { return row.Name == tested.Name }) {
			rows = append(rows, tested)
		}
	}
	folderOf := func(number int) string {
		folder, _ := tierFolder(root, cfg.Tiers[tierName(number)].Dir)
		return folder
	}
	for _, number := range ran {
		if row, _ := cfg.Languages.Lookup(cfg.TestedLanguage(cfg.Tiers[tierName(number)])); len(row.Files.SourceExtensions) == 0 {
			return nil
		}
	}
	return slices.DeleteFunc(rows, func(row langtable.Row) bool {
		if len(row.Files.SourceExtensions) == 0 {
			return true
		}
		tiers := tiersOfRow(cfg, row)
		return len(tiers) > 0 && !slices.ContainsFunc(tiers, func(number int) bool {
			return !slices.ContainsFunc(tiers, func(other int) bool { return slices.Contains(ran, other) && folderOf(other) == folderOf(number) })
		})
	})
}

// tiersOfRow returns the declared tiers that test the language of row, ascending.
func tiersOfRow(cfg gateslot.Config, row langtable.Row) []int {
	return slices.DeleteFunc(cfg.TierNumbers(), func(number int) bool {
		return cfg.TestedLanguage(cfg.Tiers[tierName(number)]) != row.Name
	})
}

// untestedLinesOf returns one line per way forward, naming the files of paths that count for no tier of ran.
// Only source and build configuration files of row are named.
// paths are worktree-relative slash paths, and form is the form of the call's scope.
// Under explicit targets, a tier whose command takes them is not counted for a file by its declared further inputs.
func untestedLinesOf(cfg gateslot.Config, root string, row langtable.Row, ran []int, paths []string, form string) []string {
	view, inert := cfg.ViewOf(row.Name), inertIn(cfg, root)
	tiers := tiersOfRow(cfg, row)
	rules := make(map[int]impactset.PathRules, len(tiers))
	for _, number := range tiers {
		rules[number] = folderPathRules(view, root, cfg.Tiers[tierName(number)].Dir, nil)
	}
	files := map[string][]string{}
	var wayForwards []string
	for _, rel := range paths {
		if len(sourceFilesOf(row, []string{rel})) == 0 && !row.IsBuildConfig(rel) || inert(rel) {
			continue
		}
		readsFile := func(number int) bool {
			_, declared := cfg.InputChange(cfg.Tiers[tierName(number)], []string{rel}, inert)
			return declared
		}
		testing := slices.DeleteFunc(slices.Clone(tiers), func(number int) bool { return rules[number].Skips(rel) && !readsFile(number) })
		covered := func(number int) bool {
			if form == scopeTargets && gateslot.HoldsTargets(cfg.Tiers[tierName(number)].Command) {
				return slices.Contains(tiers, number) && !rules[number].Skips(rel)
			}
			return slices.Contains(testing, number) || readsFile(number)
		}
		if slices.ContainsFunc(ran, covered) {
			continue
		}
		wayForward := untestedWayForward(cfg, row, testing)
		if files[wayForward] == nil {
			wayForwards = append(wayForwards, wayForward)
		}
		files[wayForward] = append(files[wayForward], rel)
	}
	lines := make([]string, len(wayForwards))
	for i, wayForward := range wayForwards {
		named, more := files[wayForward], ""
		if len(named) > touchedFilesListed {
			named, more = named[:touchedFilesListed], fmt.Sprintf(" and %d more", len(named)-touchedFilesListed)
		}
		lines[i] = fmt.Sprintf("gate test: no test ran for %s%s: the change touches them and the call ran no tier that tests %s code there, so its pass says nothing about them; way forward: %s",
			strings.Join(named, ", "), more, row.Name, wayForward)
	}
	return lines
}

// untestedWayForward returns the step that gets changed files of row tested.
// tiers are the declared tiers that test them, ascending.
// The step names the lowest tier that is neither manual, tier3 nor a tmux tier.
// A run's agent asks its parent for any other.
func untestedWayForward(cfg gateslot.Config, row langtable.Row, tiers []int) string {
	for _, number := range tiers {
		if tier := cfg.Tiers[tierName(number)]; !tier.Manual && !tier.Tmux && number != gateslot.BilledTier {
			return fmt.Sprintf("run \"lym gate test --tier %d\"", number)
		}
	}
	if len(tiers) > 0 {
		return fmt.Sprintf("name the files as untested in your report, or ask your parent for a run of %s", tierNames(tiers))
	}
	return fmt.Sprintf("name the files as untested in your report, since the hub declares no tier that tests %s code there", row.Name)
}
