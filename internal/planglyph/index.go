// index.go implements planindex.Index and planindex.Delta over this package's gates and its quarry delta.

package planglyph

import (
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/planindex"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/tentrun"
	"github.com/Knatte18/quarry/glyph"
	"github.com/Knatte18/quarry/quarry"
)

var (
	_ planindex.Index = index{}
	_ planindex.Delta = batchDelta{}
)

// NewSlottedIndex returns the real code index.
// matcher is the fabric-reference rule of the card-fabric-reference check.
// The index's format validation runs that check;
// dispatch validation does not run it.
// The index's type load for caller-uncovered waits for a slot of slots first, noting the wait in waitDir.
// The wait is bounded at a minute.
// A slot not held within the bound leaves caller-uncovered to the import-path scan, as a failed load does,
// and the validation then holds an informational reference-scan-only finding.
// A nil slots loads without a slot.
// tent returns where the type load compiles, and is called once per load; its error fails the load.
// A nil tent, or a nil Tent from it, compiles outside every tent.
// progress receives the name of each stage of the plan gates as it starts; nil drops them.
func NewSlottedIndex(matcher planparser.FabricReferenceMatcher, slots *gateslot.Pool, waitDir string, tent func() (*tentrun.Tent, error), progress planindex.Progress) planindex.Index {
	return NewQueuedIndex(matcher, slots, waitDir, nil, tent, progress)
}

// NewQueuedIndex returns the index NewSlottedIndex returns, with the slot wait bounded by what slotWait returns.
// slotWait is called once per type load that waits for a slot, and never when slots is nil.
// It returns a duration above zero.
// A nil slotWait bounds the wait as NewSlottedIndex does.
func NewQueuedIndex(matcher planparser.FabricReferenceMatcher, slots *gateslot.Pool, waitDir string, slotWait func() time.Duration, tent func() (*tentrun.Tent, error), progress planindex.Progress) planindex.Index {
	loader := goListLoader{timeout: typesLoadTimeout, tent: tent, slots: slots, waitDir: waitDir, slotWait: slotWait, progress: progress}
	return index{matcher: matcher, loader: loader, progress: progress}
}

// Stages the index names to its progress callback.
const (
	// formatChecksStage covers the pure checks, the quarry resolve pass and the plan-gate pass.
	formatChecksStage = "plan format and quarry resolve checks"
	// fabricChecksStage covers card-fabric-reference and fabric-vocabulary-name.
	fabricChecksStage = "card-fabric-reference and fabric-vocabulary-name checks"
	// editTestFileStage covers edit-test-file.
	editTestFileStage = "edit-test-file check through quarry's file listing"
)

// index is the planindex.Index over this package's gates.
type index struct {
	matcher  planparser.FabricReferenceMatcher
	loader   typesLoader
	progress planindex.Progress
}

// Validate runs the plan gate with the plan-unapproved approval check.
func (i index) Validate(plan *planparser.Plan, worktreeRoot string) ([]Finding, error) {
	i.progress.Report(formatChecksStage)
	return validate(plan, worktreeRoot, i.loader)
}

// ValidateFormat runs the format gate for a plan some of whose cards are done.
// It adds the card-fabric-reference, fabric-vocabulary-name and edit-test-file findings.
// edit-test-file skips the done cards, and admits a test file listed with no symbol.
func (i index) ValidateFormat(plan *planparser.Plan, worktreeRoot string, done []planparser.Card) ([]Finding, error) {
	i.progress.Report(formatChecksStage)
	findings, err := validateFormatAfter(plan, worktreeRoot, done, i.loader)
	i.progress.Report(fabricChecksStage)
	findings = append(findings, convertAll(planparser.CheckCardFabricReference(plan, i.matcher))...)
	findings = append(findings, convertAll(planparser.CheckFabricVocabularyName(plan))...)
	i.progress.Report(editTestFileStage)
	return append(findings, convertAll(planparser.CheckEditTestFile(plan, done, glyphlessFile(worktreeRoot)))...), err
}

// glyphlessFile returns a test reporting whether the file at a repository-relative path under worktreeRoot
// is listed, read whole, with no symbol, so a card has no member glyph to name in it.
// A file that cannot be listed or read whole, the case for one that does not exist, is not glyphless.
func glyphlessFile(worktreeRoot string) func(file string) bool {
	return func(file string) bool {
		answer, err := TOC(worktreeRoot, file)
		if err != nil {
			return false
		}
		for _, entry := range answer.Files {
			if entry.Name == path.Base(file) {
				return entry.Error == "" && !entry.Lossy && entry.Symbols != nil && len(*entry.Symbols) == 0
			}
		}
		return false
	}
}

// ValidateDispatch runs dispatch validation.
// It adds the fabric-vocabulary-name findings of the forthcoming cards.
// A completed card's declared name has already landed, so a finding against it is no defect the writer can fix.
func (index) ValidateDispatch(plan *planparser.Plan, worktreeRoot string, completed, forthcoming []planparser.Card) ([]Finding, error) {
	findings, err := ValidateDispatch(plan, worktreeRoot, completed, forthcoming)
	done := cardIDSet(completed)
	for _, finding := range convertAll(planparser.CheckFabricVocabularyName(plan)) {
		if !done[finding.Card] {
			findings = append(findings, finding)
		}
	}
	return findings, err
}

func (index) DoneChecks(plan *planparser.Plan, cards []planparser.Card, worktreeRoot string) ([]Finding, error) {
	return DoneChecks(plan, cards, worktreeRoot)
}

func (index) RebindResigns(plan *planparser.Plan, cards []planparser.Card, worktreeRoot string) ([]Finding, error) {
	return RebindResigns(plan, cards, worktreeRoot)
}

// Delta reads the range's git delta;
// on ErrQuarryUnavailable the returned delta is the empty one, which a caller may still bind handles against.
// Any other error is returned bare with no delta.
func (index) Delta(worktree, fromSHA, toSHA string) (planindex.Delta, error) {
	answer, err := Delta(worktree, fromSHA, toSHA)
	if err != nil && !errors.Is(err, ErrQuarryUnavailable) {
		return nil, err
	}
	return batchDelta{answer: answer}, err
}

// batchDelta is one batch's quarry delta behind planindex.Delta.
type batchDelta struct {
	answer quarry.GitDeltaAnswer
}

func (d batchDelta) BindHandles(plan *planparser.Plan, planDir string, cards []planparser.Card) ([]Finding, error) {
	return BindHandles(plan, planDir, d.answer, cards)
}

func (d batchDelta) ScopeGuard(plan *planparser.Plan, cards []planparser.Card) []Finding {
	return ScopeGuard(plan, cards, d.answer)
}

// RemovedTargets checks the plan pending after completed.
func (d batchDelta) RemovedTargets(fullPlan *planparser.Plan, completed, own []planparser.Card, reported []planindex.Rename) []Finding {
	return RemovedTargets(PendingPlan(fullPlan, completed), own, d.answer, reported)
}

// DetectDrift checks the plan pending after completed.
func (d batchDelta) DetectDrift(fullPlan *planparser.Plan, completed []planparser.Card, reported []planindex.Rename, planDir, worktreeRoot, sha, now string) ([]Finding, error) {
	return DetectDrift(fullPlan, PendingPlan(fullPlan, completed), planDir, worktreeRoot, d.answer, reported, sha, now)
}

// candidatesGoSource reports whether every candidate's glyph alphabet names a language row of the go plan kind.
// A plan may hold several languages, so the candidates' own alphabets say whether their files are Go source.
func candidatesGoSource(candidates []quarry.Symbol) bool {
	return !slices.ContainsFunc(candidates, func(candidate quarry.Symbol) bool {
		return !planparser.GoToolchainAlphabet(string(candidate.Glyph.Lang))
	})
}

// ResolveGlyphs resolves glyphs and answers each by the status policy a card ref gets,
// so a glyph resolves here exactly when a card ref naming it would raise no blocking finding.
// One whose name stands in a file that may declare it, and that could not be read whole, is found in that file.
// A quarry failure is returned wrapping ErrQuarryUnavailable, never an answer.
func (index) ResolveGlyphs(worktreeRoot string, glyphs []string) ([]planindex.GlyphAnswer, error) {
	if len(glyphs) == 0 {
		return nil, nil
	}
	repo, err := openRepo(worktreeRoot)
	if err != nil {
		return nil, err
	}
	results, err := resolveTargets(repo, glyphs)
	if err != nil {
		return nil, err
	}
	// The glyphs belong to no plan, so the empty plan stands in for the shipped language table.
	finder := newIncompleteFinder(repo, worktreeRoot, &planparser.Plan{})

	answers := make([]planindex.GlyphAnswer, len(glyphs))
	for i, r := range results {
		verdict, readable, classified := resolveVerdict(worktreeRoot, r)
		answer := planindex.GlyphAnswer{Glyph: glyphs[i], Verdict: verdict}
		switch verdict {
		case planindex.GlyphFound:
			var files []string
			for _, symbol := range r.Symbols {
				files = append(files, symbol.File)
			}
			for _, candidate := range classified.Candidates {
				files = append(files, candidate.File)
			}
			answer.Files = dedupe(files)
		case planindex.GlyphAmbiguous:
			for _, candidate := range classified.Candidates {
				answer.Candidates = append(answer.Candidates, candidateList([]constrainedCandidate{candidate}))
			}
		case planindex.GlyphMissing:
			if !readable {
				break
			}
			unread, err := finder.filesNamingAnyReading(r)
			if err != nil {
				return nil, err
			}
			if len(unread) > 0 {
				answer.Verdict, answer.Files = planindex.GlyphFound, unread
			}
		}
		answers[i] = answer
	}
	return answers, nil
}

// filesNamingAnyReading returns the incomplete files that may declare the member of the not_found answer r.
// The text of each may declare that member under some glyph alphabet.
// Only the files r itself lists count for a target in a directory of the worktree.
// Such a target has a reading whose unit is a directory holding source of the reading's alphabet.
// They are worktree-relative and sorted.
// A failed query or file read is wrapped in ErrQuarryUnavailable.
func (f *incompleteFinder) filesNamingAnyReading(r quarry.ResolveResult) ([]string, error) {
	readings := memberReadings(r.Target)
	files := slices.Clone(r.Incomplete)
	inDirectory := slices.ContainsFunc(readings, f.namesDirectory)
	for _, g := range readings {
		if _, isPath := g.UnitPath(); inDirectory || g.IsSelf() || isPath {
			continue
		}
		named, err := f.namedUnitFiles(g)
		if err != nil {
			return nil, err
		}
		files = append(files, named...)
	}
	slices.Sort(files)
	return filesHolding(f.worktreeRoot, slices.Compact(files), readings)
}

// namesDirectory reports whether g's unit is a path to a directory holding a source file of g's glyph alphabet.
// The path of a Go external test unit stands for its package's directory.
func (f *incompleteFinder) namesDirectory(g glyph.Glyph) bool {
	unit, isPath := g.UnitPath()
	if !isPath {
		return false
	}
	entries, err := os.ReadDir(filepath.Join(f.worktreeRoot, filepath.FromSlash(planparser.GoPackageDir(unit))))
	if err != nil {
		return false
	}
	return slices.ContainsFunc(entries, func(entry os.DirEntry) bool {
		row, ok := f.plan.Languages().RowOfSourceExtension(path.Ext(entry.Name()))
		return !entry.IsDir() && ok && row.Plan.GlyphAlphabet == string(g.Lang)
	})
}

// memberReadings returns target as every glyph alphabet that accepts it reads it.
func memberReadings(target string) []glyph.Glyph {
	var readings []glyph.Glyph
	for alphabet := range alphabetCodes {
		if g, err := planparser.ParseRefIn(alphabet, target); err == nil {
			readings = append(readings, g)
		}
	}
	return readings
}

// dedupe returns values without repeats, keeping first-seen order.
func dedupe(values []string) []string {
	seen := make(map[string]bool, len(values))
	var unique []string
	for _, value := range values {
		if !seen[value] {
			seen[value] = true
			unique = append(unique, value)
		}
	}
	return unique
}
