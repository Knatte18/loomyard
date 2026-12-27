// incomplete.go finds the files that quarry could not read whole and that may declare a member it did not find.

package planglyph

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/quarry/glyph"
	"github.com/Knatte18/quarry/quarry"
)

// maxListedIncompleteFiles caps how many files one finding detail names.
const maxListedIncompleteFiles = 3

// unitKey identifies one unit of one glyph alphabet.
type unitKey struct {
	lang glyph.Language
	unit string
}

// incompleteFinder finds the incomplete files behind the missing members of one plan.
// It keeps every answer, so it serves one pass over an unchanged tree.
type incompleteFinder struct {
	repo         *quarry.Repo
	worktreeRoot string
	plan         *planparser.Plan
	units        map[unitKey][]string
	// tree lists the whole worktree, nil until a unit that is no path needs it.
	tree *quarry.GlyphsAnswer
}

// newIncompleteFinder returns a finder for the refs of plan over repo, which is rooted at worktreeRoot.
func newIncompleteFinder(repo *quarry.Repo, worktreeRoot string, plan *planparser.Plan) *incompleteFinder {
	return &incompleteFinder{repo: repo, worktreeRoot: worktreeRoot, plan: plan, units: make(map[unitKey][]string)}
}

// filesFor returns the incomplete files that may declare the member target names, worktree-relative and sorted.
// An incomplete file is one quarry could not read whole.
// It returns none for a self glyph and for a target that no language of the plan reads.
// A failed query or file read is wrapped in ErrQuarryUnavailable.
func (f *incompleteFinder) filesFor(target string) ([]string, error) {
	readings, err := planparser.RefReadings(f.plan, target)
	if err != nil {
		return nil, nil
	}
	var files []string
	for _, g := range readings {
		if g.IsSelf() {
			continue
		}
		key := unitKey{lang: g.Lang, unit: g.Unit}
		found, known := f.units[key]
		if !known {
			if found, err = f.unitFiles(g); err != nil {
				return nil, err
			}
			f.units[key] = found
		}
		files = append(files, found...)
	}
	slices.Sort(files)
	return slices.Compact(files), nil
}

// unitFiles returns the incomplete files of g's language that may hold declarations of g's unit.
func (f *incompleteFinder) unitFiles(g glyph.Glyph) ([]string, error) {
	var files []string
	var err error
	if unitPath, isPath := g.UnitPath(); isPath {
		files, err = f.pathFiles(g.Lang, unitPath)
	} else {
		files, err = f.namedUnitFiles(g)
	}
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(files, func(file string) bool {
		row, ok := f.plan.Languages().RowOfSourceExtension(path.Ext(file))
		return !ok || row.Plan.GlyphAlphabet != string(g.Lang)
	}), nil
}

// pathFiles returns the incomplete files directly in the directory unitPath, or unitPath itself when it is such a file.
// A Go external test unit's files may also sit in its package's directory, so the test files there count too.
// A path that does not exist has none.
func (f *incompleteFinder) pathFiles(lang glyph.Language, unitPath string) ([]string, error) {
	var files []string
	for _, listed := range unitListingPaths(lang, unitPath) {
		answer, err := f.repo.TOC(listed, quarry.TOCOptions{})
		// A path that runs through a file does not exist either.
		if errors.Is(err, quarry.ErrTargetNotFound) || errors.Is(err, syscall.ENOTDIR) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("%w: list %s: %v", ErrQuarryUnavailable, listed, err)
		}
		for _, entry := range answer.Files {
			// Go reads an external test package from _test.go files alone.
			if listed != unitPath && !strings.HasSuffix(entry.Name, "_test.go") {
				continue
			}
			if entry.Lossy || entry.Error != "" {
				files = append(files, path.Join(answer.Dir, entry.Name))
			}
		}
	}
	return files, nil
}

// namedUnitFiles returns the incomplete files that may hold declarations of g's unit, a namespace or module.
// Those are the files that declare a symbol of the unit.
// For a C# namespace, a file that yields no symbol is one too.
// A file whose namespace declarations name the last dotted segment of a namespace other than global is one as well.
// For a Python module, a file that yields no symbol is one only when its path spells the module.
func (f *incompleteFinder) namedUnitFiles(g glyph.Glyph) ([]string, error) {
	if f.tree == nil {
		answer, err := f.repo.Glyphs(".")
		if err != nil {
			return nil, fmt.Errorf("%w: list the worktree's declarations: %v", ErrQuarryUnavailable, err)
		}
		f.tree = &answer
	}
	inUnit := make(map[string]bool)
	for _, s := range f.tree.Symbols {
		inUnit[s.File] = inUnit[s.File] || s.Glyph.Unit == g.Unit
	}
	var files []string
	for _, file := range f.tree.Incomplete {
		holds, hasSymbols := inUnit[file]
		if !holds {
			var err error
			holds, err = codeOf(g.Lang).mayDeclareUnread(g.Unit, file, hasSymbols, func() ([]byte, error) {
				return os.ReadFile(filepath.Join(f.worktreeRoot, filepath.FromSlash(file)))
			})
			if err != nil {
				return nil, fmt.Errorf("%w: read %s: %v", ErrQuarryUnavailable, file, err)
			}
		}
		if holds {
			files = append(files, file)
		}
	}
	return files, nil
}

// incompleteFileList renders files for a finding detail, naming a capped number of them and counting the rest.
func incompleteFileList(files []string) string {
	named := files[:min(len(files), maxListedIncompleteFiles)]
	list := strings.Join(named, ", ")
	if rest := len(files) - len(named); rest > 0 {
		list += fmt.Sprintf(" and %d more", rest)
	}
	return list
}
