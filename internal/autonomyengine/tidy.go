// tidy.go holds the module's part of the board tidy: the removal of each note a board-tidy report lists as done,
// and the mail that tells the orch what was removed and what was skipped.

package autonomyengine

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/stopclass"
)

// removalsHeading opens the section of a board-tidy report that lists the notes a landed commit did whole.
const removalsHeading = "## Removals"

// orchHeading opens the section of a board-tidy report that lists what needs the orch or the operator.
const orchHeading = "## For the orch"

// noneWord is the one list item of a removal list that names no note, and how a line words an empty list.
const noneWord = "none"

// removalFields is how many code spans a removal list item holds: the slug, the revised time and the commit.
const removalFields = 3

// codeSpan matches one code span of a removal list item.
var codeSpan = regexp.MustCompile("`([^`]+)`")

// removal is one item of a board-tidy report's removal list.
type removal struct {
	// Slug is the note the agent found done.
	Slug string
	// Revised is the note's revised time as the agent read it.
	Revised time.Time
	// Commit is the landed commit that did the note's work.
	Commit string
}

// tidyMemory is what the module did with one report's removal list, kept until the report's file is gone.
type tidyMemory struct {
	// Mailed reports that the orch was mailed the report's line.
	Mailed bool `json:"mailed,omitempty"`
	// Removed maps each removed note to the commit its why named.
	Removed map[string]string `json:"removed,omitempty"`
	// Skipped maps each note the re-check kept to why.
	Skipped map[string]string `json:"skipped,omitempty"`
}

// boardEntry is the part of an entry `lym board get` prints that the re-check reads.
type boardEntry struct {
	Kind         string    `json:"kind"`
	Labels       []string  `json:"labels"`
	Parked       string    `json:"parked"`
	OutsiderText bool      `json:"outsider_text"`
	Recur        string    `json:"recur"`
	Revised      time.Time `json:"revised"`
}

// handTidy settles the end of a board-tidy agent at reading, the dobby's own.
// It removes each note the report lists as done, or skips it with why,
// and mails the orch the report with what was removed and what was skipped.
// A tidy that gave no report, and a report whose removal list does not read, are mailed with no removal.
// A line handed again takes no note twice, and one handed again after the mail is answered mailed with no second mail.
func (m *Module) handTidy(ctx context.Context, line Line, reading stopclass.Reading) Outcome {
	it := item{kind: tidyKind, line: line.Text, reach: stopclass.OperatorReach(reading)}
	if line.ReportPath == "" {
		return m.mailOutcome(it, stopclass.VerdictOrch)
	}
	if already, err := m.tidyTaken(line.ReportPath); err != nil {
		return Outcome{Kind: OutcomeNotSent, Err: err}
	} else if already.Mailed {
		return Outcome{Kind: OutcomeMailed}
	}
	removals, err := readRemovals(line.ReportPath)
	if err != nil {
		it.line += "; its removal list does not read, so the module removed no note: " + err.Error()
		return m.mailOutcome(it, stopclass.VerdictOrch)
	}
	for _, listed := range removals {
		taken, err := m.tidyTaken(line.ReportPath)
		if err != nil {
			return Outcome{Kind: OutcomeNotSent, Err: err}
		}
		if _, removed := taken.Removed[listed.Slug]; removed {
			continue
		}
		if _, skipped := taken.Skipped[listed.Slug]; skipped {
			continue
		}
		why, err := m.removeDone(ctx, listed, line.NoteReadings)
		if err != nil {
			return Outcome{Kind: OutcomeNotSent, Err: err}
		}
		err = m.updateCache(func(c *cache) {
			memory := c.Tidy[line.ReportPath]
			if why == "" {
				memory.Removed = setKey(memory.Removed, listed.Slug, listed.Commit)
			} else {
				memory.Skipped = setKey(memory.Skipped, listed.Slug, why)
			}
			if c.Tidy == nil {
				c.Tidy = map[string]tidyMemory{}
			}
			c.Tidy[line.ReportPath] = memory
		})
		if err != nil {
			return Outcome{Kind: OutcomeNotSent, Err: err}
		}
	}
	taken, err := m.tidyTaken(line.ReportPath)
	if err != nil {
		return Outcome{Kind: OutcomeNotSent, Err: err}
	}
	it.line += "; " + taken.text()
	outcome := m.mailOutcome(it, stopclass.VerdictOrch)
	if outcome.Kind == OutcomeMailed {
		err := m.updateCache(func(c *cache) {
			memory := c.Tidy[line.ReportPath]
			memory.Mailed = true
			if c.Tidy == nil {
				c.Tidy = map[string]tidyMemory{}
			}
			c.Tidy[line.ReportPath] = memory
		})
		if err != nil {
			return Outcome{Kind: OutcomeMailed, Err: err}
		}
	}
	return outcome
}

// forgetMailedTidies drops the memory of each mailed report whose file is gone.
func (m *Module) forgetMailedTidies() error {
	memory, err := readCacheField(m.deps.Paths, func(c cache) map[string]tidyMemory { return c.Tidy })
	if err != nil {
		return err
	}
	var gone []string
	for path, taken := range memory {
		if _, statErr := os.Stat(path); taken.Mailed && errors.Is(statErr, os.ErrNotExist) {
			gone = append(gone, path)
		}
	}
	if len(gone) == 0 {
		return nil
	}
	return m.updateCache(func(c *cache) {
		for _, path := range gone {
			delete(c.Tidy, path)
		}
	})
}

// tidyTaken reads what the cache holds of the report at path.
func (m *Module) tidyTaken(path string) (tidyMemory, error) {
	return readCacheField(m.deps.Paths, func(c cache) tidyMemory { return c.Tidy[path] })
}

// removeDone removes the note listed names, once the re-check reads it as the agent did, and returns why it skipped it.
// The note must be open with a reading in readings, at which the tidy-remove-note row gives the module the removal.
// As it reads now, it must be a note, no Sketch and no dossier, and stand unparked.
// It must carry no outsider text and no recurrence, and hold the revised time the agent read.
// The removal's why names the landed commit.
// A refusal of the note's read or removal is a skip with the refusal.
func (m *Module) removeDone(ctx context.Context, listed removal, readings map[string]stopclass.Reading) (string, error) {
	reading, open := readings[listed.Slug]
	if !open {
		return "it is no open note", nil
	}
	if stopclass.Decide(stopclass.ActionTidyRemoveNote, reading) != stopclass.VerdictModule {
		return "the tidy-remove-note row gives the autonomy module no removal at its level", nil
	}
	var got struct {
		OK    bool        `json:"ok"`
		Error string      `json:"error"`
		Task  *boardEntry `json:"task"`
	}
	if err := m.deps.Verb(ctx, &got, "board", "get", listed.Slug); err != nil {
		return "", fmt.Errorf("read the note %s again: %w", listed.Slug, err)
	}
	if why := m.skipReason(got.OK, got.Error, got.Task, listed); why != "" {
		return why, nil
	}
	payload, err := json.Marshal(map[string]string{
		"slug": listed.Slug,
		"why":  "the board-tidy agent reports its whole work done by the landed commit " + listed.Commit,
	})
	if err != nil {
		return "", fmt.Errorf("write the removal's payload: %w", err)
	}
	var removed struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := m.deps.Verb(ctx, &removed, "board", "remove", string(payload)); err != nil {
		return "", fmt.Errorf("remove the note %s: %w", listed.Slug, err)
	}
	if !removed.OK {
		return "the board refused its removal: " + removed.Error, nil
	}
	m.record(listed.Slug, fmt.Sprintf("removed the note %s", listed.Slug),
		fmt.Sprintf("the board-tidy agent reports its work done by the landed commit %s", listed.Commit))
	return "", nil
}

// skipReason returns why the re-check keeps the entry a get printed, empty when the note may go.
// ok and refusal are the get's outcome, and entry what it printed, nil for no entry.
func (m *Module) skipReason(ok bool, refusal string, entry *boardEntry, listed removal) string {
	switch {
	case !ok:
		return "it does not read: " + refusal
	case entry == nil:
		return "it is no longer on the board"
	case m.deps.IsSketch(entry.Kind, entry.Labels):
		return "it is a Sketch"
	case m.deps.IsDossier(entry.Kind, entry.Labels):
		return "it is a dossier"
	case entry.Kind != kindNote:
		return "it is no note"
	case entry.Parked != "":
		return "it is parked"
	case entry.OutsiderText:
		return "it carries outsider text"
	case entry.Recur != "":
		return "it is a recurring note"
	case !entry.Revised.Equal(listed.Revised):
		return "it was revised after the board-tidy agent read it"
	}
	return ""
}

// readRemovals reads the removal list of the report at path: the list under its removals heading, up to the next heading.
// Each item names the slug, the revised time and the commit in three code spans, in that order;
// one item reading none names no note.
func readRemovals(path string) ([]removal, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var removals []removal
	inSection, found := false, false
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		text := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(text, "#") {
			inSection = text == removalsHeading
			found = found || inSection
			continue
		}
		item, isItem := strings.CutPrefix(text, "- ")
		if !inSection || !isItem || strings.TrimSpace(item) == noneWord {
			continue
		}
		spans := codeSpan.FindAllStringSubmatch(item, -1)
		if len(spans) != removalFields {
			return nil, fmt.Errorf("the removal %q names no slug, revised time and commit in three code spans", item)
		}
		revised, err := time.Parse(time.RFC3339Nano, spans[1][1])
		if err != nil {
			return nil, fmt.Errorf("the removal %q holds no revised time: %w", item, err)
		}
		removals = append(removals, removal{Slug: spans[0][1], Revised: revised, Commit: spans[2][1]})
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if !found {
		return nil, errors.New("the report holds no `" + removalsHeading + "` section")
	}
	return removals, nil
}

// ReportAsksNothing reports whether the board-tidy report at path asks for no removal and no step of anyone.
// A report that lacks either section asks something.
func ReportAsksNothing(path string) (bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	sections := map[string][]string{}
	heading := ""
	for line := range strings.Lines(string(data)) {
		text := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(text, "# ") || strings.HasPrefix(text, "## "):
			heading = text
		case text != "":
			sections[heading] = append(sections[heading], text)
		}
	}
	none := []string{"- " + noneWord}
	return slices.Equal(sections[removalsHeading], none) && slices.Equal(sections[orchHeading], none), nil
}

// text words what the module did with a removal list: each note removed with its commit, each skipped with why.
func (t tidyMemory) text() string {
	removed := make([]string, 0, len(t.Removed))
	for slug, commit := range t.Removed {
		removed = append(removed, fmt.Sprintf("`%s` (commit %s)", slug, commit))
	}
	skipped := make([]string, 0, len(t.Skipped))
	for slug, why := range t.Skipped {
		skipped = append(skipped, fmt.Sprintf("`%s` (%s)", slug, why))
	}
	slices.Sort(removed)
	slices.Sort(skipped)
	return fmt.Sprintf("the module removed: %s; it skipped: %s", listOrNone(removed), listOrNone(skipped))
}

// setKey sets key to value in values, making the map when it is nil.
func setKey(values map[string]string, key, value string) map[string]string {
	if values == nil {
		values = map[string]string{}
	}
	values[key] = value
	return values
}

// listOrNone joins values with commas, or says none.
func listOrNone(values []string) string {
	if len(values) == 0 {
		return noneWord
	}
	return strings.Join(values, ", ")
}
