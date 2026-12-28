// reflow.go puts the prose of a Markdown text on one sentence or clause per line.

package rewriteengine

import (
	"bytes"
	"cmp"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
)

// markdown reads and renders Markdown, with raw HTML rendered as written so that a change of it shows.
var markdown = goldmark.New(
	goldmark.WithExtensions(extension.GFM, extension.Footnote),
	goldmark.WithRendererOptions(html.WithUnsafe()),
)

// maskByte stands for each byte of a text no break may fall in.
const maskByte = 0

var (
	// foreignSyntax matches a line that another Markdown dialect reads as more than prose.
	// Such a line is a container fence, a definition, a formula, a template tag or a table row.
	foreignSyntax = regexp.MustCompile(`^(?:\||:|\$\$|\{%|\{\{[^{}]*\}\}\s*$|!!!|\?\?\?|\[[^\]]+\]:\s)`)

	// blockStart matches text that would open another block, or end the paragraph, at the start of a line.
	blockStart = regexp.MustCompile(`^(?:[-+*](?:\s|$)|\d{1,9}[.)](?:\s|$)|#{1,6}(?:\s|$)|[*_]{3,}\s*$|--|~~~|` + "```[^`]*$" + `|\$\$|\{%|!!!|\?\?\?|[=|:>]|<[A-Za-z!/?]|\[[^\]]+\]:)`)

	// preTag matches the start of a <pre> tag, and no tag whose name only begins with those letters.
	preTag = regexp.MustCompile(`(?i)<pre(?:[\s/>]|$)`)

	// unbroken holds what no break may fall in, code spans aside: a tag or autolink, a link, a URL and a character reference.
	unbroken = []*regexp.Regexp{
		regexp.MustCompile(`<[A-Za-z!/][^<>]*>`),
		regexp.MustCompile(`\[[^\]]*\]\([^)]*\)`),
		regexp.MustCompile(`\[[^\]]*\]\[[^\]]*\]`),
		regexp.MustCompile(`https?://\S*[^\s.,;:!?)]`),
		regexp.MustCompile(`&#?\w+;`),
	}

	// boundary matches a place a break may fall:
	// after a sentence, after a semicolon, or after a comma before a conjunction.
	// Its groups are the space at each of the three, and the word after the conjunction.
	boundary = regexp.MustCompile(`[.!?]["')\]*_”’»]*(\s+)|;(\s+)|,(\s+)(?:and|but|or)\s+([A-Za-z]+)`)

	englishWord = regexp.MustCompile(`[A-Za-z]+`)
	verbEnding  = regexp.MustCompile(`(?:s|ed|ing)$`)

	abbreviations = wordSet(`e.g i.e etc vs cf approx no fig eq al et a.m p.m u.s u.k vol ch pp p
		dr mr mrs ms prof sr jr st ave inc ltd co corp`)
	subjectOpeners = wordSet(`i you he she it we they this that these those
		a an the my your his her its our their no some any each every many most such`)
	prepositions = wordSet(`to of in on at for with from by as into onto about over under between among through
		during per via within without against across after before`)
	commonVerbs = wordSet(`is are was were be been being has have had do does did will would can could shall should
		may might must took went came made said got put ran saw gave found told knew felt kept held meant began
		brought thought became`)
)

// wordSet returns the set of the words in text.
func wordSet(text string) map[string]bool {
	set := map[string]bool{}
	for _, word := range strings.Fields(text) {
		set[word] = true
	}
	return set
}

// Reflow puts each sentence of the paragraphs and list items of a Markdown text on a line of its own.
// It also breaks a sentence after a semicolon,
// and it breaks after a comma before a conjunction that opens a clause with its own subject.
// Everything else stays as written, block quotes, headings, tables, code and front matter among it.
// It refuses a text whose words or structure the new line breaks would change.
func Reflow(content string) TextEdit {
	if !utf8.ValidString(content) {
		return TextEdit{Refusal: notUTF8}
	}
	body := content[frontMatterLength(content):]
	reflowed := reflowBody(body)
	if !sameButLineBreaks(body, reflowed) {
		return TextEdit{Refusal: "the new line breaks would change more than whitespace"}
	}
	return TextEdit{Text: content[:len(content)-len(body)] + reflowed}
}

// frontMatterLength returns the length of the YAML or TOML front matter that opens content, or zero without any.
func frontMatterLength(content string) int {
	fence := ""
	length := 0
	for line := range strings.Lines(content) {
		length += len(line)
		mark := strings.TrimRight(strings.TrimPrefix(line, "\ufeff"), " \t\r\n")
		switch {
		case fence == "" && mark != "---" && mark != "+++":
			return 0
		case fence == "":
			fence = mark
		case mark == fence:
			return length
		}
	}
	return 0
}

// reflowBody returns the Markdown text body, which holds no front matter, with its paragraphs reflowed.
func reflowBody(body string) string {
	source := []byte(body)
	newline := "\n"
	if strings.Contains(body, "\r\n") {
		newline = "\r\n"
	}
	type edit struct {
		start, end int
		text       string
	}
	var edits []edit
	// The walk never returns an error, since its function returns none.
	_ = ast.Walk(markdown.Parser().Parse(text.NewReader(source)), func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch node.Kind() {
		case ast.KindBlockquote:
			return ast.WalkSkipChildren, nil
		case ast.KindParagraph, ast.KindTextBlock:
			if lines, end := reflowParagraph(source, node.Lines()); len(lines) > 0 {
				start := node.Lines().At(0).Start
				edits = append(edits, edit{start, end, strings.Join(lines, newline+continuationIndent(source, start))})
			}
			return ast.WalkSkipChildren, nil
		}
		return ast.WalkContinue, nil
	})
	// Footnotes stand last in the tree, wherever the text holds them.
	slices.SortFunc(edits, func(a, b edit) int { return cmp.Compare(a.start, b.start) })

	var out strings.Builder
	copied := 0
	for _, e := range edits {
		out.WriteString(body[copied:e.start])
		out.WriteString(e.text)
		copied = e.end
	}
	out.WriteString(body[copied:])
	return out.String()
}

// reflowParagraph returns the new lines of the paragraph that segments hold of source, without indentation,
// and the offset in source its text ends at.
// It returns no lines for a paragraph that stays as written.
// A line that ends in a hard break still ends in it.
func reflowParagraph(source []byte, segments *text.Segments) (lines []string, end int) {
	var joined []string
	for i := range segments.Len() {
		segment := segments.At(i)
		line := strings.TrimRight(string(source[segment.Start:segment.Stop]), "\r\n")
		// The line breaks of an inline <pre> show on the page, which the comparison of the HTML does not see.
		if foreignSyntax.MatchString(line) || holdsPreTag(line) {
			return nil, 0
		}
		last := i == segments.Len()-1
		hardBreak := !last && (strings.HasSuffix(line, "  ") || strings.HasSuffix(line, `\`))
		if !hardBreak {
			line = strings.TrimRight(line, " \t")
		}
		joined = append(joined, line)
		if hardBreak || last {
			lines = append(lines, splitProse(strings.Join(joined, " "))...)
			joined = nil
		}
		end = segment.Start + len(line)
	}
	return lines, end
}

// holdsPreTag reports whether line holds a <pre> tag outside its code spans.
func holdsPreTag(line string) bool {
	masked := []byte(line)
	maskCodeSpans(masked)
	return preTag.Match(masked)
}

// continuationIndent returns the indentation that puts a new line right below the text at offset start of source.
func continuationIndent(source []byte, start int) string {
	lineStart := bytes.LastIndexByte(source[:start], '\n') + 1
	return strings.Map(func(r rune) rune {
		if r == '\t' {
			return r
		}
		return ' '
	}, string(source[lineStart:start]))
}

// splitProse returns prose, one line of text, divided at its sentence and clause boundaries.
func splitProse(prose string) []string {
	masked := maskUnbroken(prose)
	var lines []string
	start := 0
	for _, match := range boundary.FindAllStringSubmatchIndex(masked, -1) {
		var space []int
		switch {
		case match[2] >= 0:
			space = match[2:4]
			if !endsSentence(masked, match[0], space[1]) {
				continue
			}
		case match[4] >= 0:
			space = match[4:6]
		default:
			space = match[6:8]
			if !opensClause(masked, match[8], match[9]) {
				continue
			}
		}
		// A break at the end of the prose, or before the backslash of a hard break, would leave a line with no words.
		if space[1] == len(prose) || prose[space[1]:] == `\` || blockStart.MatchString(prose[space[1]:]) {
			continue
		}
		lines = append(lines, prose[start:space[0]])
		start = space[1]
	}
	return append(lines, prose[start:])
}

// maskUnbroken returns prose with maskByte for each byte of what no break may fall in.
func maskUnbroken(prose string) string {
	masked := []byte(prose)
	maskCodeSpans(masked)
	for _, pattern := range unbroken {
		for _, at := range pattern.FindAllIndex(masked, -1) {
			mask(masked[at[0]:at[1]])
		}
	}
	return string(masked)
}

// mask sets each byte of part to maskByte.
func mask(part []byte) {
	for i := range part {
		part[i] = maskByte
	}
}

// maskCodeSpans masks each code span of prose: a run of backticks up to the next run of the same length.
func maskCodeSpans(prose []byte) {
	runEnd := func(at int) int {
		for at < len(prose) && prose[at] == '`' {
			at++
		}
		return at
	}
	for at := 0; at < len(prose); at++ {
		if prose[at] == '\\' {
			at++
			continue
		}
		if prose[at] != '`' {
			continue
		}
		opened := runEnd(at)
		next := opened
		for closing := opened; closing < len(prose); closing++ {
			if prose[closing] != '`' {
				continue
			}
			closed := runEnd(closing)
			if closed-closing == opened-at {
				mask(prose[at:closed])
				next = closed
				break
			}
			closing = closed
		}
		at = next - 1
	}
}

// endsSentence reports whether the punctuation at offset mark of masked ends a sentence and the text at next opens one.
func endsSentence(masked string, mark, next int) bool {
	before := masked[:mark]
	word := strings.ToLower(before[len(strings.TrimRightFunc(before, func(r rune) bool { return r == '.' || unicode.IsLetter(r) })):])
	if abbreviations[word] || utf8.RuneCountInString(word) == 1 {
		return false
	}
	opening := strings.TrimLeft(masked[next:], "*_\"'[(“‘«")
	first, _ := utf8.DecodeRuneInString(opening)
	return opening != "" && (first == maskByte || unicode.IsUpper(first))
}

// opensClause reports whether the word at masked[start:end] opens a clause with a verb of its own.
// The word stands right after a conjunction.
func opensClause(masked string, start, end int) bool {
	if !subjectOpeners[strings.ToLower(masked[start:end])] {
		return false
	}
	following := []rune(strings.ReplaceAll(masked[end:], string(rune(maskByte)), ""))
	// A dash soon after means that the words close an aside and open no clause.
	if strings.ContainsAny(string(following[:min(len(following), 25)]), "—–") {
		return false
	}
	for _, word := range englishWord.FindAllString(string(following[:min(len(following), 60)]), 6) {
		word = strings.ToLower(word)
		if prepositions[word] {
			return false
		}
		if commonVerbs[word] || verbEnding.MatchString(word) {
			return true
		}
	}
	return false
}

// sameButLineBreaks reports whether two Markdown texts hold the same words and render alike, whitespace aside.
func sameButLineBreaks(before, after string) bool {
	return collapsed(before) == collapsed(after) && rendered(before) == rendered(after)
}

// collapsed returns content with each run of whitespace as one space, and none at its ends.
func collapsed(content string) string {
	return strings.Join(strings.Fields(content), " ")
}

// rendered returns the HTML of a Markdown text, collapsed.
func rendered(content string) string {
	var out bytes.Buffer
	if err := markdown.Convert([]byte(content), &out); err != nil {
		panic("rewriteengine: rendering Markdown to memory failed: " + err.Error())
	}
	return collapsed(out.String())
}
