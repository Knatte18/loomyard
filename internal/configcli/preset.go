// preset.go — the lym config preset verb, which writes a language row's preset into the hub's config.

package configcli

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/sandboxhub"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// presetCommand returns the cobra command for lym config preset.
func presetCommand() *cobra.Command {
	languages := presetLanguages(langtable.Shipped())
	cmd := &cobra.Command{
		Use:         "preset <language>",
		Short:       "write the hub config of a language, for a new hub or beside the languages a hub has",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Args:        cobra.ExactArgs(1),
		ValidArgs:   languages,
		Long: "preset writes the hub config a new hub of one language starts from,\n" +
			"or adds the language to a hub that has others:\n" +
			"the preset of the language's row in the language table, such as its entry in\n" +
			"gate.languages with the shared build, a test tier, the inert paths, the refused\n" +
			"raw test runs and the review lens set. Each module's keys are written into the hub's default\n" +
			"layer as `lym config <module> --layer default --set` writes them, replacing\n" +
			"the value a key held, and committed in " + fabriclayout.BoltDirName + ".\n" +
			"In a hub that has another language, the language joins gate.languages with its\n" +
			"build and gets a tier of its own, which each gate key that runs the\n" +
			"lowest tier, itself or through a tier that covers it, then lists too. The\n" +
			"other languages' tiers run as before, and one that named no language gets the\n" +
			"scoper it had. Their builds and the inert paths stay as they are,\n" +
			"and the lists both have, such as the lens set and the skills, hold both. A\n" +
			"preset's single-value keys of other modules, such as shuttle.deny_python,\n" +
			"act on the whole hub. Running it again adds no second tier, unless the\n" +
			"language's tier was made manual since: a manual tier is left as it is.\n" +
			"It runs from the hub's prime worktree, outside a task session.\n" +
			"A dev build writes it only in a hub that is its sandbox.\n" +
			"Afterwards set what the preset cannot know, such as the directories a tier's\n" +
			"whole run tests.\n\n" +
			"Languages with a preset: " + strings.Join(languages, ", ") + ".",
	}
	why := cmd.Flags().String("why", "", "the reason for this change, recorded in the hub's event record")
	cmd.RunE = clihelp.WrapRunCtx(func(ctx context.Context, out io.Writer, args []string) int {
		return runPreset(ctx, out, args[0], *why)
	})
	return cmd
}

// runPreset runs lym config preset for language from the worktree the cwd in ctx resolves to,
// and returns the exit code.
// Each module it wrote then re-renders the board when the write may change a value the board's settings show.
func runPreset(ctx context.Context, out io.Writer, language, why string) int {
	l, _, commit, err := resolveReal(ctx)
	if err != nil {
		return output.Err(out, err.Error())
	}
	dirs := dirsOf(l)
	// A preset's values are the binary's own, and a worktree of no hub meets the preset's own refusal.
	if dirs.board != "" {
		if refusal := sandboxhub.RefuseDevBuild(l.HubPath); refusal != nil {
			return output.Err(out, refusal.Error())
		}
	}
	dirs.hubWriteGuard = realHubWriteGuard(l)
	dirs.why = why
	code, written := applyPreset(dirs, out, langtable.Shipped(), language, commit)
	for _, module := range written {
		refreshBoardAfterWrite(l, module.Module, module.Keys())
	}
	return code
}

// presetLanguages returns the names of the table's rows that hold a preset, in file order.
func presetLanguages(languages langtable.Table) []string {
	var names []string
	for _, row := range languages.Rows() {
		if len(row.Preset) > 0 {
			names = append(names, row.Name)
		}
	}
	return names
}

// applyPreset writes the preset of the row named language into the hub's default layer, module by module in its order.
// Each module's keys are one write to its hub file, checked and committed as a --set there is.
// In a hub that has other languages, the language is added beside them,
// and the envelope names them, its tiers and the keys that act on the whole hub.
// It stops at the first module whose write fails or is not committed,
// and the refusal names the modules already written.
// It returns the modules it wrote.
func applyPreset(dirs configDirs, out io.Writer, languages langtable.Table, language string, commit hubCommitFunc) (int, []langtable.PresetModule) {
	row, _ := languages.Lookup(language)
	if len(row.Preset) == 0 {
		return output.Err(out, fmt.Sprintf("the language %q has no preset; way forward: lym config preset with one of %s, "+
			"or set each key with lym config <module> --layer default --set from the hub's prime worktree",
			language, strings.Join(presetLanguages(languages), ", "))), nil
	}
	if dirs.board == "" {
		return output.Err(out, "lym config preset writes a hub's config, and this worktree belongs to no hub; "+
			"way forward: run it from the prime worktree of the hub to set up"), nil
	}
	modules := make([]configreg.Module, len(row.Preset))
	for i, part := range row.Preset {
		module, ok := configreg.Lookup(part.Module)
		if !ok {
			panic(fmt.Sprintf("configcli: the %s preset names the config module %s, which the registry lacks", language, part.Module))
		}
		modules[i] = module
	}
	for _, module := range modules {
		if exitCode, refused := dirs.refuseHubWrite(out, module.Name); refused {
			return exitCode, nil
		}
	}
	preset, err := presetForHub(dirs.board, row)
	if err != nil {
		return output.Err(out, fmt.Sprintf("the %s preset wrote nothing, since the languages the hub has cannot be read: %v; "+
			"way forward: take the step the error names, then run lym config preset %s again", language, err, language)), nil
	}
	var written []langtable.PresetModule
	for i, part := range preset.Preset {
		pairs := make([]yamlengine.KV, len(part.Settings))
		for j, setting := range part.Settings {
			pairs[j] = yamlengine.KV{Key: setting.Key, Value: setting.Value}
		}
		result := writeHubWide(dirs, modules[i], setPairs(pairs), commit)
		if failure := result.failure(); failure != "" {
			return output.ErrFields(out, fmt.Sprintf("the %s preset stopped at the %s config: %s; "+
				"way forward: correct what the error names, then run lym config preset %s again, which writes every key of the preset anew",
				language, part.Module, failure, language), map[string]any{"written": moduleNames(written)}), written
		}
		written = append(written, part)
	}
	envelope := map[string]any{
		"language": language,
		"message": fmt.Sprintf("wrote the %s preset into the hub's %s config and committed each in %s",
			language, strings.Join(moduleNames(written), ", "), fabriclayout.BoltDirName),
		"written": moduleNames(written),
	}
	if len(preset.beside) > 0 {
		envelope["beside"], envelope["tiers"] = preset.beside, preset.tiers
		message := fmt.Sprintf("%s beside %s, with its tests in %s; the tests and builds of %s are unchanged",
			envelope["message"], strings.Join(preset.beside, ", "), strings.Join(preset.tiers, ", "), strings.Join(preset.beside, ", "))
		if len(preset.wholeHub) > 0 {
			message += "; set for the whole hub: " + strings.Join(preset.wholeHub, ", ")
		}
		envelope["message"] = message
	}
	return output.Ok(out, envelope), written
}

// moduleNames returns the names of modules in order, an empty list for none.
func moduleNames(modules []langtable.PresetModule) []string {
	names := make([]string, len(modules))
	for i, module := range modules {
		names[i] = module.Module
	}
	return names
}
