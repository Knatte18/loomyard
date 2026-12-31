// landings.go maps each first-parent commit of the parent branch to the run that landed it.
// It adds the landings that only a run's index row gives.
// It classifies each landing's kind from the board labels and judges whether a fix repaired freshly landed code.

package reportengine

import (
	"fmt"
	"maps"
	"path"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// The kinds of a Landing.
const (
	LandingKindFix      = "fix"
	LandingKindFeature  = "feature"
	LandingKindOther    = "other"
	LandingKindUnmapped = "unmapped"
)

// The joins that map a landing to a run, from the surest to a guess.
// A trailer of the landing commit names the run, or the run's index row names the commit.
// An exact join goes by the run's task commit, and a time join by the window the run landed in.
const (
	JoinTrailer  = "trailer"
	JoinIndexRow = "index-row"
	JoinExact    = "exact"
	JoinTime     = "time"
)

// The verdicts of the fresh-code rule on a fix.
const (
	FreshnessFresh      = "fresh"
	FreshnessAged       = "aged"
	FreshnessNoPreImage = "no-pre-image"
)

// LLMStepsLanding is the LLMSteps key that counts a run landed by hand.
const LLMStepsLanding = "landing"

const (
	// firstHistoryPage is the page size of the first read of a walk down a tag's history.
	firstHistoryPage = 64

	// boardStatusDone is the status a board entry carries once its task is done.
	boardStatusDone = "done"

	labelBug         = boardengine.LabelBug
	labelFeature     = boardengine.LabelFeature
	labelEnhancement = boardengine.LabelEnhancement
)

// Landing is one first-parent commit of the parent branch that the report keeps, named by its SHA.
// Committed is its time in UTC, and Week its ISO week.
// Kind is one of the LandingKind constants.
// Slug names the run that landed the commit, and Tag is its tag, empty when no tag is matched to the landing.
// Join is the join that mapped the commit to its run, and is empty for an unmapped commit.
// Elsewhere marks a landing that only the run's index row gives, and that no count of landings includes:
// the row names a commit of another branch, or one that is not mapped to the run on the parent branch.
// Hand marks a commit landed without a finished run, and is never set for a time join.
// LandIncomplete is nil unless the claiming tag's full run has finished finalizing and has a record snapshot.
// Its value is true when the last record snapshot holds no completed landing entry.
// Fresh holds the fresh-code verdict of a fix or unmapped landing.
// It is empty for any other kind and when the read rates none.
type Landing struct {
	Commit         string    `json:"commit"`
	Committed      time.Time `json:"committed"`
	Week           string    `json:"week"`
	Kind           string    `json:"kind"`
	Slug           string    `json:"slug,omitempty"`
	Tag            string    `json:"tag,omitempty"`
	Join           string    `json:"join,omitempty"`
	Elsewhere      bool      `json:"elsewhere,omitempty"`
	Hand           bool      `json:"hand"`
	LandIncomplete *bool     `json:"land_incomplete"`
	Fresh          string    `json:"fresh,omitempty"`
}

// landingClaim is a run's claim on one parent-branch commit.
// selected is the index of the claiming tag among the selected tags, or -1 when no tag claims the commit.
type landingClaim struct {
	slug     string
	tag      string
	selected int
	join     string
}

// landingJoiner holds the state of one landing read.
type landingJoiner struct {
	src    Sources
	opts   Options
	report *Report

	// chain is the first-parent walk, oldest first,
	// and position maps a commit to its index in it.
	chain    []gitrepo.LogCommit
	position map[string]int

	// trailersFrom is the chain index of the oldest commit with a landing trailer, or the chain's length without one.
	// Only a commit before it can be a landing that neither a trailer nor an index row names.
	trailersFrom int

	// claimed maps a chain index to the claims on it.
	claimed map[int][]landingClaim

	// elsewhere holds the landings that only an index row gives, in tag order.
	elsewhere []Landing

	// pairOpened maps the index of each selected tag without a task commit to the opening of its pair.
	// The value is the committer time of the commit that opened the pair, zero when the history ended before it.
	pairOpened map[int]time.Time

	// checkpoints are the committer times of the landing checkpoint commits per slug, oldest first.
	checkpoints map[string][]time.Time

	// board is the board history the time join and the landing kinds read.
	board *boardHistory
}

// landingWalkStart returns the time the walk of the parent branch opens at:
// Options.FreshDays before Options.Since, so a fix's blamed lines can reach landings just before the window.
// It is zero, the whole history, for a zero Since.
func landingWalkStart(opts Options) time.Time {
	if opts.Since.IsZero() {
		return time.Time{}
	}
	return opts.Since.AddDate(0, 0, -opts.FreshDays)
}

// readLandings fills `Report.Landings` with one landing per first-parent commit of the parent branch
// that is not before `Options.Since`, and then the landings elsewhere made in that time.
// It sets `Landing` on each run that a landing maps to.
// Each run's `LLMSteps` entry for `LLMStepsLanding` is 1 for a hand landing and 0 otherwise.
// Under `Options.joinOnly` a mapped landing is of kind `LandingKindOther`,
// and no landing gets a fresh-code verdict.
func readLandings(src Sources, opts Options, report *Report) error {
	j := &landingJoiner{
		src:        src,
		opts:       opts,
		report:     report,
		position:   map[string]int{},
		claimed:    map[int][]landingClaim{},
		pairOpened: map[int]time.Time{},
	}
	for i := range report.Runs {
		report.Runs[i].LLMSteps[LLMStepsLanding] = 0
	}

	since := landingWalkStart(opts)
	newestFirst, err := src.Code.Log(src.ParentTip, gitrepo.LogQuery{FirstParent: true, Since: since})
	if err != nil {
		return fmt.Errorf("reportengine: walk the parent branch: %w", err)
	}
	for i := len(newestFirst) - 1; i >= 0; i-- {
		j.position[newestFirst[i].SHA] = len(j.chain)
		j.chain = append(j.chain, newestFirst[i])
	}

	settled := j.joinNamed()
	var owners []windowOwner
	if j.trailersFrom > 0 {
		if err := j.joinExact(settled); err != nil {
			return err
		}
		if j.checkpoints, err = readCheckpoints(src.Records, src.RecordsTip, j.checkpointFloor(since)); err != nil {
			return err
		}
		owners = j.timeJoinOwners(settled)
	}
	floor := since
	for _, owner := range owners {
		if !floor.IsZero() && owner.open.Before(floor) {
			floor = owner.open
		}
	}
	if j.board, err = listBoardHistory(src.Board, src.BoardTip, floor); err != nil {
		return err
	}
	if err := j.joinTime(owners); err != nil {
		return err
	}
	j.elsewhere = j.landingsElsewhere()
	if !opts.joinOnly {
		if err := j.board.readRest(); err != nil {
			return err
		}
		if err := j.board.readOlderLabels(j.slugsLackingLabels()); err != nil {
			return err
		}
	}
	j.assemble()
	return j.judgeFreshness()
}

// readCheckpoints returns the committer times of the landing checkpoint commits per slug, oldest first.
// It reads the records branch's first-parent line from floor to the tip.
// A zero floor reads the whole history.
func readCheckpoints(records Reader, tip string, floor time.Time) (map[string][]time.Time, error) {
	commits, err := records.Log(tip, gitrepo.LogQuery{FirstParent: true, Since: floor})
	if err != nil {
		return nil, fmt.Errorf("reportengine: walk the records branch for landing checkpoints: %w", err)
	}
	checkpoints := map[string][]time.Time{}
	for i := len(commits) - 1; i >= 0; i-- {
		subject, _, _ := strings.Cut(commits[i].Message, "\n")
		if slug, ok := loomengine.LandingCheckpointSlug(subject); ok {
			checkpoints[slug] = append(checkpoints[slug], commits[i].Committed)
		}
	}
	return checkpoints, nil
}

// checkpointFloor returns the time the walk for landing checkpoints opens at.
// That is since, the start of the parent walk.
// An older opening of a pair a tag found no task commit for moves it back.
// It is zero, the whole history, when since is zero or such a pair's opening was not reached.
func (j *landingJoiner) checkpointFloor(since time.Time) time.Time {
	floor := since
	for _, opened := range j.pairOpened {
		if opened.IsZero() {
			return time.Time{}
		}
		if !floor.IsZero() && opened.Before(floor) {
			floor = opened
		}
	}
	return floor
}

// slugsLackingLabels returns the slugs, sorted, that claim a landing kept in the report.
// Each has no entry in the board commits read at the landing's time.
func (j *landingJoiner) slugsLackingLabels() []string {
	lacking := map[string]bool{}
	note := func(slug string, landed time.Time) {
		if _, found := j.board.labelsAt(slug, landed); !found {
			lacking[slug] = true
		}
	}
	for index, commit := range j.chain {
		if held := j.claimed[index]; len(held) == 1 && !commit.Committed.Before(j.opts.Since) {
			note(held[0].slug, commit.Committed)
		}
	}
	for _, landing := range j.elsewhere {
		note(landing.Slug, landing.Committed)
	}
	return slices.Sorted(maps.Keys(lacking))
}

// taskCommitSearch is the outcome of a walk down a tag's history for a task-commit trailer.
// It holds the task commit when found.
// Otherwise openedAt is the committer time of the commit that opened the slug's pair, zero when the history ended first.
type taskCommitSearch struct {
	task     string
	found    bool
	openedAt time.Time
}

// taskCommitBelow returns the task commit named by the newest trailer in the first-parent history of tagCommit.
// The walk stops at that trailer, at the commit that opened slug's pair, or at the end of the history,
// so a trailer below that commit, which belongs to the parent and names one of its landings, is never read.
func (j *landingJoiner) taskCommitBelow(tagCommit, slug string) (taskCommitSearch, error) {
	var search taskCommitSearch
	err := walkTagHistory(j.src.Records, tagCommit, func(commit gitrepo.LogCommit) bool {
		if opensPair(commit, slug) {
			search.openedAt = commit.Committed
			return true
		}
		if sha, ok := fabricengine.TaskCommitOf(commit.Message); ok {
			search.task, search.found = sha, true
			return true
		}
		return false
	})
	return search, err
}

// opensPair reports whether commit is the origin-record commit that opened slug's pair.
func opensPair(commit gitrepo.LogCommit, slug string) bool {
	subject, _, _ := strings.Cut(commit.Message, "\n")
	opened, ok := fabriclayout.OriginRecordSlug(subject)
	return ok && opened == slug
}

// walkTagHistory calls visit on each commit of tagCommit's first-parent history in records, newest first.
// It stops when visit reports true or the history ends.
func walkTagHistory(records Reader, tagCommit string, visit func(gitrepo.LogCommit) bool) error {
	visited := 0
	for limit := firstHistoryPage; ; limit *= 2 {
		commits, err := records.Log(tagCommit, gitrepo.LogQuery{FirstParent: true, Limit: limit})
		if err != nil {
			return fmt.Errorf("reportengine: walk the history of %s: %w", tagCommit, err)
		}
		for _, commit := range commits[visited:] {
			if visit(commit) {
				return nil
			}
		}
		if len(commits) < limit {
			return nil
		}
		visited = len(commits)
	}
}

// landingOfTask returns the chain index of the commit before trailersFrom that landed task, or -1 when none did.
// A commit landed task when it is task itself, a merge with task as a parent after the first,
// or a squash with task's tree.
func (j *landingJoiner) landingOfTask(task string) int {
	if index, ok := j.position[task]; ok {
		if index < j.trailersFrom {
			return index
		}
		return -1
	}
	older := j.chain[:j.trailersFrom]
	for index, commit := range older {
		if len(commit.Parents) > 1 && slices.Contains(commit.Parents[1:], task) {
			return index
		}
	}
	taskCommits, err := j.src.Code.Log(task, gitrepo.LogQuery{Limit: 1})
	if err != nil || len(taskCommits) == 0 {
		return -1
	}
	for index, commit := range older {
		if commit.Tree != "" && commit.Tree == taskCommits[0].Tree {
			return index
		}
	}
	return -1
}

// isForkPoint reports whether commit is older than the opening of slug's pair in the history of tagCommit.
// A task branch that still ends at such a commit holds no work of its own.
// It reports false when that history holds no opening.
func (j *landingJoiner) isForkPoint(commit gitrepo.LogCommit, tagCommit, slug string) (bool, error) {
	var opened time.Time
	err := walkTagHistory(j.src.Records, tagCommit, func(record gitrepo.LogCommit) bool {
		if !opensPair(record, slug) {
			return false
		}
		opened = record.Committed
		return true
	})
	return commit.Committed.Before(opened), err
}

// joinNamed maps each commit whose landing trailer names a run to that run,
// and each other commit that an index row names to the run of that row.
// It sets trailersFrom.
// The returned set holds the indexes of the selected tags that are mapped or hold an index row.
func (j *landingJoiner) joinNamed() map[int]bool {
	settled := map[int]bool{}
	j.trailersFrom = len(j.chain)
	for index, commit := range j.chain {
		slug, named := fabriccore.TrailerValue(commit.Message, fabriclayout.LandingTrailerKey)
		if !named {
			continue
		}
		j.trailersFrom = min(j.trailersFrom, index)
		claim := landingClaim{slug: slug, selected: j.tagOfLanding(slug, commit), join: JoinTrailer}
		if claim.selected >= 0 {
			claim.tag = j.report.inputs.selected[claim.selected].tag.Name
			settled[claim.selected] = true
		}
		j.claimed[index] = []landingClaim{claim}
	}
	claims := map[int][]int{}
	for i, selected := range j.report.inputs.selected {
		if !selected.row.held {
			continue
		}
		settled[i] = true
		if index, ok := j.position[selected.row.commit]; ok && len(j.claimed[index]) == 0 {
			claims[index] = append(claims[index], i)
		}
	}
	j.addClaims(claims, JoinIndexRow)
	return settled
}

// tagOfLanding returns the index of slug's selected tag that archived the run commit landed, or -1 when there is none.
// That is the tag whose index row names commit.
// Without one it is the oldest tag not older than commit whose row names no commit.
func (j *landingJoiner) tagOfLanding(slug string, commit gitrepo.LogCommit) int {
	oldest := -1
	for i, selected := range j.report.inputs.selected {
		if selected.slug != slug {
			continue
		}
		if selected.row.commit == commit.SHA {
			return i
		}
		if oldest < 0 && selected.row.commit == "" && !selected.tag.Committed.Before(commit.Committed) {
			oldest = i
		}
	}
	return oldest
}

// addClaims records through join the claims of the selected tags on each chain index they are listed under.
// Two tags claiming one commit are a finding.
func (j *landingJoiner) addClaims(claims map[int][]int, join string) {
	for _, index := range slices.Sorted(maps.Keys(claims)) {
		tags := claims[index]
		if len(tags) > 1 {
			names := make([]string, len(tags))
			for k, i := range tags {
				names[k] = j.report.inputs.selected[i].tag.Name
			}
			j.report.Findings = append(j.report.Findings, Finding{Tag: names[0], Error: fmt.Sprintf("the tags %s claim one landing commit, %s", strings.Join(names, ", "), j.chain[index].SHA)})
		}
		for _, i := range tags {
			selected := j.report.inputs.selected[i]
			j.claimed[index] = append(j.claimed[index], landingClaim{slug: selected.slug, tag: selected.tag.Name, selected: i, join: join})
		}
	}
}

// joinExact maps each selected tag that is not settled and has a task commit to the commit that landed that task.
// Two tags claiming one commit are both left unmapped and the clash is a finding.
// It adds to settled each tag whose join it attempted, whether or not it mapped.
func (j *landingJoiner) joinExact(settled map[int]bool) error {
	claims := map[int][]int{}
	for i, selected := range j.report.inputs.selected {
		if settled[i] {
			continue
		}
		search, err := j.taskCommitBelow(selected.tag.Commit, selected.slug)
		if err != nil {
			return err
		}
		if !search.found {
			j.pairOpened[i] = search.openedAt
			continue
		}
		settled[i] = true
		index := j.landingOfTask(search.task)
		if index < 0 || len(j.claimed[index]) > 0 {
			continue
		}
		if landed := j.chain[index]; landed.SHA == search.task {
			forked, err := j.isForkPoint(landed, selected.tag.Commit, selected.slug)
			if err != nil {
				return err
			}
			if forked {
				continue
			}
		}
		claims[index] = append(claims[index], i)
	}
	j.addClaims(claims, JoinExact)
	return nil
}

// landingsElsewhere returns, in tag order, the landing each index row gives that no commit of the chain maps to its run.
// Those made before Options.Since are left out, and no landing has its kind yet.
func (j *landingJoiner) landingsElsewhere() []Landing {
	var landings []Landing
	for i, selected := range j.report.inputs.selected {
		row := selected.row
		if row.commit == "" || row.committed.Before(j.opts.Since) {
			continue
		}
		if index, ok := j.position[row.commit]; ok {
			if held := j.claimed[index]; len(held) == 1 && held[0].selected == i {
				continue
			}
		}
		landings = append(landings, Landing{
			Commit: row.commit, Committed: row.committed.UTC(), Week: isoWeekLabel(row.committed),
			Slug: selected.slug, Tag: selected.tag.Name, Join: JoinIndexRow, Elsewhere: true,
		})
	}
	return landings
}

// newestCheckpoint returns the newest of the times that lie after floor and at or before ceiling.
// A nil floor or ceiling leaves that bound open.
func newestCheckpoint(times []time.Time, floor, ceiling *time.Time) (time.Time, bool) {
	for k := len(times) - 1; k >= 0; k-- {
		if (floor == nil || times[k].After(*floor)) && (ceiling == nil || !times[k].After(*ceiling)) {
			return times[k], true
		}
	}
	return time.Time{}, false
}

// windowOwner is a run the time join maps: its slug, its tag, its index among the selected tags or -1 when it has none,
// and the landing checkpoint that opens its window.
type windowOwner struct {
	slug     string
	tag      string
	selected int
	open     time.Time
}

// timeJoinOwners returns the runs the time join maps, each with the checkpoint that opens its window:
// the tags that are not settled, and the slugs with a checkpoint after their newest tag.
// A slug with no tag needs only some checkpoint.
func (j *landingJoiner) timeJoinOwners(settled map[int]bool) []windowOwner {
	var owners []windowOwner
	taggedSlugs := map[string]bool{}
	for i, selected := range j.report.inputs.selected {
		taggedSlugs[selected.slug] = true
		if settled[i] {
			continue
		}
		ceiling := selected.tag.Committed
		if open, ok := newestCheckpoint(j.checkpoints[selected.slug], selected.previous, &ceiling); ok {
			owners = append(owners, windowOwner{slug: selected.slug, tag: selected.tag.Name, selected: i, open: open})
		}
	}
	var untagged []string
	for slug := range j.checkpoints {
		untagged = append(untagged, slug)
	}
	sort.Strings(untagged)
	for _, slug := range untagged {
		var floor *time.Time
		if newest, ok := j.report.inputs.newestTag[slug]; ok {
			floor = &newest
		}
		if open, ok := newestCheckpoint(j.checkpoints[slug], floor, nil); ok {
			owners = append(owners, windowOwner{slug: slug, selected: -1, open: open})
		}
	}
	return owners
}

// joinTime maps each owner to the first commit before trailersFrom in its window.
// A commit that a surer join claimed is skipped.
// A window opens at the owner's opening,
// and closes at the time of the first board commit after that opening that shows the slug's entry done.
// A window with no such board commit maps nothing.
// Two slugs claiming one commit are both left unmapped, and the clash is a finding.
// Under `Options.joinSlug`, another slug's window maps only when it may claim a commit
// that the named slug's windows claim, so a landing that only such a window would claim is left unmapped.
func (j *landingJoiner) joinTime(owners []windowOwner) error {
	claims := map[int][]windowOwner{}
	claim := func(owner windowOwner) error {
		index, err := j.windowCommit(owner)
		if err != nil || index < 0 {
			return err
		}
		claims[index] = append(claims[index], owner)
		return nil
	}
	for _, owner := range owners {
		if j.opts.joinSlug == "" || owner.slug == j.opts.joinSlug {
			if err := claim(owner); err != nil {
				return err
			}
		}
	}
	if j.opts.joinSlug != "" {
		var focus []int
		for index := range claims {
			focus = append(focus, index)
		}
		for _, owner := range owners {
			if owner.slug == j.opts.joinSlug || !slices.ContainsFunc(focus, func(index int) bool { return j.mayClaim(owner, index) }) {
				continue
			}
			if err := claim(owner); err != nil {
				return err
			}
		}
	}
	order := make([]int, 0, len(claims))
	for index := range claims {
		order = append(order, index)
	}
	sort.Ints(order)
	for _, index := range order {
		holders := claims[index]
		if len(holders) > 1 {
			names := make([]string, len(holders))
			for k, holder := range holders {
				names[k] = holder.slug
			}
			j.report.Findings = append(j.report.Findings, Finding{Tag: holders[0].tag, Error: fmt.Sprintf("the slugs %s claim one landing commit, %s, through the time join", strings.Join(names, ", "), j.chain[index].SHA)})
			continue
		}
		holder := holders[0]
		j.claimed[index] = append(j.claimed[index], landingClaim{slug: holder.slug, tag: holder.tag, selected: holder.selected, join: JoinTime})
	}
	return nil
}

// windowCommit returns the chain index of the first commit before trailersFrom in owner's window that no join claimed,
// or -1 when the window holds none or no board commit after its opening shows the slug's entry done.
func (j *landingJoiner) windowCommit(owner windowOwner) (int, error) {
	var closed *time.Time
	for index, commit := range j.chain[:j.trailersFrom] {
		if len(j.claimed[index]) > 0 || commit.Committed.Before(owner.open) {
			continue
		}
		if closed == nil {
			at, found, err := j.board.doneAfter(owner.slug, owner.open)
			if err != nil || !found {
				return -1, err
			}
			closed = &at
		}
		if !commit.Committed.After(*closed) {
			return index, nil
		}
	}
	return -1, nil
}

// mayClaim reports whether owner's window can claim the chain commit at target, whatever close the board gives it.
// It reports false when target lies before the opening,
// or when an earlier unclaimed commit at or after the opening is no newer than target.
func (j *landingJoiner) mayClaim(owner windowOwner, target int) bool {
	targetTime := j.chain[target].Committed
	if targetTime.Before(owner.open) {
		return false
	}
	for index, commit := range j.chain[:target] {
		if len(j.claimed[index]) > 0 || commit.Committed.Before(owner.open) {
			continue
		}
		if !commit.Committed.After(targetTime) {
			return false
		}
	}
	return true
}

// kindOfLabels maps board labels to a landing kind.
func kindOfLabels(labels []string) string {
	switch {
	case slices.Contains(labels, labelBug):
		return LandingKindFix
	case slices.Contains(labels, labelFeature), slices.Contains(labels, labelEnhancement):
		return LandingKindFeature
	}
	return LandingKindOther
}

// kindOfRun returns the kind of a landing that the run slug, archived under tag, made at landed.
// A slug that no board commit holds is a finding.
// Under Options.joinOnly it is the kind of no labels, and the board is not read.
func (j *landingJoiner) kindOfRun(slug, tag string, landed time.Time) string {
	if j.opts.joinOnly {
		return kindOfLabels(nil)
	}
	labels, found := j.board.labelsAt(slug, landed)
	if !found {
		j.report.Findings = append(j.report.Findings, Finding{Tag: tag, Error: fmt.Sprintf("no board commit holds an entry for the slug %q", slug)})
	}
	return kindOfLabels(labels)
}

// assemble builds Report.Landings from the walk and the claims, and appends the landings elsewhere.
func (j *landingJoiner) assemble() {
	for index, commit := range j.chain {
		if commit.Committed.Before(j.opts.Since) {
			continue
		}
		landing := Landing{Commit: commit.SHA, Committed: commit.Committed.UTC(), Week: isoWeekLabel(commit.Committed), Kind: LandingKindUnmapped}

		held := j.claimed[index]
		if len(held) == 1 {
			claim := held[0]
			landing.Slug, landing.Tag, landing.Join = claim.slug, claim.tag, claim.join
			landing.Kind = j.kindOfRun(claim.slug, claim.tag, commit.Committed)
			j.applyRun(&landing, claim)
		}
		j.report.Landings = append(j.report.Landings, landing)
	}
	for _, landing := range j.elsewhere {
		landing.Kind = j.kindOfRun(landing.Slug, landing.Tag, landing.Committed)
		j.report.Landings = append(j.report.Landings, landing)
	}
}

// applyRun sets what the claiming tag says about its landing:
// whether it was landed by hand, and whether the batten record never reached Land.
// A full run also points at the landing and counts a hand landing as an LLM step.
func (j *landingJoiner) applyRun(landing *Landing, claim landingClaim) {
	if claim.selected < 0 {
		return
	}
	selected := j.report.inputs.selected[claim.selected]
	if claim.join != JoinTime {
		landing.Hand = selected.noFinalize || (selected.run >= 0 && !selected.finalizeDone)
	}
	if selected.run < 0 {
		return
	}
	row := &j.report.Runs[selected.run]
	if selected.finalizeDone && len(row.battenSnapshots) > 0 {
		reachedLand := slices.ContainsFunc(row.battenSnapshots[len(row.battenSnapshots)-1].History, func(entry shedengine.HistoryEntry) bool {
			return entry.Producer == battenrecipe.NameLand && entry.Outcome == shedengine.Done
		})
		incomplete := !reachedLand
		landing.LandIncomplete = &incomplete
	}
}

// judgeFreshness rates each fix and unmapped landing by whether its modified lines mostly came from freshly landed code.
// Under Options.joinOnly or Options.SkipFreshness it rates none, and it never rates a landing elsewhere.
// It runs after assemble, which builds the landings it reads.
// It also points each full run at its landing on the parent branch.
func (j *landingJoiner) judgeFreshness() error {
	unrated := j.opts.joinOnly || j.opts.SkipFreshness
	for i := range j.report.Landings {
		landing := &j.report.Landings[i]
		if !unrated && !landing.Elsewhere && (landing.Kind == LandingKindFix || landing.Kind == LandingKindUnmapped) {
			fresh, err := j.freshnessOf(*landing)
			if err != nil {
				return err
			}
			landing.Fresh = fresh
		}
	}

	for i := range j.report.Landings {
		landing := &j.report.Landings[i]
		if landing.Elsewhere {
			continue
		}
		held := j.claimed[j.position[landing.Commit]]
		if len(held) != 1 || held[0].selected < 0 || j.report.inputs.selected[held[0].selected].run < 0 {
			continue
		}
		row := &j.report.Runs[j.report.inputs.selected[held[0].selected].run]
		row.Landing = landing
		if landing.Hand {
			row.LLMSteps[LLMStepsLanding] = 1
		}
	}
	return nil
}

// freshnessOf returns the verdict on the lines landing modifies or deletes in its first parent.
// It returns FreshnessNoPreImage when the landing modifies no code outside tests and docs or has no parent.
// Otherwise it returns FreshnessFresh when over half of those lines came from landings
// within Options.FreshDays days before it, and FreshnessAged when not.
func (j *landingJoiner) freshnessOf(landing Landing) (string, error) {
	preImage, err := j.src.Code.PreImageLines(landing.Commit)
	if err != nil {
		return "", fmt.Errorf("reportengine: read the pre-image of %s: %w", landing.Commit, err)
	}
	var paths []string
	for name, lines := range preImage {
		if len(lines) > 0 && !strings.HasSuffix(name, "_test.go") && !strings.HasPrefix(name, "docs/") && path.Ext(name) != ".md" {
			paths = append(paths, name)
		}
	}
	commit := j.chain[j.position[landing.Commit]]
	if len(paths) == 0 || len(commit.Parents) == 0 {
		return FreshnessNoPreImage, nil
	}
	sort.Strings(paths)

	window := time.Duration(j.opts.FreshDays) * 24 * time.Hour
	total, fresh := 0, 0
	for _, name := range paths {
		lines := preImage[name]
		attributed, err := j.src.Code.BlameLines(commit.Parents[0], name, lines)
		if err != nil {
			return "", fmt.Errorf("reportengine: blame %s at %s: %w", name, commit.Parents[0], err)
		}
		for _, line := range lines {
			total++
			index, walked := j.position[attributed[line]]
			if !walked {
				continue
			}
			written := j.chain[index].Committed
			if !written.After(landing.Committed) && landing.Committed.Sub(written) <= window {
				fresh++
			}
		}
	}
	if fresh*2 > total {
		return FreshnessFresh, nil
	}
	return FreshnessAged, nil
}
