// autonomytable.go implements `lym beam autonomy`.
// It prints a worktree's autonomy level beside the settlement table's action rows as the worktree resolves them.

package beamcli

import (
	"context"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// autonomyView is the result of `beam autonomy`: the worktree it read, the level it reads, and the resolved table.
type autonomyView struct {
	// Worktree names the worktree whose level was read.
	Worktree string `json:"worktree"`
	// Level is the worktree's level, or off when the level did not read.
	Level string `json:"level"`
	// Read reports whether the level read;
	// when it did not, every row is taken at its off cell.
	Read bool `json:"read"`
	// Inherited reports whether the level comes from above the worktree rather than from its own files.
	Inherited bool `json:"inherited"`
	// From names the place the level comes from, the worktree itself for a level of its own.
	// It is empty when the level did not read.
	From string `json:"from,omitempty"`
	// Table is the settlement table's resolved action rows as one markdown table, every config key named in full.
	Table string `json:"table"`
	// Cells holds every row's resolved cell at every level, in the order of the table.
	Cells []autonomyCellView `json:"cells"`
	// Refused holds each override read as unset, with its way forward.
	Refused []autonomyRefusedView `json:"refused"`
	// Unread holds each place that may hold overrides but did not read, with its way forward.
	Unread []autonomyUnreadView `json:"unread_places"`
}

// autonomyCellView is one resolved cell of the table in the JSON output.
type autonomyCellView struct {
	// Row is the id of the cell's action row.
	Row string `json:"row"`
	// Level is the cell's autonomy level.
	Level string `json:"level"`
	// Verdict is who takes the action at the level, as the worktree resolves it.
	Verdict string `json:"verdict"`
	// Shipped is the verdict the table ships for the cell.
	Shipped string `json:"shipped"`
	// Source names the place of the override that decided the cell; empty when none did.
	Source string `json:"source,omitempty"`
	// UnreadPlace names the unread place that narrowed the cell; empty when none did.
	UnreadPlace string `json:"unread_place,omitempty"`
}

// autonomyRefusedView is a refused override in the JSON output.
type autonomyRefusedView struct {
	// Name is the cell's name as written in the place that set it.
	Name string `json:"name"`
	// Value is the verdict text the place gave the cell.
	Value string `json:"value"`
	// Source names the place that set it.
	Source string `json:"source"`
	// WayForward names the verdicts the cell allows, or says it takes no override.
	WayForward string `json:"way_forward"`
}

// autonomyUnreadView is an unread place in the JSON output.
type autonomyUnreadView struct {
	// Place names the file or place that did not read.
	Place string `json:"place"`
	// WayForward names how to make the place read.
	WayForward string `json:"way_forward"`
}

// autonomyCmd returns the `beam autonomy` verb.
func autonomyCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "autonomy",
		Short:       "print this worktree's autonomy level and the resolved table of what each level lets the orch decide",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Prints the worktree's ` + autonomyName() + ` level, read as a run reads it, and the
resolved settlement table's action rows: one row per kind of decision, one column per
level. A cell names who takes the action: the operator, the orch or the
autonomy module. A run's stops have no row, since the orch
settles those of the runs it parents at every level. A cell reading
"orch, reports" has the orch take the action and report it to the operator
afterwards. A cell an override set names the place that set it and its shipped
verdict, and a cell narrowed because a place did not read names that place.
A refused override and an unread place are listed after the table with their ways
forward. The last column names what enforces each row: code, or the text that
holds it. A level that did not read prints off with read false.
"inherited" says whether the level comes from above the worktree or is its own,
and "from" names the place it comes from. It writes nothing.

It runs from the prime or a beam.

Example:
  lym beam autonomy`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runVerb(cmd, func(_ context.Context, acting string, prime *lymcwd.Location) (any, error) {
				return readAutonomy(prime, acting)
			})
		},
	}
}

// readAutonomy returns the autonomy reading of the worktree named acting in the hub of prime, with the resolved table.
// A level that did not read reads as off.
func readAutonomy(prime *lymcwd.Location, acting string) (*autonomyView, error) {
	state, refusal := hubgeom.ReadAutonomyState(prime, acting)
	return autonomyViewOf(state), refusal
}

// autonomyViewOf builds the view of a worktree from its autonomy state.
func autonomyViewOf(state hubgeom.AutonomyState) *autonomyView {
	reading := state.Reading
	view := &autonomyView{
		Worktree:  state.Worktree,
		Level:     string(reading.Level),
		Read:      reading.Read,
		Inherited: state.Inherited(),
		From:      state.From,
		Table:     autonomyTable(reading),
	}
	for _, cell := range stopclass.ResolveCells(reading) {
		view.Cells = append(view.Cells, autonomyCellView{
			Row:         string(cell.Action),
			Level:       string(cell.Level),
			Verdict:     string(cell.Verdict),
			Shipped:     string(cell.Shipped),
			Source:      cell.Source,
			UnreadPlace: cell.UnreadPlace,
		})
	}
	for _, refused := range reading.Refused {
		view.Refused = append(view.Refused, autonomyRefusedView{
			Name: refused.Name, Value: refused.Value, Source: refused.Source, WayForward: refused.WayForward,
		})
	}
	for _, unread := range reading.Unread {
		view.Unread = append(view.Unread, autonomyUnreadView{Place: unread.Place, WayForward: unread.WayForward})
	}
	return view
}

// autonomyTable returns the settlement table's action rows, resolved by the reading, as one markdown table.
// Every config key is named in full.
func autonomyTable(reading stopclass.Reading) string {
	return stopclass.RenderActions(hubgeom.AutonomyTableKeys(), reading)
}
