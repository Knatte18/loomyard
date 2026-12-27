// picklists.go builds the read-only verbs that print what a session reads to fill in an entry:
// labels, profiles, entry-types and the board policy's topics.

package boardcli

import (
	"io"

	"github.com/Knatte18/loomyard/contracts/specs"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/runprofile"
	"github.com/Knatte18/loomyard/internal/specverb"
	"github.com/spf13/cobra"
)

// pickListCommands builds the labels, profiles and entry-types verbs and the policy group.
// The verbs read `config`, `profiles` and `location` when they run, after the configuration is resolved.
// `location` may return nil under --board-path.
func pickListCommands(config *boardengine.Config, profiles func() (runprofile.Profiles, error),
	location func() *lymcwd.Location) []*cobra.Command {
	labelsCmd := &cobra.Command{
		Use:         "labels",
		Short:       "print the configured types and labels with their descriptions, to pick an entry's labels",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Print the type labels and the other labels configured in board.yaml, each list in file order
with its descriptions. An empty list prints as []. Takes no payload.
Every board also has the types user, for a step or decision only the operator can take, chore, which every note with recur takes,
and sketch and dossier, which only lym writes.
Add a label with "lym config board --set labels.<name>=<description>", or edit both maps with "lym config board".

Output:
  {"ok":true,"types":[{"label":"bug","description":"..."}],"labels":[{"label":"quarry","description":"..."}]}

Example:
  lym board labels`,
		Args: cobra.NoArgs,
		RunE: clihelp.WrapRun(func(out io.Writer, args []string) int {
			return output.Ok(out, map[string]any{
				"types":  labelEntries(config.Types),
				"labels": labelEntries(config.Labels),
			})
		}),
	}

	profilesCmd := &cobra.Command{
		Use:         "profiles",
		Short:       "print the hub's run profiles with their settings and each recipe's default, to pick a task's profile",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Print every run profile in the hub's profiles.yaml, in name order, with its settings:
one block per recipe, each module name to config keys, the shape of a task's run_settings. An empty list prints as [].
Seed-Child writes only the task recipe's block; defaults maps a recipe to the profile its task takes naming none, a discussed task taking light instead.
docs, research, groundwork, driver and evaluation are darn-only; "lym board entry-types" says when to choose each profile.
Takes no payload. Edit the profiles with "lym config profiles".

Output:
  {"ok":true,"defaults":{"tapestry":"light"},"profiles":[{"name":"light","settings":{"tapestry":{"arras":{"plan":{"max_bounces":1}}}}}]}

Example:
  lym board profiles`,
		Args: cobra.NoArgs,
		RunE: clihelp.WrapRun(func(out io.Writer, args []string) int {
			loaded, err := profiles()
			if err != nil {
				return outputError(out, err.Error())
			}
			entries := []map[string]any{}
			for _, name := range loaded.Names() {
				entries = append(entries, map[string]any{"name": name, "settings": loaded.ByName[name]})
			}
			return output.Ok(out, map[string]any{"profiles": entries, "defaults": loaded.Defaults})
		}),
	}

	entryTypesCmd := specverb.Command("entry-types",
		"print the rule set for each entry type's task, recipe and profile, and for paths and waits",
		`Print the hub's copy of the rule set for what a board entry of each type becomes as a task:
its recipe and profile, the profiles to choose from, how notes bundle into tasks,
and when one task waits on another over the paths both change.
Every session that makes, promotes, bundles or changes a task follows it.
The rule set is the spec `+specs.BoardEntryTypesSpecName+`, read at call time from the hub's specs directory.
It prints as markdown, not JSON; an error prints as JSON. Takes no payload.

Example:
  lym board entry-types`,
		specs.BoardEntryTypesSpecName, specHubOf(location))

	return []*cobra.Command{labelsCmd, profilesCmd, entryTypesCmd, policyCommand(location)}
}

// labelEntries returns labels for JSON output, an empty list rather than null when there are none.
func labelEntries(labels []boardengine.Label) []boardengine.Label {
	if labels == nil {
		return []boardengine.Label{}
	}
	return labels
}
