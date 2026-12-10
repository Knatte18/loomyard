// overview.go renders HEDDLE.md at the Bolt checkout's root for a reader: an index of the files heddle renders beside it.
// It also holds the rendering of entries by the places they land in, which those files share.

package heddleengine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fsx"
)

// OverviewFileName is the file at the Bolt checkout's root that indexes the files heddle renders beside it.
const OverviewFileName = "HEDDLE.md"

// overviewIntro opens the overview under its title and names the sources the overview labels entries with.
const overviewIntro = "What heddle delivers to every worktree and session in this hub, and the file beside this one that shows each part.\n" +
	"lym rewrites these files whole at every heddle write; change an entry with `lym heddle set`, never a file.\n" +
	"Each section names one file and lists the entries that feed it in render order, each with its order within its source.\n" +
	"Two targets are shared: `agents-file` lands in both agent files, and `agents-prompt` in the prompt of every Claude and Codex session.\n" +
	"\n" +
	"Sources:\n" +
	"\n" +
	"- **repo** — this hub's `heddle.json`; yours to change.\n" +
	"- **lym** — shipped with lym; change it only through an override (`lym heddle set --layer " + OverrideLayer + "`).\n" +
	"- **lym, overridden** — shipped with lym, its text replaced by this hub's override.\n" +
	"- **derived** — rendered from this hub's config, such as `agents.yaml`.\n" +
	"\n" +
	"Each operator's own entries, kept outside every repository, are left out here; `lym heddle list` shows them.\n" +
	"An entry marked with a glob renders only where the repository tracks a file matching it.\n"

// minimumFence is the shortest code fence the overview opens.
const minimumFence = 3

// overviewGroup is one source group of a text place's entries, in the order the overview shows the groups.
// A collapsed group shows each entry's text folded under a one-line summary.
type overviewGroup struct {
	heading   string
	collapsed bool
	holds     func(LayeredEntry) bool
}

// overviewGroups puts what this hub sets before what lym ships, and folds away only lym's own unchanged texts.
var overviewGroups = []overviewGroup{
	{heading: "From this repository", holds: func(entry LayeredEntry) bool { return entry.Layer == LayerRepository }},
	{heading: "From lym, overridden by this hub", holds: func(entry LayeredEntry) bool { return entry.Overridden }},
	{heading: "Derived from this hub's config", holds: func(entry LayeredEntry) bool { return entry.Layer == LayerDerived }},
	{heading: "From lym", collapsed: true, holds: func(entry LayeredEntry) bool { return entry.Layer == LayerShipped && !entry.Overridden }},
}

// overviewPlace is the set of places a group of entries land in together:
// file targets, JSON-object targets or prompt targets.
// It holds the targets in table order and their rows in the target table.
// It also holds the entries that reach exactly those targets, in render order.
type overviewPlace struct {
	targets   []Target
	tableRows []int
	entries   []LayeredEntry
}

// object reports whether the place's entries each hold one JSON object rather than text:
// every target of the place is a JSON-object target.
func (place overviewPlace) object() bool {
	return !slices.ContainsFunc(place.targets, func(target Target) bool { return !target.JSONObject })
}

// RenderOverview rewrites OverviewFileName in the Bolt checkout boltDir from what heddle holds there now.
// It reports whether the file changed.
// It lists the shipped entries with any override in force.
// It also lists the entries derived from the hub's agents.yaml and heddle.json's entries.
// When agents.yaml does not load, the overview says the effort defaults are left out and why.
// It lists each entry whatever its condition, marked with the condition's glob.
// It takes no lock; the caller holds the Bolt write lock.
func RenderOverview(boltDir string) (bool, error) {
	layers, err := readBoltLayers(boltDir)
	if err != nil {
		return false, err
	}
	return writeChanged(boltDir, OverviewFileName, overviewText(layers))
}

// readBoltLayers reads heddle's layers in the Bolt checkout boltDir for a file rendered there for a reader.
// It reads no operator layer, since such a file is shared through the Bolt checkout and that layer is one machine's.
// The derived entries come from the agents.yaml in the Bolt checkout alone, so a machine-layer agents.yaml is not read.
func readBoltLayers(boltDir string) (Layers, error) {
	layers, err := ReadLayers(boltDir, "")
	if err != nil {
		return Layers{}, err
	}
	layers.addDerived(configengine.Dirs{Board: boltDir})
	return layers, nil
}

// writeChanged writes text to the file name in dir unless the file already holds it, and reports whether it wrote.
// The write is atomic, so a reader never sees a partial file.
func writeChanged(dir, name, text string) (bool, error) {
	current, err := os.ReadFile(filepath.Join(dir, name))
	switch {
	case err == nil && string(current) == text:
		return false, nil
	case err != nil && !errors.Is(err, os.ErrNotExist):
		return false, fmt.Errorf("read %s: %w", name, err)
	}
	if err := fsx.AtomicWrite(dir, name, text); err != nil {
		return false, fmt.Errorf("write %s: %w", name, err)
	}
	return true, nil
}

// overviewText renders the overview of layers: a section per file of targetViews, in their order.
// Each section says what its file shows and lists, in render order, every entry that reaches a target the file shows.
// A row names the entry's order, source and slug, where it lands among the file's targets, and what it does.
// An entry that reaches the targets of several files has a row in each of their sections.
// The layers' warnings show as notes under the intro.
func overviewText(layers Layers) string {
	var out strings.Builder
	out.WriteString("# Heddle\n\n" + overviewIntro)
	out.WriteString(warningNotes(layers.OverrideWarning, layers.DerivedWarning))
	entries := layers.Ordered()
	for _, view := range targetViews {
		fmt.Fprintf(&out, "\n## `%s`\n\n%s\n", view.name, view.about)
		var rows strings.Builder
		for _, entry := range entries {
			targets := tableTargets(reachedTableRows(entry.Targets, view.targets))
			if len(targets) == 0 {
				continue
			}
			object := overviewPlace{targets: targets}.object()
			fmt.Fprintf(&rows, "| %d | %s | `%s` | %s | %s |\n", entry.Order, entrySource(entry), entry.Slug, placeTitle(targets),
				tableCell(entrySummary(object, entry)+conditionNote(entry)))
		}
		if rows.Len() == 0 {
			out.WriteString("\nNo entry reaches it.\n")
			continue
		}
		out.WriteString("\n| Order | Source | Entry | Lands in | What it does |\n|---|---|---|---|---|\n" + rows.String())
	}
	return out.String()
}

// warningNotes renders each warning that is not empty as a note, each after a blank line.
func warningNotes(warnings ...string) string {
	var out strings.Builder
	for _, warning := range warnings {
		if warning != "" {
			fmt.Fprintf(&out, "\nNote: %s\n", warning)
		}
	}
	return out.String()
}

// overviewPlaces groups entries by the set of the targets named in shown that each reaches.
// A shared target counts as the targets it renders into.
// The groups come in table order of their targets, a group whose targets begin another's sorting first,
// so a file's own entries come just before the entries it shares with a later file.
// An entry that reaches none of those targets is left out.
func overviewPlaces(entries []LayeredEntry, shown []string) []overviewPlace {
	var places []overviewPlace
	for _, entry := range entries {
		rows := reachedTableRows(entry.Targets, shown)
		if len(rows) == 0 {
			continue
		}
		index := slices.IndexFunc(places, func(place overviewPlace) bool { return slices.Equal(place.tableRows, rows) })
		if index < 0 {
			places = append(places, overviewPlace{tableRows: rows, targets: tableTargets(rows)})
			index = len(places) - 1
		}
		places[index].entries = append(places[index].entries, entry)
	}
	slices.SortStableFunc(places, func(a, b overviewPlace) int { return slices.Compare(a.tableRows, b.tableRows) })
	return places
}

// reachedTableRows returns the target table's rows, in order, that an entry aimed at targets renders into.
// It returns only the rows of the targets named in shown.
// A shared target's row is never among them: its entries reach the rows it renders into.
func reachedTableRows(targets, shown []string) []int {
	var rows []int
	for row, target := range targetTable {
		if len(target.RendersInto) == 0 && slices.Contains(shown, target.Name) && reachesFileTarget(target.Name, targets) {
			rows = append(rows, row)
		}
	}
	return rows
}

// tableTargets returns the targets of the target table's rows, in the rows' order.
func tableTargets(rows []int) []Target {
	targets := make([]Target, 0, len(rows))
	for _, row := range rows {
		targets = append(targets, targetTable[row])
	}
	return targets
}

// placeTitle names where entries aimed at targets land: their files, then the sessions whose system prompt they reach.
// Two files read as "`CLAUDE.local.md` and `AGENTS.override.md`".
func placeTitle(targets []Target) string {
	var parts, sessions []string
	for _, target := range targets {
		if target.Delivery == DeliveryPrompt {
			sessions = append(sessions, promptReach(target))
			continue
		}
		parts = append(parts, "`"+target.File+"`")
	}
	if len(sessions) > 0 {
		parts = append(parts, "system prompt of "+joinedList(sessions))
	}
	title := joinedList(parts)
	return strings.ToUpper(title[:1]) + title[1:]
}

// joinedList joins items as prose, such as "a, b and c".
func joinedList(items []string) string {
	if len(items) == 1 {
		return items[0]
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}

// promptReach names the sessions the prompt target reaches, such as "every orch session".
func promptReach(target Target) string {
	reached := "every"
	if target.Engine != "" {
		reached += " " + target.Engine
	}
	if target.Role != "" {
		reached += " " + target.Role
	}
	return reached + " session"
}

// placeReach says how targets deliver their entries, one line per distinct way, a file's before a prompt's.
// object says the place folds its entries to one JSON object, which the reach then announces.
func placeReach(targets []Target, object bool) string {
	var lines, sessions []string
	for _, target := range targets {
		if target.Delivery == DeliveryPrompt {
			sessions = append(sessions, promptReach(target))
			continue
		}
		if line := fileReach(target, object); !slices.Contains(lines, line) {
			lines = append(lines, line)
		}
	}
	if len(sessions) > 0 {
		lines = append(lines, "Appended to the system prompt of "+joinedList(sessions)+" at its launch.")
	}
	return strings.Join(lines, "\n")
}

// fileReach says how the file target delivers its entries.
// A JSON-object target announces the object that follows only when object is set.
func fileReach(target Target, object bool) string {
	switch {
	case target.JSONObject:
		line := "Merged into the file at every worktree's anchor; a key the file holds that heddle never set stays."
		if object {
			line += "\nWhat heddle merges in, with the entry that sets each key:"
		}
		return line
	case target.Skill != "":
		return "Rendered at every worktree's anchor as the `" + target.Skill + "` skill, which a session loads by that name."
	}
	return "Rendered at every worktree's anchor."
}

// entrySource labels where entry comes from, in bold when this hub sets its text.
func entrySource(entry LayeredEntry) string {
	switch {
	case entry.Layer == LayerRepository, entry.Overridden:
		return "**" + plainSource(entry) + "**"
	}
	return plainSource(entry)
}

// plainSource labels where entry comes from, with no markup.
func plainSource(entry LayeredEntry) string {
	switch {
	case entry.Layer == LayerDerived:
		return "derived"
	case entry.Layer == LayerRepository:
		return "repo"
	case entry.Overridden:
		return "lym, overridden"
	}
	return "lym"
}

// entrySummary returns one line saying what entry does.
// An entry holding a JSON object, as object says, is summed up by the keys it sets.
// A text entry is summed up by its first heading, or its first line when it has no heading.
func entrySummary(object bool, entry LayeredEntry) string {
	if object {
		object, ok := decodeObject(entry.Text)
		if !ok {
			return "holds no JSON object"
		}
		return codeList(slices.Sorted(maps.Keys(object)))
	}
	var first string
	for line := range strings.Lines(entry.Text) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#") {
			return strings.TrimSpace(strings.TrimLeft(line, "#"))
		}
		if first == "" {
			first = line
		}
	}
	return first
}

// conditionNote says where entry renders when its condition narrows that, and is empty otherwise.
func conditionNote(entry LayeredEntry) string {
	if entry.When == nil || entry.When.Tracks == "" {
		return ""
	}
	return " (only where the repository tracks `" + entry.When.Tracks + "`)"
}

// tableCell makes text safe inside a markdown table cell.
func tableCell(text string) string {
	return strings.ReplaceAll(text, "|", `\|`)
}

// textPlaceText renders the entries of a text or prompt place by source group.
// An entry of an open group shows its whole text under its slug;
// one of a collapsed group shows it folded under its slug and summary.
// Either names its condition beside its slug.
func textPlaceText(place overviewPlace) string {
	var out strings.Builder
	for _, group := range overviewGroups {
		var held []LayeredEntry
		for _, entry := range place.entries {
			if group.holds(entry) {
				held = append(held, entry)
			}
		}
		if len(held) == 0 {
			continue
		}
		fmt.Fprintf(&out, "\n### %s\n", group.heading)
		for _, entry := range held {
			block := fenced("markdown", strings.Trim(entry.Text, "\n"))
			if group.collapsed {
				fmt.Fprintf(&out, "\n<details>\n<summary><code>%s</code> — %s</summary>\n\n%s\n</details>\n",
					html.EscapeString(entry.Slug), html.EscapeString(entrySummary(place.object(), entry)+conditionNote(entry)), block)
				continue
			}
			fmt.Fprintf(&out, "\n#### `%s`%s\n\n%s", entry.Slug, conditionNote(entry), block)
		}
	}
	return out.String()
}

// objectPlaceText renders the object a JSON-object place's entries fold to, as a jsonc block.
// Each run of top-level keys set by the same entries opens with a comment naming those entries and their sources.
// Keys come in the order their first entry sets them, an entry's own keys sorted.
// An entry whose text holds no JSON object is left out of the object and named in a note.
func objectPlaceText(place overviewPlace) string {
	folded, _, _, warnings := foldObjects(place.targets[0], place.entries)
	var keys []string
	setters := map[string][]string{}
	for _, entry := range place.entries {
		object, ok := decodeObject(entry.Text)
		if !ok {
			continue
		}
		for _, key := range slices.Sorted(maps.Keys(object)) {
			if _, seen := setters[key]; !seen {
				keys = append(keys, key)
			}
			setters[key] = append(setters[key], entry.Slug+" ("+plainSource(entry)+")")
		}
	}
	var body strings.Builder
	body.WriteString("{\n")
	var lastComment string
	for i, key := range keys {
		comment := "// " + strings.Join(setters[key], ", ")
		if comment != lastComment {
			if i > 0 {
				body.WriteString("\n")
			}
			body.WriteString("  " + comment + "\n")
			lastComment = comment
		}
		separator := ","
		if i == len(keys)-1 {
			separator = ""
		}
		fmt.Fprintf(&body, "  %s: %s%s\n", encodeMember(key), encodeMember(folded[key]), separator)
	}
	body.WriteString("}")
	var out strings.Builder
	for _, warning := range warnings {
		fmt.Fprintf(&out, "\nNote: %s\n", warning)
	}
	out.WriteString("\n" + fenced("jsonc", body.String()))
	return out.String()
}

// encodeMember encodes value as a member of a top-level object indented by two spaces, with no HTML escaping.
func encodeMember(value any) string {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("  ", "  ")
	if err := encoder.Encode(value); err != nil {
		panic(fmt.Sprintf("heddleengine: a decoded JSON value did not encode: %v", err))
	}
	return strings.TrimSuffix(out.String(), "\n")
}

// codeList renders names as a comma-separated list of code spans.
func codeList(names []string) string {
	spans := make([]string, len(names))
	for i, name := range names {
		spans[i] = "`" + name + "`"
	}
	return strings.Join(spans, ", ")
}

// fenced renders body as a fenced block in language, the fence one backtick longer than body's longest backtick run.
func fenced(language, body string) string {
	fence := strings.Repeat("`", max(minimumFence, longestBacktickRun(body)+1))
	return fence + language + "\n" + body + "\n" + fence + "\n"
}

// longestBacktickRun returns the length of the longest run of backticks in text,
// so a fence one longer can enclose it.
func longestBacktickRun(text string) int {
	longest, run := 0, 0
	for _, r := range text {
		if r != '`' {
			run = 0
			continue
		}
		run++
		longest = max(longest, run)
	}
	return longest
}
