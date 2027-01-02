// faketui_test.go implements a fake terminal pane that redraws over time as text is pasted and submitted,
// and the test engines that read its frames.

package shuttleengine

import (
	"strings"
	"time"
	"unicode"
)

// tuiReed is a fakeReed standing in for a Claude pane over time on its clock.
// The pane reads "IDLE", then the history of submitted texts and the input box after a caret.
// While working is set the pane reads a turn in flight in place of "IDLE".
// Pasted text lands in the box, and C-u empties it.
// Enter submits the box into the history once swallowEnterUntil has passed.
// While picker is set the pane shows it alone, and Escape clears it unless pickerSticky is set.
type tuiReed struct {
	*fakeReed

	clock             Clock
	activeUntil       time.Time
	swallowEnterUntil time.Time
	working           bool

	picker       string
	pickerSticky bool

	box     string
	history []string
	// typedAt is the clock time of the first paste; zero while nothing was pasted.
	typedAt time.Time
	// clears counts the C-u keys played.
	clears int
	// keepOnClear makes C-u leave the box as it is, as when a character survives the clear.
	keepOnClear bool
	// showsLongPastes makes a long paste land as its own text, as in a pane that collapses none.
	showsLongPastes bool
	// suggestion is the prompt suggestion drawn after the caret while the box is empty; empty draws nothing.
	suggestion string
}

// PasteSubmit puts text into the box as one paste and submits it unless the Enter is swallowed.
// A text of pasteCollapseRunes or more characters collapses into the placeholder, as Claude Code does.
// With showsLongPastes set, no text collapses.
func (r *tuiReed) PasteSubmit(guid, text string, submit bool) error {
	if r.typedAt.IsZero() {
		r.typedAt = r.clock.Now()
	}
	if !r.showsLongPastes && len([]rune(text)) >= pasteCollapseRunes {
		r.box += pastePlaceholder
	} else {
		r.box += text
	}
	if submit && !r.clock.Now().Before(r.swallowEnterUntil) {
		r.submitBox()
	}
	return r.fakeReed.PasteSubmit(guid, text, submit)
}

func (r *tuiReed) SendKey(guid, key string) error {
	switch key {
	case "C-u":
		if !r.keepOnClear {
			r.box = ""
		}
		r.clears++
	case "Enter":
		if !r.clock.Now().Before(r.swallowEnterUntil) {
			r.submitBox()
		}
	case "Escape":
		if !r.pickerSticky {
			r.picker = ""
		}
	}
	return r.fakeReed.SendKey(guid, key)
}

// submitBox moves the box's text into the history; an empty box adds nothing.
func (r *tuiReed) submitBox() {
	if r.box != "" {
		r.history = append(r.history, r.box)
		r.box = ""
	}
}

func (r *tuiReed) CapturePane(guid string) (string, error) {
	if _, err := r.fakeReed.CapturePane(guid); err != nil {
		return "", err
	}
	return r.frame(r.suggestion), nil
}

// CapturePaneStyled draws the pane with the suggestion wrapped in ~ marks, as a styled capture marks placeholder cells.
func (r *tuiReed) CapturePaneStyled(guid string) (string, error) {
	if _, err := r.fakeReed.CapturePaneStyled(guid); err != nil {
		return "", err
	}
	suggestion := r.suggestion
	if suggestion != "" {
		suggestion = "~" + suggestion + "~"
	}
	return r.frame(suggestion), nil
}

// frame draws the pane with drawnSuggestion after the caret while the box is empty.
func (r *tuiReed) frame(drawnSuggestion string) string {
	if r.picker != "" {
		return r.picker
	}
	box := r.box
	if box == "" {
		box = drawnSuggestion
	}
	if r.working {
		return "working (esc to interrupt)\n❯ " + box
	}
	return "IDLE\n" + strings.Join(r.history, "\n") + "\n❯ " + box
}

// OperatorActive reads an operator active in the pane until activeUntil and answers from the embedded fakeReed after.
func (r *tuiReed) OperatorActive(guid string) (bool, time.Duration, error) {
	if r.clock.Now().Before(r.activeUntil) {
		return true, 5 * time.Second, nil
	}
	return r.fakeReed.OperatorActive(guid)
}

// blankMarkedSpans replaces every ~…~ span of a fake capture, tildes included, by spaces.
// The blanks stand in for a provider's placeholder cells.
func blankMarkedSpans(styled string) string {
	var out strings.Builder
	for {
		open := strings.Index(styled, "~")
		if open < 0 {
			break
		}
		closeAt := strings.Index(styled[open+1:], "~")
		if closeAt < 0 {
			break
		}
		span := styled[open : open+1+closeAt+1]
		out.WriteString(styled[:open])
		out.WriteString(strings.Repeat(" ", len([]rune(span))))
		styled = styled[open+len(span):]
	}
	out.WriteString(styled)
	return out.String()
}

// styledPasteEngine is a fake engine that reads a styled capture by blanking its ~…~ spans.
type styledPasteEngine struct {
	*strayPasteEngine
}

func (e *styledPasteEngine) PlainBoxCapture(styled string) string {
	return blankMarkedSpans(styled)
}

var (
	_ StyledBoxReader = (*styledReadinessEngine)(nil)
	_ StyledBoxReader = (*styledPasteEngine)(nil)
)

var _ ReedOps = (*tuiReed)(nil)

// tuiEngine is a fake engine that reads its input box from the text after the last caret in a capture.
type tuiEngine struct {
	*clearableBoxEngine
}

func (e *tuiEngine) InputBoxText(capture string) (string, bool) {
	caret := strings.LastIndex(capture, "❯ ")
	if caret < 0 {
		return "", false
	}
	return strings.TrimSpace(capture[caret+len("❯ "):]), true
}

const (
	// pasteCollapseRunes is the rune count from which a fake pane collapses a paste into a placeholder.
	pasteCollapseRunes = 20
	pastePlaceholder   = "[Pasted text #1]"
)

// pasteEngine is a tuiEngine answering PasteSubmits from pasteSubmits.
type pasteEngine struct {
	*tuiEngine

	pasteSubmits bool
}

func (e *pasteEngine) PasteSubmits() bool { return e.pasteSubmits }

// strayPasteEngine is a pasteEngine that implements StrayInputReader.
// Its idle reading needs an empty box.
// A box holding exactly one character that is neither a letter, a digit nor whitespace is a candidate.
type strayPasteEngine struct {
	*pasteEngine
}

func (e *strayPasteEngine) IdleSession(capture string) bool {
	text, _ := e.InputBoxText(capture)
	return strings.HasPrefix(capture, "IDLE") && text == ""
}

func (e *strayPasteEngine) StrayInput(capture string) (string, bool) {
	text, _ := e.InputBoxText(capture)
	runes := []rune(text)
	if !strings.HasPrefix(capture, "IDLE") || len(runes) != 1 || unicode.IsLetter(runes[0]) || unicode.IsDigit(runes[0]) || unicode.IsSpace(runes[0]) {
		return "", false
	}
	return text, true
}

var _ StrayInputReader = (*strayPasteEngine)(nil)

// newTUIEngine returns a fake engine whose pane starts ready and whose redraw settle is 100 ms.
func newTUIEngine() *tuiEngine {
	return &tuiEngine{&clearableBoxEngine{inputBoxEngine: &inputBoxEngine{fakeEngine: readyAgentEngine(), settle: 100 * time.Millisecond}}}
}

// framedReed wraps a pane reed so that its capture returns the fixed frame while one is set.
type framedReed struct {
	*tuiReed

	frame string
}

func (r *framedReed) CapturePane(guid string) (string, error) {
	if r.frame != "" {
		return r.frame, nil
	}
	return r.tuiReed.CapturePane(guid)
}

var _ ReedOps = (*framedReed)(nil)
