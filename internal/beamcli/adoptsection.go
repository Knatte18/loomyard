// adoptsection.go renders the adopt hold the hub's Bolt records as the `adopt` section of `beam status`.

package beamcli

import (
	"fmt"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
)

// adoptSection is the `adopt` section of `beam status`: the adopt hold that stands over the hub.
// Machine is the machine that wrote the hold, and At is when.
// FixTask and Tries, each subject's fix-try count, are set only under an adopt-fix hold.
// Rerun is the `lym adopt <subjects>` command, set only for this machine's own hold.
// Lines is the section rendered as text, opening with `adopt hold`.
type adoptSection struct {
	Kind     string         `json:"kind"`
	Machine  string         `json:"machine"`
	At       time.Time      `json:"at"`
	Subjects []string       `json:"subjects"`
	FixTask  string         `json:"fix_task,omitempty"`
	Tries    map[string]int `json:"tries,omitempty"`
	Rerun    string         `json:"rerun,omitempty"`
	Lines    []string       `json:"lines"`
}

// adoptSectionOf returns the section for hold;
// own reports whether the hold's machine reads as this machine.
func adoptSectionOf(hold boardengine.Hold, own bool) *adoptSection {
	subjects := make([]string, len(hold.Subjects))
	for i, held := range hold.Subjects {
		subjects[i] = held.Subject
	}
	section := &adoptSection{
		Kind:     hold.Kind,
		Machine:  hold.Machine,
		At:       hold.At,
		Subjects: subjects,
		Lines: []string{
			fmt.Sprintf("adopt hold (%s) by %s since %s over %s", hold.Kind, hold.Machine, hold.At.Format(time.RFC3339), boardengine.SubjectList(subjects)),
		},
	}
	if hold.Kind == boardengine.HoldKindAdoptFix {
		section.FixTask = hold.FixTask
		section.Tries = make(map[string]int, len(hold.Subjects))
		tries := make([]string, len(hold.Subjects))
		for i, held := range hold.Subjects {
			section.Tries[held.Subject] = held.Tries
			tries[i] = fmt.Sprintf("%s %d", held.Subject, held.Tries)
		}
		line := "fix task " + hold.FixTask
		if len(tries) > 0 {
			line += ", tries " + strings.Join(tries, ", ")
		}
		section.Lines = append(section.Lines, line)
	}
	if own {
		section.Rerun = boardengine.AdoptCommand(subjects)
		section.Lines = append(section.Lines, "way forward: "+section.Rerun)
	}
	return section
}
