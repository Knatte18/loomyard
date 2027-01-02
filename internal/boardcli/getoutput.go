// getoutput.go writes the envelope `get` prints.
// It holds the entry, the beam it belongs to, how a beam project is driven, when a chore acts, and a project's members.

package boardcli

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
)

// outputGetTask writes the `get` envelope to out, with task as its `task` value.
// A nil task writes `null` and no `parent_beam`.
// Otherwise `parent_beam` is the slug of the beam the entry belongs to, or the root subject when the prime is its parent.
// A beam project's task also writes `driven`, with the value `root-driven` or `self-driven`.
// A task's own fields are written as they are, except that `discussed` is written only as `true`,
// when its run's Discussion was approved; otherwise there is no `discussed` key.
// A chore read from board also writes `recur_text`, the line that says what it does and when.
// It writes `recur_next`, the time it next files a task or sends its mail in RFC 3339, when it will.
// A non-nil `members` is written under the `members` key.
// A nil one writes no `members` key.
// A non-empty notice is written under the `notice` key.
func outputGetTask(out io.Writer, board *boardengine.Board, task *boardengine.Task, parentBeam string, members *projectMembers, notice string) int {
	envelope := map[string]any{"task": task}
	if task != nil {
		if parentBeam == "" {
			parentBeam = boardengine.RootSubject
		}
		envelope["parent_beam"] = parentBeam
		if driven := boardengine.DrivenText(*task); driven != "" {
			envelope["driven"] = driven
		}
		if task.Recur != "" {
			recurrence, err := board.Recurrence(task.Slug)
			if err != nil {
				return outputError(out, err.Error())
			}
			envelope["recur_text"] = recurrence.Text
			if !recurrence.Next.IsZero() {
				envelope["recur_next"] = recurrence.Next.Format(time.RFC3339)
			}
		}
	}
	if members != nil {
		envelope["members"] = members
	}
	return outputOkWithNoticeAndWarning(out, envelope, notice, "")
}

// movedHandleNotice returns the notice that selector is a handle task held before its present one.
// It is empty for a slug, an id and the present handle.
func movedHandleNotice(selector any, task boardengine.Task) string {
	handle, isHandle := selector.(boardengine.Handle)
	if !isHandle || strings.EqualFold(string(handle), task.Handle) {
		return ""
	}
	return fmt.Sprintf("the entry %s named is now %s, slug %s: use the new handle or the slug", handle, task.Handle, task.Slug)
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
