// actionguard.go judges what a write does to the board's actions.
// It holds who may write one, which status, script and waits a write may give it,
// and the stamp of the operator's release.

package boardengine

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/actionconfig"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/operatorcommand"
)

// runningActionWayForward is the way forward of a refusal over a running action, formatted with its slug.
const runningActionWayForward = "wait until its run is settled, which for a script that replaces lym can come well after the script ends, " +
	"or, while its script still runs, have the operator or an orch end it with `lym action stop %s`"

// actionWrite is one write as the rules for actions read it.
type actionWrite struct {
	// strandName is the writing session, empty for the operator.
	strandName string
	// loaded and after hold the entries before and after the write by slug, under any rename the write made.
	loaded, after map[string]Task
	// ownRewrite marks a write in which the board itself moves the dependencies on one entry to others.
	ownRewrite bool
	// scripts reads the hub's scripts.
	// A nil scripts reads none.
	scripts func() (actionconfig.Config, error)
	// releaseCommit is the one commit the operator's release holds for, empty when it holds for any.
	releaseCommit string
}

// settleActions checks a write against the rules for actions and returns the first refusal, or nil.
// When the write passes, it updates the operator's release stamp on each action in after.
// A write of an action's own run passes as it stands, with no check and no update.
// ownRewrite is true when the board itself moves the dependencies on one entry to others.
// renamedTo is the slug the write renamed an entry to, or empty when it renamed none.
func (b *Board) settleActions(loaded, after []Task, ownRewrite bool, renamedTo string) error {
	if b.actionRunWrite {
		return nil
	}
	write := actionWrite{
		strandName: b.strandName, loaded: tasksBySlug(loaded), after: tasksBySlug(after),
		ownRewrite: ownRewrite, scripts: b.actionScripts, releaseCommit: b.releaseCommit,
	}
	for _, before := range loaded {
		if _, kept := write.after[before.Slug]; !kept && before.Kind == KindAction && !isDone(before) && !isOperatorOrOrchSession(b.strandName) {
			return actionWriterRefusal(b.strandName, before.Slug)
		}
	}
	if renamed, found := write.after[renamedTo]; found && renamed.Kind == KindAction && !isOperatorOrOrchSession(b.strandName) {
		return actionWriterRefusal(b.strandName, renamedTo)
	}
	for _, now := range after {
		if err := write.judge(now); err != nil {
			return err
		}
	}
	for i := range after {
		if after[i].Kind == KindAction {
			write.stamp(&after[i])
		}
	}
	return nil
}

// tasksBySlug indexes tasks by slug.
func tasksBySlug(tasks []Task) map[string]Task {
	bySlug := make(map[string]Task, len(tasks))
	for _, task := range tasks {
		bySlug[task.Slug] = task
	}
	return bySlug
}

// prior returns the entry the board held under now's slug, and whether it held one.
// Its holds leave out every slug the write removed from the board.
// Its dependencies do too, unless the write is an own rewrite or now still names the slug.
func (w actionWrite) prior(now Task) (Task, bool) {
	before, existed := w.loaded[now.Slug]
	if !existed {
		return Task{}, false
	}
	if w.ownRewrite {
		before.DependsOn = now.DependsOn
	} else {
		kept := keptSlugs(before.DependsOn, w.loaded, w.after)
		before.DependsOn = slices.DeleteFunc(slices.Clone(before.DependsOn), func(slug string) bool {
			return !slices.Contains(kept, slug) && !slices.Contains(now.DependsOn, slug)
		})
	}
	before.Holds = keptSlugs(before.Holds, w.loaded, w.after)
	return before, true
}

// keptSlugs returns slugs, leaving out those the write removed from the board.
// A slug not in loaded, such as one of another hub's entries, stays in the result.
func keptSlugs(slugs []string, loaded, after map[string]Task) []string {
	return slices.DeleteFunc(slices.Clone(slugs), func(slug string) bool {
		_, held := loaded[slug]
		_, kept := after[slug]
		return held && !kept
	})
}

// replayedOwnWaits returns a function that reports whether a commit's change of a wait on slug is the board's own.
// A hold of slug counts as a wait on it.
// parent holds the entries before the commit.
// commit holds the entries after it.
// origin holds the entries the commit is applied onto.
// The board's own waits are those on an entry the commit took off the board, and on the entry a rename of it added.
// So is a hold that an action not done in parent gained in place of such entries.
// A wait on an entry that origin changed, or that a task in origin newly waits on,
// is never the board's own, since origin keeps that entry.
func replayedOwnWaits(parent, commit, origin []Task) func(slug string) bool {
	held, kept, standing := tasksBySlug(parent), tasksBySlug(commit), tasksBySlug(origin)
	own, removedIDs := map[string]bool{}, map[int]bool{}
	for _, before := range parent {
		if _, found := kept[before.Slug]; found {
			continue
		}
		changed := false
		if now, found := standing[before.Slug]; found {
			changed = !replayFields.Same(now, before)
		}
		waitedOnAnew := slices.ContainsFunc(origin, func(t Task) bool {
			return slices.Contains(t.DependsOn, before.Slug) && !slices.Contains(held[t.Slug].DependsOn, before.Slug) ||
				slices.Contains(t.Holds, before.Slug) && !slices.Contains(held[t.Slug].Holds, before.Slug)
		})
		if !changed && !waitedOnAnew {
			own[before.Slug], removedIDs[before.ID] = true, true
		}
	}
	// A renamed entry keeps its id.
	for _, now := range commit {
		if _, found := held[now.Slug]; !found && removedIDs[now.ID] {
			own[now.Slug] = true
		}
	}
	for _, before := range parent {
		now, found := kept[before.Slug]
		if !found || before.Kind != KindAction || isDone(before) {
			continue
		}
		lost := slugsNotIn(before.Holds, now.Holds)
		if len(lost) == 0 || slices.ContainsFunc(lost, func(slug string) bool { return !own[slug] }) {
			continue
		}
		for _, taker := range slugsNotIn(now.Holds, before.Holds) {
			own[taker] = true
		}
	}
	return func(slug string) bool { return own[slug] }
}

// slugsNotIn returns the slugs of slugs that others lacks.
func slugsNotIn(slugs, others []string) []string {
	return slices.DeleteFunc(slices.Clone(slugs), func(slug string) bool { return slices.Contains(others, slug) })
}

// judge checks the write's effect on now against the rules for actions.
func (w actionWrite) judge(now Task) error {
	before, existed := w.prior(now)
	if existed {
		if err := checkActionKind(now.Slug, before.Kind, now.Kind); err != nil {
			return err
		}
	}
	if now.Kind != KindAction {
		return nil
	}
	// The compared fields read a null status and an empty one as equal,
	// and here the two differ.
	changed := !existed || len(changedFields(before, now)) > 0 || (before.Status == nil) != (now.Status == nil)
	if !isOperatorOrOrchSession(w.strandName) && changed {
		return actionWriterRefusal(w.strandName, now.Slug)
	}
	if err := checkActionStatus(before, existed, now); err != nil {
		return err
	}
	if !existed || before.Script != now.Script {
		if err := w.checkScript(now); err != nil {
			return err
		}
	}
	if w.strandName != "" && releases(before, existed, now) {
		if err := w.checkRelease(now); err != nil {
			return err
		}
	}
	if err := w.checkAddedHolds(before, now); err != nil {
		return err
	}
	return w.checkAddedWaits(before.DependsOn, now)
}

// actionWriterRefusal returns the error for a write by session strandName to action slug.
func actionWriterRefusal(strandName, slug string) error {
	return fmt.Errorf("the session %s cannot create, change or remove the action %q: only the operator and an orch write an action; "+
		"way forward: file what it should run, and when, as a note with `lym board upsert` and \"kind\":\"note\"", strandName, slug)
}

// checkActionStatus checks that the status a write gives the action is one a hand may set now.
// A write may release a draft or failed action, and make a released one a draft again.
func checkActionStatus(before Task, existed bool, now Task) error {
	held, wanted := "", statusText(now.Status)
	if now.Status != nil && wanted == "" {
		wanted = StatusDraft
	}
	if existed {
		held = statusText(before.Status)
	}
	if existed && (statusText(before.Status) == statusText(now.Status) && (before.Status == nil) == (now.Status == nil)) {
		return nil
	}
	switch {
	case held == StatusRunning:
		return fmt.Errorf("action %q is running, and no write changes the status of a running action: way forward: "+runningActionWayForward, now.Slug, now.Slug)
	case held == StatusDone:
		return fmt.Errorf("action %q is done, and a done action never runs again: way forward: file a new action with the same script", now.Slug)
	case wanted == "", wanted == StatusDraft && held != StatusFailed:
		return nil
	case wanted == StatusDraft:
		return fmt.Errorf("action %q has failed, and a write only releases it again: way forward: `%s` tries it again, or park it to hold it back", now.Slug, releaseCommand(now.Slug))
	}
	return fmt.Errorf("action %q cannot take status %q from a write, since only the run of its script sets running, failed and done: way forward: release it with `%s`, or set %q to hold it back",
		now.Slug, wanted, releaseCommand(now.Slug), StatusDraft)
}

// readScripts returns the hub's action scripts, and an empty config when the write reads none.
func (w actionWrite) readScripts(slug string) (actionconfig.Config, error) {
	if w.scripts == nil {
		return actionconfig.Config{}, nil
	}
	config, err := w.scripts()
	if err != nil {
		return actionconfig.Config{}, fmt.Errorf("the write of action %q cannot be checked, since the hub's action config does not load: %w", slug, err)
	}
	return config, nil
}

// checkScript checks that the hub's config names the script of the action now.
func (w actionWrite) checkScript(now Task) error {
	config, err := w.readScripts(now.Slug)
	if err != nil {
		return err
	}
	if _, configured := config.Scripts[now.Script]; configured {
		return nil
	}
	names := "none"
	if len(config.Scripts) > 0 {
		names = strings.Join(config.Names(), ", ")
	}
	return fmt.Errorf("action %q names script %q, which %s does not hold; it holds: %s; way forward: name one of those, "+
		"or have the operator add the script with `lym config %s --set '%s.<name>.command=<command>'`, from the hub's prime worktree in a shell outside any lym session",
		now.Slug, now.Script, configengine.KeyName(actionconfig.ModuleName, actionconfig.ScriptsKey), names, actionconfig.ModuleName, actionconfig.ScriptsKey)
}

// checkRelease checks that the session may release the action now, which its script does not leave to the operator.
func (w actionWrite) checkRelease(now Task) error {
	config, err := w.readScripts(now.Slug)
	if err != nil {
		return err
	}
	script := config.Scripts[now.Script]
	if !script.OperatorRelease {
		return nil
	}
	fromSlack := ""
	if script.ReplacesLym {
		fromSlack = fmt.Sprintf(", or with `%s` in the hub's Slack channel", operatorcommand.Command{Verb: operatorcommand.Deploy})
	}
	return fmt.Errorf("the session %s cannot release action %q, since %s leaves its release to the operator; "+
		"way forward: ask the operator to release it in the hub view, or with `%s` in a shell outside any lym session%s",
		w.strandName, now.Slug, configengine.KeyName(actionconfig.ModuleName, actionconfig.ScriptsKey+"."+now.Script+"."+operatorReleaseKey), releaseCommand(now.Slug), fromSlack)
}

// checkAddedWaits checks that no dependency the write adds to now lands inside an open beam.
// before are the dependencies the action had.
func (w actionWrite) checkAddedWaits(before []string, now Task) error {
	for _, dep := range now.DependsOn {
		if slices.Contains(before, dep) {
			continue
		}
		if beam := outermostOpenBeam(w.after, dep); beam != "" {
			return fmt.Errorf("action %q cannot wait on %q, which lands inside the beam %q while the action runs in the prime; "+
				"way forward: name %q in depends_on instead, which is done once that beam has landed", now.Slug, dep, beam, beam)
		}
	}
	return nil
}

// checkMovedWaits checks that no dependency an action has in after but not in loaded lands inside an open beam.
func checkMovedWaits(loaded, after []Task) error {
	before, write := tasksBySlug(loaded), actionWrite{after: tasksBySlug(after)}
	for _, now := range after {
		if now.Kind != KindAction {
			continue
		}
		if err := write.checkAddedWaits(before[now.Slug].DependsOn, now); err != nil {
			return err
		}
	}
	return nil
}

// stamp gives the action now the stamp of the operator's release the write leaves it with.
// The operator's release stamps the script's name and the one commit it holds for, if any.
// Any other session's release clears the stamp and its commit.
// A release also clears the facts of the last run and the count of runner deaths.
// The operator's change of the script on a stamped action moves the stamp to the new name.
// Another session's change of the script, the dependencies or the holds voids the stamp and makes the action a draft.
func (w actionWrite) stamp(now *Task) {
	before, existed := w.prior(*now)
	now.OperatorRelease, now.OperatorReleaseCommit = before.OperatorRelease, before.OperatorReleaseCommit
	scriptChanged := existed && before.Script != now.Script
	switch {
	case releases(before, existed, *now):
		clearActionRun(now)
		now.ActionRunnerDeaths = 0
		now.OperatorRelease, now.OperatorReleaseCommit = "", ""
		if w.strandName == "" {
			now.OperatorRelease, now.OperatorReleaseCommit = now.Script, w.releaseCommit
		}
	case now.OperatorRelease == "":
	case w.strandName == "" && scriptChanged:
		now.OperatorRelease = now.Script
	case w.strandName != "" && (scriptChanged || !slices.Equal(before.DependsOn, now.DependsOn) || !slices.Equal(before.Holds, now.Holds)):
		draft := StatusDraft
		now.OperatorRelease, now.OperatorReleaseCommit, now.Status = "", "", &draft
	}
}

// runningActionGoneRefusal returns the error for a write that takes the slug of a running action off the board.
func runningActionGoneRefusal(slug string) error {
	return fmt.Errorf("action %q is running, and a running action is not removed or renamed: way forward: "+runningActionWayForward, slug, slug)
}

// refuseActionStatusPush checks that a pushed status write does not set the status of the action selector names,
// and passes every other entry.
func refuseActionStatusPush(store *Store, selector any) error {
	entry, found := store.GetTask(selector)
	if !found || entry.Kind != KindAction {
		return nil
	}
	return fmt.Errorf("entry %q is an action, and only the run of its script settles its status: way forward: release it with `%s`", entry.Slug, releaseCommand(entry.Slug))
}

// checkActionLocks checks that a write removes no running action,
// and that it changes neither the script, the dependencies nor the holds of a running or done action.
// A dependency or a held task the write itself removed from the board is no change.
// Nor is a change ownWait accepts, whether it was added or removed.
// A nil ownWait accepts none.
func checkActionLocks(loaded, after []Task, ownWait func(slug string) bool) error {
	loadedBySlug, afterBySlug := tasksBySlug(loaded), tasksBySlug(after)
	unchanged := func(before, now []string) bool {
		before = keptSlugs(before, loadedBySlug, afterBySlug)
		if ownWait != nil {
			before = slices.DeleteFunc(before, ownWait)
			now = slices.DeleteFunc(slices.Clone(now), ownWait)
		}
		return slices.Equal(before, now)
	}
	for _, before := range loaded {
		if before.Kind != KindAction || (!isRunningAction(before) && !isDone(before)) {
			continue
		}
		now, kept := afterBySlug[before.Slug]
		if !kept {
			if isRunningAction(before) {
				return runningActionGoneRefusal(before.Slug)
			}
			continue
		}
		if before.Script == now.Script && unchanged(before.DependsOn, now.DependsOn) && unchanged(before.Holds, now.Holds) {
			continue
		}
		if isRunningAction(before) {
			return fmt.Errorf("action %q is running, and its %s, depends_on and %s stand while it runs: way forward: "+runningActionWayForward,
				before.Slug, scriptKey, holdsKey, before.Slug)
		}
		return fmt.Errorf("action %q is done, and its %s, depends_on and %s stay as the record of what ran: way forward: file a new action", before.Slug, scriptKey, holdsKey)
	}
	return nil
}
