// taskguard.go — which sessions a board write is judged to come from.
// It holds the refusal of a write that creates or promotes a task from a run's agent session,
// and the stamp a note such a session adds carries.
// It also holds the refusal of every write of a dobby's run relay but a user note.
// So it does of every write of a dobby's autonomy module but a note's removal.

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
// That holds bar the removed slugs dropped from its depends_on and ahead_of, and the revised time that drop stamps.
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
	before := make(map[string]Task, len(loaded))
	for _, task := range loaded {
		task.DependsOn = slices.DeleteFunc(slices.Clone(task.DependsOn), removed)
		task.AheadOf = slices.DeleteFunc(slices.Clone(task.AheadOf), removed)
		before[task.Slug] = task
	}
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
// The relay files the user note of a run's operator-only step, and makes no other board write.
// An entry the write leaves as it was, and a done entry it drops, are no write of the relay's.
// It returns the first refusal in after's order, then in loaded's.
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

// stampFiledBy stamps the notes a write adds when strandName names a session of a run of the hub hubShortname names.
// Each note of after whose slug loaded lacks gets the slug strandName carries as its FiledBy.
// A run of another hub is stamped nothing, since its slug names no entry of this board.
func stampFiledBy(strandName, hubShortname string, loaded, after []Task) {
	name, err := agentname.Parse(strandName)
	if err != nil || name.Shortname != hubShortname || !IsRunAgentSession(strandName) {
		return
	}
	existed := make(map[string]bool, len(loaded))
	for _, task := range loaded {
		existed[task.Slug] = true
	}
	for i := range after {
		if after[i].Kind == KindNote && !existed[after[i].Slug] {
			after[i].FiledBy = agentname.TaskSlug(strandName)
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
// triageStrand is the triage strand a triage record names and whose write passed its guard, "" for none;
// that strand creates tasks as its record allows.
// sandboxOwnerRun, when set, reports whether the session is a run of another hub that owns this hub as a sandbox.
// Such a run creates tasks as the operator does, and the check is read only once a task is created.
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
			return refuseTaskCreation(strandName, task.Slug, sandboxOwnerRun)
		}
	}
	return nil
}

// refuseTaskCreation refuses the run session strandName making slug a task.
// It passes when sandboxOwnerRun reports the session a run of a hub that owns this hub as a sandbox.
// A sandboxOwnerRun that fails refuses, naming its cause.
func refuseTaskCreation(strandName, slug string, sandboxOwnerRun func() (bool, error)) error {
	opening := fmt.Sprintf("the run session %s cannot make %q a task: only the operator decides what becomes a task", strandName, slug)
	const fileNote = "file the follow-up as a note with `lym board upsert` and \"kind\":\"note\""
	refusal := opening + "; way forward: " + fileNote + ", which the operator may promote"
	if sandboxOwnerRun == nil {
		return errors.New(refusal)
	}
	permitted, err := sandboxOwnerRun()
	if err != nil {
		return fmt.Errorf("%s; whether the session's hub owns this hub as a sandbox cannot be settled: %w; way forward: resolve the cause above, or %s",
			opening, err, fileNote)
	}
	if permitted {
		return nil
	}
	return errors.New(refusal)
}
