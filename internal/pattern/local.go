// local.go holds PATTERN's local form: the rendered, git-excluded file beside a worktree's own files.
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

	"github.com/Knatte18/loomyard/internal/stencil"
)

// LocalFileName is the file name of PATTERN's local form at a worktree's anchor.
const LocalFileName = "PATTERN.local.md"

const (
	// localTitle opens the overview part of the local form.
	localTitle = "# Local PATTERN entries"
	// topicPrefix opens a topic heading of an overview, and the optional topic line of a local entry's text.
	topicPrefix = "## "
	// localBackgroundPrefix opens the heading of an entry's background in the local form.
	// The first line opening with it ends the overview part.
	localBackgroundPrefix = "# PATTERN-"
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
// A background link on the entry line is dropped, since the render writes its own.
// A text of another shape, or one whose rule text is over MaxEntryTextChars, is refused with a way forward.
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

// Text renders the entry in the shape ParseLocalEntry reads.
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

// LocalOverview renders the overview part of the local form from entries in their order.
// The entries stand grouped by topic, the topics in the order they first appear and the entries without one first.
// The link of an entry with a background names the heading of that background in the same file.
func LocalOverview(entries []LocalEntry) string {
	topics := []string{""}
	lines := map[string][]string{}
	for _, entry := range entries {
		if !slices.Contains(topics, entry.Topic) {
			topics = append(topics, entry.Topic)
		}
		line := "- `" + entry.ID + "` — " + entry.Rule
		if entry.Background != "" {
			line += " — [background](#" + strings.ToLower(entry.ID) + ")"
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

// RenderLocal renders the local form's text from entries in their order:
// the overview, then each background under a heading that is its entry's ID.
func RenderLocal(entries []LocalEntry) string {
	sections := []string{strings.TrimSuffix(LocalOverview(entries), "\n")}
	for _, entry := range entries {
		if entry.Background == "" {
			continue
		}
		heading := "# " + entry.ID
		if first, _, _ := strings.Cut(entry.Background, "\n"); strings.TrimSpace(first) != heading {
			sections = append(sections, heading)
		}
		sections = append(sections, entry.Background)
	}
	return strings.Join(sections, "\n\n") + "\n"
}

// ReadLocalOverview returns the overview part of the local form of the worktree at worktreeRoot, without backgrounds.
// The file is read at the anchor anchorPath alone, and an empty anchorPath reads the worktree root.
// It returns nil when the anchor holds no local form.
func ReadLocalOverview(anchorPath, worktreeRoot string) ([]byte, error) {
	dir := filepath.Join(worktreeRoot, filepath.FromSlash(TreeDirs(anchorPath, worktreeRoot)[0]))
	data, present, err := readFileAt(filepath.Join(dir, LocalFileName))
	if err != nil || !present {
		return nil, err
	}
	text := stencil.StripLeadingComment(strings.ReplaceAll(string(data), "\r\n", "\n"))
	if overview, _, found := strings.Cut(text, "\n"+localBackgroundPrefix); found {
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
// A line that is no well-formed entry, and a linked background file that cannot be read, are errors.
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
	return markdownLinkTargetRe.ReplaceAllStringFunc(background, func(match string) string {
		link := markdownLinkTargetRe.FindStringSubmatch(match)
		target, title := link[1], link[2]
		if strings.HasPrefix(target, "#") || strings.HasPrefix(target, "/") || strings.Contains(target, ":") {
			return match
		}
		file, _, _ := strings.Cut(target, "#")
		if entry := entryBackgroundFileRe.FindStringSubmatch(path.Base(file)); entry != nil {
			return "](#pattern-" + entry[1] + title + ")"
		}
		return "](" + path.Join(backgroundDir, target) + title + ")"
	})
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
// A stat error other than not-existing, or a read error on an existing file, is returned.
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
