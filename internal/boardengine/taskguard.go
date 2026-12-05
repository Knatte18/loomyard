// taskguard.go — which sessions a board write is judged to come from.
// It holds the refusal of a write that creates or promotes a task from a run's agent session.

package boardengine

import (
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
// A task is created when after holds one whose slug loaded holds no task for.
// A promote, a note upserted to kind task and a merge upserting a new task count;
// a note write and an edit of an existing task do not.
// It returns the first refusal in after's order.
func checkTaskCreation(strandName, triageStrand string, loaded, after []Task) error {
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
			return fmt.Errorf("the run session %s cannot make %q a task: only the operator decides what becomes a task; "+
				"way forward: file the follow-up as a note with `lym board upsert` and \"kind\":\"note\", which the operator may promote",
				strandName, task.Slug)
		}
	}
	return nil
}
