// storedtexts.go holds the verbs that print a text the board keeps after its entry has left.
// Each prints it verbatim, with no envelope.
// `raddle` prints the approved proposal that filed a Sketch, and `dossier` the report of a dossier.

package boardcli

import (
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
)

// raddleCommand returns the verb that prints the approved raddle proposal of a Sketch or of an entry filed from it.
// It reads the board that board returns when the verb runs.
func raddleCommand(board func() *boardengine.Board) *cobra.Command {
	return &cobra.Command{
		Use:         "raddle <slug>",
		Short:       "print the approved raddle proposal that filed a Sketch or one of its entries",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to see how a Sketch was split into entries, also after the Sketch has left the board.
Prints its raddle run's approved proposal.yaml, verbatim, with no envelope; the slug is the Sketch's or any its run filed.
It works until prune has removed the Sketch and all it filed, and on another machine once its board pulled the store.
An error for a slug the store does not hold: "lym report raddle" lists the stored Sketches and the removed ones the board's history still shows.

Example:
  lym board raddle my-sketch`,
		Args: cobra.ExactArgs(1),
		RunE: clihelp.WrapRun(func(out io.Writer, args []string) int {
			proposal, found, err := board().RaddleProposal(args[0])
			if err != nil {
				return outputError(out, err.Error())
			}
			if !found {
				return outputError(out, fmt.Sprintf("the raddle store holds no Sketch or filed entry %q: `lym report raddle` lists the stored Sketches and the removed ones the board's history still shows", args[0]))
			}
			return writeText(out, proposal)
		}),
	}
}

// dossierCommand returns the verb that prints the whole report of a dossier.
// It reads the board that board returns when the verb runs.
func dossierCommand(board func() *boardengine.Board) *cobra.Command {
	return &cobra.Command{
		Use:         "dossier <slug>",
		Short:       "print the whole report of a dossier, also after it has left the board",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to read the study an entry came from: the entry's "dossiers" holds the slug.
Prints the report verbatim, with no envelope.
Once an entry names the dossier, the report is kept until prune finds neither the dossier nor an entry naming it on the board.

Example:
  lym board dossier my-study`,
		Args: cobra.ExactArgs(1),
		RunE: clihelp.WrapRun(func(out io.Writer, args []string) int {
			report, found, err := board().DossierReport(args[0])
			if err != nil {
				return outputError(out, err.Error())
			}
			if !found {
				return outputError(out, fmt.Sprintf("no dossier %q is on the board and no report of it is stored: read the slug in the \"dossiers\" of the entry that came from it, with `lym board get`", args[0]))
			}
			return writeText(out, report)
		}),
	}
}

// writeText writes text to out as it is and returns the exit code.
func writeText(out io.Writer, text []byte) int {
	if _, err := out.Write(text); err != nil {
		return outputError(out, err.Error())
	}
	return 0
}
