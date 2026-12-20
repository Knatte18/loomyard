// startlabel.go forms and reads the label of a hub's tenter start.
// tenter writes that label into each of the start's proxy events.
// It also renders a Confinement's label as the flag of `tenter run`.

package tenting

import (
	"path/filepath"
	"strings"
	"unicode"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/shell"
)

// labelFlag is `tenter run`'s flag that gives a start its label.
const labelFlag = "--label"

// startLabelSeparator parts a start label's hub from the run or strand it names.
const startLabelSeparator = "/"

// maxStartLabelBytes is the most bytes tenter takes in a start's label.
const maxStartLabelBytes = 256

// StartLabel answers the label of a start made for run in the hub whose Bolt checkout is boltDir: `<hub>/<run>`.
// The hub is named by its directory's name without the hub suffix.
// tenter writes the label into each proxy event of the start,
// so a reader of an events file that several hubs share can tell whose start an event is of.
// tenter refuses a label that holds a control character or passes its byte limit,
// so the label loses its control characters and is cut to that limit, ending on a whole character.
// An empty boltDir, a start outside every hub, answers "".
func StartLabel(boltDir, run string) string {
	if boltDir == "" {
		return ""
	}
	hub := strings.TrimSuffix(filepath.Base(filepath.Dir(boltDir)), fabriclayout.HubSuffix)
	label := LabelText(hub + startLabelSeparator + run)
	if len(label) <= maxStartLabelBytes {
		return label
	}
	return strings.ToValidUTF8(label[:maxStartLabelBytes], "")
}

// LabelText answers text as a start's label holds it: valid UTF-8 without control characters.
// A reader of a label compares a name it holds in this form.
func LabelText(text string) string {
	return strings.ToValidUTF8(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, text), "")
}

// ParseStartLabel answers the hub and the run or strand that label, a start's label in tenter's events, names.
// It reads both the label StartLabel forms and the label of a strand's pane line.
// It reports false for a label that names no hub, such as the empty label of a start that set none.
func ParseStartLabel(label string) (hub, run string, ok bool) {
	hub, run, found := strings.Cut(label, startLabelSeparator)
	return hub, run, found && hub != ""
}

// labelWords returns the flag and value, in sh's dialect, that give a start under c its label; nil when c has no Label.
// A PaneStrand start's value names the hub of Label.
// In place of its run it names the strand the line's shell expands from agentname.StrandNameEnv.
// The shell expands that name uncut, and a strand name has no maximum length,
// so a hub name that takes more than half of tenter's byte limit gets Label as it stands.
func (c Confinement) labelWords(sh shell.Shell) []string {
	if c.Label == "" {
		return nil
	}
	hub, _, _ := ParseStartLabel(c.Label)
	if !c.PaneStrand || len(hub)+len(startLabelSeparator) > maxStartLabelBytes/2 {
		return []string{labelFlag, sh.Quote(c.Label)}
	}
	return []string{labelFlag, sh.Quote(hub+startLabelSeparator) + sh.EnvRef(agentname.StrandNameEnv)}
}

// cutLabel drops a label flag and its value, in the shape labelWords writes in the POSIX dialect, from the front of rest.
// It reports false when rest opens with the flag and no quoted value follows.
// A rest that does not open with the flag comes back unchanged.
func cutLabel(rest string) (string, bool) {
	after, found := strings.CutPrefix(rest, " "+labelFlag+" ")
	if !found {
		return rest, true
	}
	after, ok := skipQuoted(after, "")
	return strings.TrimPrefix(after, shell.Posix().EnvRef(agentname.StrandNameEnv)), ok
}
