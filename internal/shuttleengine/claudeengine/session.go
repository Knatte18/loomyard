// session.go implements shuttleengine.SessionCycler for Claude:
// the idle-session probe and the clear-session and compact-session choreographies.
// The shuttleengine.SkillLoader implementation lives in skillload.go.
// The session-cycling pieces are pure over a capture string or literal text;
// all Claude TUI shape knowledge stays in this package, per the Shuttle Provider-Seam Invariant.
package claudeengine

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

var (
	_ shuttleengine.SessionCycler    = (*Claude)(nil)
	_ shuttleengine.SkillLoader      = (*Claude)(nil)
	_ shuttleengine.InputBoxReader   = (*Claude)(nil)
	_ shuttleengine.InputBoxClearer  = (*Claude)(nil)
	_ shuttleengine.StrayInputReader = (*Claude)(nil)
	_ shuttleengine.TextPaster       = (*Claude)(nil)

	_ shuttleengine.InterruptGuard          = (*Claude)(nil)
	_ shuttleengine.QueuedInputReader       = (*Claude)(nil)
	_ shuttleengine.RewindPickerReader      = (*Claude)(nil)
	_ shuttleengine.DismissiblePickerReader = (*Claude)(nil)
)

// pastePlaceholderShape matches the whole input-box reading Claude Code shows for a collapsed paste:
// `[Pasted text #<n>]`, or `[Pasted text #<n> +<m> lines]` when it shows a line count.
// The first capture group is that count, or empty when there is none.
var pastePlaceholderShape = regexp.MustCompile(`^\[Pasted text #\d+(?: \+(\d+) lines)?\]$`)

// runningTurnNeedle is the lowercase, whitespace-free form of Claude's running-turn hint.
const runningTurnNeedle = "esctointerrupt"

// queuedInputNeedle is the lowercase, whitespace-free form of the line Claude Code draws under a message it queued:
// `⎿  Queued · ctrl+x ctrl+s to send now`.
const queuedInputNeedle = "⎿queued·ctrl+xctrl+stosendnow"

// rewindPickerNeedle is the lowercase, whitespace-free form of the subtitle of Claude's rewind picker.
const rewindPickerNeedle = "restorethecodeand/orconversationtothepointbefore"

// interruptSettle is how long after an interrupt key the pane is left alone before it is read again.
// It assumes Claude Code's double-Esc window is under 2 seconds.
const interruptSettle = 2 * time.Second

// boxRuleChars are the characters a horizontal-rule line of the input box may carry besides whitespace:
// the rule glyph itself, box corners and side bars.
const boxRuleChars = "─╭╮╰╯│"

// boxInteriorChars are stripped from a line between the rules before judging it blank:
// the caret and side bars, on top of whitespace.
const boxInteriorChars = gateCaretMarker + "│>"

// shellEOLMark is zsh's PROMPT_EOL_MARK, which the pane's login shell prints before reed's launch line starts Claude.
// A pane resize can leave it on the row Claude later draws its box on, so Claude never received it as input.
const shellEOLMark = "%"

// boxMinRows is the fewest pane rows Claude's input box needs:
// the top rule, the caret line, the bottom rule and the footer under it.
const boxMinRows = 4

// PaneTooShort reports whether capture shows a pane too short to draw the input box:
// no caret line anywhere, and fewer rows than the input box needs.
// A pane of normal height that is busy or showing a dialog is never too short, whatever it draws.
func (c *Claude) PaneTooShort(capture string) bool {
	if strings.Contains(capture, gateCaretMarker) {
		return false
	}
	rows := strings.Split(strings.TrimSuffix(capture, "\n"), "\n")
	return len(rows) < boxMinRows
}

// IdleSession reports whether capture shows Claude idle: no turn in progress, and an empty input box on screen.
//
// The box is located from the last line carrying gateCaretMarker.
// It walks up and down to the first horizontal-rule line on each side.
// A permission prompt or other select dialog draws its caret on an option line with no rule below it, so it is not idle;
// a draft leaves non-blank text between the rules.
//
// A plain capture carries no styling, so any non-empty box classifies as not idle,
// and the watcher skips the poll and retries.
// The greyed prompt suggestion does not appear in a shuttle-launched session, since every settings file switches it off.
// A caller that reads through PlainBoxCapture sees a box holding only the placeholder or suggestion as empty.
// This holds only under that method's bounds.
// A transcript line quoting "esc to interrupt" anywhere in the capture classifies as not idle.
// The running-turn hint is matched over the whole capture.
//
// A box holding only a lone `%` reads idle: that is the shell's end-of-line mark left on screen, never input.
// A box holding only the prompt Claude Code leaves there after an API error reads idle too.
// Bound: an operator draft of exactly `%` typed outside reed's quiet window reads as empty,
// so a paste can merge with it.
// The operator-activity hold runs before every write behind the pre-write guard,
// but a caller that reads the box without that hold sees a lone `%` as idle with no operator check.
func (c *Claude) IdleSession(capture string) bool {
	if c.RunningTurn(capture) {
		return false
	}
	interior, ok := inputBoxInterior(capture)
	if !ok {
		return false
	}
	if holdsOnlyEOLMark(interior) || holdsOnlyAPIErrorPrompt(interior) {
		return true
	}
	for _, line := range interior {
		if !isBlankBoxInterior(line) {
			return false
		}
	}
	return true
}

// InputBoxText returns the text the input box holds in capture:
// the non-blank interior lines, stripped of the caret, side bars and surrounding whitespace, joined by single spaces.
// ok is false when capture shows no input box.
// The box is located from the last caret line to the rules on either side of it;
// a running turn over an empty box answers ok true with empty text.
// A box holding only a lone `%`, the shell's end-of-line mark left on screen, answers empty text too.
// So does a box holding only the prompt Claude Code puts there after an API error, which nobody typed.
// Bound: an operator draft of exactly `%`, or of exactly that prompt, typed outside reed's quiet window reads as empty,
// so a paste can merge with it;
// the pre-write guard's operator-activity hold still runs before every write.
func (c *Claude) InputBoxText(capture string) (text string, ok bool) {
	interior, ok := inputBoxInterior(capture)
	if !ok {
		return "", false
	}
	if holdsOnlyEOLMark(interior) || holdsOnlyAPIErrorPrompt(interior) {
		return "", true
	}
	var parts []string
	for _, line := range interior {
		line = strings.NewReplacer(gateCaretMarker, "", "│", "").Replace(line)
		if line = strings.TrimSpace(line); line != "" {
			parts = append(parts, line)
		}
	}
	return strings.Join(parts, " "), true
}

// StrayInput reports whether capture shows Claude idle but for one stray-character candidate in the box, and returns it.
// A candidate is a single character that is neither a letter, a digit nor whitespace.
// A running turn on screen yields no candidate.
// The lone `%` reads as an empty box, so it is never a candidate.
func (c *Claude) StrayInput(capture string) (text string, ok bool) {
	if c.RunningTurn(capture) {
		return "", false
	}
	boxText, ok := c.InputBoxText(capture)
	if !ok || utf8.RuneCountInString(boxText) != 1 {
		return "", false
	}
	character, _ := utf8.DecodeRuneInString(boxText)
	if unicode.IsLetter(character) || unicode.IsDigit(character) || unicode.IsSpace(character) {
		return "", false
	}
	return boxText, true
}

// RunningTurn reports whether capture shows a turn in progress: it carries Claude's "esc to interrupt" hint.
// Bound: a transcript line quoting the hint anywhere in the capture reads as a running turn.
func (c *Claude) RunningTurn(capture string) bool {
	return strings.Contains(normalizeCapture(capture), runningTurnNeedle)
}

// QueuedInput reports whether capture shows command queued by Claude Code behind a running turn:
// the queued hint's own line sits under a message that opens with the command's name.
// Claude Code runs such input once the turn ends.
// Only the name is compared, since Claude Code draws the message as markdown and wraps it.
// Bound: a transcript quoting both the message line and the hint line reads as queued.
func (c *Claude) QueuedInput(capture, command string) bool {
	name, _, _ := strings.Cut(strings.TrimSpace(command), " ")
	message := normalizeCapture(gateCaretMarker + name)
	lines := strings.Split(capture, "\n")
	underCommand := false
	for i, line := range lines {
		if normalized := normalizeCapture(line); strings.HasPrefix(normalized, gateCaretMarker) {
			underCommand = strings.HasPrefix(normalized, message)
		}
		// The rest of the capture is matched, so a hint a narrow pane wraps still reads.
		if underCommand && strings.HasPrefix(normalizeCapture(strings.Join(lines[i:], "\n")), queuedInputNeedle) {
			return true
		}
	}
	return false
}

// RewindPicker reports whether capture shows Claude's rewind picker: its subtitle is on screen and the input box is not.
// The no-box condition keeps a transcript that quotes the subtitle above a live input box from reading as the picker.
// Bound: a release that rewords the subtitle leaves the picker undetected.
func (c *Claude) RewindPicker(capture string) bool {
	if !strings.Contains(normalizeCapture(capture), rewindPickerNeedle) {
		return false
	}
	_, boxShown := inputBoxInterior(capture)
	return !boxShown
}

// escapeKey is the tmux name of the Escape key.
const escapeKey = "Escape"

// dismissiblePicker is a Claude Code mid-session picker that Escape closes while keeping the current setting.
type dismissiblePicker struct {
	// name names the picker in logs and hold reasons.
	name string
	// needles are lowercase, whitespace-free phrases that must all be on screen.
	needles []string
}

// dismissiblePickers lists the known mid-session pickers, checked in order.
// The autocompact picker asks whether to autocompact earlier, and its Escape answers "not now".
var dismissiblePickers = []dismissiblePicker{
	{name: "autocompact", needles: []string{"werecommendcompactingearlier", "escnotnow"}},
}

// DismissiblePicker reports whether capture shows a known Claude Code mid-session picker in place of the input box:
// it returns the picker's name and one Escape, which closes it and keeps the current setting.
// Every needle of the picker must be on screen and the input box must not,
// so a transcript quoting the wording above a live box is not the picker.
// Bound: a release that rewords the picker leaves it unrecognised.
func (c *Claude) DismissiblePicker(capture string) (name string, keys []shuttleengine.PaneInput, ok bool) {
	if _, boxShown := inputBoxInterior(capture); boxShown {
		return "", nil, false
	}
	normalized := normalizeCapture(capture)
	for _, picker := range dismissiblePickers {
		missing := slices.ContainsFunc(picker.needles, func(needle string) bool { return !strings.Contains(normalized, needle) })
		if !missing {
			return picker.name, []shuttleengine.PaneInput{{Key: escapeKey}}, true
		}
	}
	return "", nil, false
}

// InterruptSettle returns how long after an interrupt key the pane is left alone before it is read again.
// It exceeds Claude Code's double-Esc window, so two of lym's keys never read as a double Esc.
func (c *Claude) InterruptSettle() time.Duration {
	return interruptSettle
}

// SubmitSettle returns how long after an Enter the input box needs to be redrawn before it is read.
func (c *Claude) SubmitSettle() time.Duration {
	return time.Duration(c.submitRedrawSettleMS) * time.Millisecond
}

// ClearInputSequence returns one C-u, which deletes from the caret to the start of the line.
// Sent text is one line with the caret at its end, and so is a lone stray-character candidate, so that empties the box;
// C-u is neither Escape nor C-c, so it never interrupts a running turn.
// A restored multi-line prompt needs more than one C-u, since one C-u deletes only the caret's row.
func (c *Claude) ClearInputSequence() []shuttleengine.PaneInput {
	return []shuttleengine.PaneInput{{Key: "C-u"}}
}

var _ shuttleengine.RestoredPromptClearer = (*Claude)(nil)

// RestoredPromptClearSequence returns the keys that empty the input box capture shows.
// The capture is plain, holding the prompt of a turn that was just interrupted.
// The box's lines are counted from the first interior row that holds text to the last, blank rows between them included.
// For n lines it returns n C-u with one BSpace between each pair:
// C-u deletes the caret's row, and a BSpace at a row's start joins it to the row above.
// A capture with no box, or a box with no text, answers no keys.
// The sequence holds no Escape, C-c or Enter, so it never interrupts a running turn.
func (c *Claude) RestoredPromptClearSequence(capture string) []shuttleengine.PaneInput {
	interior, ok := inputBoxInterior(capture)
	if !ok {
		return nil
	}
	stripper := strings.NewReplacer(gateCaretMarker, "", "│", "")
	first, last := -1, -1
	for i, row := range interior {
		if strings.TrimSpace(stripper.Replace(row)) == "" {
			continue
		}
		if first == -1 {
			first = i
		}
		last = i
	}
	if first == -1 {
		return nil
	}
	lines := last - first + 1
	keys := []shuttleengine.PaneInput{{Key: "C-u"}}
	for i := 1; i < lines; i++ {
		keys = append(keys, shuttleengine.PaneInput{Key: "BSpace"}, shuttleengine.PaneInput{Key: "C-u"})
	}
	return keys
}

// pasteSubmitsOnEnter is whether an Enter right after a bracketed paste's end submits the pasted text in Claude Code.
// A live check pins it; false makes shuttle paste without the Enter and send the first Enter as a guarded one.
const pasteSubmitsOnEnter = true

// PasteCollapseMinChars is the length from which Claude Code collapses a paste into a placeholder in its input box.
const PasteCollapseMinChars = 800

// PasteSubmits reports whether an Enter right after the paste end submits the pasted text.
func (c *Claude) PasteSubmits() bool { return pasteSubmitsOnEnter }

// OwnPastePlaceholder reports whether boxText, trimmed, is the whole placeholder that a paste of text produces.
// The text must be long enough for Claude Code to collapse it,
// and a placeholder showing `+<m> lines` must count m as the newlines in text.
// A draft that quotes the placeholder inside other words is not one.
func (c *Claude) OwnPastePlaceholder(boxText, text string) bool {
	if utf8.RuneCountInString(text) < PasteCollapseMinChars {
		return false
	}
	match := pastePlaceholderShape.FindStringSubmatch(strings.TrimSpace(boxText))
	if match == nil {
		return false
	}
	if match[1] == "" {
		return true
	}
	lines, err := strconv.Atoi(match[1])
	return err == nil && lines == strings.Count(text, "\n")
}

// inputBoxInterior returns the lines between the input box's rules in capture.
// The box is located from the last line carrying gateCaretMarker.
// It walks up and down to the first horizontal-rule line on each side.
// ok is false when there is no caret line or no rule on either side of it.
func inputBoxInterior(capture string) (interior []string, ok bool) {
	lines := strings.Split(capture, "\n")
	caret := -1
	for i, line := range lines {
		if strings.Contains(line, gateCaretMarker) {
			caret = i
		}
	}
	if caret == -1 {
		return nil, false
	}
	top := -1
	for i := caret - 1; i >= 0; i-- {
		if isTopBoxRule(lines[i]) {
			top = i
			break
		}
	}
	bottom := -1
	for i := caret + 1; i < len(lines); i++ {
		if isBoxRule(lines[i]) {
			bottom = i
			break
		}
	}
	if top == -1 || bottom == -1 {
		return nil, false
	}
	return lines[top+1 : bottom], true
}

// labelledRuleEnd ends a top rule whose label leaves room for one rule glyph only:
// the label, a space and that glyph.
const labelledRuleEnd = " ─"

// isTopBoxRule reports whether line is the input box's top rule: a plain rule, or a labelled one.
// A named session labels its top rule at the right (`──── tst:orch ─`).
// A label that nearly fills the pane leaves one rule glyph on each side of it (`─ ly:run:plan-burler-review ─`),
// so a line that starts and ends with a rule glyph counts as a top rule, whatever its label says.
// A label that fills the pane leaves no rule glyph before it (` ly:run:code-burler-review ─`),
// and a label too long for the pane is cut with an ellipsis first (` ly:run:code-burler… ─`),
// so a line ending in a label and one rule glyph counts as a top rule too.
// Only the top rule carries a label, so the bottom rule must be a plain rule.
// A draft line shaped like a labelled rule below the caret therefore never closes the box.
func isTopBoxRule(line string) bool {
	trimmed := strings.TrimSpace(line)
	if strings.HasPrefix(trimmed, "─") && strings.HasSuffix(trimmed, "─") {
		return true
	}
	if strings.HasSuffix(trimmed, labelledRuleEnd) {
		return true
	}
	return isBoxRule(line)
}

// isBoxRule reports whether line is a horizontal rule of the input box:
// non-blank, made only of rule glyphs, corners, side bars and whitespace, with at least one rule glyph.
func isBoxRule(line string) bool {
	trimmed := strings.TrimSpace(line)
	if !strings.Contains(trimmed, "─") {
		return false
	}
	for _, r := range trimmed {
		if r != ' ' && !strings.ContainsRune(boxRuleChars, r) {
			return false
		}
	}
	return true
}

// apiErrorRetryPrompts are the texts Claude Code leaves in its input box after an API error ends a turn.
// Its releases have used each of these wordings.
// Each is Claude Code's own prompt, never input anyone typed.
var apiErrorRetryPrompts = []string{
	"Resend your message to try again",
	"Send a message to try again",
}

// holdsOnlyAPIErrorPrompt reports whether interior holds nothing but one of apiErrorRetryPrompts.
// The caret and side bars are stripped, and the words of every line are joined by single spaces,
// so a prompt wrapped over lines still matches.
func holdsOnlyAPIErrorPrompt(interior []string) bool {
	stripper := strings.NewReplacer(gateCaretMarker, "", "│", "")
	var words []string
	for _, line := range interior {
		words = append(words, strings.Fields(stripper.Replace(line))...)
	}
	return slices.Contains(apiErrorRetryPrompts, strings.Join(words, " "))
}

// holdsOnlyEOLMark reports whether interior holds nothing but the shell's end-of-line mark.
// The caret, side bars and whitespace are stripped from each line, and the lines are then joined.
func holdsOnlyEOLMark(interior []string) bool {
	stripper := strings.NewReplacer(gateCaretMarker, "", "│", "")
	var remaining strings.Builder
	for _, line := range interior {
		remaining.WriteString(strings.Join(strings.Fields(stripper.Replace(line)), ""))
	}
	return remaining.String() == shellEOLMark
}

// isBlankBoxInterior reports whether line holds nothing but the caret, side bars and whitespace.
func isBlankBoxInterior(line string) bool {
	for _, r := range line {
		if strings.ContainsRune(boxInteriorChars, r) {
			continue
		}
		if strings.TrimSpace(string(r)) != "" {
			return false
		}
	}
	return true
}

// ClearSessionSequence returns /clear and its Enter, with no leading Escape.
// The caller has just read the input box empty and empties any whitespace in it before the paste,
// and an Escape landing right after another Escape opens Claude's rewind menu instead.
// There is no pause between the text and the Enter: the paste path submits them in one tmux invocation.
func (c *Claude) ClearSessionSequence() []shuttleengine.PaneInput {
	return []shuttleengine.PaneInput{
		{Text: "/clear"},
		{Key: "Enter"},
	}
}

// CompactSessionSequence returns /compact and its Enter, followed by focus when it is non-empty.
// It has no leading Escape:
// the caller has just read the input box empty and empties any whitespace in it before the paste.
// There is no pause between the text and the Enter: the paste path submits them in one tmux invocation.
func (c *Claude) CompactSessionSequence(focus string) []shuttleengine.PaneInput {
	text := "/compact"
	if focus != "" {
		text += " " + focus
	}
	return []shuttleengine.PaneInput{
		{Text: text},
		{Key: "Enter"},
	}
}

// ReloadPluginsSequence returns /reload-plugins and its Enter.
// It has no leading Escape:
// the caller has just read the input box empty and empties any whitespace in it before the paste.
// The command rebuilds the skill list the Skill tool reads and ends no turn.
// There is no pause between the text and the Enter: the paste path submits them in one tmux invocation.
func (c *Claude) ReloadPluginsSequence() []shuttleengine.PaneInput {
	return []shuttleengine.PaneInput{
		{Text: "/reload-plugins"},
		{Key: "Enter"},
	}
}

// RemoteControlSequence returns /remote-control with name and its Enter.
// It has no leading Escape:
// the caller has just read the input box empty and empties any whitespace in it before the paste.
// There is no pause between the text and the Enter: the paste path submits them in one tmux invocation.
func (c *Claude) RemoteControlSequence(name string) []shuttleengine.PaneInput {
	return []shuttleengine.PaneInput{
		{Text: "/remote-control " + name},
		{Key: "Enter"},
	}
}

// Compile-time proof that Claude can turn on remote control in a live session.
var _ shuttleengine.RemoteController = (*Claude)(nil)

// defaultSkillLoadTimeout bounds one load turn of the whole skill list: a load turn is one short model turn.
const defaultSkillLoadTimeout = 2 * time.Minute

// DefaultSkillLoadTimeout returns the bound on one load turn of the whole skill list.
func (c *Claude) DefaultSkillLoadTimeout() time.Duration {
	return defaultSkillLoadTimeout
}
