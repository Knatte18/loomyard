// taskguard.go holds the guards that judge which session a board write comes from.
// It refuses a run agent's task creation or promotion, bar the triage strand's and those of a sandbox owner's run,
// and stamps the notes a run of the board's own hub adds with the slug its agent's name carries.
// It refuses a run agent, with the same exceptions, a release of a draft task, a change of a run status but to done,
// and a change of a done task or project to another status or kind.
// It refuses a dobby's run relay every write but a user note, and its autonomy module every write but a note's removal.

package boardengine

import (
	"errors"
	"fmt"
	"reflect"
	"slices"

	"github.com/Knatte18/loomyard/internal/agentname"
)

// isModuleSession reports whether strandName is a dobby's autonomy module, `<shortname>:AUTONOMY` or scoped.
func isModuleSession(strandName string) bool {
	_, name, err := agentname.ParseProgram(strandName)
	return err == nil && name == agentname.ProgramAutonomy
}

// checkModuleWrite refuses a net change of the autonomy module strandName that does anything but remove notes.
// The module's one board write is the removal of a note a board-tidy report lists; its other verbs write no entry.
// An entry left as it was is no write of the module's.
// That holds bar the removed slugs dropped from its depends_on, holds and ahead_of,
// and the revised time that drop stamps.
// Neither is a done entry it drops.
// It returns the first refusal in after's order, then in loaded's.
func checkModuleWrite(strandName string, loaded, after []Task) error {
	if !isModuleSession(strandName) {
		return nil
	}
	kept := make(map[string]bool, len(after))
	for _, task := range after {
		kept[task.Slug] = true
	}
	removed := func(slug string) bool { return !kept[slug] }
	for _, task := range loaded {
		if removed(task.Slug) && task.Kind != KindNote && !isDone(task) {
			return refuseModuleWrite(strandName, task.Slug)
		}
	}
	stripped := slices.Clone(loaded)
	stripReferences(stripped, removed)
	before := tasksBySlug(stripped)
	for _, task := range after {
		prior, existed := before[task.Slug]
		if existed {
			prior.Revised = task.Revised
		}
		if !existed || !reflect.DeepEqual(prior, task) {
			return refuseModuleWrite(strandName, task.Slug)
		}
	}
	return nil
}

// refuseModuleWrite refuses the autonomy module strandName its write of slug.
func refuseModuleWrite(strandName, slug string) error {
	return fmt.Errorf("the autonomy module %s cannot write %q: it only removes a note a board-tidy report lists; "+
		"way forward: mail the orch the step, which it takes or puts to the operator", strandName, slug)
}

// isRelaySession reports whether strandName is a dobby's run relay, `<shortname>:RELAY` or `<shortname>:<slug>:RELAY`.
func isRelaySession(strandName string) bool {
	_, name, err := agentname.ParseProgram(strandName)
	return err == nil && name == agentname.ProgramRelay
}

// checkRelayWrite refuses a net change of the run relay strandName that writes anything but a user note:
// a note carrying the user type label.
// The relay files a run's operator-only step as such a note.
// An entry the write leaves as it was is no write of the relay's, and neither is a done entry it drops.
// The error names the first refused entry, in after's order and then in loaded's.
func checkRelayWrite(strandName string, loaded, after []Task) error {
	if !isRelaySession(strandName) {
		return nil
	}
	before := make(map[string]Task, len(loaded))
	for _, task := range loaded {
		before[task.Slug] = task
	}
	kept := make(map[string]bool, len(after))
	for _, task := range after {
		kept[task.Slug] = true
		prior, existed := before[task.Slug]
		if existed && reflect.DeepEqual(prior, task) {
			continue
		}
		if !isUserStep(task) || (existed && !isUserStep(prior)) {
			return refuseRelayWrite(strandName, task.Slug)
		}
	}
	for _, task := range loaded {
		if !kept[task.Slug] && !isDone(task) {
			return refuseRelayWrite(strandName, task.Slug)
		}
	}
	return nil
}

// refuseRelayWrite refuses the run relay strandName its write of slug.
func refuseRelayWrite(strandName, slug string) error {
	return fmt.Errorf("the run relay %s cannot write %q: it writes only a note carrying the %s type label; "+
		"way forward: file the operator's step as a note with \"kind\":\"note\" and \"labels\":[%q]", strandName, slug, UserType, UserType)
}

// IsRunAgentSession reports whether strandName is a session of a run's agent.
// Such a name carries a task slug under any role but the orch's;
// an empty name, a slug-free name and an orch thread's name are not.
func IsRunAgentSession(strandName string) bool {
	name, err := agentname.Parse(strandName)
	return err == nil && name.Slug != "" && !agentname.MatchesRole(name.Role, agentname.RoleOrch)
}

// hubRunSlug returns the slug of the run whose agent strandName names, when it is a run of the hub hubShortname names.
// It is "" for every other session, a run of another hub included, since that run's slug names no entry of this board.
func hubRunSlug(strandName, hubShortname string) string {
	name, err := agentname.Parse(strandName)
	if err != nil || name.Shortname != hubShortname || !IsRunAgentSession(strandName) {
		return ""
	}
	return name.Slug
}

// stampFiledBy stamps the notes a write adds when strandName names a session of a run of the hub hubShortname names.
// Each note of after whose slug loaded lacks gets the slug strandName carries as its FiledBy.
func stampFiledBy(strandName, hubShortname string, loaded, after []Task) {
	run := hubRunSlug(strandName, hubShortname)
	if run == "" {
		return
	}
	existed := make(map[string]bool, len(loaded))
	for _, task := range loaded {
		existed[task.Slug] = true
	}
	for i := range after {
		if after[i].Kind == KindNote && !existed[after[i].Slug] {
			after[i].FiledBy = run
		}
	}
}

// isOperatorOrOrchSession reports whether strandName is the operator, who has no strand name, or an orch thread.
func isOperatorOrOrchSession(strandName string) bool {
	if strandName == "" {
		return true
	}
	name, err := agentname.Parse(strandName)
	return err == nil && agentname.MatchesRole(name.Role, agentname.RoleOrch)
}

// checkTaskCreation refuses a net change that creates a task, for a run agent's strandName.
// triageStrand names the triage strand, which may create tasks, or "" for none.
// sandboxOwnerRun, when set, reports whether the session is a run of another hub that owns this hub as a sandbox.
// Such a run may create tasks as the operator does,
// and sandboxOwnerRun is only called once a task is created.
// A task is created when after holds one whose slug loaded holds no task for.
// A promote, a note upserted to kind task and a merge upserting a new task count;
// a note write and an edit of an existing task do not.
// It returns the first refusal in after's order.
func checkTaskCreation(strandName, triageStrand string, sandboxOwnerRun func() (bool, error), loaded, after []Task) error {
	if !IsRunAgentSession(strandName) || (triageStrand != "" && strandName == triageStrand) {
		return nil
	}
	wasTask := make(map[string]bool, len(loaded))
	for _, task := range loaded {
		if task.Kind == KindTask {
			wasTask[task.Slug] = true
		}
	}
	for _, task := range after {
		if task.Kind == KindTask && !wasTask[task.Slug] {
			return refuseUnlessSandboxOwner(sandboxOwnerRun,
				fmt.Sprintf("the run session %s cannot make %q a task: only the operator decides what becomes a task", strandName, task.Slug),
				"file the follow-up as a note with `lym board upsert` and \"kind\":\"note\", which the operator may promote")
		}
	}
	return nil
}

// checkStatusChanges refuses a net change of a status that is not a run agent's to make, for a run agent's strandName.
// Such a change takes a task out of draft or replaces a run status by any other status but done.
// Giving a done task or project another status or kind is such a change too.
// triageStrand names the triage strand, whose status changes pass, or "" for none.
// The changes also pass when sandboxOwnerRun reports the session a run of a hub that owns this hub as a sandbox.
// sandboxOwnerRun is only called once such a change is found.
// It returns the first refusal in after's order.
func checkStatusChanges(strandName, triageStrand string, sandboxOwnerRun func() (bool, error), loaded, after []Task) error {
	if !IsRunAgentSession(strandName) || (triageStrand != "" && strandName == triageStrand) {
		return nil
	}
	before := tasksBySlug(loaded)
	for _, task := range after {
		prior, existed := before[task.Slug]
		if !existed {
			continue
		}
		moved := statusText(prior.Status) != statusText(task.Status)
		switch {
		case moved && prior.Kind == KindTask && task.Kind == KindTask && isDraft(prior):
			return refuseUnlessSandboxOwner(sandboxOwnerRun,
				fmt.Sprintf("the run session %s cannot take the task %q out of draft: only the operator decides what starts", strandName, task.Slug),
				"leave the task a draft and name it to the orch, which releases it on the operator's word")
		case (moved || task.Kind != prior.Kind) && isDone(prior) && (prior.Kind == KindTask || prior.Kind == KindProject):
			return refuseUnlessSandboxOwner(sandboxOwnerRun,
				fmt.Sprintf("the run session %s cannot reopen or recast the done entry %q: only the operator decides what starts again",
					strandName, task.Slug),
				"leave the entry done and name it to the orch, which reopens it on the operator's word")
		case moved && IsRunStatus(prior.Status) && !isDone(task):
			return refuseUnlessSandboxOwner(sandboxOwnerRun,
				fmt.Sprintf("the run session %s cannot change the status of %q from %q to %q: a run's status keeps the entry's scope fixed, and only the run's own steps move it",
					strandName, task.Slug, statusText(prior.Status), statusText(task.Status)),
				"leave the status as it stands, and file a finding as a note with `lym board upsert` and \"kind\":\"note\"")
		}
	}
	return nil
}

// refuseUnlessSandboxOwner returns the refusal opening states, with wayForward as its way forward.
// It passes when sandboxOwnerRun reports the session a run of a hub that owns this hub as a sandbox.
// A sandboxOwnerRun that fails refuses, and the refusal wraps its error.
func refuseUnlessSandboxOwner(sandboxOwnerRun func() (bool, error), opening, wayForward string) error {
	refusal := opening + "; way forward: " + wayForward
	if sandboxOwnerRun == nil {
		return errors.New(refusal)
	}
	permitted, err := sandboxOwnerRun()
	if err != nil {
		return fmt.Errorf("%s; whether the session's hub owns this hub as a sandbox cannot be settled: %w; way forward: resolve the cause above, or %s",
			opening, err, wayForward)
	}
	if permitted {
		return nil
	}
	return errors.New(refusal)
}
