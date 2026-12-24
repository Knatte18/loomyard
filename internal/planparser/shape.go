// shape.go implements the Ref-Shape Registry:
// the single ledger of kind policies for every planparser dispatch site gating on a refKind.
// An undeclared disposition panics at lookup, so a new refKind cannot slip past a gate unnoticed.
//
// diskPathForRef and refKindName also live here as switch-form ledger entries:
// each is an exhaustive kind-to-behavior switch, fail-closed.
//
// Per PATTERN-sole-parsers, only this file and classify.go may compare refKind or call classifyRef outside _test.go.
// The rule spans internal/planparser and internal/planglyph;
// every other production dispatch site routes through lookup or through the exported handle vocabulary.
//
// shape.go stays tier1-pure like classify.go:
// string analysis only, stdlib imports only, no disk access, no glyph.Parse.

package planparser

import "fmt"

// disposition is the action a refGate takes for one refKind.
// The zero value is unnamed and means "undeclared".
// A policy map missing an entry for some refKind, or a gate with no policy map, yields it.
type disposition int

const (
	// dispKeep means the gate acts on this kind.
	dispKeep disposition = iota + 1
	// dispSkip means the gate ignores this kind; the ref passes through untouched.
	dispSkip
	// dispFinding means the gate raises its own finding for this kind.
	dispFinding
)

// refGate names one kind-gate: an independently declared policy over refKind.
// It is keyed by the consuming function, or by one arm of a multi-gate function.
type refGate string

const (
	// gateBareSymbolTarget makes a bare package-qualified symbol its own finding;
	// every other kind passes through untouched.
	gateBareSymbolTarget refGate = "bare-symbol-target"
	// gateDirectoryTarget keeps only a path-shaped ref as a candidate for the directory-target finding.
	gateDirectoryTarget refGate = "directory-target"
	// gateGlyphMalformed checks only a glyph-shaped ref against the glyph grammar.
	gateGlyphMalformed refGate = "glyph-malformed"
	// gateHandleMalformed checks only a handle-shaped ref against the handle grammar.
	gateHandleMalformed refGate = "handle-malformed"
	// gateHandleClaims counts only a handle-shaped Rename New side as a claim on that handle.
	gateHandleClaims refGate = "handle-claims"
	// gateReferencedHandles counts only a handle-shaped ref as a reference to that handle.
	gateReferencedHandles refGate = "referenced-handles"
	// gateFileRenamePair keeps only a glyph-shaped side of a Rename pair, either side alike,
	// as a candidate for a file-rename pair; a skipped side means "not a file-rename pair".
	gateFileRenamePair refGate = "file-rename-pair"
	// gateRenameTo keeps a handle-shaped Rename new side;
	// a path-, symbol-, or glyph-shaped new side is the rename-to-not-handle finding.
	gateRenameTo refGate = "rename-to"
	// gateRenameFrom keeps a glyph-shaped Rename old side;
	// a path-, symbol-, or handle-shaped old side is the rename-from-not-glyph finding.
	gateRenameFrom refGate = "rename-from"
	// gateNormalizePath root:-joins only a path-shaped ref.
	gateNormalizePath refGate = "normalize-path"
	// gateCanonicalizePath keeps only a path-shaped ref as a candidate for glyph canonicalization.
	gateCanonicalizePath refGate = "canonicalize-path"
	// gateProsaPathOnly keeps a path-shaped ref under language:none;
	// a symbol-, glyph-, or handle-shaped ref is the prosa-symbol-target finding.
	gateProsaPathOnly refGate = "prosa-path-only"
	// gateRedundantTarget keeps a glyph- or handle-shaped target, which can belong to a package,
	// and skips a path- or symbol-shaped one.
	gateRedundantTarget refGate = "redundant-target"
	// gateResignTarget keeps a glyph-shaped re-sign target for a member check;
	// a path-, symbol- or handle-shaped one is the resign-not-member finding:
	// it names no member with a prior signature.
	gateResignTarget refGate = "resign-target"
	// gateEditTestFile keeps only a glyph-shaped ref, which can be a `_test.go` file self glyph under Edit.
	gateEditTestFile refGate = "edit-test-file"
	// gateUntypedFileRenamePair keeps only a path-shaped side of a Rename pair, either side alike,
	// as a candidate for a file-rename pair in a plan whose language has no glyph alphabet;
	// a skipped side means "not a file-rename pair".
	gateUntypedFileRenamePair refGate = "untyped-file-rename-pair"
	// gateDiskCheckedTarget judges on disk a path-shaped done-check key,
	// one canonicalization could not spell as a glyph;
	// every other kind is resolved and skipped here.
	gateDiskCheckedTarget refGate = "disk-checked-target"
	// gateUnparsedGlyph keeps only a glyph-shaped ref, which can be one the plan's language fails to parse.
	gateUnparsedGlyph refGate = "unparsed-glyph"
)

// allRefKinds is the complete list of every refKind classify.go's enum declares.
// Every gate's policy covers exactly these kinds.
var allRefKinds = []refKind{refKindPath, refKindSymbol, refKindGlyph, refKindHandle}

// ledger is the registry of every gate's policy, covering exactly the refGate constants declared in this file.
var ledger = map[refGate]map[refKind]disposition{
	gateBareSymbolTarget: {
		refKindPath:   dispSkip,
		refKindSymbol: dispFinding,
		refKindGlyph:  dispSkip,
		refKindHandle: dispSkip,
	},
	gateDirectoryTarget: {
		refKindPath:   dispKeep,
		refKindSymbol: dispSkip,
		refKindGlyph:  dispSkip,
		refKindHandle: dispSkip,
	},
	gateGlyphMalformed: {
		refKindPath:   dispSkip,
		refKindSymbol: dispSkip,
		refKindGlyph:  dispKeep,
		refKindHandle: dispSkip,
	},
	gateHandleMalformed: {
		refKindPath:   dispSkip,
		refKindSymbol: dispSkip,
		refKindGlyph:  dispSkip,
		refKindHandle: dispKeep,
	},
	gateHandleClaims: {
		refKindPath:   dispSkip,
		refKindSymbol: dispSkip,
		refKindGlyph:  dispSkip,
		refKindHandle: dispKeep,
	},
	gateReferencedHandles: {
		refKindPath:   dispSkip,
		refKindSymbol: dispSkip,
		refKindGlyph:  dispSkip,
		refKindHandle: dispKeep,
	},
	gateFileRenamePair: {
		refKindPath:   dispSkip,
		refKindSymbol: dispSkip,
		refKindGlyph:  dispKeep,
		refKindHandle: dispSkip,
	},
	gateRenameTo: {
		refKindPath:   dispFinding,
		refKindSymbol: dispFinding,
		refKindGlyph:  dispFinding,
		refKindHandle: dispKeep,
	},
	gateRenameFrom: {
		refKindPath:   dispFinding,
		refKindSymbol: dispFinding,
		refKindGlyph:  dispKeep,
		refKindHandle: dispFinding,
	},
	gateNormalizePath: {
		refKindPath:   dispKeep,
		refKindSymbol: dispSkip,
		refKindGlyph:  dispSkip,
		refKindHandle: dispSkip,
	},
	gateCanonicalizePath: {
		refKindPath:   dispKeep,
		refKindSymbol: dispSkip,
		refKindGlyph:  dispSkip,
		refKindHandle: dispSkip,
	},
	gateProsaPathOnly: {
		refKindPath:   dispKeep,
		refKindSymbol: dispFinding,
		refKindGlyph:  dispFinding,
		refKindHandle: dispFinding,
	},
	gateRedundantTarget: {
		refKindPath:   dispSkip,
		refKindSymbol: dispSkip,
		refKindGlyph:  dispKeep,
		refKindHandle: dispKeep,
	},
	gateResignTarget: {
		refKindPath:   dispFinding,
		refKindSymbol: dispFinding,
		refKindGlyph:  dispKeep,
		refKindHandle: dispFinding,
	},
	gateEditTestFile: {
		refKindPath:   dispSkip,
		refKindSymbol: dispSkip,
		refKindGlyph:  dispKeep,
		refKindHandle: dispSkip,
	},
	gateUntypedFileRenamePair: {
		refKindPath:   dispKeep,
		refKindSymbol: dispSkip,
		refKindGlyph:  dispSkip,
		refKindHandle: dispSkip,
	},
	gateDiskCheckedTarget: {
		refKindPath:   dispKeep,
		refKindSymbol: dispSkip,
		refKindGlyph:  dispSkip,
		refKindHandle: dispSkip,
	},
	gateUnparsedGlyph: {
		refKindPath:   dispSkip,
		refKindSymbol: dispSkip,
		refKindGlyph:  dispKeep,
		refKindHandle: dispSkip,
	},
}

// lookupIn returns the refKind of ref and the disposition that policy, the policy of gate g, declares for that kind.
func lookupIn(g refGate, policy map[refKind]disposition, ref string) (refKind, disposition) {
	k := classifyRef(ref)
	d := policy[k]
	if d == 0 {
		panic(fmt.Sprintf("planparser: gate %q has no declared disposition for kind %s", g, refKindName(k)))
	}
	return k, d
}

// lookup returns the refKind of ref and the disposition that gate g declares for that kind.
func lookup(g refGate, ref string) (refKind, disposition) {
	return lookupIn(g, ledger[g], ref)
}

// diskPathForRef maps raw to the disk-relative path it names, and reports false when raw names no path.
// A path-shaped raw maps to itself.
// A glyph-shaped raw maps to its unit's path only for a self glyph in a plan with a glyph alphabet.
// A member glyph names a symbol within its unit, not the unit itself.
// Checking the unit's directory would answer a different question.
// Every other glyph, and any plan: handle or bare symbol, reports false.
func diskPathForRef(plan *Plan, raw string) (string, bool) {
	switch classifyRef(raw) {
	case refKindPath:
		return raw, true
	case refKindGlyph:
		if _, ok := planLanguage(plan); !ok {
			return "", false
		}
		g, err := ParseRef(plan, raw)
		if err != nil || !g.IsSelf() {
			return "", false
		}
		return g.UnitPath()
	default:
		return "", false
	}
}

// refKindName returns the prose name of k, such as "a file path".
func refKindName(k refKind) string {
	switch k {
	case refKindPath:
		return "a file path"
	case refKindSymbol:
		return "a bare symbol"
	case refKindGlyph:
		return "a glyph"
	case refKindHandle:
		return "a plan: handle"
	}
	// Unreachable while classifyRef returns only the kinds named above.
	// It reports rather than panics: this package is lenient at card level,
	// and a shape it cannot name must still be reported, not crash the whole validation pass.
	return "an unrecognized shape"
}
