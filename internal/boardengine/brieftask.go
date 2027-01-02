// `brieftask.go` defines `BriefTask`, the enriched read-only view of an entry.

package boardengine

import "time"

// BriefTask is an entry's enriched read-only view, with Layer, Pending and HasProposal computed at read time.
// Its Status is done for an action whose script has succeeded, also while the action still holds what waits on it.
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
	// Dossiers lists the slugs of the dossiers the entry came from; empty for none.
	Dossiers []string `json:"dossiers,omitempty"`
	// Lane is a project's lane, empty for every other entry and for a project in no lane.
	Lane string `json:"lane,omitempty"`
	// Driven is RootDrivenText or SelfDrivenText for a beam project, and empty for every other entry.
	Driven string `json:"driven,omitempty"`
	// GoalMark says in plain words where a goal project's goal stands, and is empty for every other entry.
	GoalMark string `json:"goal_mark,omitempty"`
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
	// Recur is the period or interval at which a recurring note files a task or sends mail; empty for every other entry.
	Recur string `json:"recur,omitempty"`
	// RecurText is the text of that note's Recurrence; empty for every other entry.
	RecurText string `json:"recur_text,omitempty"`
	// Chore is the slug of the chore that filed the task; empty for every other entry.
	Chore string `json:"chore,omitempty"`
	// Script is the name of the script an action runs; empty for every other entry.
	Script string `json:"script,omitempty"`
	// Holds lists the slugs of the tasks that land only once an action is done; empty for every other entry.
	Holds []string `json:"holds,omitempty"`
}

// IsDone reports whether the entry is done.
func (t BriefTask) IsDone() bool {
	return t.Layer == doneLayer
}

// ListTasksBrief returns the tasks carrying every label in labels, or all tasks when labels is empty.
// Each brief is enriched with the computed Layer and HasProposal fields.
// A task and a project carry their effective owner, which for a task comes from its beam or the root;
// a note carries none.
func (s *Store) ListTasksBrief(labels []string) []BriefTask {
	layerMap, err := ComputeLayers(s.tasks, s.foreign)
	if err != nil {
		// A list never fails on layers it cannot compute: every layer is then empty.
		layerMap = make(map[string]string)
		for _, t := range s.tasks {
			layerMap[t.Slug] = ""
		}
	}

	// list, find and --text agree with the rendered board, which is in README order.
	// A list never fails on an order it cannot compute: it then keeps the store order.
	ordered := s.tasks
	if ro, err := RenderOrder(s.tasks, s.foreign); err == nil {
		ordered = make([]Task, len(ro))
		for i, twl := range ro {
			ordered[i] = twl.Task
		}
	}

	owners := ownersOf(s.primeOwner, s.tasks)
	parentOf := parentOfOrPrime(s.parentOf)
	dependencies := newDependencies(s.tasks).withForeign(s.foreign)
	queue := QueuePositions(s.tasks)
	parks, goals, now := NewParks(s.tasks), s.goals(), s.now()
	result := make([]BriefTask, 0, len(s.tasks))
	for _, t := range ordered {
		if !hasAllLabels(t, labels) {
			continue
		}
		owner := ""
		if t.Kind == KindTask || t.Kind == KindProject {
			// A resolver error leaves the cell empty: a list never fails on a parent it cannot read.
			owner, _ = owners.Effective(t.Slug, parentOf)
		}
		// The listing prints the prime as RootSubject, since an empty value reads as no beam.
		// A resolver error leaves the cell empty, as for the owner.
		parentBeam := ParentBeam(s.tasks, t.Slug)
		var parentErr error
		if s.parentOf != nil {
			parentBeam, parentErr = s.parentOf(t.Slug)
		}
		switch {
		case parentErr != nil:
			parentBeam = ""
		case parentBeam == "":
			parentBeam = RootSubject
		}
		brief := BriefTask{
			ID:           t.ID,
			Handle:       t.Handle,
			Slug:         t.Slug,
			Title:        t.Title,
			DependsOn:    t.DependsOn,
			Pending:      dependencies.Pending(t),
			After:        dependencies.shownPending(t),
			Kind:         t.Kind,
			Labels:       t.Labels,
			Isolated:     t.Isolated,
			Brief:        t.Brief,
			Priority:     t.Priority,
			Status:       shownStatus(t),
			Created:      t.Created,
			Revised:      t.Revised,
			Layer:        layerMap[t.Slug],
			HasProposal:  t.Body != "",
			Project:      t.Project,
			Dossiers:     t.Dossiers,
			Lane:         t.Lane,
			Queue:        queue[t.Slug],
			OwnerMachine: owner,
			ParentBeam:   parentBeam,
		}
		brief.Parked, brief.ParkedBy = parks.Of(t.Slug)
		brief.TriageSkip, brief.Driven, brief.Recur, brief.Script = t.TriageSkip, DrivenText(t), t.Recur, t.Script
		brief.Holds, brief.GoalNeed = t.Holds, t.GoalNeed
		brief.RecurText, brief.Chore = recurrenceOf(t, parks, goals, now).Text, t.Chore
		if goal := goalViewOf(t, parks, goals, now); goal != nil {
			brief.GoalMark = goal.Mark
		}
		result = append(result, brief)
	}
	return result
}
