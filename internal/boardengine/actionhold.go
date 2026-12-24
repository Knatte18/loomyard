// actionhold.go holds what an action's `holds` means:
// which actions hold a task's landing,
// and what a write may add to the field.

package boardengine

import (
	"fmt"
	"slices"

	"github.com/Knatte18/loomyard/internal/actionconfig"
	"github.com/Knatte18/loomyard/internal/configengine"
)

// holdsKey is the key of Task.Holds in board.json and in the payload of a write.
const holdsKey = "holds"

// holdsLandingsKey is the key of a script's config entry that lets its actions hold landings.
const holdsLandingsKey = "holds_landings"

// HoldingActions returns the actions that hold the landing of the task slug, in the order of tasks.
// An action holds each task it names in `holds` until it is done, whatever other status it has and also under a park.
func HoldingActions(tasks []Task, slug string) []Task {
	return slices.DeleteFunc(slices.Clone(tasks), func(t Task) bool { return !holdsLanding(t, slug) })
}

// holdsLanding reports whether t is an action that is not done and names slug in `holds`.
func holdsLanding(t Task, slug string) bool {
	return t.Kind == KindAction && !isDone(t) && slices.Contains(t.Holds, slug)
}

// isOpenTask reports whether t is a task that is neither done nor abandoned.
func isOpenTask(t Task) bool {
	return t.Kind == KindTask && !isDone(t) && statusText(t.Status) != StatusAbandoned
}

// checkHoldsExist checks that each slug t names in `holds` is a key of held.
func checkHoldsExist(t Task, held map[string]*Task) error {
	for _, slug := range t.Holds {
		if _, found := held[slug]; !found {
			return fmt.Errorf("dangling hold: %q names %q in %s, and the board holds no such entry: way forward: name an open task by its slug, or take it out", t.Slug, slug, holdsKey)
		}
	}
	return nil
}

// checkAddedHolds checks that the script of now allows each landing the write adds to its holds,
// and that each such landing is an open task that is not a front task.
// before is the action as it stood, the zero Task for a new one.
// Under another script than before, the script is judged for every landing the action holds.
func (w actionWrite) checkAddedHolds(before, now Task) error {
	added := slices.DeleteFunc(slices.Clone(now.Holds), func(slug string) bool { return slices.Contains(before.Holds, slug) })
	if len(added) == 0 && (before.Script == now.Script || len(now.Holds) == 0) {
		return nil
	}
	config, err := w.readScripts(now.Slug)
	if err != nil {
		return err
	}
	if !config.Scripts[now.Script].HoldsLandings {
		return fmt.Errorf("action %q cannot hold a landing, since %s is off; way forward: leave %s empty, name a script that has it on, "+
			"or have the operator turn it on with `lym config %s --set '%s.%s.%s=true'`, from the hub's prime worktree in a shell outside any lym session",
			now.Slug, configengine.KeyName(actionconfig.ModuleName, actionconfig.ScriptsKey+"."+now.Script+"."+holdsLandingsKey), holdsKey,
			actionconfig.ModuleName, actionconfig.ScriptsKey, now.Script, holdsLandingsKey)
	}
	for _, slug := range added {
		held := w.after[slug]
		if !isOpenTask(held) {
			return fmt.Errorf("action %q cannot hold %q, which is no open task: way forward: take it out of %s, or name a task that has not landed", now.Slug, slug, holdsKey)
		}
		if held.Front {
			return fmt.Errorf("action %q cannot hold %q, which is a front task and lands ahead of other work: way forward: take it out of %s", now.Slug, slug, holdsKey)
		}
	}
	return nil
}
