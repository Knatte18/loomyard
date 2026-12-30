// remover.go holds the registry of the code behind each import remover kind.

package unusedimports

import (
	"fmt"
	"os/exec"
	"slices"

	"github.com/Knatte18/loomyard/internal/dotnetimpact"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/sourceformat"
)

// removal is a program that removes unused imports and the files it removes them from.
type removal struct {
	// words are the program and the arguments that come before the files.
	words []string
	files []string
	// env are the NAME=value entries the program gets on top of the caller's environment.
	env []string
	// about names what the run covers, in a note.
	about string
}

// remover is the code behind one import remover kind; a kind that removes nothing leaves the field nil.
type remover struct {
	// removals splits files, slash paths under root, into the removals that rewrite them in place.
	// Each skip says why some of the files are in no run.
	removals func(root string, files []string) (runs []removal, skips []string)
}

// removers maps each import remover kind to the code that removes a source file's unused imports.
var removers = map[langtable.ImportRemoverKind]remover{
	langtable.ImportRemoverNone:        {},
	langtable.ImportRemoverDotnetStyle: {removals: dotnetStyleRemovals},
}

// unusedUsingDiagnostic is the .NET code-style diagnostic of a using directive no code needs.
const unusedUsingDiagnostic = "IDE0005"

// dotnetStyleRemovals returns one `dotnet format style` removal per project that holds some of files.
func dotnetStyleRemovals(root string, files []string) ([]removal, []string) {
	program, err := exec.LookPath(sourceformat.DotnetProgram)
	if err != nil {
		return nil, []string{"no " + sourceformat.DotnetProgram + " program is on PATH"}
	}
	env := make([]string, 0, len(proc.BuildServerOffEnv))
	for _, variable := range proc.BuildServerOffEnv {
		env = append(env, variable.Name+"="+variable.Value)
	}
	var projects []string
	filesOf := map[string][]string{}
	var skips []string
	for _, file := range files {
		project, reason := dotnetimpact.NearestProject(root, file)
		if reason != "" {
			skips = append(skips, reason)
			continue
		}
		if !slices.Contains(projects, project) {
			projects = append(projects, project)
		}
		filesOf[project] = append(filesOf[project], file)
	}
	runs := make([]removal, 0, len(projects))
	for _, project := range projects {
		// The run is told its project, since a directory that holds several projects or solutions names none by itself.
		// The diagnostic's severity is hidden unless the repository's editorconfig raises it,
		// and a run that asks for any higher severity then removes nothing and still exits 0.
		words := []string{program, "format", "style", project, "--diagnostics", unusedUsingDiagnostic, "--severity", "hidden", "--include"}
		runs = append(runs, removal{words: words, files: filesOf[project], env: env, about: fmt.Sprintf("%s format style over %s", sourceformat.DotnetProgram, project)})
	}
	return runs, skips
}
