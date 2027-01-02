// alphabet.go holds the registry of the code each glyph alphabet runs where planglyph differs by language:
// naming owners, renaming, re-signing, carried Rename handles, rejected Create handle bodies and interface methods.
// It holds unit containment, unread declarations, owner matching, comments and the check of a moved declaration too,
// and the rules for ambiguous candidates, multipart answers, the owners of members and former spellings.

package planglyph

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/quarry/glyph"
	"github.com/Knatte18/quarry/quarry"
)

// alphabetCode is the code one glyph alphabet runs where this package's handling of a plan differs by language.
type alphabetCode struct {
	// displayName is the alphabet's name as a finding prints it.
	displayName string
	// declarationOwner returns the owner chain to name head under, declared as the member g.
	// It is empty when the head states its own owner.
	declarationOwner func(g glyph.Glyph, head string) string
	// renameDeclaration derives the declaration of a Rename pair's new side newHandle on card.
	// sym is the declaration of the pair's old side oldRef, and renamed holds the renames of the plan's pairs.
	renameDeclaration func(renamed renamedRefs, card, oldRef, newHandle string, sym quarry.Symbol) (quarry.Declaration, Finding, bool)
	// carriedHandles takes an old side rewritten as old says.
	// It returns the substitutions that keep the new-side handles of its Rename pairs on cards in step with it.
	carriedHandles func(cards []planparser.Card, old glyphRewrite) map[string]string
	// interfaceMethod reports whether s is an interface method, whose own spec no head can re-sign.
	interfaceMethod func(s quarry.Symbol) bool
	// resignAccepted reports whether res, quarry's name for a re-sign head, names the member target re-signs.
	resignAccepted func(target glyph.Glyph, res quarry.NameResult) bool
	// resignWay is the way forward for a re-sign head on target that res shows is not accepted.
	resignWay func(target glyph.Glyph, res quarry.NameResult) string
	// namesRejectedBodies reports whether a Create handle body the alphabet rejects is still sent for naming,
	// which then answers the draft.
	namesRejectedBodies bool
	// rejectedBodyWay is the way forward for a Create handle body the alphabet rejects, unless namesRejectedBodies is set.
	rejectedBodyWay string
	// selfGlyphHolds reports whether the self glyph target holds the member glyph member through their units alone.
	// It serves a unit that is no path, which no file scope can cover.
	selfGlyphHolds func(target, member glyph.Glyph) bool
	// mayDeclareUnread reports whether file may declare unit although it lists no symbol of it.
	// file is one that could not be read whole.
	// hasSymbols tells that file lists symbols of other units, and source returns file's text.
	// It serves a unit that is no path.
	mayDeclareUnread func(unit, file string, hasSymbols bool, source func() ([]byte, error)) (bool, error)
	// sameOwner reports whether wanted, the owner chain of a member that was not found, may stand for the chain declared.
	sameOwner func(wanted, declared []string) bool
	// explicitMember reports whether member is the missing member wanted as an explicit implementation of an interface.
	// symbols are the declarations of wanted's unit.
	// It is nil when the alphabet writes no interface into an owner chain.
	explicitMember func(wanted, member glyph.Glyph, symbols []quarry.Symbol) bool
	// excusesEnclosingType tells that a type around a targeted member is no deviation while its head stays as it was.
	// It is set where a type's text holds its members and each declaration in it is a symbol judged by itself.
	excusesEnclosingType bool
	// formerSpellings returns the other spellings a plan may hold for a declared member, from before its glyph changed.
	// It is nil when no glyph of the alphabet changed.
	formerSpellings func(declared glyph.Glyph) []string
	// classifyCandidates describes what each candidate of an ambiguous answer is declared under.
	// It also reports whether the candidates are one member.
	// It reads the candidates' files under worktreeRoot.
	classifyCandidates func(worktreeRoot string, candidates []quarry.Symbol) ambiguity
	// renamesParts reports whether the parts of a multipart answer are one symbol,
	// so a Rename pair's declaration can be derived from its first part.
	renamesParts bool
	// memberOwners is the rule for which owners give a member a glyph.
	// It is nil when a member has a glyph whatever its owner is.
	memberOwners *memberOwnerRule
	// checkMove returns an error, naming the way forward, when move would break the code it leaves or the code it joins.
	checkMove func(move DeclarationMove) error
	// skipComments returns the offset of the first byte at or after at that is neither white space nor in a comment.
	skipComments func(source string, at int) int
}

// alphabetCodes maps each glyph alphabet the language table names to its code.
// No alphabet stands in for another.
var alphabetCodes = map[glyph.Language]alphabetCode{
	glyph.Go: {
		displayName:         "Go",
		declarationOwner:    noDeclarationOwner,
		renameDeclaration:   goRenameDeclaration,
		carriedHandles:      noCarriedHandles,
		interfaceMethod:     goInterfaceMethod,
		resignAccepted:      resignNamesTarget,
		resignWay:           goResignWay,
		namesRejectedBodies: true,
		selfGlyphHolds:      noUnitHold,
		mayDeclareUnread:    noUnreadDeclaration,
		sameOwner:           slices.Equal[[]string],
		classifyCandidates:  goBuildCandidates,
		checkMove:           noMoveCheck,
		skipComments:        skipSpaceAndComments,
	},
	glyph.CSharp: {
		displayName:          "C#",
		declarationOwner:     csharpOwner,
		renameDeclaration:    csharpRenameDeclaration,
		carriedHandles:       carriedHandleSubs,
		interfaceMethod:      noInterfaceMethod,
		resignAccepted:       csharpResignAccepted,
		resignWay:            csharpResignWay,
		rejectedBodyWay:      "spell the handle plan:<namespace>#<owner.member> in the C# alphabet with canonical parameter types",
		selfGlyphHolds:       noUnitHold,
		mayDeclareUnread:     csharpMayDeclareUnread,
		sameOwner:            csharpSameOwner,
		explicitMember:       csharpExplicitMember,
		excusesEnclosingType: true,
		formerSpellings:      csharpFormerSpellings,
		classifyCandidates:   csharpBranches.classify,
		renamesParts:         true,
		checkMove:            csharpCheckMove,
		skipComments:         skipSpaceAndComments,
	},
	glyph.Python: {
		displayName:        "Python",
		declarationOwner:   dottedOwner,
		renameDeclaration:  headRenameDeclaration,
		carriedHandles:     noCarriedHandles,
		interfaceMethod:    noInterfaceMethod,
		resignAccepted:     resignNamesTarget,
		resignWay:          pythonResignWay,
		rejectedBodyWay:    "spell the handle plan:<module>#<owner.member> in the Python alphabet, with no parameter list",
		selfGlyphHolds:     pythonModuleHolds,
		mayDeclareUnread:   pythonMayDeclareUnread,
		sameOwner:          slices.Equal[[]string],
		classifyCandidates: pythonBranches.classify,
		renamesParts:       true,
		checkMove:          pythonCheckMove,
		skipComments:       skipPythonSpaceAndComments,
	},
	glyph.TypeScript: {
		displayName:        "TypeScript",
		declarationOwner:   dottedOwner,
		renameDeclaration:  typeScriptRenameDeclaration,
		carriedHandles:     noCarriedHandles,
		interfaceMethod:    noInterfaceMethod,
		resignAccepted:     resignNamesTarget,
		resignWay:          typeScriptResignWay,
		rejectedBodyWay:    "spell the handle plan:<file path>#<owner.member> in the TypeScript alphabet, with no parameter list",
		selfGlyphHolds:     noUnitHold,
		mayDeclareUnread:   noUnreadDeclaration,
		sameOwner:          slices.Equal[[]string],
		classifyCandidates: unconstrainedCandidates,
		renamesParts:       true,
		memberOwners:       typeScriptMemberOwners,
		checkMove:          typeScriptCheckMove,
		skipComments:       skipSpaceAndComments,
	},
	glyph.Rust: {
		displayName:        "Rust",
		declarationOwner:   dottedOwner,
		renameDeclaration:  rustRenameDeclaration,
		carriedHandles:     noCarriedHandles,
		interfaceMethod:    noInterfaceMethod,
		resignAccepted:     resignNamesTarget,
		resignWay:          rustResignWay,
		rejectedBodyWay:    "spell the handle plan:<file path>#<owner.member> in the Rust alphabet, with no parameter list",
		selfGlyphHolds:     noUnitHold,
		mayDeclareUnread:   noUnreadDeclaration,
		sameOwner:          slices.Equal[[]string],
		classifyCandidates: rustCfgCandidates,
		checkMove:          noMoveCheck,
		skipComments:       skipRustSpaceAndComments,
	},
}

// codeOf returns the code of the glyph alphabet lang.
func codeOf(lang glyph.Language) alphabetCode {
	code, ok := alphabetCodes[lang]
	if !ok {
		panic(fmt.Sprintf("planglyph: glyph alphabet %q has no entry in alphabetCodes", lang))
	}
	return code
}

// noDeclarationOwner returns no owner, since a Go head states a method's receiver itself.
func noDeclarationOwner(glyph.Glyph, string) string {
	return ""
}

// dottedOwner returns g's owner chain dotted: the declarations a head sits in, such as Python classes.
// Rust impl blocks are owners too.
// It serves an alphabet whose head never states its own owner.
func dottedOwner(g glyph.Glyph, _ string) string {
	return strings.Join(g.Owner, ".")
}

// goInterfaceMethod reports whether s is a Go interface method.
func goInterfaceMethod(s quarry.Symbol) bool {
	// quarry gives an interface method's signature no func keyword and receiver.
	// The method's own name may open with "func",
	// so the keyword is told apart by the receiver's parenthesis after it.
	return s.Kind == quarry.KindMethod && !strings.HasPrefix(s.Signature, "func (") && !strings.HasPrefix(s.Signature, "func(")
}

// noCarriedHandles returns no substitution: the alphabet's rewritten old side leaves a Rename's new side as it is.
func noCarriedHandles([]planparser.Card, glyphRewrite) map[string]string {
	return nil
}

// noInterfaceMethod reports false: the alphabet's methods all carry a declaration a head can re-sign.
func noInterfaceMethod(quarry.Symbol) bool {
	return false
}

// resignNamesTarget reports whether res names target itself.
// It serves an alphabet whose member id holds no parameter list a re-sign could change.
func resignNamesTarget(target glyph.Glyph, res quarry.NameResult) bool {
	return res.Error == "" && res.ID == target.String()
}

// goResignWay is the way forward for a Go re-sign head that does not name its member.
func goResignWay(glyph.Glyph, quarry.NameResult) string {
	return "write the member's new declaration head, receiver included for a method"
}

// pythonResignWay is the way forward for a Python re-sign head that does not name its member.
func pythonResignWay(glyph.Glyph, quarry.NameResult) string {
	return "write the member's new def or class line, without its class, which the member's glyph supplies"
}

// typeScriptResignWay is the way forward for a TypeScript re-sign head that does not name its member.
func typeScriptResignWay(glyph.Glyph, quarry.NameResult) string {
	return "write the member's new declaration head, without its class, which the member's glyph supplies"
}

// rustResignWay is the way forward for a Rust re-sign head that does not name its member.
func rustResignWay(glyph.Glyph, quarry.NameResult) string {
	return "write the member's new declaration head, without its impl or trait block, which the member's glyph supplies"
}

// noUnitHold reports false: a Go, TypeScript or Rust unit is a path, which a file scope covers,
// and a C# namespace spans files across directories, so it holds no member by its unit.
func noUnitHold(glyph.Glyph, glyph.Glyph) bool {
	return false
}

// pythonModuleHolds reports whether the Python self glyph target names member's module,
// or the package one dotted segment above that module.
// The answer rests on the units alone, as no source root maps them to files,
// so a package also holds the symbols of a direct subpackage's own `__init__.py`.
// Python imports that subpackage as one of the package's modules.
// A package does not hold the modules inside its subpackages.
func pythonModuleHolds(target, member glyph.Glyph) bool {
	if member.Unit == target.Unit {
		return true
	}
	cut := strings.LastIndex(member.Unit, ".")
	return cut >= 0 && member.Unit[:cut] == target.Unit
}

// noUnreadDeclaration reports false: a Go, TypeScript or Rust unit is a path, which alone tells its files.
func noUnreadDeclaration(string, string, bool, func() ([]byte, error)) (bool, error) {
	return false, nil
}

// csharpNamespaceName matches the name a C# namespace declaration spells, and the whitespace around it.
var csharpNamespaceName = regexp.MustCompile(`\bnamespace\s+([\p{L}\p{M}\p{N}\p{Pc}.@\s]+)`)

// csharpMayDeclareUnread reports whether file may declare the namespace unit:
// when it lists no symbol, or when a namespace declaration in its text names unit's last dotted segment.
// No namespace line spells the global namespace, so no text shows it.
func csharpMayDeclareUnread(unit, _ string, hasSymbols bool, source func() ([]byte, error)) (bool, error) {
	if !hasSymbols {
		return true, nil
	}
	if unit == "global" {
		return false, nil
	}
	text, err := source()
	if err != nil {
		return false, err
	}
	segment := unit[strings.LastIndex(unit, ".")+1:]
	for _, declaration := range csharpNamespaceName.FindAllSubmatch(text, -1) {
		names := strings.FieldsFunc(string(declaration[1]), func(r rune) bool { return r == '.' || r == '@' || unicode.IsSpace(r) })
		if slices.Contains(names, segment) {
			return true, nil
		}
	}
	return false, nil
}

// pythonMayDeclareUnread reports whether file may declare the module unit:
// when it lists no symbol and its path spells unit, under any source root.
func pythonMayDeclareUnread(unit, file string, hasSymbols bool, _ func() ([]byte, error)) (bool, error) {
	if hasSymbols {
		return false, nil
	}
	stem := strings.TrimSuffix(strings.TrimSuffix(file, path.Ext(file)), "/__init__")
	module := strings.ReplaceAll(stem, "/", ".")
	return module == unit || strings.HasSuffix(module, "."+unit), nil
}

// csharpSameOwner reports whether two C# owner chains name the same types, at any arity and with any type arguments.
func csharpSameOwner(wanted, declared []string) bool {
	return slices.EqualFunc(wanted, declared, func(a, b string) bool {
		bareA, _, _ := strings.Cut(a, "<")
		bareB, _, _ := strings.Cut(b, "<")
		return bareA == bareB
	})
}

// csharpExplicitMember reports whether member implements wanted explicitly:
// it has wanted's name at any arity, and its owner chain opens with wanted's and goes on with an interface.
// A nested type goes on a chain too, and symbols, the declarations of wanted's namespace, tell the two apart.
func csharpExplicitMember(wanted, member glyph.Glyph, symbols []quarry.Symbol) bool {
	depth := len(wanted.Owner)
	if depth == 0 || len(member.Owner) <= depth || !csharpSameOwner(wanted.Owner, member.Owner[:depth]) ||
		!csharpSameOwner([]string{wanted.Name}, []string{member.Name}) {
		return false
	}
	return !slices.ContainsFunc(symbols, func(s quarry.Symbol) bool {
		return s.Kind == quarry.KindType && s.Glyph.Lang == member.Lang && strings.HasPrefix(s.ID, member.Unit+"#") &&
			csharpSameOwner(s.Glyph.Owner, member.Owner[:depth]) &&
			csharpSameOwner([]string{s.Glyph.Name}, []string{member.Owner[depth]})
	})
}
