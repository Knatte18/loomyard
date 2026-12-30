// incomplete.go finds the files that quarry could not read whole and that may declare a member it did not find.

package planglyph

import (
	"bytes"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/quarry/glyph"
	"github.com/Knatte18/quarry/quarry"
)

// maxListedIncompleteFiles caps how many files one finding detail names.
const maxListedIncompleteFiles = 3

// makeReadableWay is the way forward for a file that could not be read whole.
const makeReadableWay = "save it as UTF-8, or rewrite the code quarry cannot parse"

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
	// named holds the files of each unit that is no path.
	named map[unitKey][]string
	// tree lists the whole worktree, for a unit that is no path.
	tree *treeListing
}

// newIncompleteFinder returns a finder for the refs of plan over repo, which is rooted at worktreeRoot.
func newIncompleteFinder(repo *quarry.Repo, worktreeRoot string, plan *planparser.Plan) *incompleteFinder {
	return &incompleteFinder{
		repo:         repo,
		worktreeRoot: worktreeRoot,
		plan:         plan,
		named:        make(map[unitKey][]string),
		tree:         &treeListing{repo: repo},
	}
}

// filesFor returns the incomplete files that may declare the member r did not find, worktree-relative and sorted.
// An incomplete file is one quarry could not read whole.
// r is a not_found answer.
// It returns none for a self glyph and for a target that no language of the plan reads.
// A failed query or file read is wrapped in ErrQuarryUnavailable.
func (f *incompleteFinder) filesFor(r quarry.ResolveResult) ([]string, error) {
	readings, err := planparser.RefReadings(f.plan, r.Target)
	if err != nil {
		return nil, nil
	}
	files := slices.Clone(r.Incomplete)
	var alphabets []string
	for _, g := range readings {
		if g.IsSelf() {
			continue
		}
		alphabets = append(alphabets, string(g.Lang))
		if _, isPath := g.UnitPath(); !isPath {
			named, err := f.namedUnitFiles(g)
			if err != nil {
				return nil, err
			}
			files = append(files, named...)
		}
	}
	files = slices.DeleteFunc(files, func(file string) bool {
		row, ok := f.plan.Languages().RowOfSourceExtension(path.Ext(file))
		return !ok || !slices.Contains(alphabets, row.Plan.GlyphAlphabet)
	})
	slices.Sort(files)
	return slices.Compact(files), nil
}

// filesNaming returns those incomplete files behind the member r did not find whose text may still declare it.
// They are worktree-relative and sorted.
// r is a not_found answer.
// A failed query or file read is wrapped in ErrQuarryUnavailable.
func (f *incompleteFinder) filesNaming(r quarry.ResolveResult) ([]string, error) {
	files, err := f.filesFor(r)
	if err != nil || len(files) == 0 {
		return nil, err
	}
	readings, err := planparser.RefReadings(f.plan, r.Target)
	if err != nil {
		return nil, err
	}
	return filesHolding(f.worktreeRoot, files, readings)
}

// filesHolding returns those of files whose text may declare a member that readings name, in the order of files.
// When the member or an owner has a non-ASCII name, a file that is not plain UTF-8 text counts without that test.
// The bytes of such a file need not spell the name as the glyph does.
// files are relative to worktreeRoot, and a failed read is wrapped in ErrQuarryUnavailable.
func filesHolding(worktreeRoot string, files []string, readings []glyph.Glyph) ([]string, error) {
	var naming []string
	for _, file := range files {
		source, err := os.ReadFile(filepath.Join(worktreeRoot, filepath.FromSlash(file)))
		if err != nil {
			return nil, fmt.Errorf("%w: read %s: %v", ErrQuarryUnavailable, file, err)
		}
		unsearchable := !utf8.Valid(source) || bytes.IndexByte(source, 0) != -1
		// UTF-16 writes a NUL byte beside each ASCII character.
		text := strings.ReplaceAll(string(source), "\x00", "")
		if slices.ContainsFunc(readings, func(g glyph.Glyph) bool {
			return unsearchable && hasNonASCIIName(g) || mayDeclareMember(text, g)
		}) {
			naming = append(naming, file)
		}
	}
	return naming, nil
}

// hasNonASCIIName reports whether the written name of the member g or of one of its owners holds a non-ASCII rune.
func hasNonASCIIName(g glyph.Glyph) bool {
	beyondASCII := func(component string) bool {
		return strings.ContainsFunc(writtenName(component), func(r rune) bool { return r > unicode.MaxASCII })
	}
	return beyondASCII(g.Name) || slices.ContainsFunc(g.Owner, beyondASCII)
}

// mayDeclareMember reports whether text holds the name of the member g and the name of each of its owners as a word.
// Every declaration of an owner holds its bare name.
// A constructor counts only where a parenthesis follows its name and any type parameter list.
// A static constructor counts only where the `static` modifier also stands before its name.
// An indexer counts only where a bracket follows, and an operator only where its token follows.
// A type parameter list that never closes counts as no match.
func mayDeclareMember(text string, g glyph.Glyph) bool {
	for _, owner := range g.Owner {
		if indexIdentifier(text, writtenName(owner)) == -1 {
			return false
		}
	}
	name := writtenName(g.Name)
	follows := declarationTail(g)
	static := strings.HasPrefix(g.Name, "static ")
	for from := 0; ; {
		at := indexIdentifier(text[from:], name)
		if at == -1 {
			return false
		}
		start := from + at
		from = start + len(name)
		if follows(text[from:]) && (!static || endsInStaticModifier(text[:start])) {
			return true
		}
	}
}

// endsInStaticModifier reports whether text ends in the C# modifiers of a static constructor, `static` among them.
func endsInStaticModifier(text string) bool {
	for {
		text = strings.TrimRightFunc(text, unicode.IsSpace)
		head := strings.TrimRightFunc(text, isIdentifierRune)
		switch text[len(head):] {
		case "static":
			return true
		case "extern", "unsafe":
			text = head
		default:
			return false
		}
	}
}

// declarationTail returns a test of the text after the written name of the member g.
// The test passes where that text may continue a declaration of g.
func declarationTail(g glyph.Glyph) func(after string) bool {
	anything := func(string) bool { return true }
	// Only a C# member with a parameter list is written as more than its name.
	if g.Params == nil {
		return anything
	}
	if g.Name == "this" {
		return func(after string) bool { return strings.HasPrefix(trimLeadingSpace(after), "[") }
	}
	if token, isOperator := strings.CutPrefix(g.Name, "operator "); isOperator {
		return func(after string) bool {
			for _, word := range strings.Fields(token) {
				var found bool
				if after, found = strings.CutPrefix(trimLeadingSpace(after), word); !found {
					return false
				}
			}
			return true
		}
	}
	if len(g.Owner) > 0 && writtenName(g.Owner[len(g.Owner)-1]) == writtenName(g.Name) {
		return func(after string) bool {
			return strings.HasPrefix(skipTypeParameters(trimLeadingSpace(after)), "(")
		}
	}
	return anything
}

// trimLeadingSpace returns text without the white space it opens with.
func trimLeadingSpace(text string) string {
	return strings.TrimLeftFunc(text, unicode.IsSpace)
}

// skipTypeParameters returns text past the angle-bracket list it opens with and the space after that list.
// It returns text itself when it opens with none, and "" for a list that never closes.
func skipTypeParameters(text string) string {
	if !strings.HasPrefix(text, "<") {
		return text
	}
	depth := 0
	for i, r := range text {
		switch r {
		case '<':
			depth++
		case '>':
			depth--
			if depth == 0 {
				return trimLeadingSpace(text[i+1:])
			}
		}
	}
	return ""
}

// writtenName returns the part of a glyph component that a declaration is sure to write in one piece.
// It leaves out the `static` of a static constructor, type arguments, a macro's `!`
// and what follows a space, such as an operator's token.
func writtenName(component string) string {
	component = strings.TrimPrefix(component, "static ")
	if end := strings.IndexAny(component, "<! "); end > 0 {
		return component[:end]
	}
	return component
}

// namedUnitFiles returns the incomplete files that may hold declarations of g's unit, a namespace or module.
// Only a source file of g's own glyph alphabet counts.
// Those are the files that declare a symbol of the unit.
// For a C# namespace, a file that yields no symbol is one too.
// A file whose namespace declarations name the last dotted segment of a namespace other than global is one as well.
// For a Python module, a file that yields no symbol is one only when its path spells the module.
// They count also when no file is known to declare the unit.
func (f *incompleteFinder) namedUnitFiles(g glyph.Glyph) ([]string, error) {
	key := unitKey{lang: g.Lang, unit: g.Unit}
	if files, known := f.named[key]; known {
		return files, nil
	}
	tree, err := f.tree.glyphs()
	if err != nil {
		return nil, err
	}
	inUnit := make(map[string]bool)
	for _, s := range tree.Symbols {
		inUnit[s.File] = inUnit[s.File] || s.Glyph.Unit == g.Unit
	}
	var files []string
	for _, file := range tree.Incomplete {
		row, ok := f.plan.Languages().RowOfSourceExtension(path.Ext(file))
		if !ok || row.Plan.GlyphAlphabet != string(g.Lang) {
			continue
		}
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
	f.named[key] = files
	return files, nil
}

// unseenDeclarationNote returns the clause a finding adds when a declaration that was not found may stand in files.
// Quarry could not read any of files whole.
// The clause is empty when files is.
func unseenDeclarationNote(files []string) string {
	if len(files) == 0 {
		return ""
	}
	return fmt.Sprintf("; quarry could not read %s whole, so the declaration may stand there unseen — if it does, make the file readable: %s",
		incompleteFileList(files), makeReadableWay)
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
