// preset.go — the lym config preset verb, which writes a language row's preset into the hub's config.
//
// Each module of the preset is one write to the module's file at the board dir, committed in the Bolt checkout.

package configcli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// presetCommand returns the cobra command for lym config preset.
func presetCommand() *cobra.Command {
	languages := presetLanguages(langtable.Shipped())
	cmd := &cobra.Command{
		Use:         "preset <language>",
		Short:       "write the hub config a new hub of a language starts from",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Args:        cobra.ExactArgs(1),
		ValidArgs:   languages,
		Long: "preset writes the hub config a new hub of one language starts from:\n" +
			"the preset of the language's row in the language table, such as the scoper,\n" +
			"the shared build, a test tier, the inert paths, the refused raw test runs and\n" +
			"the review lens set. Each module's keys are written into the hub's default\n" +
			"layer as `lym config <module> --layer default --set` writes them, replacing\n" +
			"the value a key held, and committed in " + fabriclayout.BoltDirName + ".\n" +
			"It runs from the hub's prime worktree, outside a task session.\n" +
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

// runPreset runs lym config preset for language from the worktree the cwd in ctx resolves to.
// Each module it wrote then re-renders the board when the write may change a value the board's settings show.
func runPreset(ctx context.Context, out io.Writer, language, why string) int {
	l, _, commit, err := resolveReal(ctx)
	if err != nil {
		return output.Err(out, err.Error())
	}
	dirs := dirsOf(l)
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
// Each module's keys are one write to its hub file, checked by the module's loader and committed as a --set there is.
// A language with no preset, a worktree of no hub and a write the guard refuses are refused before any write.
// It stops at the first module whose write fails or is not committed,
// and the refusal names the modules already written.
// A committed module whose failed push was recorded counts as written, and the envelope's notice field carries the error.
// It returns the modules it wrote.
// A preset naming a module the registry lacks is a defect of the table, and it panics before any write.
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
	var unpushed []string
	// envelope adds the written modules and any failed push to the fields of the verb's answer.
	envelope := func(fields map[string]any) map[string]any {
		fields["written"] = moduleNames(written)
		if len(unpushed) > 0 {
			fields["notice"] = strings.Join(unpushed, "; ")
		}
		return fields
	}
	for i, part := range row.Preset {
		pairs := make([]yamlengine.KV, len(part.Settings))
		for j, setting := range part.Settings {
			pairs[j] = yamlengine.KV{Key: setting.Key, Value: setting.Value}
		}
		result := writeHubWide(dirs, modules[i], setPairs(pairs), commit)
		// A push runs only once the commit landed, so a failed push leaves the module written.
		var pushFailed *fabricengine.PushFailedError
		if result.writeErr == nil && errors.As(result.commitErr, &pushFailed) {
			unpushed = append(unpushed, fmt.Sprintf("the %s config is committed in %s but not pushed: %v",
				part.Module, fabriclayout.BoltDirName, result.commitErr))
		} else if failure := result.failure(); failure != "" {
			return output.ErrFields(out, fmt.Sprintf("the %s preset stopped at the %s config: %s; "+
				"way forward: correct what the error names, then run lym config preset %s again, which writes every key of the preset anew",
				language, part.Module, failure, language), envelope(map[string]any{})), written
		}
		written = append(written, part)
	}
	return output.Ok(out, envelope(map[string]any{
		"language": language,
		"message": fmt.Sprintf("wrote the %s preset into the hub's %s config and committed each in %s",
			language, strings.Join(moduleNames(written), ", "), fabriclayout.BoltDirName),
	})), written
}

// moduleNames returns the names of modules in order, an empty list for none.
func moduleNames(modules []langtable.PresetModule) []string {
	names := make([]string, len(modules))
	for i, module := range modules {
		names[i] = module.Module
	}
	return names
}
