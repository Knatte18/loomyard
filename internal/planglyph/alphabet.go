// alphabet.go holds the registry of the code each glyph alphabet runs where planglyph differs by language.
// That code names a head's owner for quarry.Name, derives a Rename pair's new head and spots an interface method.
// It also judges and words a re-sign head and answers a Create handle body the alphabet rejects.
// It also decides whether a self glyph holds a member through their units alone.

package planglyph

import (
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/quarry/glyph"
	"github.com/Knatte18/quarry/quarry"
)

// alphabetCode is the code one glyph alphabet runs where this package's handling of a plan differs by language.
type alphabetCode struct {
	// displayName is the alphabet's name as a finding prints it.
	displayName string
	// declarationOwner returns the owner chain quarry.Name gets for head declared as the member g.
	// It is empty when the head states its own owner.
	declarationOwner func(g glyph.Glyph, head string) string
	// renameDeclaration derives the declaration of a Rename pair's new side newHandle on card.
	// sym is the declaration of the pair's old side oldRef.
	// It reports ok false, with a rename-old-unresolved Finding, when no declaration can be derived.
	renameDeclaration func(plan *planparser.Plan, card, oldRef, newHandle string, sym quarry.Symbol) (quarry.Declaration, Finding, bool)
	// interfaceMethod reports whether s is an interface method, whose own spec no head can re-sign.
	interfaceMethod func(s quarry.Symbol) bool
	// resignAccepted reports whether res, quarry's name for a re-sign head, names the member target re-signs.
	// plan is the plan holding the arrow, whose kind parses a minted id.
	resignAccepted func(plan *planparser.Plan, target glyph.Glyph, res quarry.NameResult) bool
	// resignWay is the way forward for a re-sign head on target that res shows is not accepted.
	resignWay func(plan *planparser.Plan, target glyph.Glyph, head string, res quarry.NameResult) string
	// nameFailureWay is the way forward a handle-name-failed finding on handle adds, for a head res failed to name.
	// Empty adds none.
	nameFailureWay func(plan *planparser.Plan, handle, head string, res quarry.NameResult) string
	// namesRejectedBodies reports whether a Create handle body the alphabet rejects still goes to quarry.Name.
	// quarry.Name then answers the draft.
	namesRejectedBodies bool
	// rejectedBodyWay is the way forward for a Create handle body the alphabet rejects, unless namesRejectedBodies is set.
	rejectedBodyWay string
	// selfGlyphHolds reports whether the self glyph target holds the member glyph member through their units alone.
	// It lets a scope check cover a symbol by a target whose unit is no path, so no file scope can cover it.
	selfGlyphHolds func(target, member glyph.Glyph) bool
}

// alphabetCodes maps each glyph alphabet the language table names to its code.
// No alphabet stands in for another: an alphabet with no entry panics at its first lookup,
// and a test over the shipped language table fails first.
var alphabetCodes = map[glyph.Language]alphabetCode{
	glyph.Go: {
		displayName:         "Go",
		declarationOwner:    noDeclarationOwner,
		renameDeclaration:   goRenameDeclaration,
		interfaceMethod:     goInterfaceMethod,
		resignAccepted:      resignNamesTarget,
		resignWay:           goResignWay,
		nameFailureWay:      noNameFailureWay,
		namesRejectedBodies: true,
		selfGlyphHolds:      noUnitHold,
	},
	glyph.CSharp: {
		displayName:       "C#",
		declarationOwner:  csharpOwner,
		renameDeclaration: csharpRenameDeclaration,
		interfaceMethod:   noInterfaceMethod,
		resignAccepted:    csharpResignAccepted,
		resignWay:         csharpResignWay,
		nameFailureWay:    csharpNameFailureWay,
		rejectedBodyWay:   "spell the handle plan:<namespace>#<owner.member> in the C# alphabet with canonical parameter types",
		selfGlyphHolds:    noUnitHold,
	},
	glyph.Python: {
		displayName:       "Python",
		declarationOwner:  dottedOwner,
		renameDeclaration: headRenameDeclaration,
		interfaceMethod:   noInterfaceMethod,
		resignAccepted:    resignNamesTarget,
		resignWay:         pythonResignWay,
		nameFailureWay:    noNameFailureWay,
		rejectedBodyWay:   "spell the handle plan:<module>#<owner.member> in the Python alphabet, with no parameter list",
		selfGlyphHolds:    pythonModuleHolds,
	},
	glyph.TypeScript: {
		displayName:       "TypeScript",
		declarationOwner:  dottedOwner,
		renameDeclaration: typeScriptRenameDeclaration,
		interfaceMethod:   noInterfaceMethod,
		resignAccepted:    resignNamesTarget,
		resignWay:         typeScriptResignWay,
		nameFailureWay:    noNameFailureWay,
		rejectedBodyWay:   "spell the handle plan:<file path>#<owner.member> in the TypeScript alphabet, with no parameter list",
		selfGlyphHolds:    noUnitHold,
	},
	glyph.Rust: {
		displayName:       "Rust",
		declarationOwner:  dottedOwner,
		renameDeclaration: rustRenameDeclaration,
		interfaceMethod:   noInterfaceMethod,
		resignAccepted:    resignNamesTarget,
		resignWay:         rustResignWay,
		nameFailureWay:    noNameFailureWay,
		rejectedBodyWay:   "spell the handle plan:<file path>#<owner.member> in the Rust alphabet, with no parameter list",
		selfGlyphHolds:    noUnitHold,
	},
}

// codeOf returns the code of the glyph alphabet lang.
// It panics on an alphabet with no code, a registry gap that no plan can cause.
func codeOf(lang glyph.Language) alphabetCode {
	code, ok := alphabetCodes[lang]
	if !ok {
		panic(fmt.Sprintf("planglyph: glyph alphabet %q has no entry in alphabetCodes", lang))
	}
	return code
}

// noDeclarationOwner hands quarry.Name no owner, since a Go head states a method's receiver itself.
func noDeclarationOwner(glyph.Glyph, string) string {
	return ""
}

// dottedOwner returns g's owner chain dotted: the declarations a head sits in, such as Python classes.
// Rust impl blocks are owners too.
// It serves an alphabet whose head never states its own owner.
func dottedOwner(g glyph.Glyph, _ string) string {
	return strings.Join(g.Owner, ".")
}

// goInterfaceMethod reports whether s is a Go method whose signature opens with no func keyword and receiver.
// That is quarry's answer for an interface method.
// An interface method's own name may open with "func",
// so the keyword is told apart by the receiver's parenthesis after it.
func goInterfaceMethod(s quarry.Symbol) bool {
	return s.Kind == quarry.KindMethod && !strings.HasPrefix(s.Signature, "func (") && !strings.HasPrefix(s.Signature, "func(")
}

// noInterfaceMethod reports false: the alphabet's methods all carry a declaration a head can re-sign.
func noInterfaceMethod(quarry.Symbol) bool {
	return false
}

// resignNamesTarget reports whether res names target itself.
// It serves an alphabet whose member id holds no parameter list a re-sign could change.
func resignNamesTarget(_ *planparser.Plan, target glyph.Glyph, res quarry.NameResult) bool {
	return res.Error == "" && res.ID == target.String()
}

// goResignWay is the way forward for a Go re-sign head that does not name its member.
func goResignWay(*planparser.Plan, glyph.Glyph, string, quarry.NameResult) string {
	return "write the member's new declaration head, receiver included for a method"
}

// pythonResignWay is the way forward for a Python re-sign head that does not name its member.
func pythonResignWay(*planparser.Plan, glyph.Glyph, string, quarry.NameResult) string {
	return "write the member's new def or class line, without its class, which the member's glyph supplies"
}

// typeScriptResignWay is the way forward for a TypeScript re-sign head that does not name its member.
func typeScriptResignWay(*planparser.Plan, glyph.Glyph, string, quarry.NameResult) string {
	return "write the member's new declaration head, without its class, which the member's glyph supplies"
}

// rustResignWay is the way forward for a Rust re-sign head that does not name its member.
func rustResignWay(*planparser.Plan, glyph.Glyph, string, quarry.NameResult) string {
	return "write the member's new declaration head, without its impl or trait block, which the member's glyph supplies"
}

// noUnitHold reports false: a Go, TypeScript or Rust unit is a path, which a file scope covers,
// and a C# namespace spans files across directories, so it holds no member by its unit.
func noUnitHold(glyph.Glyph, glyph.Glyph) bool {
	return false
}

// pythonModuleHolds reports whether the Python self glyph target names member's module,
// or the package one dotted segment above that module.
// It compares units alone, with no source root to map them to files.
// A package therefore holds the symbols of a direct subpackage's own `__init__.py`.
// Python imports that subpackage as one of the package's modules.
// A package does not hold the modules inside its subpackages.
func pythonModuleHolds(target, member glyph.Glyph) bool {
	if member.Unit == target.Unit {
		return true
	}
	cut := strings.LastIndex(member.Unit, ".")
	return cut >= 0 && member.Unit[:cut] == target.Unit
}

// noNameFailureWay adds nothing to a handle-name-failed finding: quarry's own error names the way.
func noNameFailureWay(*planparser.Plan, string, string, quarry.NameResult) string {
	return ""
}
