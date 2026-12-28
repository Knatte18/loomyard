// deleteorder.go implements LaterDeleteReferences, the delete-before-reference check:
// a card that deletes a symbol while a later card's Edit code still references it.

package planglyph

import (
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/planindex"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/quarry/glyph"
	"github.com/Knatte18/quarry/quarry"
)

// refShape is the kind of target a card ref names, as far as the delete-order check cares.
type refShape int

const (
	// shapeOther is a handle or an unparseable ref: never checked.
	shapeOther refShape = iota
	// shapeMember is a member glyph, such as sub#Foo or sub#Type.Method.
	shapeMember
	// shapeFile is a Go file, spelled as a plain path or a file self glyph.
	shapeFile
	// shapePackage is a package self glyph.
	shapePackage
)

// classifyDeleteOrderRef classifies ref and returns its parsed glyph for the member and package shapes,
// and its repository-relative path for the file and package shapes.
func classifyDeleteOrderRef(plan *planparser.Plan, ref string) (refShape, glyph.Glyph, string) {
	if planparser.IsHandleRef(ref) {
		return shapeOther, glyph.Glyph{}, ""
	}
	g, err := planparser.ParseRef(plan, ref)
	if err != nil {
		if !strings.Contains(ref, "#") && path.Ext(ref) == ".go" {
			return shapeFile, glyph.Glyph{}, ref
		}
		return shapeOther, glyph.Glyph{}, ""
	}
	if !g.IsSelf() {
		return shapeMember, g, ""
	}
	unitPath, ok := g.UnitPath()
	if !ok {
		return shapeOther, glyph.Glyph{}, ""
	}
	if path.Ext(unitPath) == ".go" {
		return shapeFile, g, unitPath
	}
	return shapePackage, g, unitPath
}

// editRegion is the code one card's Edit target covers: lines start..end of file, or the whole file when end is zero.
type editRegion struct {
	card  planparser.Card
	file  string
	start int
	end   int
}

// holds reports whether line of file lies in r's code.
func (r editRegion) holds(file string, line int) bool {
	return r.file == file && (r.end == 0 || (r.start <= line && line <= r.end))
}

// editTarget is one Edit-group ref of a card, a member glyph or a file, with its shape and disk path.
type editTarget struct {
	card  planparser.Card
	ref   string
	shape refShape
	path  string
}

// collectEditTargets returns, in card and body order, every Edit- and Extends-group target of cards,
// limited to member glyphs and files.
func collectEditTargets(plan *planparser.Plan, cards []planparser.Card) []editTarget {
	var edits []editTarget
	for _, c := range cards {
		for _, group := range c.TargetGroups {
			if group.Type != planparser.CardTypeEdit && group.Type != planparser.CardTypeExtends {
				continue
			}
			for _, ref := range group.Refs {
				shape, _, refPath := classifyDeleteOrderRef(plan, ref)
				if shape == shapeMember || shape == shapeFile {
					edits = append(edits, editTarget{card: c, ref: ref, shape: shape, path: refPath})
				}
			}
		}
	}
	return edits
}

// buildEditRegions returns the code each of edits covers:
// the whole file for a file target, and each resolved span for a member glyph answered in index.
// A member whose answer cannot be read adds a glyph-rejected finding instead of a region.
func buildEditRegions(edits []editTarget, index map[string]quarry.ResolveResult, partitioned map[string]bool) ([]editRegion, []Finding) {
	var regions []editRegion
	var findings []Finding
	for _, e := range edits {
		if e.shape == shapeFile {
			regions = append(regions, editRegion{card: e.card, file: e.path})
			continue
		}
		answered, readable := answerSymbols(index[e.ref], partitioned[e.ref])
		if !readable {
			findings = append(findings, unreadableAnswerFinding(e.card, "Edit target", e.ref, index[e.ref]))
			continue
		}
		for _, s := range answered {
			regions = append(regions, editRegion{card: e.card, file: s.File, start: s.Start, end: s.End})
		}
	}
	return regions, findings
}

// LaterDeleteReferences reports every place a card in later numbered above a card in deleting still references a symbol that card deletes.
// The deleting card's Delete targets that are member glyphs or package self glyphs are looked up; a file-path Delete target, and a member target that no longer resolves found, are not checked.
// The searched code is each later card's Edit targets: a member glyph's resolved span, or the whole file for a file path or file self glyph; any other Edit target shape is not searched.
// A reference that an Edit target of the deleting card, or of a card in deleting or later numbered before it, also covers is not reported, since that card rewrites the code first.
// Only Go files outside the directories the go tool ignores are searched, so a comment, a string literal and a non-Go target never match.
// A reference is found the way a caller of the deleted member is: a package-level member by its bare identifier inside its own package and elsewhere through an import of its path, a method by its name after a dot.
// No type load runs, so a package-level reference is blocking and a method matched by name alone is informational, since its receiver is not resolved.
// A package self glyph Delete is referenced by an import of its whole import path, which is blocking;
// a package no go.mod covers has no import path and is not checked.
// The fix every finding names, moving the delete to a card after the later one, is always available; code outside a later card's Edit targets is never searched.
// For a plan with no Go code it returns no findings and opens no repository.
// An infrastructure error is wrapped in ErrQuarryUnavailable.
func LaterDeleteReferences(plan *planparser.Plan, deleting, later []planparser.Card, worktreeRoot string) ([]Finding, error) {
	if !plan.GoToolchain() {
		return nil, nil
	}

	// pendingDelete is one Delete target to check, with the card that deletes it and its shape.
	type pendingDelete struct {
		card  planparser.Card
		ref   string
		shape refShape
	}
	var deletes []pendingDelete
	for _, c := range sortedCards(deleting) {
		for _, group := range c.TargetGroups {
			if group.Type != planparser.CardTypeDelete {
				continue
			}
			for _, ref := range group.Refs {
				shape, _, _ := classifyDeleteOrderRef(plan, ref)
				if shape == shapeMember || shape == shapePackage {
					deletes = append(deletes, pendingDelete{card: c, ref: ref, shape: shape})
				}
			}
		}
	}
	if len(deletes) == 0 || len(collectEditTargets(plan, later)) == 0 {
		return nil, nil
	}
	editing := slices.Clone(later)
	for _, c := range deleting {
		if !slices.ContainsFunc(editing, func(other planparser.Card) bool { return other.Number == c.Number }) {
			editing = append(editing, c)
		}
	}
	edits := collectEditTargets(plan, sortedCards(editing))

	seenTarget := make(map[string]bool)
	var targets []string
	addTarget := func(ref string) {
		if !seenTarget[ref] {
			seenTarget[ref] = true
			targets = append(targets, ref)
		}
	}
	for _, d := range deletes {
		if d.shape == shapeMember {
			addTarget(d.ref)
		}
	}
	for _, e := range edits {
		if e.shape == shapeMember {
			addTarget(e.ref)
		}
	}
	index := make(map[string]quarry.ResolveResult)
	if len(targets) > 0 {
		sort.Strings(targets)
		repo, err := openRepo(worktreeRoot)
		if err != nil {
			return nil, err
		}
		results, err := resolveTargets(repo, targets)
		if err != nil {
			return nil, err
		}
		index = resultByTarget(results)
	}
	partitioned := partitionedAnswers(worktreeRoot, index)

	var findings []Finding
	for _, d := range deletes {
		if d.shape != shapeMember {
			continue
		}
		if _, readable := answerSymbols(index[d.ref], partitioned[d.ref]); !readable {
			findings = append(findings, unreadableAnswerFinding(d.card, "Delete target", d.ref, index[d.ref]))
		}
	}

	allRegions, regionFindings := buildEditRegions(edits, index, partitioned)
	findings = append(findings, regionFindings...)
	// Cards added from deleting only supply exemption regions;
	// a holder is reported only from a card in later.
	regions := slices.DeleteFunc(slices.Clone(allRegions), func(r editRegion) bool {
		return !slices.ContainsFunc(later, func(c planparser.Card) bool { return c.Number == r.card.Number })
	})

	deletingView := *plan
	deletingView.Cards = deleting
	allSubjects, err := coverageSubjects(&deletingView, worktreeRoot, index, partitioned)
	if err != nil {
		return findings, err
	}
	subjects := slices.DeleteFunc(allSubjects, func(subject coverageSubject) bool { return !subject.deleted })
	if len(subjects) > 0 {
		resolved, nameOnly, _, err := memberReferences(plan, worktreeRoot, subjects, regionFiles(worktreeRoot, regions), nil)
		if err != nil {
			return findings, err
		}
		findings = append(findings, deleteOrderFindings(subjects, resolved, nameOnly, regions, allRegions)...)
	}

	importFindings, err := laterImportFindings(plan, deleting, regions, worktreeRoot)
	return append(findings, importFindings...), err
}

// deleteOrderFindings returns, for each deleted subject,
// the delete-before-reference findings for its references that lie inside a later card's Edit region.
// A line that an Edit region of the deleting card or an earlier card also holds is skipped,
// since that card rewrites it before any later card runs.
// A resolved line gets one blocking finding, naming the first later card whose region holds it.
// A method's name-only lines get one informational finding per subject,
// naming every file with its lines and each later card whose region holds one of them.
// resolved and nameOnly hold, for each subject in the same order, the referencing lines of each file;
// a re-signed subject is skipped.
// regions are the later cards' Edit regions, in card order, and the only ones reported;
// allRegions adds the deleting cards' regions and serves only the rewritten-line exemption.
func deleteOrderFindings(subjects []coverageSubject, resolved, nameOnly []map[string][]int, regions, allRegions []editRegion) []Finding {
	var findings []Finding
	for i, subject := range subjects {
		if !subject.deleted {
			continue
		}
		for _, file := range sortedFiles(resolved[i]) {
			for _, line := range resolved[i][file] {
				holders := unrewrittenLaterEditRegions(regions, allRegions, subject.card.Number, file, line)
				if len(holders) == 0 {
					continue
				}
				findings = append(findings, Finding{
					Check: planindex.CheckDeleteBeforeReference,
					Card:  subject.card.ID(),
					Detail: fmt.Sprintf(
						"card %d deletes %q, but card %s still references it at %s:%d in its Edit code — move the delete to a card after card %d",
						subject.card.Number, subject.ref, holders[0].card.ID(), file, line, holders[0].card.Number,
					),
					Severity: SeverityBlocking,
				})
			}
		}

		var sites, holderIDs []string
		lastHolder := 0
		for _, file := range sortedFiles(nameOnly[i]) {
			var inside []int
			for _, line := range nameOnly[i][file] {
				holders := unrewrittenLaterEditRegions(regions, allRegions, subject.card.Number, file, line)
				if len(holders) == 0 {
					continue
				}
				inside = append(inside, line)
				for _, holder := range holders {
					if !slices.Contains(holderIDs, holder.card.ID()) {
						holderIDs = append(holderIDs, holder.card.ID())
					}
					lastHolder = max(lastHolder, holder.card.Number)
				}
			}
			if len(inside) > 0 {
				sites = append(sites, fmt.Sprintf("%s at line %s", file, lineList(inside)))
			}
		}
		if len(sites) > 0 {
			findings = append(findings, Finding{
				Check: planindex.CheckDeleteBeforeReference,
				Card:  subject.card.ID(),
				Detail: fmt.Sprintf(
					"card %d deletes %q, but its name follows a dot in %s, in the Edit code of card %s, and the receiver could not be resolved — if one is a call, move the delete to a card after card %d",
					subject.card.Number, subject.ref, strings.Join(sites, "; "), strings.Join(holderIDs, ", "), lastHolder,
				),
				Severity: SeverityInformational,
			})
		}
	}
	return findings
}

// unrewrittenLaterEditRegions returns, in order,
// the regions of cards numbered above cardNumber whose code holds line of file,
// or none when a region of allRegions of a card numbered at or below cardNumber also holds it.
func unrewrittenLaterEditRegions(regions, allRegions []editRegion, cardNumber int, file string, line int) []editRegion {
	rewritten := slices.ContainsFunc(allRegions, func(r editRegion) bool {
		return r.card.Number <= cardNumber && r.holds(file, line)
	})
	if rewritten {
		return nil
	}
	return laterEditRegions(regions, cardNumber, file, line)
}

// deletedPackage is one package self glyph a card deletes, with the import path of its package.
type deletedPackage struct {
	card       planparser.Card
	ref        string
	importPath string
}

// deletedPackages returns, in card and body order, the packages that a Delete group of cards names by self glyph.
// A package that no go.mod under worktreeRoot covers has no import path and is left out.
func deletedPackages(plan *planparser.Plan, cards []planparser.Card, worktreeRoot string) ([]deletedPackage, error) {
	// modules is read on the first package, since the walk costs a tree read.
	var modules []string
	modulesRead := false
	var packages []deletedPackage
	for _, c := range sortedCards(cards) {
		for _, group := range c.TargetGroups {
			if group.Type != planparser.CardTypeDelete {
				continue
			}
			for _, ref := range group.Refs {
				shape, _, unitPath := classifyDeleteOrderRef(plan, ref)
				if shape != shapePackage {
					continue
				}
				if !modulesRead {
					modules, modulesRead = planparser.NestedModules(plan, 0, worktreeRoot), true
				}
				importPath, err := importPathOf(worktreeRoot, modules, unitPath)
				if err != nil {
					return nil, fmt.Errorf("%w: read module path for %q: %v", ErrQuarryUnavailable, unitPath, err)
				}
				if importPath != "" {
					packages = append(packages, deletedPackage{card: c, ref: ref, importPath: importPath})
				}
			}
		}
	}
	return packages, nil
}

// importLine is one import of a Go file: the path it names and the line that path stands on.
type importLine struct {
	path string
	line int
}

// importLinesOf returns the imports of the Go file at filePath, in source order.
// A file absent from disk has none, and one that does not parse past its imports yields what was read.
func importLinesOf(filePath string) ([]importLine, error) {
	source, err := os.ReadFile(filePath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	fileSet := token.NewFileSet()
	file, _ := parser.ParseFile(fileSet, filePath, source, parser.ImportsOnly)
	var imports []importLine
	for _, spec := range file.Imports {
		importPath, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		// A //line directive must not move the line, since regions count the file's own lines.
		imports = append(imports, importLine{path: importPath, line: fileSet.PositionFor(spec.Path.Pos(), false).Line})
	}
	return imports, nil
}

// laterImportFindings returns a blocking delete-before-reference finding
// for each import of a package that a card in deleting deletes,
// found in the code of a later card's region.
// A package is deleted by a package self glyph in a Delete group,
// and an import names it when the two import paths are equal.
// Only regions in Go files outside the directories the go tool ignores are searched,
// and a region file absent from disk is skipped.
func laterImportFindings(plan *planparser.Plan, deleting []planparser.Card, regions []editRegion, worktreeRoot string) ([]Finding, error) {
	packages, err := deletedPackages(plan, deleting, worktreeRoot)
	if err != nil {
		return nil, err
	}

	importsByFile := make(map[string][]importLine)
	var findings []Finding
	reported := make(map[string]bool)
	for _, deleted := range packages {
		for _, region := range regions {
			if region.card.Number <= deleted.card.Number || !isGoToolSource(region.file) {
				continue
			}
			imports, read := importsByFile[region.file]
			if !read {
				imports, err = importLinesOf(filepath.Join(worktreeRoot, filepath.FromSlash(region.file)))
				if err != nil {
					return findings, fmt.Errorf("%w: read %q: %v", ErrQuarryUnavailable, region.file, err)
				}
				importsByFile[region.file] = imports
			}
			for _, imported := range imports {
				if imported.path != deleted.importPath || !region.holds(region.file, imported.line) {
					continue
				}
				key := fmt.Sprintf("%s|%s|%s:%d", deleted.card.ID(), deleted.ref, region.file, imported.line)
				if reported[key] {
					continue
				}
				reported[key] = true
				findings = append(findings, Finding{
					Check: planindex.CheckDeleteBeforeReference,
					Card:  deleted.card.ID(),
					Detail: fmt.Sprintf(
						"card %d deletes %q, but card %s still references it at %s:%d in its Edit code — move the delete to a card after card %d",
						deleted.card.Number, deleted.ref, region.card.ID(), region.file, imported.line, region.card.Number,
					),
					Severity: SeverityBlocking,
				})
			}
		}
	}
	return findings, nil
}

// regionFiles returns, sorted, the Go files of regions that the go tool reads and that exist under worktreeRoot.
func regionFiles(worktreeRoot string, regions []editRegion) []string {
	seen := make(map[string]bool)
	var files []string
	for _, region := range regions {
		if seen[region.file] || !isGoToolSource(region.file) {
			continue
		}
		seen[region.file] = true
		if _, err := os.Stat(filepath.Join(worktreeRoot, filepath.FromSlash(region.file))); errors.Is(err, os.ErrNotExist) {
			continue
		}
		files = append(files, region.file)
	}
	sort.Strings(files)
	return files
}

// ignoredByGoTool reports whether the go tool skips a directory named dirName: testdata, vendor, and a name starting with . or _.
func ignoredByGoTool(dirName string) bool {
	return dirName == "testdata" || dirName == "vendor" || strings.HasPrefix(dirName, ".") || strings.HasPrefix(dirName, "_")
}

// isGoToolSource reports whether file, slash-separated and relative to the worktree root,
// is Go source in a directory the go tool reads.
func isGoToolSource(file string) bool {
	if path.Ext(file) != ".go" {
		return false
	}
	dir := path.Dir(file)
	if dir == "." {
		return true
	}
	return !slices.ContainsFunc(strings.Split(dir, "/"), ignoredByGoTool)
}

// partitionedAnswers returns the targets of answers whose ambiguous candidates
// no single build environment selects together.
// worktreeRoot is the root the candidate files are read under.
// An answer whose candidates are not all Go source is not partitioned.
func partitionedAnswers(worktreeRoot string, answers map[string]quarry.ResolveResult) map[string]bool {
	partitioned := make(map[string]bool)
	for target, answer := range answers {
		if len(answer.Candidates) >= 2 && classifyAmbiguity(candidatesGoSource(answer.Candidates), worktreeRoot, answer.Candidates).Partitioned {
			partitioned[target] = true
		}
	}
	return partitioned
}

// answerSymbols returns the declarations a resolve answer names:
// the symbols of a found or multipart answer,
// the candidates of an ambiguous one that partitioned reports partitioned by build constraints,
// and none for a not_found or any other ambiguous one.
// readable is false for an answer whose status is none of found, multipart, ambiguous and not_found,
// a pre-resolution rejection included.
func answerSymbols(r quarry.ResolveResult, partitioned bool) (symbols []quarry.Symbol, readable bool) {
	switch r.Status {
	case quarry.StatusFound, quarry.StatusMultipart:
		return r.Symbols, true
	case quarry.StatusAmbiguous:
		if partitioned {
			return r.Candidates, true
		}
		return nil, true
	case quarry.StatusNotFound:
		return nil, true
	default:
		return nil, false
	}
}

// unreadableAnswerFinding returns the blocking glyph-rejected finding for a target of card whose answer could not be read;
// noun names the target's group.
func unreadableAnswerFinding(card planparser.Card, noun, target string, r quarry.ResolveResult) Finding {
	return Finding{
		Check:    "glyph-rejected",
		Card:     card.ID(),
		Detail:   unreadableStatusDetail(noun, target, r),
		Severity: SeverityBlocking,
	}
}

// packageNameOfFile returns the package name declared by the Go source file at filePath.
func packageNameOfFile(filePath string) (string, error) {
	file, err := parser.ParseFile(token.NewFileSet(), filePath, nil, parser.PackageClauseOnly)
	if err != nil {
		return "", err
	}
	return file.Name.Name, nil
}
