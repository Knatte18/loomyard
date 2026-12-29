// movecheck.go tells whether a declaration's lines can be moved on their own and still parse where they land.

package planglyph

import (
	"errors"
	"regexp"
	"strings"

	"github.com/Knatte18/quarry/quarry"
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
	return codeOf(move.Symbol.Glyph.Lang).checkMove(move)
}

// noMoveCheck returns nil: braces rather than indentation bound the alphabet's blocks,
// and each name of a statement spans the whole statement.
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
