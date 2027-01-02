// profilespanel.go implements the panel of the page hub's run profiles:
// a table of what each profile sets for each recipe, in plain words, and the rules for choosing one.

package hubview

import (
	"cmp"
	"embed"
	"fmt"
	"html/template"
	"io"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/contracts/specs"
	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/darnengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lenses"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/reviewbudget"
	"github.com/Knatte18/loomyard/internal/runprofile"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/weaverengine"
)

const (
	profilesPanelName = "profiles"
	// profileRulesHeading heads the section of the entry-type rules that says when to choose each profile.
	profileRulesHeading = "## Profiles"
)

//go:embed templates/profiles.html
var profilesFiles embed.FS

var profilesTemplate = parsedOnce(profilesFiles, "templates/profiles.html")

// profileColumns lists the recipes the table has a column for, each with the parts of its run that are reviewed.
var profileColumns = []struct {
	Recipe  string
	Perches []loomengine.Perch
}{
	{shedrun.RecipeDarn, []loomengine.Perch{loomengine.PerchCode}},
	{shedrun.RecipeMotif, []loomengine.Perch{loomengine.PerchDiscussion}},
	{shedrun.RecipeArras, []loomengine.Perch{loomengine.PerchPlan, loomengine.PerchCode}},
	{shedrun.RecipeTapestry, []loomengine.Perch{loomengine.PerchDiscussion, loomengine.PerchPlan, loomengine.PerchCode}},
}

// profilesPanel shows the run profiles of the page's hub.
type profilesPanel struct{}

// profilesPage is what the profiles panel's template renders.
type profilesPage struct {
	// Cause is why the table cannot be shown, and empty when it can.
	Cause   string
	Recipes []string
	// Common are the profiles for ordinary work, and DarnOnly those that only a darn task can take.
	Common   []profileRow
	DarnOnly []profileRow
	// Span is the number of the table's columns.
	Span int
	// Discussed is the profile a task with a discussed design takes before its recipe's default.
	Discussed string
	// Rules says when to choose each profile, and RulesCause why that cannot be read.
	Rules      template.HTML
	RulesCause string
}

// profileRow is one profile as the table shows it, with a cell for each of profileColumns.
type profileRow struct {
	Name  string
	Cells []profileCell
	// darnOnly is true when the darn recipe is the only one the profile holds settings for.
	darnOnly bool
	// rounds is the sum of the review rounds of every cell.
	rounds int
}

// profileCell is what one profile sets for one recipe.
// It is empty when the profile does not cover the recipe.
type profileCell struct {
	Default bool
	Lines   []string
	// Cause is why the profile's settings for the recipe cannot be read, and empty when they read.
	Cause string
}

// profileConfigs holds the config of each module a cell tells of.
type profileConfigs struct {
	loom   loomengine.Config
	arras  loomengine.TapestryConfig
	motif  loomengine.MotifConfig
	darn   darnengine.Config
	weaver weaverengine.Config
}

// profileStage is what a config says of one reviewed part of a run.
type profileStage struct {
	rounds   *int
	checkers lenses.FanList
	writers  []string
	// ownReviewers is the part's own reviewer list, and reviewers the list a run takes.
	ownReviewers burlerengine.ModelSpecList
	reviewers    burlerengine.ModelSpecList
}

// Smallest implements Panel.
func (profilesPanel) Smallest() Size {
	return Size{Width: 8, Height: 4}
}

// Render implements Panel.
// A table that cannot be shown says why beside the rules, and the other way round.
func (profilesPanel) Render(w io.Writer, request PanelRequest) error {
	markup, err := request.template("profiles.html", profilesTemplate())
	if err != nil {
		return err
	}
	page := profilesPage{Span: len(profileColumns) + 1, Discussed: runprofile.LightProfile}
	for _, column := range profileColumns {
		page.Recipes = append(page.Recipes, column.Recipe)
	}
	// A new task starts from the hub's own values, not from those of the prime's worktree.
	rows, err := profileRows(configengine.Dirs{Board: request.Hub.ConfigDirs.Board})
	if err != nil {
		page.Cause = strings.ReplaceAll(err.Error(), "\n", " ")
	}
	for _, row := range rows {
		if row.darnOnly {
			page.DarnOnly = append(page.DarnOnly, row)
		} else {
			page.Common = append(page.Common, row)
		}
	}
	if page.Rules, err = profileRules(request.Hub); err != nil {
		page.RulesCause = strings.ReplaceAll(err.Error(), "\n", " ")
	}
	return markup.Execute(w, page)
}

// profileRules returns the hub's rules for choosing a profile, rendered as HTML.
func profileRules(hub Hub) (template.HTML, error) {
	text, err := stencilstore.Read(fabriclayout.SpecsDir(hub.Path), specs.BoardEntryTypesSpecName)
	if err != nil {
		return "", err
	}
	section, found := markdownSection(string(text), profileRulesHeading)
	if !found {
		return "", fmt.Errorf("%s holds no section %q", specs.BoardEntryTypesSpecName, profileRulesHeading)
	}
	// The rules link to their own headings.
	return renderLinkedMarkdown([]byte(section))
}

// profileRows returns a row for each run profile under dirs, those with the fewest review rounds first.
func profileRows(dirs configengine.Dirs) ([]profileRow, error) {
	profiles, err := runprofile.Load(dirs)
	if err != nil {
		return nil, err
	}
	hubDocuments, err := profileDocuments(dirs)
	if err != nil {
		return nil, err
	}
	var rows []profileRow
	for _, name := range profiles.Names() {
		held := profiles.ByName[name]
		_, holdsDarn := held[shedrun.RecipeDarn]
		row := profileRow{Name: name, darnOnly: holdsDarn && len(held) == 1}
		for _, column := range profileColumns {
			cell := profileCell{Default: profiles.Defaults[column.Recipe] == name}
			block, held, err := profiles.Block(name, column.Recipe)
			if err == nil && held {
				// A run takes the value of a former key name under the new one.
				block, _, err = configreg.MoveRunSettings(block)
			}
			if err == nil && held {
				var rounds int
				cell.Lines, rounds, err = profileLines(hubDocuments, block, column.Recipe, column.Perches)
				row.rounds += rounds
			}
			if err != nil {
				cell.Cause = strings.ReplaceAll(err.Error(), "\n", " ")
			}
			row.Cells = append(row.Cells, cell)
		}
		rows = append(rows, row)
	}
	slices.SortStableFunc(rows, func(a, b profileRow) int { return cmp.Compare(a.rounds, b.rounds) })
	return rows, nil
}

// profileDocuments returns the config document under dirs of each module a cell tells of, by module name.
func profileDocuments(dirs configengine.Dirs) (map[string][]byte, error) {
	documents := map[string][]byte{}
	for _, spec := range []configengine.Spec{
		loomengine.ConfigSpec(), loomengine.TapestryConfigSpec(), loomengine.MotifConfigSpec(),
		darnengine.ConfigSpec(), weaverengine.ConfigSpec(),
	} {
		document, err := configengine.LoadOrTemplate(dirs, spec)
		if err != nil {
			return nil, err
		}
		documents[spec.Name] = document
	}
	return documents, nil
}

// decodeProfileConfigs returns the configs that block, a profile's settings by module name, gives over documents.
// With nil documents, only what the block sets is filled.
func decodeProfileConfigs(documents map[string][]byte, block map[string]any) (profileConfigs, error) {
	var configs profileConfigs
	for module, config := range map[string]any{
		loomengine.ConfigSpec().Name:         &configs.loom,
		loomengine.TapestryConfigSpec().Name: &configs.arras,
		loomengine.MotifConfigSpec().Name:    &configs.motif,
		darnengine.ConfigSpec().Name:         &configs.darn,
		weaverengine.ConfigSpec().Name:       &configs.weaver,
	} {
		if err := yaml.Unmarshal(documents[module], config); err != nil {
			return profileConfigs{}, fmt.Errorf("read the hub's %s config: %w", module, err)
		}
		settings, set := block[module]
		if !set {
			continue
		}
		document, err := yaml.Marshal(settings)
		if err != nil {
			return profileConfigs{}, fmt.Errorf("read the profile's %s settings: %w", module, err)
		}
		if err := yaml.Unmarshal(document, config); err != nil {
			return profileConfigs{}, fmt.Errorf("read the profile's %s settings: %w", module, err)
		}
	}
	return configs, nil
}

// stage returns what the configs say of the part perch of a run of recipe.
func (c profileConfigs) stage(recipe string, perch loomengine.Perch) profileStage {
	var stage profileStage
	switch perch {
	case loomengine.PerchDiscussion:
		own := c.motif.Discussion
		stage = profileStage{rounds: own.MaxBounces, checkers: own.ReviewerFan, writers: []string{own.Model}, ownReviewers: own.ReviewerModel}
	case loomengine.PerchPlan:
		own := c.arras.Plan
		stage = profileStage{rounds: own.MaxBounces, checkers: own.ReviewerFan, writers: []string{own.Model}, ownReviewers: own.ReviewerModel}
	case loomengine.PerchCode:
		own := c.loom.Code
		stage = profileStage{rounds: own.MaxBounces, checkers: own.ReviewerFan, writers: c.weaver.Ladder, ownReviewers: own.ReviewerModel}
		if recipe == shedrun.RecipeDarn {
			stage.writers = []string{c.darn.Writer}
		}
	}
	stage.reviewers = stage.ownReviewers
	if stage.ownReviewers.Unset() {
		stage.reviewers = c.loom.Review.ReviewerModel
	}
	return stage
}

// profileLines returns what block, a profile's settings for recipe, means for a run, and the sum of its review rounds.
// What the block leaves out is the hub's own, from hubDocuments.
// A writer shows only when the block sets it, and a reviewer only when the block sets the list a run takes it from.
func profileLines(hubDocuments map[string][]byte, block map[string]any, recipe string, perches []loomengine.Perch) ([]string, int, error) {
	effective, err := decodeProfileConfigs(hubDocuments, block)
	if err != nil {
		return nil, 0, err
	}
	set, err := decodeProfileConfigs(nil, block)
	if err != nil {
		return nil, 0, err
	}
	var lines []string
	total := 0
	for _, perch := range perches {
		label := strings.ToUpper(string(perch[:1])) + string(perch[1:])
		writerLabel, reviewerLabel := label+" writer", label+" reviewer"
		if len(perches) == 1 {
			writerLabel, reviewerLabel = "Writer", "Reviewer"
		}
		stage, named := effective.stage(recipe, perch), set.stage(recipe, perch)
		rounds := reviewbudget.Resolve(string(perch), effective.loom.Review.MaxBounces, 0, stage.rounds, 0).Soft
		total += rounds
		review := label + " review: " + plainRounds(rounds)
		if perch == loomengine.PerchCode && rounds > 0 {
			review += ", " + plainCheckers(stage.checkers, rounds)
		}
		lines = append(lines, review)
		if writers := plainModels(named.writers); writers != "" {
			lines = append(lines, writerLabel+": "+writers)
		}
		// An empty list is not nil: a block that sets one changes who reviews.
		namesOwn := named.ownReviewers != nil
		namesShared := stage.ownReviewers.Unset() && !set.loom.Review.ReviewerModel.Unset()
		if rounds <= 0 || !namesOwn && !namesShared {
			continue
		}
		// A reviewer list holds one entry per round.
		if reviewers := plainModels(stage.reviewers[:min(rounds, len(stage.reviewers))]); reviewers != "" {
			lines = append(lines, reviewerLabel+": "+reviewers)
		}
	}
	if recipe == shedrun.RecipeDarn {
		lines = append(lines, darnOutcomes(effective.darn)...)
	}
	return lines, total, nil
}

// darnOutcomes returns what darn, the settings a run gets, makes of the run's result beside an ordinary change.
func darnOutcomes(darn darnengine.Config) []string {
	var outcomes []string
	switch {
	case darn.Dossier:
		outcomes = append(outcomes, "Lands no code: its report goes on the board")
	case darn.ReportDir != "":
		outcomes = append(outcomes, "Commits a report under "+darn.ReportDir)
	}
	if darn.NoChange {
		outcomes = append(outcomes, "May change no file")
	}
	return outcomes
}

// plainRounds returns a review's round count in words.
func plainRounds(rounds int) string {
	switch rounds {
	case 0:
		return "none"
	case 1:
		return "1 round"
	}
	return fmt.Sprintf("up to %d rounds", rounds)
}

// plainCheckers returns in words whether any of a review's rounds runs with extra checkers.
// checkers holds one entry per round, whose last one serves every later round.
func plainCheckers(checkers lenses.FanList, rounds int) string {
	within := checkers[:min(rounds, len(checkers))]
	if slices.ContainsFunc(within, func(fan string) bool { return fan != "" }) {
		return "with extra checkers"
	}
	return "without extra checkers"
}

// plainModels returns the models that specs name one after another, in words, and nothing when they name none.
func plainModels(specs []string) string {
	var models []string
	for _, text := range specs {
		if text == "" {
			continue
		}
		model := text
		if spec, err := modelspec.Parse(text); err == nil {
			model = cmp.Or(spec.Alias, spec.Model)
			if effort := spec.Params["effort"]; effort != "" {
				model += " (" + effort + " effort)"
			}
		}
		models = append(models, model)
	}
	return strings.Join(models, ", then ")
}
