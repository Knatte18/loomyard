// preset.go — the lym config preset verb, which writes a language row's preset into the hub's config.

package configcli

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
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
		Long: "Can be used to give a hub a language's usual gate, tests and review settings in one step.\n\n" +
			"It writes the language's preset, such as its entry in\n" +
			"gate.languages with any shared build, a test tier, the inert paths, the refused\n" +
			"raw test runs and the review lens set. Each key goes into the hub's default\n" +
			"layer as `lym config <module> --layer default --set` writes it, replacing\n" +
			"its value, and is committed in " + fabriclayout.BoltDirName + ".\n" +
			"In a hub that has another language, the language joins gate.languages with any\n" +
			"build of its preset and gets a tier of its own, which each gate key that runs the\n" +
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
// Their values are fitted to the hub's config as it stands inside that write,
// so a language another writer added since the call began stays.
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
	var written []langtable.PresetModule
	var beside, tiers, wholeHub []string
	for i, part := range row.Preset {
		var fitted hubPresetModule
		result := writeHubWide(dirs, modules[i], func(boardDirs configengine.Dirs, spec configengine.Spec, layer configengine.Layer) error {
			var err error
			if fitted, err = presetModuleForHub(dirs.board, language, part); err != nil {
				return fmt.Errorf("fit the preset to the languages the hub has: %w", err)
			}
			return setPairs(pairsOf(fitted.PresetModule))(boardDirs, spec, layer)
		}, commit)
		if failure := result.failure(); failure != "" {
			return output.ErrFields(out, fmt.Sprintf("the %s preset stopped at the %s config: %s; "+
				"way forward: correct what the error names, then run lym config preset %s again, which writes every key of the preset anew",
				language, part.Module, failure, language), map[string]any{"written": moduleNames(written)}), written
		}
		written = append(written, fitted.PresetModule)
		// Only the gate's part has tiers, and the languages it was fitted beside are the ones those tiers stand beside.
		if len(fitted.tiers) > 0 {
			beside, tiers = fitted.beside, fitted.tiers
		}
		wholeHub = append(wholeHub, fitted.wholeHub...)
	}
	envelope := map[string]any{
		"language": language,
		"message": fmt.Sprintf("wrote the %s preset into the hub's %s config and committed each in %s",
			language, strings.Join(moduleNames(written), ", "), fabriclayout.BoltDirName),
		"written": moduleNames(written),
	}
	if len(beside) > 0 {
		envelope["beside"], envelope["tiers"] = beside, tiers
		message := fmt.Sprintf("%s beside %s, with its tests in %s; the tests and builds of %s are unchanged",
			envelope["message"], strings.Join(beside, ", "), strings.Join(tiers, ", "), strings.Join(beside, ", "))
		if len(wholeHub) > 0 {
			message += "; set for the whole hub: " + strings.Join(wholeHub, ", ")
		}
		envelope["message"] = message
	}
	return output.Ok(out, envelope), written
}

// pairsOf returns the settings of module as the pairs a config set takes, in order.
func pairsOf(module langtable.PresetModule) []yamlengine.KV {
	pairs := make([]yamlengine.KV, len(module.Settings))
	for i, setting := range module.Settings {
		pairs[i] = yamlengine.KV{Key: setting.Key, Value: setting.Value}
	}
	return pairs
}

// moduleNames returns the names of modules in order, an empty list for none.
func moduleNames(modules []langtable.PresetModule) []string {
	names := make([]string, len(modules))
	for i, module := range modules {
		names[i] = module.Module
	}
	return names
}
