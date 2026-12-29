// deployrelease.go holds the operator's release of a deploy for one confirmed commit:
// which action of the board it releases, and the action it makes when none waits.

package boardengine

import "fmt"

// ReleaseDeploy releases one action that runs script, as the operator's own release that holds for commit alone.
// It releases the first draft of that script that nothing but its release holds back, and makes one when none stands.
// It releases nothing while an action of that script runs, or is released with nothing holding it back.
// It also returns the slugs of the draft actions of script that a park or an unmet wait holds back.
// It leaves those drafts as they are.
// commit is a full commit id, and the caller vouches that the operator confirmed it.
func (b *Board) ReleaseDeploy(script, commit string) (Task, []string, error) {
	operator := *b
	operator.strandName, operator.releaseCommit = "", commit
	if _, _, err := operator.boardCriticalSection(func(store *Store) (any, error) {
		_, found, _, err := readyDeployDraft(store, script)
		if err != nil {
			return nil, err
		}
		if found {
			return noWrite{}, nil
		}
		short := commit[:min(len(commit), shownCommitLength)]
		return store.UpsertTask(map[string]any{
			"slug": freeSlug(store, "deploy-"+short), "kind": KindAction, "title": "Deploy " + short, scriptKey: script,
		})
	}, nil); err != nil {
		return Task{}, nil, err
	}
	var waiting []string
	released, _, err := operator.boardCriticalSection(func(store *Store) (any, error) {
		draft, found, held, err := readyDeployDraft(store, script)
		waiting = held
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, fmt.Errorf("the draft action of the script %q changed while it was released, so nothing was released", script)
		}
		if err := store.SetStatus(draft.Slug, nil); err != nil {
			return nil, err
		}
		task, _ := store.GetTask(draft.Slug)
		return task, nil
	}, nil)
	if err != nil {
		return Task{}, nil, err
	}
	return released.(Task), waiting, nil
}

// readyDeployDraft returns the first draft action of script that no park and no unmet wait holds back,
// and the slugs of the drafts that one does hold back.
// No action of script may run or be about to.
func readyDeployDraft(store *Store, script string) (Task, bool, []string, error) {
	parks, dependencies := NewParks(store.tasks), newDependencies(store.tasks).withForeign(store.foreign)
	var draft Task
	var held []string
	found := false
	for _, task := range store.tasks {
		if task.Kind != KindAction || task.Script != script {
			continue
		}
		_, parkedBy := parks.Of(task.Slug)
		ready := parkedBy == "" && len(dependencies.Pending(task)) == 0
		if isRunningAction(task) || ready && IsEmptyStatus(task.Status) {
			return Task{}, false, nil, fmt.Errorf("the action %s `%s` of the script %q is already %s, so nothing more was released",
				task.Handle, task.Slug, script, ActionStatusText(task.Status))
		}
		switch {
		case !isDraft(task):
		case !ready:
			held = append(held, task.Slug)
		case !found:
			draft, found = task, true
		}
	}
	return draft, found, held, nil
}

// freeSlug returns base, or base with the first number from 2 that makes it a slug the store lacks.
func freeSlug(store *Store, base string) string {
	slug := base
	for number := 2; ; number++ {
		if _, taken := store.index(slug); !taken {
			return slug
		}
		slug = fmt.Sprintf("%s-%d", base, number)
	}
}
