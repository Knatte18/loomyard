// replay.go holds the flow of the records replay, which brings a records branch level with a moved upstream,
// and the classification of the local commits it replays, sets aside or drops.

package fabriccore

import (
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// EndedHandedOver marks, in the ended set of a replay, a run this machine handed over to another.
const EndedHandedOver = "handed-over"

const (
	// FieldReplayAhead is the upstream's commit, the branch's tip and the commits the upstream lacks.
	// For the board it includes their merge base.
	// A replay handed a base reads the commits past that base instead, and the base stands in for the merge base.
	FieldReplayAhead Field = "replay_ahead"
	// FieldFinalizePair is the status of the next ended run's own pair.
	FieldFinalizePair Field = "finalize_pair"
	// FieldFinalizeParent is whether that pair's parent branch holds its task work.
	FieldFinalizeParent Field = "finalize_parent"
	// FieldFinalizePrime is the status the prime holds of that run.
	FieldFinalizePrime Field = "finalize_prime"
	// FieldReplayCommits is each commit's detail, and what the classification of it needs.
	FieldReplayCommits Field = "replay_commits"
	// FieldReplayBaseline is the tip after the picks and the worktree's changed files.
	FieldReplayBaseline Field = "replay_baseline"
	// FieldReplayEnd is the tip the replay ended on.
	FieldReplayEnd Field = "replay_end"
)

const (
	// ActionReplayPick picks Commits, oldest first, on top of SHA, the upstream.
	// It then moves the branch of the checkout at Path there from its tip Before, in one move.
	// It refuses a tracked change on any of Paths: Store, Path, SHA, Before, Commits and Paths.
	// It produces Dropped, the paths a pick conflicted on in Paths, and MoveFailed.
	ActionReplayPick ActionKind = "replay_pick"
	// ActionByEntryApply applies the commit SHA by entry to the checkout at Path through the replayers that claim its Paths.
	// Each file is read at Base, Before and SHA: Store, Path, SHA, Paths, Base and Before.
	// It produces Applied.
	ActionByEntryApply ActionKind = "by_entry_apply"
	// ActionByEntryCommit commits in the checkout at Path what the replayers kept of the commit SHA.
	// It leaves out Paths, the files the checkout held changed before: Store, Path, SHA, Message and Paths.
	ActionByEntryCommit ActionKind = "by_entry_commit"
	// ActionReplayRestore puts the checkout at Path back on its starting tip SHA: Store, Path and SHA.
	ActionReplayRestore ActionKind = "replay_restore"
	// ActionReplayKeep keeps the starting tip SHA of the checkout at Path under a local tag that also names Base,
	// so a process that ends in the replay leaves its commits on a ref: Store, Path, SHA and Base.
	ActionReplayKeep ActionKind = "replay_keep"
	// ActionReplayRelease drops the tag an ActionReplayKeep made: Store, Path, SHA, Base and Guarded.
	ActionReplayRelease ActionKind = "replay_release"
)

// OutcomeReplayDirty is a replay refused over an uncommitted change on a path it would touch.
const OutcomeReplayDirty OutcomeClass = "replay_dirty"

// ReplayCommit is one local commit the upstream lacks.
type ReplayCommit struct {
	SHA     string
	Message string
	Paths   []string
	Parent  string
	// Claimants maps each claimed path to the name of the replayer that claims it.
	Claimants map[string]string
	// Runs are the runs the run ledger says a commit touches whose every path is claimed.
	Runs []string
}

// ReplayFinalizeCheck is what is read of one ended run to tell whether this machine's own landing has reached it.
type ReplayFinalizeCheck struct {
	Slug        string
	PairFound   bool
	PairRows    fabriclayout.RunStatusRows
	ParentRead  bool
	ParentHolds bool
	PrimeRead   bool
	PrimeFound  bool
	PrimeRows   fabriclayout.RunStatusRows
	// Failed is set when a read failed, which counts the run as past its Finalize merge.
	Failed bool
}

// ReplayApplied is what one replayer answered when it applied a commit by entry.
type ReplayApplied struct {
	Replayer string
	Lost     []fabriclayout.ReplayFinding
	Refused  []fabriclayout.ReplayFinding
	// Empty is set when the replayer changed nothing.
	Empty bool
}

// ReplayFacts is what a records replay is handed and what its phases read.
type ReplayFacts struct {
	// Store is StoreRecords for a records worktree and StoreBolt for the board checkout, and Dir is that checkout.
	Store    Store
	Dir      string
	Upstream string
	// Base, when set, is the commit the local commits are counted from and applied against, in place of the merge base.
	// A replay handed one moves the checkout onto the upstream even when no local commit lies past it.
	Base string
	// Tip, when set, is the commit whose history past Base is replayed onto the checkout, in place of the checkout's own.
	// It is the tip a replay that ended early left under its tag.
	Tip string
	// Landed are the commits of Tip's history that the checkout already holds a copy of, so none is picked again.
	Landed []string
	// Ended maps each run origin has ended, or this machine handed over, to how.
	Ended map[string]string
	// LedgerName is the name of the replayer that implements the run ledger.
	LedgerName string

	// AheadRead is set once the upstream, the tip and the commits ahead were read.
	AheadRead   bool
	UpstreamSHA string
	Start       string
	// Ahead are the commits the upstream lacks, oldest first.
	Ahead     []string
	MergeBase string

	// Narrowed holds the checks of the ended runs read so far, in slug order.
	Narrowed []ReplayFinalizeCheck

	CommitsRead bool
	Commits     []ReplayCommit
	// RunDirs maps each live ended run to its record directory, a records-repository-relative slash path.
	RunDirs map[string]string

	BaselineRead bool
	AfterPicks   string
	Baseline     []string
	BaselineErr  error
	EndRead      bool
	End          string
	EndErr       error
}

// ReplayClasses is how a replay treats each local commit.
type ReplayClasses struct {
	// Live is the part of the ended set whose commits the replay may set aside.
	Live map[string]string
	// SetAside are the commits kept only under a tag, with the slug of each.
	SetAside []ReplaySetAside
	// Seed are the seed commits dropped.
	Seed []string
	// Picks are the commits replayed by cherry-pick, and ByEntry those replayed by entry, both oldest first.
	Picks   []string
	ByEntry []ReplayCommit
}

// ReplaySetAside is a commit a replay did not re-apply as it stood, kept under a tag.
type ReplaySetAside struct {
	Commit string
	Slug   string
	Tag    string
}

// ReplayResult is what a replay did with the local commits.
type ReplayResult struct {
	Replayed []string
	Dropped  []string
	SetAside []ReplaySetAside
	// Conflicts are the paths a stop conflicted on.
	Conflicts []string
	Lost      []fabriclayout.ReplayFinding
	Refused   []fabriclayout.ReplayFinding
	// Moved reports that the tip the replay ended on differs from the tip after the picks.
	Moved bool
	// Stop is the class of the action that stopped the flow, empty for none.
	Stop OutcomeClass
	// ReadErr is the failed read of the baseline or the end tip that stopped the flow.
	ReadErr error
}

// IsSeedCommit reports whether a commit is a droppable seeding commit:
// its first line is `lym: seed <subtree>` followed by one space and a non-empty parenthesised label,
// and it has at least one path, every one under the stencils or specs subtree.
// A bare `lym: seed <subtree>` subject, a sync commit and a hub-wide config commit report false.
func IsSeedCommit(message string, paths []string) bool {
	subject, _, _ := strings.Cut(message, "\n")
	rest, found := strings.CutPrefix(subject, fabriclayout.SeedSubjectPrefix)
	if !found {
		return false
	}
	subtree, label, found := strings.Cut(rest, " ")
	if !found || subtree == "" || len(label) <= len("()") || !strings.HasPrefix(label, "(") || !strings.HasSuffix(label, ")") {
		return false
	}
	if len(paths) == 0 {
		return false
	}
	for _, path := range paths {
		if !strings.HasPrefix(path, fabriclayout.StencilsSubtreeRel()+"/") && !strings.HasPrefix(path, fabriclayout.SpecsSubtreeRel()+"/") {
			return false
		}
	}
	return true
}

// EndedRunSlug returns the slug of the ended run whose record directory holds the first of paths.
// It reports true only when every path lies under some ended run's directory.
// runDirs maps each ended slug to its directory;
// a path that several directories hold counts for the slug that sorts first.
func EndedRunSlug(paths []string, runDirs map[string]string) (string, bool) {
	slugs := make([]string, 0, len(runDirs))
	for slug := range runDirs {
		slugs = append(slugs, slug)
	}
	slices.Sort(slugs)

	first := ""
	for _, path := range paths {
		index := slices.IndexFunc(slugs, func(slug string) bool { return strings.HasPrefix(path, runDirs[slug]+"/") })
		if index < 0 {
			return "", false
		}
		if first == "" {
			first = slugs[index]
		}
	}
	return first, first != ""
}

// RunsAllEnded reports whether runs is non-empty and every run in it is in ended.
func RunsAllEnded(runs []string, ended map[string]string) bool {
	return len(runs) > 0 && !slices.ContainsFunc(runs, func(slug string) bool { _, isEnded := ended[slug]; return !isEnded })
}

// ClaimedAsideSlug returns the set-aside slug of a by-entry commit whose replayer reported a loss or a refusal:
// the finding's entry when the replayer is the run ledger's, and `replayer/<name>` otherwise.
func ClaimedAsideSlug(ledgerName, replayerName, entry string) string {
	if replayerName == ledgerName {
		return entry
	}
	return "replayer/" + replayerName
}

// ClassifyReplay says how the replay treats each commit facts holds, and which part of the ended set is live.
func ClassifyReplay(facts ReplayFacts) ReplayClasses {
	classes := ReplayClasses{Live: LiveEnded(facts)}
	for _, commit := range facts.Commits {
		switch {
		case facts.Store == StoreRecords:
			if slug, aside := EndedRunSlug(commit.Paths, facts.RunDirs); aside {
				classes.SetAside = append(classes.SetAside, ReplaySetAside{Commit: commit.SHA, Slug: slug})
				continue
			}
			classes.Picks = append(classes.Picks, commit.SHA)
		case IsSeedCommit(commit.Message, commit.Paths):
			classes.Seed = append(classes.Seed, commit.SHA)
		case len(commit.Paths) > 0 && len(commit.Claimants) == len(commit.Paths):
			touchesOtherReplayer := slices.ContainsFunc(commit.Paths, func(path string) bool { return commit.Claimants[path] != facts.LedgerName })
			if RunsAllEnded(commit.Runs, classes.Live) && !touchesOtherReplayer {
				classes.SetAside = append(classes.SetAside, ReplaySetAside{Commit: commit.SHA, Slug: commit.Runs[0]})
				continue
			}
			classes.ByEntry = append(classes.ByEntry, commit)
		default:
			if !slices.Contains(facts.Landed, commit.SHA) {
				classes.Picks = append(classes.Picks, commit.SHA)
			}
		}
	}
	return classes
}

// NarrowedSlugs returns, sorted, the ended runs whose Finalize state decides whether they stay in the set.
// A run marked EndedHandedOver is not among them.
func NarrowedSlugs(ended map[string]string) []string {
	var slugs []string
	for slug, how := range ended {
		if how != EndedHandedOver {
			slugs = append(slugs, slug)
		}
	}
	slices.Sort(slugs)
	return slugs
}

// finalizeCheck judges one run's check as far as it was read.
// next is the read the judgement still needs, empty once entered is final.
func finalizeCheck(how string, check ReplayFinalizeCheck) (entered bool, next Field) {
	if check.Failed {
		return true, ""
	}
	if check.PairFound {
		byPair, askParent := FinalizeEnteredByPair(how, check.PairRows)
		switch {
		case byPair:
			return true, ""
		case askParent && !check.ParentRead:
			return false, FieldFinalizeParent
		case askParent && check.ParentHolds:
			return true, ""
		}
	}
	if !check.PrimeRead {
		return false, FieldFinalizePrime
	}
	return check.PrimeFound && FinalizeEnteredByPrime(check.PrimeRows), ""
}

// NextFinalizeRead returns the read that narrowing the ended set needs next, empty once every run was judged.
func NextFinalizeRead(facts ReplayFacts) Field {
	for i, slug := range NarrowedSlugs(facts.Ended) {
		if i >= len(facts.Narrowed) {
			return FieldFinalizePair
		}
		if _, next := finalizeCheck(facts.Ended[slug], facts.Narrowed[i]); next != "" {
			return next
		}
	}
	return ""
}

// LiveEnded returns the ended set without the runs whose check shows them past their Finalize merge.
func LiveEnded(facts ReplayFacts) map[string]string {
	live := map[string]string{}
	for slug, how := range facts.Ended {
		live[slug] = how
	}
	for _, check := range facts.Narrowed {
		if entered, _ := finalizeCheck(facts.Ended[check.Slug], check); entered {
			delete(live, check.Slug)
		}
	}
	return live
}

// ReplayRule answers the next step of a records replay.
// It reads the commits ahead and narrows the ended set to the runs this machine's own landing has not reached.
// It then classifies the commits, tags those set aside and picks.
// A board replay then applies each by-entry commit, restoring the starting tip when anything past the pick fails.
// It keeps the starting tip under a tag from before the pick until it ended.
// A failed move of the branch that may have left files of it in the checkout leaves that tag standing.
func ReplayRule(snapshot Snapshot) Answer {
	facts := snapshot.Replay
	ask := func(field Field) Answer { return Answer{Phase: PhaseUnderLock, Read: []Field{field}} }
	if !facts.AheadRead {
		return ask(FieldReplayAhead)
	}
	if len(facts.Ahead) == 0 && facts.Base == "" {
		return Answer{}
	}
	if len(NarrowedSlugs(facts.Ended)) > 0 {
		if snapshot.Seams == nil {
			return ask(FieldSeams)
		}
		if refusal := RefuseUnsupplied(snapshot, SeamRunRecordPaths, SeamStatusCodec); refusal != nil {
			return Answer{Refusal: refusal}
		}
		if next := NextFinalizeRead(facts); next != "" {
			return ask(next)
		}
	}
	if !facts.CommitsRead {
		return ask(FieldReplayCommits)
	}

	classes := ClassifyReplay(facts)
	if len(snapshot.Outcomes) == 0 {
		var actions []Action
		var touched []string
		for _, aside := range classes.SetAside {
			actions = append(actions, setAsideTagAction(facts, aside.Slug, aside.Commit))
		}
		// Every commit's paths count as touched, since the reset drops a set-aside commit too.
		for _, commit := range facts.Commits {
			touched = append(touched, commit.Paths...)
		}
		if keepsStart(facts, classes) {
			actions = append(actions, Action{Kind: ActionReplayKeep, Store: facts.Store, Path: facts.Dir, SHA: facts.Start, Base: facts.MergeBase})
		}
		return Answer{Actions: append(actions, Action{
			Kind: ActionReplayPick, Store: facts.Store, Path: facts.Dir, SHA: facts.UpstreamSHA, Before: facts.Start,
			Commits: classes.Picks, Paths: touched,
		})}
	}
	if !ranDone(snapshot, ActionReplayPick, facts.UpstreamSHA) || hasRun(snapshot, ActionReplayRestore, facts.Start) {
		// A failed move may have left its files in the checkout, and the tag is what refuses a commit of them.
		if pick, _ := ranKind(snapshot, ActionReplayPick); pick.Produced.MoveFailed {
			return Answer{}
		}
		return releaseStart(snapshot, true)
	}
	if facts.Store == StoreRecords || hasRun(snapshot, ActionReplayRelease, facts.Start) {
		return Answer{}
	}
	if lastFailed(snapshot) || facts.BaselineErr != nil || facts.EndErr != nil {
		return Answer{Actions: []Action{{Kind: ActionReplayRestore, Store: facts.Store, Path: facts.Dir, SHA: facts.Start}}}
	}
	if !facts.BaselineRead {
		return ask(FieldReplayBaseline)
	}
	applied := replayApplied(snapshot)
	for _, commit := range classes.ByEntry {
		apply := Action{
			Kind: ActionByEntryApply, Store: facts.Store, Path: facts.Dir, SHA: commit.SHA,
			Paths: byEntryPaths(facts, classes.Live, commit), Base: facts.MergeBase, Before: commit.Parent,
		}
		if !hasRun(snapshot, apply.Kind, commit.SHA) {
			return Answer{Actions: []Action{apply}}
		}
		var next []Action
		for _, action := range byEntryFollowUps(facts, applied, classes.Live, commit) {
			if !hasRun(snapshot, action.Kind, commit.SHA) {
				next = append(next, action)
			}
		}
		if len(next) > 0 {
			return Answer{Actions: next}
		}
	}
	if !facts.EndRead {
		return ask(FieldReplayEnd)
	}
	return releaseStart(snapshot, false)
}

// keepsStart reports whether a replay keeps its starting tip under a tag while it runs.
// A by-entry commit is made only once the branch has moved, so nothing else holds the original meanwhile.
// A replay of a Tip needs none, since that tip's own tag still stands.
func keepsStart(facts ReplayFacts, classes ReplayClasses) bool {
	return facts.Store == StoreBolt && facts.Tip == "" && len(classes.ByEntry) > 0
}

// releaseStart answers the release of the starting tip's tag, and the end of the flow when none stands or a release ran.
// A guarded release keeps the tag of a tip nothing else holds.
func releaseStart(snapshot Snapshot, guarded bool) Answer {
	facts := snapshot.Replay
	if !ranDone(snapshot, ActionReplayKeep, facts.Start) || hasRun(snapshot, ActionReplayRelease, facts.Start) {
		return Answer{}
	}
	return Answer{Actions: []Action{{
		Kind: ActionReplayRelease, Store: facts.Store, Path: facts.Dir, SHA: facts.Start, Base: facts.MergeBase, Guarded: guarded,
	}}}
}

// hasRun reports whether an action of kind on sha ran, whatever its outcome.
func hasRun(snapshot Snapshot, kind ActionKind, sha string) bool {
	return countRun(snapshot, func(a Action) bool { return a.Kind == kind && a.SHA == sha }) > 0
}

// ranDone reports whether an action of kind on sha ran and succeeded.
func ranDone(snapshot Snapshot, kind ActionKind, sha string) bool {
	return slices.ContainsFunc(snapshot.Outcomes, func(o Outcome) bool {
		return o.Action.Kind == kind && o.Action.SHA == sha && o.Class == OutcomeDone
	})
}

// setAsideTagAction returns the action that keeps the replayed checkout's commit sha under the local set-aside tag of slug.
func setAsideTagAction(facts ReplayFacts, slug, sha string) Action {
	return Action{Kind: ActionTag, Local: true, Store: facts.Store, Path: facts.Dir, Slug: slug, SHA: sha}
}

// replayTags maps each commit a done set-aside tag keeps to that tag.
func replayTags(snapshot Snapshot) map[string]string {
	tags := map[string]string{}
	for _, outcome := range snapshot.Outcomes {
		if outcome.Action.Kind == ActionTag && outcome.Class == OutcomeDone {
			tags[outcome.Action.SHA] = outcome.Produced.Tag
		}
	}
	return tags
}

// replayApplied maps each commit applied by entry to its replayers' answers, in the order they ran.
func replayApplied(snapshot Snapshot) map[string][]ReplayApplied {
	applied := map[string][]ReplayApplied{}
	for _, outcome := range snapshot.Outcomes {
		if outcome.Action.Kind == ActionByEntryApply {
			applied[outcome.Action.SHA] = append(applied[outcome.Action.SHA], outcome.Produced.Applied...)
		}
	}
	return applied
}

// byEntryPaths returns the paths of commit its by-entry apply applies:
// all of them, less the run ledger's own files when every run the commit touches is live.
func byEntryPaths(facts ReplayFacts, live map[string]string, commit ReplayCommit) []string {
	if !RunsAllEnded(commit.Runs, live) {
		return commit.Paths
	}
	return slices.DeleteFunc(slices.Clone(commit.Paths), func(path string) bool { return commit.Claimants[path] == facts.LedgerName })
}

// claimedAside returns the set-aside slug of a commit applied by entry, and whether its original is set aside.
// Every run of it being live sets it aside under the first of them;
// otherwise the first replayer in applied that reported a loss or a refusal does.
func claimedAside(facts ReplayFacts, applied map[string][]ReplayApplied, live map[string]string, commit ReplayCommit) (slug string, aside bool) {
	if RunsAllEnded(commit.Runs, live) {
		return commit.Runs[0], true
	}
	for _, answer := range applied[commit.SHA] {
		for _, findings := range [][]fabriclayout.ReplayFinding{answer.Lost, answer.Refused} {
			if len(findings) > 0 {
				return ClaimedAsideSlug(facts.LedgerName, answer.Replayer, findings[0].Entry), true
			}
		}
	}
	return "", false
}

// allEmpty reports whether no replayer in applied changed anything for the commit sha.
func allEmpty(applied map[string][]ReplayApplied, sha string) bool {
	return !slices.ContainsFunc(applied[sha], func(answer ReplayApplied) bool { return !answer.Empty })
}

// byEntryFollowUps lists what follows the apply of commit: the tag of its original and the commit of what was kept.
func byEntryFollowUps(facts ReplayFacts, applied map[string][]ReplayApplied, live map[string]string, commit ReplayCommit) []Action {
	var actions []Action
	if slug, aside := claimedAside(facts, applied, live, commit); aside {
		actions = append(actions, setAsideTagAction(facts, slug, commit.SHA))
	}
	if !allEmpty(applied, commit.SHA) {
		actions = append(actions, Action{
			Kind: ActionByEntryCommit, Store: facts.Store, Path: facts.Dir, SHA: commit.SHA, Message: commit.Message, Paths: facts.Baseline,
		})
	}
	return actions
}

// appendFindingsOf appends to all a copy of each of findings, marked as reported by replayer.
func appendFindingsOf(all []fabriclayout.ReplayFinding, replayer string, findings []fabriclayout.ReplayFinding) []fabriclayout.ReplayFinding {
	for _, finding := range findings {
		finding.Replayer = replayer
		all = append(all, finding)
	}
	return all
}

// ReplayVerdict reports what the flow the snapshot ended on did with the local commits.
// A replay that restored its starting tip replayed and dropped nothing.
func ReplayVerdict(snapshot Snapshot) ReplayResult {
	facts := snapshot.Replay
	var result ReplayResult
	if !facts.CommitsRead {
		return result
	}
	classes := ClassifyReplay(facts)
	tags, applied := replayTags(snapshot), replayApplied(snapshot)
	pick, _ := ranKind(snapshot, ActionReplayPick)
	for _, aside := range classes.SetAside {
		aside.Tag = tags[aside.Commit]
		result.SetAside = append(result.SetAside, aside)
	}
	result.Conflicts = pick.Produced.Paths
	for _, outcome := range snapshot.Outcomes {
		if outcome.Class != OutcomeDone && result.Stop == "" {
			result.Stop = outcome.Class
		}
	}
	result.ReadErr = facts.BaselineErr
	if result.ReadErr == nil {
		result.ReadErr = facts.EndErr
	}
	for _, commit := range classes.ByEntry {
		for _, answer := range applied[commit.SHA] {
			result.Lost = appendFindingsOf(result.Lost, answer.Replayer, answer.Lost)
			result.Refused = appendFindingsOf(result.Refused, answer.Replayer, answer.Refused)
		}
	}
	if !ranDone(snapshot, ActionReplayPick, facts.UpstreamSHA) {
		return result
	}

	result.Dropped = append(append(result.Dropped, pick.Produced.Dropped...), classes.Seed...)
	for _, commit := range facts.Commits {
		if slices.Contains(classes.Picks, commit.SHA) {
			if !slices.Contains(pick.Produced.Dropped, commit.SHA) {
				result.Replayed = append(result.Replayed, commit.SHA)
			}
			continue
		}
		if !slices.ContainsFunc(classes.ByEntry, func(c ReplayCommit) bool { return c.SHA == commit.SHA }) {
			continue
		}
		// A step that did not finish ends the walk, since no later commit was applied.
		unfinished := !ranDone(snapshot, ActionByEntryApply, commit.SHA) ||
			slices.ContainsFunc(byEntryFollowUps(facts, applied, classes.Live, commit), func(a Action) bool { return !ranDone(snapshot, a.Kind, a.SHA) })
		if unfinished {
			break
		}
		slug, aside := claimedAside(facts, applied, classes.Live, commit)
		if !allEmpty(applied, commit.SHA) {
			result.Replayed = append(result.Replayed, commit.SHA)
		}
		switch {
		case aside:
			result.SetAside = append(result.SetAside, ReplaySetAside{Commit: commit.SHA, Slug: slug, Tag: tags[commit.SHA]})
		case allEmpty(applied, commit.SHA):
			result.Dropped = append(result.Dropped, commit.SHA)
		}
	}
	if ranDone(snapshot, ActionReplayRestore, facts.Start) {
		result.Replayed, result.Dropped = nil, nil
	}
	result.Moved = facts.EndRead && facts.EndErr == nil && facts.End != facts.AfterPicks
	return result
}
