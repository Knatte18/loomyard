// getoutput.go writes the envelope `get` prints.
// It holds the entry, the beam it belongs to, how a beam project is driven, and a project's members.

package boardcli

import (
	"io"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/output"
)

// outputGetTask writes {"ok":true,"task":{...},"parent_beam":"..."} with task as a pointer.
// A nil task writes null and omits parent_beam.
// parentBeam is the slug of the beam the entry belongs to, empty when the prime is its parent;
// the envelope prints the prime as boardengine.RootSubject, since an empty value reads as no beam.
// The task carries "discussed": true when its run's Discussion was approved, and no discussed key otherwise.
// A beam project also writes "driven", root-driven or self-driven.
// A non-nil members is written as "members", and a nil one writes no members key.
func outputGetTask(out io.Writer, task *boardengine.Task, parentBeam string, members *projectMembers) int {
	envelope := map[string]any{"task": task}
	if task != nil {
		if parentBeam == "" {
			parentBeam = boardengine.RootSubject
		}
		envelope["parent_beam"] = parentBeam
		if driven := boardengine.DrivenText(*task); driven != "" {
			envelope["driven"] = driven
		}
	}
	if members != nil {
		envelope["members"] = members
	}
	return output.Ok(out, envelope)
}

// projectMember is one member of a project as `get` prints it.
type projectMember struct {
	Handle string  `json:"handle,omitempty"`
	Slug   string  `json:"slug"`
	Kind   string  `json:"kind"`
	Status *string `json:"status,omitempty"`
}

// projectMembers is a project's members as `get` prints them, the done ones apart from the open ones.
// Both lists print as arrays, empty for none, so an empty project reads as such.
type projectMembers struct {
	Open []projectMember `json:"open"`
	Done []projectMember `json:"done"`
}

// splitMembers returns members split into the open ones and the done ones, each list keeping the order given.
func splitMembers(members []boardengine.BriefTask) *projectMembers {
	split := &projectMembers{Open: []projectMember{}, Done: []projectMember{}}
	for _, member := range members {
		row := projectMember{Handle: member.Handle, Slug: member.Slug, Kind: member.Kind, Status: member.Status}
		if boardengine.IsDoneStatus(member.Status) {
			split.Done = append(split.Done, row)
		} else {
			split.Open = append(split.Open, row)
		}
	}
	return split
}
