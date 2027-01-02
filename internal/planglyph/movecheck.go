// movecheck.go tells whether a declaration's lines can be moved on their own and still parse where they land.

package planglyph

import (
	"bytes"
	"errors"
	"regexp"
	"strings"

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

// checkEnumMemberMove returns an error when moving an enum member would leave two members with no comma between them.
// textOrComment returns a text of the enum's language, its length kept.
// It also returns, for each literal, comment and directive there, offsets that open with its start and end.
func checkEnumMemberMove(move DeclarationMove, textOrComment func(source []byte) ([]byte, [][]int)) error {
	rest, _, _ := strings.Cut(string(move.Source[move.Symbol.DeclEnd:]), "\n")
	if next := skipSpaceAndComments(rest, 0); !strings.HasPrefix(rest[next:], ",") {
		return errors.New("no comma follows it on its last line, so it would run into the member after its new place; " +
			"add the comma with an edit first, or move whole lines by path:start-end")
	}

	lines := strings.SplitAfter(string(move.Destination), "\n")
	if move.At != linemove.Append {
		lines = lines[:move.At-1]
	}
	before := strings.TrimPrefix(strings.Join(lines, ""), linemove.ByteOrderMark)
	text, matches := textOrComment([]byte(before))
	var kept strings.Builder
	end := 0
	for _, match := range matches {
		kept.Write(text[end:match[0]])
		if found := bytes.TrimSpace(text[match[0]:match[1]]); found[0] == '/' || found[0] == '#' {
			kept.WriteString(" ")
		} else {
			kept.WriteString(`""`)
		}
		end = match[1]
	}
	kept.Write(text[end:])
	code := strings.TrimSpace(kept.String())
	if code != "" && !strings.HasSuffix(code, ",") && !strings.HasSuffix(code, "{") {
		return errors.New("the code before its new place ends in neither a comma nor an opening brace; " +
			"add the comma there with an edit first, or move whole lines by path:start-end")
	}
	return nil
}

// csharpCheckMove returns an error when the moved symbol is an enum member whose commas would not fit its new place.
func csharpCheckMove(move DeclarationMove) error {
	// Quarry gives a const field and an enum member one kind, and only the field's head writes the keyword.
	if move.Symbol.Kind != quarry.KindConst || holdsDepthZeroWord(tokenizeHead(move.Symbol.Signature), "const") {
		return nil
	}
	return checkEnumMemberMove(move, csharpDirectivesAndText)
}

// noMoveCheck returns nil, since moving whole lines breaks no declaration of the alphabet.
// Braces rather than indentation bound its blocks, and each name of a statement spans the whole statement.
// No member that a separator parts from the next one has a glyph.
func noMoveCheck(DeclarationMove) error {
	return nil
}

// typeScriptGap matches the white space and comments between two words.
// Its block comment ends at the first closing mark, so no match runs on into the code after it.
const typeScriptGap = `(?:\s|/\*[^*]*\*+(?:[^/*][^*]*\*+)*/|//[^\n]*\n)+`

// typeScriptVariableHead matches the head of a name that a const, let or var statement declares.
// An enum member or a property may bear one of the keywords as its name, so another name must follow.
var typeScriptVariableHead = regexp.MustCompile(
	`^(?:(?:export|declare)` + typeScriptGap + `)*(?:const|let|var)` + typeScriptGap + `[\p{L}\p{Nl}_$\\]`)

// typeScriptCommentOrText matches a TypeScript comment, or a string or template literal.
var typeScriptCommentOrText = regexp.MustCompile(`(?m)/\*(?s:.*?)\*/|//.*$` +
	"|`(?s:\\\\.|[^`\\\\])*`" + `|"(?:\\.|[^"\\\n])*"|'(?:\\.|[^'\\\n])*'`)

// typeScriptCommentsAndText returns source and the offsets of every comment and literal in it.
func typeScriptCommentsAndText(source []byte) ([]byte, [][]int) {
	return source, typeScriptCommentOrText.FindAllIndex(source, -1)
}

// typeScriptCheckMove returns an error when the statement that declares the moved name goes on to declare another.
// It also returns one when the moved symbol is an enum member whose commas would not fit its new place.
func typeScriptCheckMove(move DeclarationMove) error {
	if !typeScriptVariableHead.MatchString(move.Symbol.Signature) {
		// A const with an owner and no keyword in its head is an enum member.
		if move.Symbol.Kind == quarry.KindConst && len(move.Symbol.Glyph.Owner) > 0 {
			return checkEnumMemberMove(move, typeScriptCommentsAndText)
		}
		return nil
	}
	source := string(move.Source)
	if next := skipSpaceAndComments(source, move.Symbol.DeclEnd); strings.HasPrefix(source[next:], ",") {
		return errors.New("its statement declares another name after it; move the whole statement by path:start-end")
	}
	return nil
}
