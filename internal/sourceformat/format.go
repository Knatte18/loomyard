// format.go implements Format, which rewrites named source files to their language's canonical formatting.
// It also holds the registry of the code behind each formatter kind.

package sourceformat

import (
	"bytes"
	"context"
	"fmt"
	"go/format"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/dotnetimpact"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/tentrun"
)

// toolTimeout bounds one formatting program's run, so a hung formatter cannot hold a row.
const toolTimeout = 5 * time.Minute

// formatter is the code behind one formatter kind;
// a kind that ships no formatter sets no field, and any other sets one of source, runs and rewrite.
type formatter struct {
	// source formats one file's bytes in-process.
	source func(source []byte) ([]byte, error)
	// runs splits files, slash paths under root, into the programs that rewrite them in place, each with its files.
	// Each skip names why some of the files are in no run;
	// with neither a run nor a skip, nothing is formatted or noted.
	runs func(root string, files []string) (runs []toolRun, skips []toolSkip)
	// rewrite formats files of language, some of request's, in place.
	// It returns a note per skip or failure.
	rewrite func(ctx context.Context, request Request, language string, files []string) []string
	// literals returns the source texts of the string literals in one UTF-8 file.
	// It is set beside the formatter for a language whose strings keep the line breaks of the source,
	// so that a change of line breaks can change what the code does.
	literals func(source []byte) []string
}

// formatters maps each formatter kind to the code that formats a source file of it.
var formatters = map[langtable.FormatterKind]formatter{
	langtable.FormatterNone:             {},
	langtable.FormatterGoFormat:         {source: format.Source},
	langtable.FormatterRuffFormat:       {runs: ruffRuns},
	langtable.FormatterNodePackage:      {runs: singleRun(nodePackageTool)},
	langtable.FormatterDotnetWhitespace: {runs: singleRun(dotnetWhitespaceTool), literals: dotnetimpact.StringLiterals},
	langtable.FormatterRustfmt:          {rewrite: formatCrateFiles},
}

// toolRun is a formatting program and the files it formats.
type toolRun struct {
	program string
	// args come before the files.
	args  []string
	files []string
}

// toolSkip is why a number of files are left unformatted.
type toolSkip struct {
	reason string
	files  int
}

// singleRun returns the runs function of a kind that formats every file of the worktree at root with one program.
// tool answers that program and the arguments that come before the files.
// An empty program formats nothing, and a non-empty reason then names why.
func singleRun(tool func(root string) (program string, args []string, reason string)) func(string, []string) ([]toolRun, []toolSkip) {
	return func(root string, files []string) ([]toolRun, []toolSkip) {
		program, args, reason := tool(root)
		switch {
		case program != "":
			return []toolRun{{program: program, args: args, files: files}}, nil
		case reason != "":
			return nil, []toolSkip{{reason: reason, files: len(files)}}
		}
		return nil, nil
	}
}

// UnderTestdata reports whether the slash path file has a `testdata` element.
// A file there is a fixture whose bytes a test reads, so rewriting it can change what the test does.
func UnderTestdata(file string) bool {
	return slices.Contains(strings.Split(file, "/"), "testdata")
}

// Request names the files one Format call rewrites.
type Request struct {
	// Root is the worktree's absolute root.
	Root string
	// Files are slash-separated paths relative to Root.
	// A path that is not a regular file, such as a deleted file or a symlink, is passed over.
	Files []string
	// Languages is the table whose rows' source extensions pick each file's formatter.
	Languages langtable.Table
	// Tent is where a formatting program runs; nil runs it outside a tent.
	Tent *tentrun.Tent
}

// Outcome is what one Format call did.
type Outcome struct {
	// Rewritten are the files of the request whose bytes changed, in request order.
	Rewritten []string
	// Notes are one line per file, group of files or program whose formatting was skipped or failed, naming why.
	// A note quotes no parser error or program output, since both can carry a file's text to whoever reads the note;
	// the log holds them.
	Notes []string
	// Originals holds the bytes each file the call formatted had before it.
	Originals map[string][]byte
}

// languageFiles are the files of one language row a Format call formats.
type languageFiles struct {
	row   langtable.Row
	files []string
}

// Format rewrites each file of request in place to its language's canonical formatting and reports what changed.
// A file whose extension no row holds, or whose row ships no formatter, is left alone.
// So is a file of any language under a `testdata` directory.
// A file an in-process formatter cannot parse is left alone with a note.
// Files whose program is missing get one note per reason,
// and a program failure that leaves a file of the request unformatted gets one;
// a failed program's rewrites so far stand.
// Formatting never fails its caller.
func Format(ctx context.Context, request Request) Outcome {
	before := map[string][]byte{}
	var groups []*languageFiles
	byRow := map[string]*languageFiles{}
	for _, file := range request.Files {
		row, ok := request.Languages.RowOfSourceExtension(path.Ext(file))
		if !ok || row.Plan.Formatter == langtable.FormatterNone || UnderTestdata(file) {
			continue
		}
		source, ok := readRegular(filepath.Join(request.Root, filepath.FromSlash(file)))
		if !ok {
			continue
		}
		before[file] = source
		group := byRow[row.Name]
		if group == nil {
			group = &languageFiles{row: row}
			byRow[row.Name] = group
			groups = append(groups, group)
		}
		group.files = append(group.files, file)
	}

	outcome := Outcome{Originals: before}
	for _, group := range groups {
		code := formatters[group.row.Plan.Formatter]
		var notes []string
		switch {
		case code.source != nil:
			notes = formatInProcess(request.Root, group.files, before, code.source)
		case code.rewrite != nil:
			notes = code.rewrite(ctx, request, group.row.Name, group.files)
		default:
			notes = runTool(ctx, request, group, code)
		}
		outcome.Notes = append(outcome.Notes, notes...)
	}
	for _, file := range request.Files {
		source, held := before[file]
		if !held {
			continue
		}
		after, ok := readRegular(filepath.Join(request.Root, filepath.FromSlash(file)))
		if ok && !bytes.Equal(after, source) {
			outcome.Rewritten = append(outcome.Rewritten, file)
		}
	}
	return outcome
}

// readRegular returns the bytes of the regular file at path;
// ok is false for any other path or a failed read.
func readRegular(path string) (source []byte, ok bool) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, false
	}
	source, err = os.ReadFile(path)
	return source, err == nil
}

// formatInProcess rewrites each of files under root with formatSource and returns a note per file it left alone.
// before holds each file's bytes;
// a file already in its formatted form is not written.
func formatInProcess(root string, files []string, before map[string][]byte, formatSource func([]byte) ([]byte, error)) []string {
	var notes []string
	for _, file := range files {
		formatted, err := formatSource(before[file])
		if err != nil {
			logger.Warn("sourceformat: a file does not parse", "file", file, "cause", err)
			notes = append(notes, file+" does not parse, so it was left as it is")
			continue
		}
		if bytes.Equal(formatted, before[file]) {
			continue
		}
		full := filepath.Join(root, filepath.FromSlash(file))
		info, err := os.Stat(full)
		if err == nil {
			err = os.WriteFile(full, formatted, info.Mode().Perm())
		}
		if err != nil {
			notes = append(notes, fmt.Sprintf("%s could not be rewritten: %v", file, err))
		}
	}
	return notes
}

// runTool runs the programs code answers for group's files under request's root.
// It returns the notes that name a skip or a failure, none when every run was clean or no program was declared.
func runTool(ctx context.Context, request Request, group *languageFiles, code formatter) []string {
	language := group.row.Name
	runs, skips := code.runs(request.Root, group.files)
	var notes []string
	for _, skip := range skips {
		notes = append(notes, skipNote(language, skip, len(group.files)))
	}
	for _, run := range runs {
		if note := runProgram(ctx, request, language, run); note != "" {
			notes = append(notes, note)
		}
	}
	return slices.Compact(notes)
}

// skipNote returns the note that names skip, which left files of the total files of language unformatted.
func skipNote(language string, skip toolSkip, total int) string {
	unformatted := fmt.Sprintf("no %s file was formatted", language)
	if skip.files < total {
		unformatted = fmt.Sprintf("%d of %d %s files were not formatted", skip.files, total, language)
	}
	return fmt.Sprintf("%s: %s, so %s", language, skip.reason, unformatted)
}

// runProgram runs the formatting program of run over its files of language.
// It returns the note that names a failure, empty when the program ran clean.
func runProgram(ctx context.Context, request Request, language string, run toolRun) string {
	words := slices.Concat([]string{run.program}, run.args)
	code, err := Tool{Root: request.Root, Words: words, Files: run.files, Tent: request.Tent, Timeout: toolTimeout}.Run(ctx)
	switch {
	case err != nil:
		return fmt.Sprintf("%s: %s did not run to an end: %v", language, run.program, err)
	case code != 0:
		return fmt.Sprintf("%s: %s exited %d", language, run.program, code)
	}
	return ""
}

// DotnetProgram is the name of the .NET SDK's program.
const DotnetProgram = "dotnet"

// dotnetWhitespaceTool answers `dotnet format whitespace` in folder mode, which needs no project to load.
func dotnetWhitespaceTool(string) (string, []string, string) {
	program, err := exec.LookPath(DotnetProgram)
	if err != nil {
		return "", nil, "no " + DotnetProgram + " program is on PATH"
	}
	return program, []string{"format", "whitespace", "--folder", "--include"}, ""
}

// isFile reports whether path names a file, following a symlink.
func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// isDirectory reports whether path names a directory, following a symlink.
func isDirectory(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
