// taskguard.go — which sessions a board write is judged to come from.
// It holds the refusal of a write that creates or promotes a task from a run's agent session,
// and the stamp a note such a session adds carries.

package boardengine

import (
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/agentname"
)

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
