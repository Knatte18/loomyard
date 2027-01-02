// movecheck.go tells whether a declaration's lines can be moved on their own and still parse where they land.

package planglyph

import (
	"errors"
	"regexp"
	"strings"
	"unicode"

	"github.com/Knatte18/quarry/quarry"

	"github.com/Knatte18/loomyard/internal/linemove"
)

// DeclarationMove is a move of one declaration's whole lines, unchanged, to another place.
type DeclarationMove struct {
	// Symbol is the declaration, as resolved in Source.
	Symbol quarry.Symbol
	// Source and Destination are the texts of the two files before the move.
	Source, Destination []byte
	// Within tells that both texts are one file's.
	Within bool
	// At is the 1-based line of Destination the lines go before, or linemove.Append.
	At int
}

// CheckMove returns an error when move would break code, by the rules of the declaration's language.
// The error's text names the way forward.
func CheckMove(move DeclarationMove) error {
	code := codeOf(move.Symbol.Glyph.Lang)
	if !hasLinesToItself(move.Symbol, string(move.Source), code.skipComments) {
		return errors.New("its first or last line holds other code too, such as a brace or the header of the type around it; " +
			"put it on lines of its own with an edit first, or move whole lines by path:start-end")
	}
	return code.checkMove(move)
}

// hasLinesToItself reports whether the lines of symbol, a declaration in source, hold no other code.
// White space and comments may stand on them, and commas and semicolons after the declaration.
// skip returns the offset of the first byte at or after at that is neither white space nor in a comment.
func hasLinesToItself(symbol quarry.Symbol, source string, skip func(source string, at int) int) bool {
	first := 0
	for range symbol.Start - 1 {
		first += strings.IndexByte(source[first:], '\n') + 1
	}
	if first == 0 && strings.HasPrefix(source, linemove.ByteOrderMark) {
		first = len(linemove.ByteOrderMark)
	}
	if skip(source, first) < symbol.DeclStart {
		return false
	}

	rest, _, _ := strings.Cut(source[symbol.DeclEnd:], "\n")
	// A comment left open on this line runs past the marker on the next one.
	probe := rest + "\nx"
	at := skip(probe, 0)
	for at < len(probe) && (probe[at] == ',' || probe[at] == ';') {
		at = skip(probe, at+1)
	}
	return at == len(rest)+1
}

// noMoveCheck returns nil: braces rather than indentation bound the alphabet's blocks,
// and each name of a statement spans the whole statement.
func noMoveCheck(DeclarationMove) error {
	return nil
}

// csharpCheckMove returns an error when move would leave two enum members without a comma between them.
func csharpCheckMove(move DeclarationMove) error {
	// quarry gives an enum member the kind of a const, whose own head writes the keyword.
	if move.Symbol.Kind != quarry.KindConst || holdsDepthZeroWord(tokenizeHead(move.Symbol.Signature), "const") {
		return nil
	}
	const way = "; add the comma with an edit first, or move whole lines by path:start-end"
	source := string(move.Source)
	if next := skipSpaceAndComments(source, move.Symbol.DeclEnd); !strings.HasPrefix(source[next:], ",") {
		return errors.New("it is an enum member with no comma after it" + way)
	}
	before := string(move.Destination)
	if move.At != linemove.Append {
		lines := strings.SplitAfter(before, "\n")
		before = strings.Join(lines[:min(move.At-1, len(lines))], "")
	}
	if code := csharpCodeAlone(before); !strings.HasSuffix(code, ",") && !strings.HasSuffix(code, "{") {
		return errors.New("it is an enum member, and the code before the destination ends in neither a comma nor the opening brace" + way)
	}
	return nil
}

// csharpCodeAlone returns source without its comments, directive lines and trailing white space.
// Each literal stands in the answer as a placeholder.
func csharpCodeAlone(source string) string {
	code := csharpDirectiveOrText.ReplaceAllStringFunc(strings.TrimPrefix(source, linemove.ByteOrderMark), func(match string) string {
		if strings.ContainsAny(match[:1], `"'@`) {
			return "_"
		}
		return ""
	})
	return strings.TrimRightFunc(code, unicode.IsSpace)
}

// typeScriptGap matches the white space and comments between two words.
// Its block comment ends at the first closing mark, so no match runs on into the code after it.
const typeScriptGap = `(?:\s|/\*[^*]*\*+(?:[^/*][^*]*\*+)*/|//[^\n]*\n)+`

// typeScriptVariableHead matches the head of a name that a const, let or var statement declares.
// An enum member or a property may bear one of the keywords as its name, so another name must follow.
var typeScriptVariableHead = regexp.MustCompile(
	`^(?:(?:export|declare)` + typeScriptGap + `)*(?:const|let|var)` + typeScriptGap + `[\p{L}\p{Nl}_$\\]`)

// typeScriptCheckMove returns an error when the statement that declares the moved name goes on to declare another.
func typeScriptCheckMove(move DeclarationMove) error {
	if !typeScriptVariableHead.MatchString(move.Symbol.Signature) {
		return nil
	}
	source := string(move.Source)
	if next := skipSpaceAndComments(source, move.Symbol.DeclEnd); strings.HasPrefix(source[next:], ",") {
		return errors.New("its statement declares another name after it; move the whole statement by path:start-end")
	}
	return nil
}
