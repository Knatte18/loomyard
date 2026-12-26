// `brieftask.go` defines `BriefTask`, the enriched read-only view of an entry.

package boardengine

import "time"

// BriefTask is an entry's enriched read-only view, with Layer, Pending and HasProposal computed at read time.
type BriefTask struct {
	ID        int      `json:"id"`
	Handle    string   `json:"handle,omitempty"`
	Slug      string   `json:"slug"`
	Title     string   `json:"title"`
	DependsOn []string `json:"depends_on"`
	// Pending lists the dependencies that are not yet met, in depends_on order; empty when the entry waits on nothing.
	Pending []string `json:"pending,omitempty"`
	// After lists the same dependencies as the board names them:
	// a slug of this board, or another hub's entry by its shortname and handle, such as `ten:T3`.
	After       []string  `json:"after,omitempty"`
	Kind        string    `json:"kind"`
	Labels      []string  `json:"labels"`
	Isolated    bool      `json:"isolated"`
	Brief       string    `json:"brief"`
	Priority    string    `json:"priority,omitempty"`
	Status      *string   `json:"status,omitempty"`
	Created     time.Time `json:"created,omitzero"`
	Revised     time.Time `json:"revised,omitzero"`
	Layer       string    `json:"layer"`
	HasProposal bool      `json:"has_proposal"`
	// Project is the slug of the project the entry belongs to, empty for an entry under no project.
	Project string `json:"project,omitempty"`
	// Lane is a project's lane, empty for every other entry and for a project in no lane.
	Lane string `json:"lane,omitempty"`
	// Driven is RootDrivenText or SelfDrivenText for a beam project, and empty for every other entry.
	Driven string `json:"driven,omitempty"`
	// Queue is a released task's 1-based place in its parent's release queue, the order its parent starts tasks in;
	// zero, stored as no key, for every other entry.
	Queue int `json:"queue,omitempty"`
	// OwnerMachine is the effective owner, recorded or read through the parent; empty for a note or when unresolved.
	OwnerMachine string `json:"owner_machine,omitempty"`
	// ParentBeam is the slug of the beam the entry belongs to, RootSubject for the prime;
	// empty when the beam cannot be resolved.
	ParentBeam string `json:"parent_beam,omitempty"`
	// Parked is the reason of the park the entry stands under, its own or its nearest parked project's;
	// empty when no park holds it.
	Parked string `json:"parked,omitempty"`
	// ParkedBy is the slug of the entry carrying that park, the entry's own slug for its own park; empty for none.
	ParkedBy string `json:"parked_by,omitempty"`
	// TriageSkip is the reason the triage with auto on leaves the note out; empty when the note is not skipped.
	TriageSkip string `json:"triage_skip,omitempty"`
	// GoalNeed says whether the goal a note stands under is reached without its work; empty for no mark.
	GoalNeed string `json:"goal_need,omitempty"`
	// Recur is the period a recurring note files a task for; empty for every other entry.
	Recur string `json:"recur,omitempty"`
	// Script is the name of the script an action runs; empty for every other entry.
	Script string `json:"script,omitempty"`
	// Holds lists the slugs of the tasks that land only once an action is done; empty for every other entry.
	Holds []string `json:"holds,omitempty"`
}

// IsDone reports whether the entry is done.
func (t BriefTask) IsDone() bool {
	return t.Layer == doneLayer
}
