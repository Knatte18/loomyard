// check.go holds the rules that judge a proposal against the Sketch's decision record and the board;
// it also holds the board context the rules read and the Finding type they return.

package raddleparser

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/discussionparser"
)

// The names of the rules a proposal can break; each finding carries one of them.
const (
	CheckSketchMismatch         = "sketch-mismatch"
	CheckDecisionUnbuilt        = "decision-unbuilt"
	CheckDecisionUnknown        = "decision-unknown"
	CheckCriterionUncarried     = "criterion-uncarried"
	CheckCriterionUnknown       = "criterion-unknown"
	CheckCriterionCut           = "criterion-cut"
	CheckRiskUncarried          = "risk-uncarried"
	CheckRiskUnknown            = "risk-unknown"
	CheckRiskCut                = "risk-cut"
	CheckRiskSettledInvalid     = "risk-settled-invalid"
	CheckPatternUncarried       = "pattern-uncarried"
	CheckPatternShared          = "pattern-shared"
	CheckPatternUnknown         = "pattern-unknown"
	CheckPatternClusterInvalid  = "pattern-cluster-invalid"
	CheckPatternClusterUnknown  = "pattern-cluster-unknown"
	CheckPatternClusterShared   = "pattern-cluster-shared"
	CheckCriteriaMissDecision   = "criteria-miss-decision"
	CheckCarriedDecisionUnbuilt = "carried-decision-unbuilt"
	CheckBoardUnchecked         = "board-unchecked"
	CheckDependsCycle           = "depends-cycle"
	CheckDependsUnknown         = "depends-unknown"
	CheckDependsLanded          = "depends-landed"
	CheckDependsIsolated        = "depends-isolated"
	CheckDependsMissing         = "depends-missing"
	CheckPackagesShared         = "packages-shared"
	CheckRecipeInvalid          = "recipe-invalid"
	CheckProfileUnknown         = "profile-unknown"
	CheckProfileNotAllowed      = "profile-not-allowed"
	CheckProfileBoundaryUnnamed = "profile-boundary-unnamed"
	CheckArrasUnreasoned        = "arras-unreasoned"
	CheckTypeInvalid            = "type-invalid"
	CheckLabelsMissing          = "labels-missing"
	CheckLabelUnknown           = "label-unknown"
	CheckLabelDuplicate         = "label-duplicate"
	CheckSlugTaken              = "slug-taken"
	CheckSlugSketch             = "slug-sketch"
	CheckSlugDuplicate          = "slug-duplicate"
	CheckSlugInvalid            = "slug-invalid"
	CheckShapeInvalid           = "shape-invalid"
	CheckCostMissing            = "cost-missing"
	CheckCostLineSum            = "cost-line-sum"
	CheckCostRuns               = "cost-runs"
	CheckPartsOverBound         = "parts-over-bound"
	CheckDarnOverSize           = "darn-over-size"
	CheckRevisedMoved           = "revised-moved"
)

// darnSizeCut is the most changed lines a darn part's package sizes may sum to: about what one darn run builds.
const darnSizeCut = 2000

// changedLinesPattern matches a line count a cost line states, such as `1,440 changed lines`.
var changedLinesPattern = regexp.MustCompile(`\b(\d{1,3}(?:,\d{3})+|\d+)\s+changed lines\b`)

// partsBound is the most parts a proposal files with no stated reason.
// Each part pays a run's fixed cost whatever its size, so a split past the bound must say why its parts cannot merge.
const partsBound = 3

// runCountPattern matches a run count a cost line states, such as `2 runs` or `1 run`.
var runCountPattern = regexp.MustCompile(`\b(\d+)\s+runs?\b`)

// arrasReasonPattern matches the reason an arras part's cost_line gives for needing a plan.
// An example is `not four darns: the writer and the reader share one record shape`.
// A part that can be cut into at most four chained darn parts runs as darns.
var arrasReasonPattern = regexp.MustCompile(`\bnot four darns:\s*\S`)

// boundaryPattern matches the trust or process boundary a cost_line names, such as `crosses the farm boundary`.
var boundaryPattern = regexp.MustCompile(`\bcrosses the \S[^;.]*? boundary\b`)

// The board entry kinds the checks count as work another proposal could collide with.
const (
	KindTask    = "task"
	KindProject = "project"
)

// KindNote is the board entry kind of a note.
const KindNote = "note"

// sectionOpenRisks and sectionCriteria are the decision record sections whose bullets a part carries.
const (
	sectionOpenRisks = "Open risks"
	sectionCriteria  = "Acceptance criteria"
)

// Finding reports one broken rule: the check it breaks and what to fix.
// Part is the slug of the part or entry it concerns, when it concerns one.
type Finding struct {
	Check  string `json:"check"`
	Part   string `json:"part,omitempty"`
	Detail string `json:"detail"`
}

// BoardEntry is one board entry as the checks read it.
type BoardEntry struct {
	Slug   string
	Kind   string
	Labels []string
	// Open is false for a done entry.
	Open bool
	// Isolated is true for an entry that no other entry may depend on.
	Isolated bool
	// Revised is the entry's `revised` stamp in RFC 3339.
	Revised string
	// Paths are the repository paths the entry's work changes, each a file or a package directory:
	// the files its run in flight has changed, and the packages its part lists in an approved raddle proposal.
	Paths []string
	// DependsOn are the slugs the entry depends on.
	DependsOn []string
}

// BoardContext is what the checks read of the board.
type BoardContext struct {
	// Sketch is the Sketch's slug.
	Sketch string
	// Entry is the slug of the run's own entry.
	Entry string
	// ModuleLabels are the Sketch's labels that are not type labels.
	ModuleLabels []string
	Entries      []BoardEntry
	// Store holds the slugs the raddle store keeps, each as a Sketch slug or a filed slug.
	Store []string
	// TypeLabels are the board's type labels a part may take.
	TypeLabels []string
	// LabelVocabulary holds the board's module labels, the configured labels that are not type labels.
	LabelVocabulary []string
	// Profiles maps each part recipe to the profiles of `profiles.yaml` that hold a block for it.
	Profiles map[string][]string
	// SketchProfile is the profile a part of either recipe may take.
	SketchProfile string
	// SmallChangeProfile is the one a darn part may take instead.
	SmallChangeProfile string
	// BoundaryProfile is the one an arras part may take instead when its cost_line names a boundary its change crosses.
	BoundaryProfile string
	// Filing is true at the run that files an approved proposal.
	// A filing run skips the edge checks, the cost-line sum and run count checks and the parts bound check.
	// It also skips the checks of the parts' profiles and arras reasons.
	// The approval already weighed them.
	Filing bool
	// LivePattern reports whether the run's committed or local PATTERN overview holds the entry id.
	LivePattern func(id string) bool
	// ValidateSlug returns the refusal of a filed slug by the board's slug rules and the pair slug rule.
	// It returns nil for a slug they admit, and a nil ValidateSlug checks nothing.
	ValidateSlug func(slug string) error
	// ForeignDependency reports whether a depends_on value names an entry of another hub's board.
	// For such a value it returns why the value does not check, or nil when it does.
	// A nil ForeignDependency admits no such value.
	ForeignDependency func(dependency string) (foreign bool, err error)
}

// decisionIDPattern matches a decision id as a whole word;
// a longer id such as D10 is matched whole.
var decisionIDPattern = regexp.MustCompile(`\bD[1-9][0-9]*\b`)

// backtickSpanPattern matches a span set in backticks, the way a record bullet names a task by its slug.
var backtickSpanPattern = regexp.MustCompile("`([^`]+)`")

// Check judges p against record, the Sketch's decision record, and board.
// It returns one finding for each instance of a broken rule, in the order the checks run.
// A proposal that breaks no rule returns no finding.
func Check(p Proposal, record []byte, board BoardContext) []Finding {
	c := checker{proposal: p, record: record, board: board, recordIDs: discussionparser.DecisionIDs(record)}
	findings := c.sketch()
	findings = append(findings, c.coverage()...)
	findings = append(findings, c.settledRisks()...)
	findings = append(findings, c.criteriaNameDecisions()...)
	for _, slug := range uncheckedEntries(p, board) {
		findings = append(findings, Finding{Check: CheckBoardUnchecked, Detail: fmt.Sprintf("the open entry %q carries a module label of the Sketch and is not in board_checked", slug)})
	}
	findings = append(findings, c.dependencies()...)
	findings = append(findings, c.missingDependencies()...)
	findings = append(findings, c.sharedPackages()...)
	findings = append(findings, c.vocabulary()...)
	findings = append(findings, c.sketchProfiles()...)
	findings = append(findings, c.slugs()...)
	findings = append(findings, c.shape()...)
	findings = append(findings, c.partCount()...)
	findings = append(findings, c.costLines()...)
	findings = append(findings, c.partSizes()...)
	return findings
}

// checker holds the inputs that the rules share, including the decision ids parsed from the record.
type checker struct {
	proposal  Proposal
	record    []byte
	board     BoardContext
	recordIDs []string
}

// sketch reports a proposal whose sketch is not the slug of the board's Sketch.
func (c *checker) sketch() []Finding {
	if c.proposal.Sketch == c.board.Sketch {
		return nil
	}
	return []Finding{{Check: CheckSketchMismatch, Detail: fmt.Sprintf("sketch is %q, and the run splits the Sketch %q; way forward: set sketch to %q, then run lym loom raddle-propose again", c.proposal.Sketch, c.board.Sketch, c.board.Sketch)}}
}

// partBuilds reports whether any of parts builds the decision id.
func partBuilds(parts []Part, id string) bool {
	return slices.ContainsFunc(parts, func(part Part) bool { return slices.Contains(part.Decisions, id) })
}

// coverage reports the decisions, criteria, risks and PATTERN changes the parts leave out or invent.
// A carried text that is only the start of a record bullet is reported as cut short instead of invented.
// A risk the proposal lists as settled is never reported as left out.
// It also reports a PATTERN change that more than one part carries.
func (c *checker) coverage() []Finding {
	var findings []Finding
	parts := c.proposal.Parts
	for _, id := range c.recordIDs {
		if !partBuilds(parts, id) {
			findings = append(findings, Finding{Check: CheckDecisionUnbuilt, Detail: fmt.Sprintf("decision %s is built by no part", id)})
		}
	}
	for _, part := range parts {
		for _, id := range part.Decisions {
			if !slices.Contains(c.recordIDs, id) {
				findings = append(findings, Finding{Check: CheckDecisionUnknown, Part: part.Slug, Detail: fmt.Sprintf("builds %s, which the decision record does not hold", id)})
			}
		}
	}

	settled := func(bullet string) bool {
		return slices.ContainsFunc(c.proposal.SettledRisks, func(risk SettledRisk) bool { return risk.Risk == bullet })
	}
	carried := []struct {
		section, uncarried, unknown, cut string
		texts                            func(Part) []string
		exempt                           func(string) bool
	}{
		{sectionCriteria, CheckCriterionUncarried, CheckCriterionUnknown, CheckCriterionCut, func(part Part) []string { return part.Criteria }, func(string) bool { return false }},
		{sectionOpenRisks, CheckRiskUncarried, CheckRiskUnknown, CheckRiskCut, func(part Part) []string { return part.OpenRisks }, settled},
	}
	for _, kind := range carried {
		bullets := discussionparser.SectionBullets(c.record, kind.section)
		for _, bullet := range bullets {
			if kind.exempt(bullet) {
				continue
			}
			if !slices.ContainsFunc(parts, func(part Part) bool { return slices.Contains(kind.texts(part), bullet) }) {
				findings = append(findings, Finding{Check: kind.uncarried, Detail: fmt.Sprintf("no part carries the %s bullet %q", kind.section, bullet)})
			}
		}
		for _, part := range parts {
			for _, text := range kind.texts(part) {
				if slices.Contains(bullets, text) {
					continue
				}
				whole := slices.IndexFunc(bullets, func(bullet string) bool { return text != "" && strings.HasPrefix(bullet, text) })
				if whole >= 0 {
					findings = append(findings, Finding{Check: kind.cut, Part: part.Slug, Detail: fmt.Sprintf("carries %q, only the start of the %s bullet %q; way forward: carry the bullet whole, as the decision record holds it, then run lym loom raddle-propose again", text, kind.section, bullets[whole])})
					continue
				}
				findings = append(findings, Finding{Check: kind.unknown, Part: part.Slug, Detail: fmt.Sprintf("carries %q, which is no %s bullet of the decision record", text, kind.section)})
			}
		}
	}

	changes, _ := discussionparser.ParsePatternChanges(c.record)
	for _, change := range changes {
		var carriers []string
		for _, part := range parts {
			if slices.Contains(part.PatternChanges, change.ID) {
				carriers = append(carriers, part.Slug)
			}
		}
		switch {
		case len(carriers) == 0:
			findings = append(findings, Finding{Check: CheckPatternUncarried, Detail: fmt.Sprintf("no part carries %s", change.ID)})
		case len(carriers) > 1:
			findings = append(findings, Finding{Check: CheckPatternShared, Detail: fmt.Sprintf("%s is carried by %s; exactly one part carries it", change.ID, strings.Join(carriers, ", "))})
		}
	}
	for _, part := range parts {
		for _, id := range part.PatternChanges {
			if !slices.ContainsFunc(changes, func(change discussionparser.PatternChange) bool { return change.ID == id }) {
				findings = append(findings, Finding{Check: CheckPatternUnknown, Part: part.Slug, Detail: fmt.Sprintf("carries %s, which the decision record's PATTERN changes do not hold", id)})
			}
		}
	}
	return append(findings, c.patternClusters(changes)...)
}

// settledRisks reports a settled_risks entry that the record and the board do not bear out.
// An entry holds an Open risks bullet of the record that no part carries, and lists at least one landed task.
// Each task it lists is set in backticks in the bullet,
// and no task or project the bullet sets in backticks is open on the board, the run's own entry aside.
// A task gone from the board passes as landed, since only the main branch's history still shows it.
func (c *checker) settledRisks() []Finding {
	bullets := discussionparser.SectionBullets(c.record, sectionOpenRisks)
	var findings []Finding
	for _, settled := range c.proposal.SettledRisks {
		invalid := func(problem string) {
			findings = append(findings, Finding{Check: CheckRiskSettledInvalid, Detail: fmt.Sprintf("the settled risk %q %s", settled.Risk, problem)})
		}
		if !slices.Contains(bullets, settled.Risk) {
			invalid("is no Open risks bullet of the decision record; way forward: copy the bullet whole into risk")
			continue
		}
		if slices.ContainsFunc(c.proposal.Parts, func(part Part) bool { return slices.Contains(part.OpenRisks, settled.Risk) }) {
			invalid("is carried by a part too; way forward: drop it from the part's open_risks, or from settled_risks while a task it names has not landed")
		}
		if len(settled.Landed) == 0 {
			invalid("lists no landed task; way forward: list in landed the slug of each task the risk names")
		}
		var named []string
		for _, match := range backtickSpanPattern.FindAllStringSubmatch(settled.Risk, -1) {
			named = append(named, match[1])
		}
		for _, slug := range settled.Landed {
			if !slices.Contains(named, slug) {
				invalid(fmt.Sprintf("lists %q in landed, which the risk does not name in backticks; way forward: list only the tasks the risk names", slug))
			}
		}
		for _, slug := range slices.Compact(slices.Sorted(slices.Values(named))) {
			if c.openWork(slug) {
				wayForward := fmt.Sprintf("carry the risk in a part that depends on %q", slug)
				if slices.ContainsFunc(c.board.Entries, func(entry BoardEntry) bool { return entry.Slug == slug && entry.Isolated }) {
					wayForward = fmt.Sprintf("%q is isolated, so the board refuses a dependency on it; carry the risk in a part and name %q in its cost_line with why no edge is kept", slug, slug)
				}
				invalid(fmt.Sprintf("names %q, which is open on the board; way forward: %s", slug, wayForward))
			}
		}
	}
	return findings
}

// openWork reports whether slug is a task or project open on the board other than the run's own entry.
func (c *checker) openWork(slug string) bool {
	if slug == c.board.Entry {
		return false
	}
	return slices.ContainsFunc(c.board.Entries, func(entry BoardEntry) bool {
		return entry.Slug == slug && entry.Open && (entry.Kind == KindTask || entry.Kind == KindProject)
	})
}

// patternClusters reports the pattern_clusters mappings the filing could not write.
// A mapping fails when its part does not carry its change, or when its change is mapped twice.
// It also fails when its text is empty, spans more than one line, or is over the cap of a PATTERN.md entry.
// A mapping of an entry whose background the record edits fails too, and so does one onto such an entry.
// Its entry must be one PATTERN.md holds, and no other declared change or mapping may already claim it.
func (c *checker) patternClusters(changes []discussionparser.PatternChange) []Finding {
	claimedBy := make(map[string]string, len(changes))
	editsBackground := map[string]bool{}
	for _, change := range changes {
		claimedBy[change.ID] = change.ID
		if change.Action == discussionparser.PatternActionBackground {
			editsBackground[change.ID] = true
		}
	}
	mapped := map[string]bool{}
	var findings []Finding
	for _, part := range c.proposal.Parts {
		for _, cluster := range part.PatternClusters {
			invalid := func(problem string) {
				findings = append(findings, Finding{Check: CheckPatternClusterInvalid, Part: part.Slug, Detail: fmt.Sprintf("the mapping of %s %s", cluster.SketchID, problem)})
			}
			if cluster.Entry != cluster.SketchID && editsBackground[cluster.Entry] {
				findings = append(findings, Finding{Check: CheckPatternClusterShared, Part: part.Slug, Detail: fmt.Sprintf("maps %s onto %s, and the record edits the background of that entry; way forward: drop the mapping and keep the change under its own id", cluster.SketchID, cluster.Entry)})
				continue
			}
			text := strings.TrimSpace(cluster.Text)
			switch {
			case !slices.Contains(part.PatternChanges, cluster.SketchID):
				invalid("names a change this part does not carry; way forward: list the id in the part's pattern_changes, or drop the mapping")
			case mapped[cluster.SketchID]:
				invalid("is written twice; way forward: keep one mapping per id")
			case editsBackground[cluster.SketchID]:
				invalid("moves an entry whose background the record edits, so that edit would be lost; way forward: drop the mapping, since the entry is live already")
			case text == "" || strings.Contains(text, "\n"):
				invalid("needs its entry's whole new text on one line; way forward: write it in text")
			case discussionparser.PatternTextOverCap(text):
				invalid("carries a rule text over the cap of a PATTERN.md entry; way forward: shorten the text and move its detail to the entry's background file")
			}
			mapped[cluster.SketchID] = true

			if !c.board.LivePattern(cluster.Entry) {
				findings = append(findings, Finding{Check: CheckPatternClusterUnknown, Part: part.Slug, Detail: fmt.Sprintf("maps %s onto %s, which neither PATTERN.md nor PATTERN.local.md holds; way forward: name a live entry, or keep the change under its own id", cluster.SketchID, cluster.Entry)})
			}
			if claimant, claimed := claimedBy[cluster.Entry]; claimed && claimant != cluster.SketchID {
				findings = append(findings, Finding{Check: CheckPatternClusterShared, Part: part.Slug, Detail: fmt.Sprintf("maps %s onto %s, which %s already claims; way forward: fold both changes into one mapping's text, since a record declares an entry once", cluster.SketchID, cluster.Entry, claimant)})
			}
			claimedBy[cluster.Entry] = cluster.SketchID
		}
	}
	return findings
}

// namesDecision reports whether any of texts names the decision id as a whole word.
func namesDecision(texts []string, id string) bool {
	return slices.ContainsFunc(texts, func(text string) bool { return slices.Contains(decisionIDPattern.FindAllString(text, -1), id) })
}

// criteriaNameDecisions reports a part whose carried criteria leave a built decision unnamed.
// It also reports a carried criterion or risk that names a decision neither it nor a part on its depends_on path builds.
func (c *checker) criteriaNameDecisions() []Finding {
	var findings []Finding
	for _, part := range c.proposal.Parts {
		for _, id := range part.Decisions {
			if slices.Contains(c.recordIDs, id) && !namesDecision(part.Criteria, id) {
				findings = append(findings, Finding{Check: CheckCriteriaMissDecision, Part: part.Slug, Detail: fmt.Sprintf("builds %s and carries no criterion that names it", id)})
			}
		}

		reachable := c.reachable(part.Slug)
		builtOnPath := func(id string) bool {
			if slices.Contains(part.Decisions, id) {
				return true
			}
			return slices.ContainsFunc(c.proposal.Parts, func(other Part) bool { return reachable[other.Slug] && slices.Contains(other.Decisions, id) })
		}
		for _, text := range slices.Concat(part.Criteria, part.OpenRisks) {
			for _, id := range slices.Compact(decisionIDPattern.FindAllString(text, -1)) {
				if slices.Contains(c.recordIDs, id) && !builtOnPath(id) {
					findings = append(findings, Finding{Check: CheckCarriedDecisionUnbuilt, Part: part.Slug, Detail: fmt.Sprintf("carries %q, which names %s, built by neither this part nor a part on its depends_on path", text, id)})
				}
			}
		}
	}
	return findings
}

// reachable returns the slugs that slug depends on, directly or through a chain of depends_on entries.
// The chain runs through the proposal's parts, and through the board's entries for a slug that names no part.
func (c *checker) reachable(slug string) map[string]bool {
	seen := map[string]bool{}
	var visit func(string)
	visit = func(from string) {
		var deps []string
		if c.isPart(from) {
			for _, part := range c.proposal.Parts {
				if part.Slug == from {
					deps = append(deps, part.DependsOn...)
				}
			}
		} else if entry := slices.IndexFunc(c.board.Entries, func(entry BoardEntry) bool { return entry.Slug == from }); entry >= 0 {
			deps = c.board.Entries[entry].DependsOn
		}
		for _, dep := range deps {
			if !seen[dep] {
				seen[dep] = true
				visit(dep)
			}
		}
	}
	visit(slug)
	return seen
}

// moduleLabelShared reports whether the entry shares a module label with the Sketch.
func moduleLabelShared(entry BoardEntry, board BoardContext) bool {
	return slices.ContainsFunc(entry.Labels, func(label string) bool { return slices.Contains(board.ModuleLabels, label) })
}

// uncheckedEntries returns the slugs of the open tasks and projects that share a module label with the Sketch.
// The run's own entry is never returned, and an entry counts as checked when board_checked lists it.
func uncheckedEntries(p Proposal, board BoardContext) []string {
	var unchecked []string
	for _, entry := range board.Entries {
		if !entry.Open || entry.Slug == board.Entry || (entry.Kind != KindTask && entry.Kind != KindProject) || !moduleLabelShared(entry, board) {
			continue
		}
		if !slices.ContainsFunc(p.BoardChecked, func(checked BoardCheck) bool { return checked.Slug == entry.Slug }) {
			unchecked = append(unchecked, entry.Slug)
		}
	}
	return unchecked
}

// dependencies reports a depends_on cycle and a depends_on that names no part, no board entry and no board_checked entry.
// A board_checked entry gone from the board passes as landed, whether or not the run is filing.
// A depends_on on another hub's entry is reported when it does not check.
// Outside a filing run it also reports a depends_on on a task or project that is done on the board.
// An edge to landed work holds nothing back.
// It also reports a depends_on on an isolated entry, the run's own entry aside.
func (c *checker) dependencies() []Finding {
	var findings []Finding
	parts := c.proposal.Parts

	const (
		unvisited = iota
		onStack
		done
	)
	state := map[string]int{}
	var stack []string
	var visit func(string)
	visit = func(slug string) {
		state[slug] = onStack
		stack = append(stack, slug)
		for _, part := range parts {
			if part.Slug != slug {
				continue
			}
			for _, dep := range part.DependsOn {
				switch state[dep] {
				case onStack:
					loop := append(slices.Clone(stack[slices.Index(stack, dep):]), dep)
					findings = append(findings, Finding{Check: CheckDependsCycle, Part: dep, Detail: "depends_on cycle: " + strings.Join(loop, " -> ")})
				case unvisited:
					if slices.ContainsFunc(parts, func(other Part) bool { return other.Slug == dep }) {
						visit(dep)
					}
				}
			}
		}
		stack = stack[:len(stack)-1]
		state[slug] = done
	}
	for _, part := range parts {
		if state[part.Slug] == unvisited {
			visit(part.Slug)
		}
	}

	for _, part := range parts {
		for _, dep := range part.DependsOn {
			if c.isPart(dep) {
				continue
			}
			if foreign, err := c.board.foreignDependency(dep); foreign {
				if err != nil {
					findings = append(findings, Finding{Check: CheckDependsUnknown, Part: part.Slug, Detail: fmt.Sprintf("depends_on names %q, an entry of another hub's board that does not check: %v; way forward: name an entry that the board of a hub lym creel hubs lists holds, then run lym loom raddle-propose again", dep, err)})
				}
				continue
			}
			entry := slices.IndexFunc(c.board.Entries, func(entry BoardEntry) bool { return entry.Slug == dep })
			checked := slices.ContainsFunc(c.proposal.BoardChecked, func(checked BoardCheck) bool { return checked.Slug == dep })
			switch {
			case entry < 0 && !checked:
				findings = append(findings, Finding{Check: CheckDependsUnknown, Part: part.Slug, Detail: fmt.Sprintf("depends_on names %q, which is no part, no board entry and no board_checked entry", dep)})
			case entry >= 0 && !c.board.Filing && landed(c.board.Entries[entry]):
				findings = append(findings, Finding{Check: CheckDependsLanded, Part: part.Slug, Detail: fmt.Sprintf("depends_on names %q, which is done on the board; way forward: drop %q from depends_on, then run lym loom raddle-propose again", dep, dep)})
			case entry >= 0 && c.board.Entries[entry].Isolated && dep != c.board.Entry:
				findings = append(findings, Finding{Check: CheckDependsIsolated, Part: part.Slug, Detail: fmt.Sprintf("depends_on names %q, an isolated entry, and the board refuses a dependency on one; way forward: drop %q from depends_on, name it in the part's cost_line with why no edge is kept when both change one package, then run lym loom raddle-propose again", dep, dep)})
			}
		}
	}
	return findings
}

// foreignDependency reports whether dep names an entry of another hub's board.
// For such a dep it returns why the dep does not check, or nil when it does.
func (b BoardContext) foreignDependency(dep string) (bool, error) {
	if b.ForeignDependency == nil {
		return false, nil
	}
	return b.ForeignDependency(dep)
}

// landed reports whether entry is a task or project that is done.
func landed(entry BoardEntry) bool {
	return !entry.Open && (entry.Kind == KindTask || entry.Kind == KindProject)
}

// missingDependencies reports a part that shares a package with an open task it has no depends_on path to.
// The task's paths are the files its run in flight changed and the packages its approved raddle part lists.
// A part whose cost_line names the task's slug passes: the line says why no edge is kept.
// The run's own entry is never weighed, and a filing run reports nothing.
func (c *checker) missingDependencies() []Finding {
	if c.board.Filing {
		return nil
	}
	var findings []Finding
	for _, part := range c.proposal.Parts {
		reachable := c.reachable(part.Slug)
		for _, entry := range c.board.Entries {
			if !entry.Open || entry.Kind != KindTask || entry.Slug == c.board.Entry || c.isPart(entry.Slug) ||
				reachable[entry.Slug] || slugNamed(part.CostLine, entry.Slug) {
				continue
			}
			if pkg, shared := sharedPackage(part.Packages, entry.Paths); shared {
				wayForward := fmt.Sprintf("add %q to depends_on, or name %q in the part's cost_line with why no edge is kept", entry.Slug, entry.Slug)
				if entry.Isolated {
					wayForward = fmt.Sprintf("%q is isolated, so the board refuses a dependency on it; name it in the part's cost_line with why no edge is kept", entry.Slug)
				}
				findings = append(findings, Finding{Check: CheckDependsMissing, Part: part.Slug, Detail: fmt.Sprintf("changes the package %s, which the open task %q also changes, and no depends_on path reaches %q; way forward: %s, then run lym loom raddle-propose again", pkg, entry.Slug, entry.Slug, wayForward)})
			}
		}
	}
	return findings
}

// isPart reports whether slug is the slug of a part of the proposal.
func (c *checker) isPart(slug string) bool {
	return slices.ContainsFunc(c.proposal.Parts, func(part Part) bool { return part.Slug == slug })
}

// sharedPackage returns the first of packages that one of paths falls in, and whether there is one.
// A path falls in a package when it is the package's directory or a file directly inside it.
func sharedPackage(packages []Package, paths []string) (string, bool) {
	for _, pkg := range packages {
		dir := path.Clean(pkg.Path)
		for _, changed := range paths {
			changed = path.Clean(changed)
			if changed == dir || path.Dir(changed) == dir {
				return dir, true
			}
		}
	}
	return "", false
}

// slugNamed reports whether text names slug as a whole word, bounded by no letter, digit or hyphen.
func slugNamed(text, slug string) bool {
	return regexp.MustCompile(`(^|[^A-Za-z0-9-])` + regexp.QuoteMeta(slug) + `($|[^A-Za-z0-9-])`).MatchString(text)
}

// sharedPackages reports two parts with no depends_on path between them that list a common package.
func (c *checker) sharedPackages() []Finding {
	var findings []Finding
	parts := c.proposal.Parts
	for i, first := range parts {
		for _, second := range parts[i+1:] {
			if c.reachable(first.Slug)[second.Slug] || c.reachable(second.Slug)[first.Slug] {
				continue
			}
			for _, pkg := range first.Packages {
				if slices.ContainsFunc(second.Packages, func(other Package) bool { return other.Path == pkg.Path }) {
					findings = append(findings, Finding{Check: CheckPackagesShared, Part: first.Slug, Detail: fmt.Sprintf("parts %s and %s both list the package %s and no depends_on path orders them", first.Slug, second.Slug, pkg.Path)})
				}
			}
		}
	}
	return findings
}

// filedTypes returns the type labels a filed entry may carry: the board context's, other than the Sketch's.
func filedTypes(board BoardContext) []string {
	return slices.DeleteFunc(slices.Clone(board.TypeLabels), func(label string) bool { return label == TypeSketch })
}

// vocabulary reports a part whose recipe is neither arras nor darn, a part naming tapestry included.
// It also reports a part whose profile holds no block for its recipe.
// It also reports a part or project whose type is no type label a filed entry may carry.
// It also reports a part that names no module label, and a part label that is no module label of the board;
// a module label the Sketch does not carry passes, since a split can find a module the Sketch's labels missed.
// It also reports a part label that the part's labels list more than once, once per repeated label,
// since an entry must not carry a label twice.
func (c *checker) vocabulary() []Finding {
	var findings []Finding
	types := filedTypes(c.board)
	for _, part := range c.proposal.Parts {
		if part.Recipe != RecipeArras && part.Recipe != RecipeDarn {
			findings = append(findings, Finding{Check: CheckRecipeInvalid, Part: part.Slug, Detail: fmt.Sprintf("recipe %q is neither %s nor %s; a part filed from a Sketch is filed with its decision record, and %s is the recipe that builds from it; way forward: set the part's recipe to %s or %s, then run lym loom raddle-propose again", part.Recipe, RecipeArras, RecipeDarn, RecipeArras, RecipeArras, RecipeDarn)})
		} else if !slices.Contains(c.board.Profiles[part.Recipe], part.Profile) {
			findings = append(findings, Finding{Check: CheckProfileUnknown, Part: part.Slug, Detail: fmt.Sprintf("profile %q holds no block for the %s recipe", part.Profile, part.Recipe)})
		}
		if !slices.Contains(types, part.Type) {
			findings = append(findings, Finding{Check: CheckTypeInvalid, Part: part.Slug, Detail: fmt.Sprintf("type %q is no type a filed part may take; way forward: set the part's type to one of %s, then run lym loom raddle-propose again", part.Type, strings.Join(types, ", "))})
		}
		if len(part.Labels) == 0 {
			findings = append(findings, Finding{Check: CheckLabelsMissing, Part: part.Slug, Detail: "the part names no module label; way forward: list in labels the module label of each module the part's work changes"})
		}
		var seenLabels, repeatedLabels []string
		for _, label := range part.Labels {
			if slices.Contains(seenLabels, label) && !slices.Contains(repeatedLabels, label) {
				repeatedLabels = append(repeatedLabels, label)
				findings = append(findings, Finding{Check: CheckLabelDuplicate, Part: part.Slug, Detail: fmt.Sprintf("the label %q is listed more than once; way forward: list each module label once in labels", label)})
			}
			seenLabels = append(seenLabels, label)
			if !slices.Contains(c.board.LabelVocabulary, label) {
				findings = append(findings, Finding{Check: CheckLabelUnknown, Part: part.Slug, Detail: fmt.Sprintf("the label %q is no module label of the board; way forward: name a label that lym board labels lists under labels, or have the operator add the module's label to the board config", label)})
			}
		}
	}
	if project := c.proposal.Project; project != nil && !slices.Contains(types, project.Type) {
		findings = append(findings, Finding{Check: CheckTypeInvalid, Part: project.Slug, Detail: fmt.Sprintf("the project's type %q is no type a filed project may take; way forward: set the project's type to one of %s, then run lym loom raddle-propose again", project.Type, strings.Join(types, ", "))})
	}
	return findings
}

// sketchProfiles reports a part whose profile a split of a Sketch does not allow,
// and an arras part whose cost_line gives no reason it cannot run as chained darns.
// Every part may take the board's SketchProfile, and a darn part its SmallChangeProfile.
// An arras part may take its BoundaryProfile when its cost_line names the boundary its change crosses.
// A part whose recipe is neither arras nor darn is not reported.
// A filing run reports nothing, since the approval already weighed the profiles and the reasons.
func (c *checker) sketchProfiles() []Finding {
	if c.board.Filing {
		return nil
	}
	sketch := c.board.SketchProfile
	var findings []Finding
	for _, part := range c.proposal.Parts {
		arras := part.Recipe == RecipeArras
		if !arras && part.Recipe != RecipeDarn {
			continue
		}
		other := c.board.SmallChangeProfile
		if arras {
			other = c.board.BoundaryProfile
		}
		switch {
		case part.Profile == sketch:
		case part.Profile != other:
			findings = append(findings, Finding{Check: CheckProfileNotAllowed, Part: part.Slug, Detail: fmt.Sprintf("profile %q is neither %s nor %s, the profiles a part of recipe %s may take; way forward: set the part's profile to the one of the two that fits by the section Profiles of \"lym board entry-types\", then run lym loom raddle-propose again", part.Profile, sketch, other, part.Recipe)})
		case arras && !boundaryPattern.MatchString(part.CostLine):
			findings = append(findings, Finding{Check: CheckProfileBoundaryUnnamed, Part: part.Slug, Detail: fmt.Sprintf("the arras part takes the %s profile, and its cost_line names no trust or process boundary its change crosses; way forward: name it in the cost_line as \"crosses the <name> boundary\", such as the release or farm boundary, or set the part's profile to %s, then run lym loom raddle-propose again", other, sketch)})
		}
		if arras && !arrasReasonPattern.MatchString(part.CostLine) {
			findings = append(findings, Finding{Check: CheckArrasUnreasoned, Part: part.Slug, Detail: "the arras part's cost_line gives no reason it cannot be cut into at most four chained darn parts; way forward: state the reason in the cost_line as \"not four darns: <why>\", or cut the part into chained darn parts, then run lym loom raddle-propose again"})
		}
	}
	return findings
}

// filedSlugs returns the slug of the project, when there is one, then of each part.
func filedSlugs(p Proposal) []string {
	var slugs []string
	if p.Project != nil {
		slugs = append(slugs, p.Project.Slug)
	}
	for _, part := range p.Parts {
		slugs = append(slugs, part.Slug)
	}
	return slugs
}

// takenSlug reports whether slug is on the board or in the raddle store.
// The Sketch's slug and the run's own entry are exempt.
func takenSlug(slug string, board BoardContext) bool {
	if slug == board.Entry || slug == board.Sketch {
		return false
	}
	return slices.ContainsFunc(board.Entries, func(entry BoardEntry) bool { return entry.Slug == slug }) || slices.Contains(board.Store, slug)
}

// slugs reports a filed slug that is the Sketch's, taken, used twice, or refused by the board's slug rules.
// The run's own entry is never reported as taken.
func (c *checker) slugs() []Finding {
	var findings []Finding
	var seen []string
	for _, slug := range filedSlugs(c.proposal) {
		if slug == c.board.Sketch {
			findings = append(findings, Finding{Check: CheckSlugSketch, Part: slug, Detail: "a filed slug equals the Sketch's slug"})
		}
		if takenSlug(slug, c.board) {
			findings = append(findings, Finding{Check: CheckSlugTaken, Part: slug, Detail: fmt.Sprintf("the slug %q is already on the board or in the raddle store", slug)})
		}
		if slices.Contains(seen, slug) {
			findings = append(findings, Finding{Check: CheckSlugDuplicate, Part: slug, Detail: fmt.Sprintf("the slug %q is filed twice", slug)})
		}
		if c.board.ValidateSlug != nil {
			if err := c.board.ValidateSlug(slug); err != nil {
				findings = append(findings, Finding{Check: CheckSlugInvalid, Part: slug, Detail: fmt.Sprintf("the board refuses the slug: %v; way forward: pick a slug the board admits, then run lym loom raddle-propose again", err)})
			}
		}
		seen = append(seen, slug)
	}
	return findings
}

// shape reports a shape the spec does not name.
// It also reports a tapestry that is not one part building every decision, and a project that does not match the shape.
func (c *checker) shape() []Finding {
	p := c.proposal
	invalid := func(detail string) []Finding {
		return []Finding{{Check: CheckShapeInvalid, Detail: detail}}
	}
	switch p.Shape {
	case ShapeTapestry:
		if len(p.Parts) != 1 {
			return invalid(fmt.Sprintf("shape %s has exactly one part, and the proposal has %d", ShapeTapestry, len(p.Parts)))
		}
		for _, id := range c.recordIDs {
			if !slices.Contains(p.Parts[0].Decisions, id) {
				return invalid(fmt.Sprintf("shape %s has one part that builds every decision, and the part does not build %s", ShapeTapestry, id))
			}
		}
		fallthrough
	case ShapeTasks:
		if p.Project != nil {
			return invalid(fmt.Sprintf("shape %s files no project, and the proposal holds one", p.Shape))
		}
	case ShapeProject, ShapeBeam:
		if p.Project == nil {
			return invalid(fmt.Sprintf("shape %s files a project, and the proposal holds none", p.Shape))
		}
	default:
		return invalid(fmt.Sprintf("shape %q is none of %s, %s, %s and %s", p.Shape, ShapeTapestry, ShapeTasks, ShapeProject, ShapeBeam))
	}
	return nil
}

// partCount reports a proposal of more parts than the parts bound whose parts_reason is empty.
// A filing run reports nothing, since the approval already weighed the count.
func (c *checker) partCount() []Finding {
	count := len(c.proposal.Parts)
	if c.board.Filing || count <= partsBound || strings.TrimSpace(c.proposal.PartsReason) != "" {
		return nil
	}
	return []Finding{{Check: CheckPartsOverBound, Detail: fmt.Sprintf("the proposal files %d parts, past the bound of %d, and states no parts_reason; way forward: merge the parts that change the same packages or must run in series, or state in parts_reason why each part past the bound of %d cannot merge into another, then run lym loom raddle-propose again", count, partsBound, partsBound)}}
}

// costLines reports a missing proposal cost line and a missing next-best cost line.
// Outside a filing run it also reports a proposal cost line whose first `<N> runs` is missing or wrong.
// The right count is the number of parts, since each part is filed as one run.
// A later run figure, such as a cost cell's sample count, cannot pass a wrong run count.
func (c *checker) costLines() []Finding {
	var findings []Finding
	line := strings.TrimSpace(c.proposal.Cost.Line)
	runs := strconv.Itoa(len(c.proposal.Parts))
	match := runCountPattern.FindStringSubmatch(line)
	statesRuns := match != nil && match[1] == runs
	switch {
	case line == "":
		findings = append(findings, Finding{Check: CheckCostMissing, Detail: "the proposal's cost line is missing"})
	case !statesRuns && !c.board.Filing:
		findings = append(findings, Finding{Check: CheckCostRuns, Detail: fmt.Sprintf("the proposal's cost line does not open its run figures with a run count equal to its %s parts; way forward: state \"%s runs\" first in cost.line, with the fixed cost each run pays, then run lym loom raddle-propose again", runs, runs)})
	}
	if strings.TrimSpace(c.proposal.Cost.NextBest.Line) == "" {
		findings = append(findings, Finding{Check: CheckCostMissing, Detail: "the next-best split's cost line is missing"})
	}
	return findings
}

// partSizes reports a part whose cost_line states no `<N> changed lines` equal to the sum of its package sizes.
// A filing run skips that report, since a proposal approved with another cost_line form must still file.
// It also reports a darn part whose package sizes sum past the darn size cut.
func (c *checker) partSizes() []Finding {
	var findings []Finding
	for _, part := range c.proposal.Parts {
		sum := 0
		for _, pkg := range part.Packages {
			sum += pkg.Size
		}
		var stated []string
		statesSum := false
		for _, match := range changedLinesPattern.FindAllStringSubmatch(part.CostLine, -1) {
			stated = append(stated, match[1])
			count, err := strconv.Atoi(strings.ReplaceAll(match[1], ",", ""))
			statesSum = statesSum || (err == nil && count == sum)
		}
		switch {
		case statesSum, c.board.Filing:
		case len(stated) == 0:
			findings = append(findings, Finding{Check: CheckCostLineSum, Part: part.Slug, Detail: fmt.Sprintf("the cost_line states no line count in the form \"<N> changed lines\"; way forward: state the sum of the part's package sizes as \"%d changed lines\", then run lym loom raddle-propose again", sum)})
		default:
			findings = append(findings, Finding{Check: CheckCostLineSum, Part: part.Slug, Detail: fmt.Sprintf("the cost_line states %s changed lines, and the part's package sizes sum to %d; way forward: state the sum as \"%d changed lines\", or correct the package sizes, then run lym loom raddle-propose again", strings.Join(stated, " and "), sum, sum)})
		}
		if part.Recipe == RecipeDarn && sum > darnSizeCut {
			findings = append(findings, Finding{Check: CheckDarnOverSize, Part: part.Slug, Detail: fmt.Sprintf("the darn part's package sizes sum to %d changed lines, past the darn cut of %d; way forward: cut the part at a seam into chained darns, or make it an arras part when no seam holds, then run lym loom raddle-propose again", sum, darnSizeCut)})
		}
	}
	return findings
}
