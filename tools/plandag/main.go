// Command plandag reads a plan directory and draws its cards as a dependency graph.
// The graph shows which cards the plan could run in parallel.
//
//	go run ./tools/plandag <plan-dir>
//	go run ./tools/plandag -out .scratch/dag ../some-pair/_lym/plan
//
// The two launchers beside this file, plandag.sh and plandag.cmd, are the intended entry points.
// Each takes the plan directory, relative or absolute,
// and writes into .scratch/plandag under the repository root, overwriting the fixed file names on every run.
//
// A plan with no language: key is read as a go plan, whatever hub it is from.
//
// The tool builds a matrix with one row per card and one column per ref any card names:
// a glyph, `plan:` handle, file or directory.
// A `plan:` handle a card creates and the glyph a later card names for the same member share a column.
// A cell is C when the card changes the ref, naming it under a type label other than Extends.
// It is E when the card names the ref only under Extends, and U when only under Uses.
//
// A later card depends on an earlier one when an overlapping column pair conflicts.
// Two uses never conflict.
// Two E cells conflict only when both cards fence a verbatim PATTERN.md line for one entry ID.
// Two columns overlap when they are equal;
// or when both are member glyphs of one unit and one names a member of the other, so `pkg#T` and `pkg#T.M` overlap.
// Edges run in plan order, earlier card to later, so the graph is acyclic.
// Cards with no path between them are independent:
// the report's levels table groups cards by the longest chain ending at each,
// and the cards of one level could run in parallel.
//
// -out receives three files:
// plandag.md, the report holding the levels table, each card's direct dependencies and the matrix;
// plandag.dot, the transitively reduced graph, an edge drawn dashed when one of its cards only uses the shared ref;
// and plandag.svg, rendered with `dot -Tsvg` when dot is on PATH.
// Without dot on PATH the tool says so and names the command that renders the DOT file.
//
// -additive-guess adds one report line giving the critical path and the best speedup, without the guess and with it.
// With the guess, an overlapping column pair with no use on either side makes no edge
// when either column is guessed additive; a column some card labels Extends is never guessed.
// The speedup is cards divided by critical path.
// A column is guessed additive when it is a path or self glyph of one of these:
// a doc.go, PATTERN.md, anything under docs/, or anything under contracts/specs/;
// a member glyph whose last dotted name segment starts with wire or is addWeftVerbs is guessed additive too.
// The guess never changes the DOT file or the rest of the report.
// The report's legends name E only when some card has an E cell.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/planparser"
)

// main reads the command line and writes the plan's report and graph files.
func main() {
	out := flag.String("out", ".scratch/plandag", "directory receiving plandag.md, plandag.dot and plandag.svg")
	additiveGuess := flag.Bool("additive-guess", false, "also report the critical path and best speedup with additive-looking shared columns ignored")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "usage: plandag [-out dir] [-additive-guess] <plan-dir>")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() != 1 {
		flag.Usage()
		os.Exit(2)
	}

	dotBinary, err := exec.LookPath("dot")
	if err != nil {
		dotBinary = ""
	}
	if err := run(flag.Arg(0), *out, dotBinary, *additiveGuess, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "plandag:", err)
		os.Exit(1)
	}
}

// run parses the plan at planDir and writes its report and DOT graph into outDir, printing each written path to stdout.
// It renders the SVG through dotBinary, and with dotBinary empty prints that no SVG was rendered and how to render it.
// With additiveGuess set the report also carries the critical path and speedup under the additive guess;
// the DOT graph is the plain one either way.
func run(planDir, outDir, dotBinary string, additiveGuess bool, stdout io.Writer) error {
	plan, err := planparser.ParsePlan(langtable.HubWithLanguages, planDir)
	if err != nil {
		return err
	}
	graph := buildCardGraph(plan, false)
	var guessed *cardGraph
	if additiveGuess {
		guessedGraph := buildCardGraph(plan, true)
		guessed = &guessedGraph
	}

	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	reportPath := filepath.Join(outDir, "plandag.md")
	if err := os.WriteFile(reportPath, []byte(renderMarkdown(graph, guessed, planDir)), 0o644); err != nil {
		return err
	}
	fmt.Fprintln(stdout, reportPath)
	dotPath := filepath.Join(outDir, "plandag.dot")
	if err := os.WriteFile(dotPath, []byte(renderDOT(graph)), 0o644); err != nil {
		return err
	}
	fmt.Fprintln(stdout, dotPath)

	svgPath := filepath.Join(outDir, "plandag.svg")
	if dotBinary == "" {
		fmt.Fprintf(stdout, "dot is not on PATH, so no SVG was rendered; render it with: dot -Tsvg -o %s %s\n", svgPath, dotPath)
		return nil
	}
	render := exec.Command(dotBinary, "-Tsvg", "-o", svgPath, dotPath)
	if output, err := render.CombinedOutput(); err != nil {
		return fmt.Errorf("dot -Tsvg: %w: %s", err, output)
	}
	fmt.Fprintln(stdout, svgPath)
	return nil
}
