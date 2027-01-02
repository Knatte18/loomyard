// local.go holds PATTERN's local form: the rendered, git-excluded overview and background files at a worktree's anchor.
// It holds the form's entry text, its render and read, and the merge with the committed overview.

package pattern

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/Knatte18/loomyard/internal/codefence"
	"github.com/Knatte18/loomyard/internal/stencil"
)

// LocalFileName is the file name of the local form's overview at a worktree's anchor.
const LocalFileName = "PATTERN.local.md"

// LocalBackgroundDir is the directory of the local form's background files at a worktree's anchor.
const LocalBackgroundDir = "pattern.local"

const (
	// entryIDPrefix opens every entry ID.
	entryIDPrefix = "PATTERN-"
	// backgroundFileSuffix ends the name of an entry's background file, after the entry ID.
	backgroundFileSuffix = ".md"
	// localTitle opens the overview of the local form.
	localTitle = "# Local PATTERN entries"
	// topicPrefix opens a topic heading of an overview, and the optional topic line of a local entry's text.
	topicPrefix = "## "
	// inlineBackgroundPrefix opens the heading of a background that stands in the overview's file.
	// A local form rendered before each background had a file of its own has that shape.
	// The first line opening with it ends the overview.
	inlineBackgroundPrefix = "# " + entryIDPrefix
	// committedBackgroundDir is the directory of the committed form's background files at a worktree's anchor.
	committedBackgroundDir = "pattern"
)

// localEntryLineRe matches a well-formed entry line, capturing the entry ID and what follows the separator.
var localEntryLineRe = regexp.MustCompile("^- `(PATTERN-[a-z0-9-]+)` — (.+)$")

// LocalEntry is one entry of PATTERN's local form.
type LocalEntry struct {
	// ID is the entry ID with its `PATTERN-` prefix.
	ID string
	// Topic is the overview heading the entry stands under, empty for none.
	Topic string
	// Rule is what follows the ID on the entry line: the rule text and an optional " (test)" marker, with no link.
	Rule string
	// Background is the entry's background markdown, empty for none.
	Background string
}

// ParseLocalEntry parses the text of one local entry:
// an optional `## <topic>` line, the one-line entry bullet, and the background markdown after it.
// A background link on the entry line is dropped.
func ParseLocalEntry(text string) (LocalEntry, error) {
	var entry LocalEntry
	lines, _ := splitOverviewLines([]byte(strings.TrimSpace(text)))
	if len(lines) > 0 && strings.HasPrefix(lines[0], topicPrefix) {
		entry.Topic = strings.TrimSpace(strings.TrimPrefix(lines[0], topicPrefix))
		lines = lines[1:]
		for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
			lines = lines[1:]
		}
	}
	const shape = "way forward: write an optional `## <topic>` line, then \"- `PATTERN-<id>` — <rule text>\" on one line, then a blank line and the background"
	if len(lines) == 0 {
		return LocalEntry{}, fmt.Errorf("the PATTERN entry text holds no entry line; %s", shape)
	}
	head := localEntryLineRe.FindStringSubmatch(lines[0])
	if head == nil {
		return LocalEntry{}, fmt.Errorf("%q is no PATTERN entry line; %s", lines[0], shape)
	}
	if len(lines) > 1 && continues(lines[1]) {
		return LocalEntry{}, fmt.Errorf("the entry line of %s continues onto the next line; %s", head[1], shape)
	}
	entry.ID = head[1]
	entry.Rule = entryLinkTailRe.ReplaceAllString(head[2], "")
	entry.Background = strings.TrimSpace(strings.Join(lines[1:], "\n"))
	if length := len([]rune(EntryRuleText(lines[0]))); length > MaxEntryTextChars {
		return LocalEntry{}, fmt.Errorf("the rule text of %s is %d characters, over the %d cap; way forward: shorten it or move its detail to the background", entry.ID, length, MaxEntryTextChars)
	}
	return entry, nil
}

// Text renders the entry as an optional `## <topic>` line, the one-line entry bullet,
// and the background markdown after it.
func (e LocalEntry) Text() string {
	var parts []string
	if e.Topic != "" {
		parts = append(parts, topicPrefix+e.Topic)
	}
	parts = append(parts, "- `"+e.ID+"` — "+e.Rule)
	if e.Background != "" {
		parts = append(parts, e.Background)
	}
	return strings.Join(parts, "\n\n") + "\n"
}

// WithRule returns the entry with rule as its rule text, a background link in rule dropped.
func (e LocalEntry) WithRule(rule string) LocalEntry {
	e.Rule = entryLinkTailRe.ReplaceAllString(strings.TrimSpace(rule), "")
	return e
}

// WithBackgroundEdit returns the entry with newText in place of oldText in its background.
// Neither text may be blank.
func (e LocalEntry) WithBackgroundEdit(oldText, newText string) (LocalEntry, error) {
	const wayForward = "way forward: copy the place word for word from the background that `lym heddle get %s` prints"
	slug := strings.ToLower(e.ID)
	switch strings.Count(e.Background, oldText) {
	case 0:
		return LocalEntry{}, fmt.Errorf("the background of %s does not hold the old text %q; "+wayForward, e.ID, oldText, slug)
	case 1:
		e.Background = strings.TrimSpace(strings.Replace(e.Background, oldText, newText, 1))
		return e, nil
	}
	return LocalEntry{}, fmt.Errorf("the background of %s holds the old text %q more than once; "+wayForward+", with enough of the text around it to name one place", e.ID, oldText, slug)
}

// HoldsBackgroundEdit reports whether the background already reads as it does once newText has replaced oldText.
// It reports false where newText is a part of oldText, since finding newText then shows nothing.
func (e LocalEntry) HoldsBackgroundEdit(oldText, newText string) bool {
	// An edit trims the background, so the blanks at an end of newText may be gone from that end of it.
	// A cut form counts at that end only where oldText stands nowhere outside it.
	cutStart, cutEnd := strings.TrimLeftFunc(newText, unicode.IsSpace), strings.TrimRightFunc(newText, unicode.IsSpace)
	first, last := strings.Index(e.Background, oldText), strings.LastIndex(e.Background, oldText)
	holdsNew := strings.Contains(e.Background, newText) ||
		strings.HasPrefix(e.Background, cutStart) && first < len(cutStart) ||
		strings.HasSuffix(e.Background, cutEnd) && (last < 0 || last >= len(e.Background)-len(cutEnd)) ||
		e.Background == strings.TrimSpace(newText)
	if !holdsNew || strings.Contains(oldText, newText) {
		return false
	}
	return strings.Contains(newText, oldText) || !strings.Contains(e.Background, oldText)
}

// LocalFile is one file of the local form.
// Path is slash-separated and relative to the anchor.
type LocalFile struct {
	Path string
	Text string
}

// localBackgroundPath returns the anchor-relative slash path of the background file of the entry named id.
func localBackgroundPath(id string) string {
	return path.Join(LocalBackgroundDir, id+backgroundFileSuffix)
}

// LocalOverview renders the overview of the local form from entries in their order.
// The entries stand grouped by topic, the topics in the order they first appear and the entries without one first.
// The link of an entry with a background names that background's own file.
func LocalOverview(entries []LocalEntry) string {
	topics := []string{""}
	lines := map[string][]string{}
	for _, entry := range entries {
		if !slices.Contains(topics, entry.Topic) {
			topics = append(topics, entry.Topic)
		}
		line := "- `" + entry.ID + "` — " + entry.Rule
		if entry.Background != "" {
			line += " — [background](" + localBackgroundPath(entry.ID) + ")"
		}
		lines[entry.Topic] = append(lines[entry.Topic], line)
	}
	sections := []string{localTitle}
	for _, topic := range topics {
		if len(lines[topic]) == 0 {
			continue
		}
		if topic != "" {
			sections = append(sections, topicPrefix+topic)
		}
		sections = append(sections, strings.Join(lines[topic], "\n"))
	}
	return strings.Join(sections, "\n\n") + "\n"
}

// RenderLocal renders the files of the local form from entries in their order:
// the overview first, then one file per background, under a heading that is its entry's ID.
// The relative links of an entry's background resolve from the anchor, and those of its file from the file's place.
// A link to the heading of another entry's background becomes a link to that background's file.
func RenderLocal(entries []LocalEntry) []LocalFile {
	files := []LocalFile{{Path: LocalFileName, Text: LocalOverview(entries)}}
	held := map[string]bool{}
	for _, entry := range entries {
		held[entry.ID] = entry.Background != ""
	}
	for _, entry := range entries {
		if entry.Background == "" {
			continue
		}
		text := linksFromBackgroundDir(entry.Background, entry.ID, held) + "\n"
		heading := "# " + entry.ID
		if first, _, _ := strings.Cut(entry.Background, "\n"); strings.TrimSpace(first) != heading {
			text = heading + "\n\n" + text
		}
		files = append(files, LocalFile{Path: localBackgroundPath(entry.ID), Text: text})
	}
	return files
}

var (
	// backtickRunOrLinkRe matches a run of backticks or a markdown link or image.
	// It captures the run first, and then the link's target and optional title.
	// A target in angle brackets is captured with them.
	backtickRunOrLinkRe = regexp.MustCompile("(`+)|" + `\]\((<[^>\n]*>|[^)\s]+)(\s[^)]*)?\)`)
	// backtickRunRe matches a run of backticks.
	backtickRunRe = regexp.MustCompile("`+")
	// referenceDefinitionRe matches the line of a link reference definition, capturing its target.
	// A footnote definition does not match, and neither does a line with other text than a title after the target.
	referenceDefinitionRe = regexp.MustCompile(`^ {0,3}\[[^\]^][^\]]*\]:\s+(<[^>\n]*>|\S+)(?:\s+(?:"[^"]*"|'[^']*'|\([^)]*\)))?\s*$`)
	// headingLineRe matches a heading line.
	headingLineRe = regexp.MustCompile(`^ {0,3}#{1,6}(?:\s|$)`)
	// listItemOrTableRowRe matches a line that opens a list item or is a table row.
	listItemOrTableRowRe = regexp.MustCompile(`^\s*(?:[-+*]\s|\d{1,9}[.)]\s|\|)`)
	// urlSchemeRe matches the scheme that opens a URL.
	urlSchemeRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)
)

// linksFromBackgroundDir rewrites the links of a background so they resolve from the directory of background files.
// The background is that of the entry owner, and its relative links resolve from the anchor.
// The map held says of each entry ID whether that entry has a background.
// Text in a code span or a fenced code block is left as it is.
func linksFromBackgroundDir(background, owner string, held map[string]bool) string {
	lines := strings.SplitAfter(background, "\n")
	fenced := codefence.Lines(lines)
	fromBackgroundDir := func(target string) string { return targetFromBackgroundDir(target, owner, held) }
	// A code span may wrap onto the next line, so the lines of one block are read as one text.
	var out, block strings.Builder
	endBlock := func() {
		out.WriteString(rewriteInlineTargets(block.String(), fromBackgroundDir))
		block.Reset()
	}
	for i, line := range lines {
		if fenced[i] || strings.TrimSpace(line) == "" {
			endBlock()
			out.WriteString(line)
			continue
		}
		heading := headingLineRe.MatchString(line)
		if heading || listItemOrTableRowRe.MatchString(line) {
			endBlock()
		}
		block.WriteString(rewriteDefinitionTarget(line, fromBackgroundDir))
		if heading {
			endBlock()
		}
	}
	endBlock()
	return out.String()
}

// rewriteInlineTargets applies rewrite to the target of each inline link and image in text outside its code spans.
// A target in angle brackets is passed without them and keeps them.
func rewriteInlineTargets(text string, rewrite func(target string) string) string {
	var out strings.Builder
	for {
		found := backtickRunOrLinkRe.FindStringSubmatchIndex(text)
		if found == nil {
			out.WriteString(text)
			return out.String()
		}
		start, end := found[0], found[1]
		if found[2] >= 0 {
			end += codeSpanRestLength(text[end:], end-start)
			out.WriteString(text[:end])
		} else {
			title := ""
			if found[6] >= 0 {
				title = text[found[6]:found[7]]
			}
			out.WriteString(text[:start] + "](" + rewriteBracketedTarget(text[found[4]:found[5]], rewrite) + title + ")")
		}
		text = text[end:]
	}
}

// codeSpanRestLength returns how much of text belongs to a code span opened by a backtick run just before it.
// The argument opening is the length of that run.
// It returns 0 when no run of that length closes the span, which leaves the opening run as plain text.
func codeSpanRestLength(text string, opening int) int {
	for _, run := range backtickRunRe.FindAllStringIndex(text, -1) {
		if run[1]-run[0] == opening {
			return run[1]
		}
	}
	return 0
}

// rewriteDefinitionTarget applies rewrite to the target of line when it is a link reference definition.
// It returns any other line as it is.
// A target in angle brackets is passed without them and keeps them.
func rewriteDefinitionTarget(line string, rewrite func(target string) string) string {
	found := referenceDefinitionRe.FindStringSubmatchIndex(line)
	if found == nil {
		return line
	}
	start, end := found[2], found[3]
	return line[:start] + rewriteBracketedTarget(line[start:end], rewrite) + line[end:]
}

// rewriteBracketedTarget applies rewrite to a link target that may stand in angle brackets.
// The result keeps the brackets.
func rewriteBracketedTarget(target string, rewrite func(target string) string) string {
	if bare, opened := strings.CutPrefix(target, "<"); opened {
		if bare, closed := strings.CutSuffix(bare, ">"); closed {
			return "<" + rewrite(bare) + ">"
		}
	}
	return rewrite(target)
}

// targetFromBackgroundDir rewrites a link target that resolves from the anchor to resolve from the background directory.
// The entry owner is the one whose background holds the link.
// The map held says of each entry ID whether that entry has a background.
func targetFromBackgroundDir(target, owner string, held map[string]bool) string {
	file, fragment, hasFragment := strings.Cut(target, "#")
	if file == "" {
		name, isEntry := strings.CutPrefix(fragment, strings.ToLower(entryIDPrefix))
		if id := entryIDPrefix + name; isEntry && id != owner && held[id] {
			return id + backgroundFileSuffix
		}
		return target
	}
	if strings.HasPrefix(target, "/") || urlSchemeRe.MatchString(target) {
		return target
	}
	switch path.Dir(file) {
	case ".", committedBackgroundDir, LocalBackgroundDir:
		if id, isBackground := strings.CutSuffix(path.Base(file), backgroundFileSuffix); isBackground && held[id] {
			if hasFragment {
				return path.Base(file) + "#" + fragment
			}
			return path.Base(file)
		}
	}
	return path.Join("..", target)
}

// ReadLocalOverview returns the overview of the local form of the worktree at worktreeRoot.
// A background that stands in the overview's file, as an earlier render left it, is left out.
// The file is read at the anchor anchorPath alone, and an empty anchorPath reads the worktree root.
// It returns nil when the anchor holds no local form.
func ReadLocalOverview(anchorPath, worktreeRoot string) ([]byte, error) {
	dir := filepath.Join(worktreeRoot, filepath.FromSlash(TreeDirs(anchorPath, worktreeRoot)[0]))
	data, present, err := readFileAt(filepath.Join(dir, LocalFileName))
	if err != nil || !present {
		return nil, err
	}
	text := stencil.StripLeadingComment(strings.ReplaceAll(string(data), "\r\n", "\n"))
	if overview, _, found := strings.Cut(text, "\n"+inlineBackgroundPrefix); found {
		text = strings.TrimRight(overview, "\n") + "\n"
	}
	return []byte(text), nil
}

// ReadRules returns the rules in force in the worktree at worktreeRoot: the committed overview, then the local one.
// A local entry whose ID the committed overview holds is left out, since the committed text travels with the code.
// It returns the committed overview unchanged when no local entry is left, and nil when neither form is there.
func ReadRules(anchorPath, worktreeRoot string) ([]byte, error) {
	committed, err := ReadOverview(anchorPath, worktreeRoot)
	if err != nil {
		return nil, err
	}
	local, err := ReadLocalOverview(anchorPath, worktreeRoot)
	if err != nil {
		return nil, err
	}
	var shadowed []string
	kept := 0
	for _, id := range entryIDs(local) {
		if _, held := EntryBullet(committed, id); held {
			shadowed = append(shadowed, id)
		} else {
			kept++
		}
	}
	if kept == 0 {
		return committed, nil
	}
	local = ProjectOverview(local, nil, shadowed)
	if strings.TrimSpace(string(committed)) == "" {
		return local, nil
	}
	return []byte(strings.TrimRight(string(committed), "\r\n") + "\n\n" + string(local)), nil
}

// CommittedEntries returns the entries of the committed form as local entries, in overview order.
// Each carries its topic and the content of the background file its line links to.
// An entry line wrapped onto continuation lines is joined into one line with single spaces.
// A relative link in a background is rewritten to resolve from the anchor of the local form:
// a link to another entry's background becomes a link to its heading, and any other is rebased onto the anchor.
// It returns nil when the worktree holds no committed overview.
// Text outside the topic headings and entry lines is left out.
func CommittedEntries(anchorPath, worktreeRoot string) ([]LocalEntry, error) {
	for _, rel := range TreeDirs(anchorPath, worktreeRoot) {
		dir := filepath.Join(worktreeRoot, filepath.FromSlash(rel))
		overview, present, err := readFileAt(File(dir))
		if err != nil {
			return nil, err
		}
		if present {
			return committedEntriesIn(dir, overview)
		}
	}
	return nil, nil
}

// committedEntriesIn parses the entries of overview, whose background files lie under dir.
func committedEntriesIn(dir string, overview []byte) ([]LocalEntry, error) {
	var entries []LocalEntry
	topic := ""
	lines, _ := splitOverviewLines(overview)
	for i, line := range lines {
		if strings.HasPrefix(line, topicPrefix) {
			topic = strings.TrimSpace(strings.TrimPrefix(line, topicPrefix))
		}
		if !strings.HasPrefix(line, entryBulletPrefix) {
			continue
		}
		var parts []string
		for _, part := range lines[i:bulletEnd(lines, i)] {
			parts = append(parts, strings.TrimSpace(part))
		}
		bullet := strings.Join(parts, " ")
		entry, err := ParseLocalEntry(bullet)
		if err != nil {
			return nil, fmt.Errorf("%s line %d: %w", patternFileName, i+1, err)
		}
		entry.Topic = topic
		if link := entryLinkTailRe.FindStringSubmatch(bullet); link != nil {
			background, err := readFile(filepath.Join(dir, filepath.FromSlash(link[1])))
			if err != nil {
				return nil, fmt.Errorf("read the background of %s: %w", entry.ID, err)
			}
			text := strings.TrimSpace(strings.ReplaceAll(string(background), "\r\n", "\n"))
			entry.Background = rebaseBackgroundLinks(text, path.Dir(link[1]))
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

var (
	// markdownLinkTargetRe matches a markdown link or image in a background, capturing its target and an optional title.
	markdownLinkTargetRe = regexp.MustCompile(`\]\(([^)\s]+)(\s[^)]*)?\)`)
	// entryBackgroundFileRe matches the file name of an entry's background, capturing the entry ID.
	entryBackgroundFileRe = regexp.MustCompile(`^PATTERN-([a-z0-9-]+)\.md$`)
)

// rebaseBackgroundLinks rewrites the relative links of a background file so they resolve from the anchor.
// The file lies in backgroundDir, a slash path below the anchor.
// A link to another entry's background file becomes a link to that entry's heading.
// Any other relative target is joined under backgroundDir.
// A fragment-only, absolute or schemed target is left as it is.
func rebaseBackgroundLinks(background, backgroundDir string) string {
	rebase := func(target string) string { return rebaseBackgroundTarget(target, backgroundDir) }
	lines := strings.SplitAfter(background, "\n")
	fenced := codefence.Lines(lines)
	for i, line := range lines {
		if !fenced[i] {
			lines[i] = rewriteDefinitionTarget(line, rebase)
		}
	}
	return markdownLinkTargetRe.ReplaceAllStringFunc(strings.Join(lines, ""), func(match string) string {
		link := markdownLinkTargetRe.FindStringSubmatch(match)
		return "](" + rewriteBracketedTarget(link[1], rebase) + link[2] + ")"
	})
}

// rebaseBackgroundTarget rewrites one link target of a background file that lies in backgroundDir.
func rebaseBackgroundTarget(target, backgroundDir string) string {
	if strings.HasPrefix(target, "#") || strings.HasPrefix(target, "/") || urlSchemeRe.MatchString(target) {
		return target
	}
	file, _, _ := strings.Cut(target, "#")
	if entry := entryBackgroundFileRe.FindStringSubmatch(path.Base(file)); entry != nil {
		return "#pattern-" + entry[1]
	}
	return path.Join(backgroundDir, target)
}

// entryIDs returns the ID of each entry line of overview, in order.
func entryIDs(overview []byte) []string {
	var ids []string
	lines, _ := splitOverviewLines(overview)
	for _, line := range lines {
		if head := entryHeadRe.FindStringSubmatch(line); head != nil {
			ids = append(ids, head[1])
		}
	}
	return ids
}

// readFileAt returns the content of the file at path and reports whether there is one.
// An absent path and a directory in the file's place hold none.
func readFileAt(path string) ([]byte, bool, error) {
	info, err := statFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("pattern: stat %s: %w", path, err)
	}
	if info.IsDir() {
		return nil, false, nil
	}
	data, err := readFile(path)
	if err != nil {
		return nil, false, fmt.Errorf("pattern: read %s: %w", path, err)
	}
	return data, true, nil
}
