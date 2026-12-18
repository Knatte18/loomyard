// releaseoffers.go holds `lym board release-offers`, a read-only verb.
// It prints the draft releases the autonomy module of the worktree it runs in offers the orch.

package boardcli

import (
	"io"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/autonomyengine"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// releaseOffersCommand builds `release-offers` over the board board returns.
// It reads the config and worktree *config and *location hold once PersistentPreRunE resolved them.
func releaseOffersCommand(board func() *boardengine.Board, config *boardengine.Config, location **lymcwd.Location) *cobra.Command {
	return &cobra.Command{
		Use:         "release-offers",
		Short:       "print the draft releases the worktree's autonomy module offers the orch",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Print the releases of draft tasks the autonomy module of the worktree the verb runs in offers the orch.
Takes no payload, and writes nothing.

A draft task under the worktree's beam qualifies when it stands under no park, the raddle store lists it
as no filed task, and the release-draft row gives the orch the release at its own level;
a draft task labelled feature also needs the feature-note row to give the orch that release.
A task of a project other than a done project, a beam or the project ` + boardKeyName(boardengine.BundledFixesProjectKey) + ` names
is offered only through its project, once every draft member qualifies and the project's own level does too.

Prints {"offers", "drafts", "parked"}. Each offer names its "slug", whether it is a "project", its draft "tasks",
each task's "depends_on" and its "waits", the tasks sharing a module label with it that run or stand released,
and the "revised" time of the slug and of each task, which offers the release again once it changes.
"drafts" names every entry that is a draft task or a project with a draft member task,
and "parked" each of those a park holds.

Examples:
  lym board release-offers`,
		Args: cobra.NoArgs,
		RunE: clihelp.WrapRun(func(out io.Writer, args []string) int {
			return releaseOffers(out, board(), *config, *location)
		}),
	}
}

// releaseOffers prints the plan of the releases the autonomy module of location's worktree offers the orch.
// It reads each entry's level from the entry's board chain.
func releaseOffers(out io.Writer, board *boardengine.Board, config boardengine.Config, location *lymcwd.Location) int {
	if location == nil {
		return outputError(out, "the release offers are planned only from a hub worktree, not under --board-path: run the verb from a worktree of the hub")
	}
	prime, err := hubgeom.PrimeWithoutGit(location)
	if err != nil {
		return outputError(out, err.Error())
	}
	beam := ""
	if location.WorktreeName != prime.WorktreeName {
		beam = location.WorktreeName
	}
	level := func(slug string) stopclass.Reading {
		reading, _ := hubgeom.AutonomyWithRefusal(location, slug)
		return reading
	}
	plan, err := autonomyengine.PlanReleases(board, config, beam, level)
	if err != nil {
		return outputError(out, err.Error())
	}
	return output.Ok(out, map[string]any{"offers": plan.Offers, "drafts": plan.Drafts, "parked": plan.Parked})
}
