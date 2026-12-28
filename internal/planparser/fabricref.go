// fabricref.go implements the card-fabric-reference check, which refuses a command a plan carries that reaches the fabric repo.

package planparser

import (
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/codefence"
)

const cardFabricReferenceCheck = "card-fabric-reference"

// FabricReferenceMatcher is the fabric-reference rule, supplied from outside,
// so that planparser imports neither the fabric side nor its naming.
// Each method returns the matched text and whether cmd matched.
type FabricReferenceMatcher interface {
	// MatchPath reports a path that names a sibling worktree of the fabric repo.
	MatchPath(cmd string) (string, bool)
	// MatchSpelling reports a command spelling that drives the fabric repo.
	MatchSpelling(cmd string) (string, bool)
}

// scanSpan is one piece of plan text matched on its own, so quote state never carries between spans.
type scanSpan struct {
	text string
	// section is the overview heading the span sits under, empty for a card file or before the first heading.
	section string
	// spelling reports whether the spelling rule runs on the span besides the path rule.
	spelling bool
}

// CheckCardFabricReference returns one card-fabric-reference finding per distinct command a plan carries
// that reaches the fabric repo, and one per card whose card id the path rule matches.
// Such a card id would make every command naming the card, except a `lym gate` invocation,
// a fabric reference to the implementer audit; its way forward is renaming the card.
// The path rule and the spelling rule both scan a card's `**Verify:**` value,
// the overview's `## verify:` section body, and every fenced code block of every plan file whatever its info string.
// The path rule alone scans every inline code span of every plan file,
// because a span documenting a command opens with the spelling.
// Prose outside code is never scanned.
// A finding names the card, or for a hit in the overview the section it is in, and the matched text;
// its way forward is committed test data an earlier card creates, or dropping the command.
// Plan validation does not include this check.
// It misses a spelling in `bash -c "…"` or built from a variable,
// the rest of a span after an unterminated quote for the bare-word and spelling patterns,
// a spelling in an inline span or prose, and a fabric-repo path not spelled as a name ending in the suffix.
// It also misses a spelling or a path in a block whose fence is indented by a tab or four or more spaces.
// The implementer audit stays the guard for all of those.
func CheckCardFabricReference(plan *Plan, matcher FabricReferenceMatcher) []ValidationError {
	var findings []ValidationError
	seen := make(map[string]bool)
	report := func(card string, span scanSpan, matched string) {
		where := "card " + card
		if card == "" {
			where = "the overview"
			if span.section != "" {
				where = fmt.Sprintf("the overview's %q section", span.section)
			}
		}
		detail := fmt.Sprintf("%s runs a command that reaches the fabric repo: %q; take the data from committed test data an earlier card creates, or drop the command", where, matched)
		if seen[detail] {
			return
		}
		seen[detail] = true
		findings = append(findings, ValidationError{Check: cardFabricReferenceCheck, Card: card, Detail: detail})
	}
	scan := func(card string, spans []scanSpan) {
		for _, span := range spans {
			if matched, ok := matcher.MatchPath(span.text); ok {
				report(card, span, matched)
			}
			if !span.spelling {
				continue
			}
			if matched, ok := matcher.MatchSpelling(span.text); ok {
				report(card, span, matched)
			}
		}
	}

	scan("", overviewSpans(plan.OverviewText))
	for _, card := range plan.Cards {
		id := cardID(card)
		if matched, ok := matcher.MatchPath(id); ok {
			detail := fmt.Sprintf("card %s has an id the implementer audit reads as a fabric-repo worktree name: %q, so any command naming the card other than a lym gate invocation fails the audit; rename the card in the Card Index and its file name so its slug no longer ends in the fabric suffix", id, matched)
			findings = append(findings, ValidationError{Check: cardFabricReferenceCheck, Card: id, Detail: detail})
		}
		spans := codeSpans(card.Text)
		if card.Verify != "" {
			spans = append(spans, scanSpan{text: card.Verify, spelling: true})
		}
		scan(id, spans)
	}
	return findings
}

// overviewSpans returns the overview's `## verify:` section body and its code spans, each tagged with the section it sits in.
func overviewSpans(text string) []scanSpan {
	spans := codeSpans(text)
	if body := joinSectionBody(extractSection(text, planVerifyHeading)); body != "" {
		spans = append(spans, scanSpan{text: body, section: planVerifyHeading, spelling: true})
	}
	return spans
}

// codeSpans returns every fenced block body (spelling rule too) and every inline code span (path rule only) in a plan file's text.
// An unclosed fence runs to the end of the text.
// An inline span is a backtick run closed by a run of the same length on the same line.
func codeSpans(text string) []scanSpan {
	lines := strings.Split(text, "\n")
	blocks := codefence.Blocks(lines)
	var spans []scanSpan
	section := ""
	for i := 0; i < len(lines); i++ {
		if len(blocks) > 0 && blocks[0].Open == i {
			body := strings.Join(lines[i+1:blocks[0].Close], "\n")
			spans = append(spans, scanSpan{text: body, section: section, spelling: true})
			i = blocks[0].Close
			blocks = blocks[1:]
			continue
		}
		if trimmed := strings.TrimSpace(lines[i]); strings.HasPrefix(trimmed, "## ") {
			section = trimmed
		}
		for _, inline := range inlineSpans(lines[i]) {
			spans = append(spans, scanSpan{text: inline, section: section})
		}
	}
	return spans
}

// inlineSpans returns the content of every inline code span on one line.
func inlineSpans(line string) []string {
	var spans []string
	for i := 0; i < len(line); {
		if line[i] != '`' {
			i++
			continue
		}
		run := len(line[i:]) - len(strings.TrimLeft(line[i:], "`"))
		open := strings.Repeat("`", run)
		rest := line[i+run:]
		end := indexBacktickRun(rest, run)
		if end < 0 {
			i += run
			continue
		}
		spans = append(spans, rest[:end])
		i += run + end + len(open)
	}
	return spans
}

// indexBacktickRun returns the index in s of the first backtick run of exactly n backticks, or -1.
func indexBacktickRun(s string, n int) int {
	for i := 0; i < len(s); {
		if s[i] != '`' {
			i++
			continue
		}
		run := len(s[i:]) - len(strings.TrimLeft(s[i:], "`"))
		if run == n {
			return i
		}
		i += run
	}
	return -1
}
