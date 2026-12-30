// beamdescribe.go drafts a beam's change description from its board entry and member pull requests,
// and validates and commits the orch's text, or the describer agent's draft in its place.

package landingshed

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/summaryparser"
)

const (
	// beamDescriptionTitleMax is the longest title the draft carries, in characters.
	// It is also the title limit of a valid description.
	beamDescriptionTitleMax = 72
	// beamChangesHeading heads the draft's list of the commits the beam adds.
	beamChangesHeading = "## Changes"
	// beamCommitSHALength is how many characters of a commit's object name an entry shows, enough for GitHub to link it.
	beamCommitSHALength = 12
	// beamCommitSummaryMax is the longest summary an entry carries, in characters, before it is cut.
	beamCommitSummaryMax = 200
	// beamCommitTimeLayout formats the time an entry shows, in UTC.
	beamCommitTimeLayout = "2006-01-02 15:04 UTC"
	// beamMergeDangerDraft is the draft's Merge danger section, its two values left for the orch to call.
	// Neither placeholder is a valid value, so a draft left unedited is no valid description.
	beamMergeDangerDraft = summaryparser.MergeDangerHeading + "\n\n" +
		summaryparser.MergeDangerDoorLabel + " " + summaryparser.DoorOneWay + " or " + summaryparser.DoorTwoWay + "\n" +
		summaryparser.MergeDangerRadiusLabel + " one word"
)

// pullRequestSubject matches the subject of a commit a pull request landed, `<title> (#<number>)`.
// It captures the title and the number.
var pullRequestSubject = regexp.MustCompile(`^(.*\S) \(#(\d+)\)$`)

// BeamCommit is one commit on the beam branch's own line of history.
type BeamCommit struct {
	// SHA is the commit's full hex object name.
	SHA string
	// Message is the commit's full message: its subject line, then its body.
	Message string
	// Committed is the commit's committer time, which for a pull request GitHub merged is when it merged.
	Committed time.Time
}

// BeamDraftDeps carries the values a beam's draft description is written from.
// Every field is required.
type BeamDraftDeps struct {
	// Slug names the beam in the way forward of a refusal.
	Slug string
	// DescriptionPath is the absolute path where the draft is written; no file may stand there yet.
	DescriptionPath string
	// Entry reads the title and brief of the beam's board entry.
	Entry func() (title, brief string, err error)
	// Commits lists the commits on the beam branch's first-parent line that its parent branch lacks, oldest first:
	// each landing into the beam, each merge from the parent and each commit made on the beam directly.
	Commits func() ([]BeamCommit, error)
}

// requireBeamDraftDeps returns an error naming the first field of deps that is unset.
func requireBeamDraftDeps(deps BeamDraftDeps) error {
	required := []struct {
		field string
		set   bool
	}{
		{"Slug", deps.Slug != ""},
		{"DescriptionPath", deps.DescriptionPath != ""},
		{"Entry", deps.Entry != nil},
		{"Commits", deps.Commits != nil},
	}
	for _, r := range required {
		if !r.set {
			return fmt.Errorf("landingshed: DraftBeamDescription: %s is empty", r.field)
		}
	}
	return nil
}

// DraftBeamDescription writes a starting point for a beam's change description at deps.DescriptionPath.
// A description that stands there is left as it is, also one written while the draft is made.
// The draft is the entry's title cut to the title length limit as a heading, then its brief.
// The beam's commits follow oldest first under `## Changes`, so that every member pull request can be listed.
// A pull request's merge writes its subject ending in ` (#<number>)`.
// Such a commit is listed by that pull request's number, title and merge time.
// Any other commit, a merge from the parent included, is listed by its object name, subject and commit time.
// Either entry carries the first sentence of the commit's body as its summary, when the body has one.
// Each number and object name is a link in a pull request's body.
// A Merge danger section closes the draft with its door and blast radius left as placeholders to fill in.
// The draft is neither validated nor committed: it is to be edited and then recorded.
func DraftBeamDescription(deps BeamDraftDeps) error {
	if err := requireBeamDraftDeps(deps); err != nil {
		return err
	}
	fail := func(step string, err error) error {
		return fmt.Errorf("landingshed: draft the beam description: %s: %w", step, err)
	}

	title, brief, err := deps.Entry()
	if err != nil {
		return fail("read the board entry", err)
	}
	commits, err := deps.Commits()
	if err != nil {
		return fail("read the beam's commits", err)
	}
	if err := os.MkdirAll(filepath.Dir(deps.DescriptionPath), 0o755); err != nil {
		return fail("create the description directory", err)
	}
	file, err := os.OpenFile(deps.DescriptionPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return fail("create the draft", fmt.Errorf("a description already stands at %s; way forward: edit it and run \"lym beam describe %s\", or delete it to get a fresh draft", deps.DescriptionPath, deps.Slug))
	}
	if err != nil {
		return fail("create the draft", err)
	}
	_, err = file.WriteString(beamDraft(title, brief, commits))
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		// A partial draft would refuse every later one, so a failed write leaves no file.
		return fail("write the draft", errors.Join(err, os.Remove(deps.DescriptionPath)))
	}
	return nil
}

// RecordBeamDescription validates the change description at path and commits it through commit.
// slug names the beam in the way forward of a refusal.
// A line that one of forbidden matches is a finding, and a description with a finding is not committed.
func RecordBeamDescription(slug, path string, forbidden []*regexp.Regexp, commit func() error) error {
	fail := func(step string, err error) error {
		return fmt.Errorf("landingshed: record the beam description: %s: %w", step, err)
	}
	findings, err := summaryparser.ValidateDescription(path, forbidden)
	if err != nil {
		return fail("validate the description", err)
	}
	if len(findings) == 1 && findings[0].Check == summaryparser.CheckMissing {
		return fail("read the description", fmt.Errorf("no description is written at %s; way forward: write it there, or run \"lym beam describe %s --draft\" for a starting point and edit that, then run \"lym beam describe %s\" again", path, slug, slug))
	}
	if len(findings) > 0 {
		parts := make([]string, len(findings))
		for i, finding := range findings {
			parts[i] = finding.Error()
		}
		return fail("validate the description", fmt.Errorf("%s; way forward: fix the description at %s, then run \"lym beam describe %s\" again", strings.Join(parts, "; "), path, slug))
	}
	if err := commit(); err != nil {
		return fail("commit the description", err)
	}
	return nil
}

// ReplaceBeamDescription validates the draft at draftPath,
// writes it over the description at path atomically and commits it through commit.
// slug names the beam in the way forward of a refusal.
// A line that one of forbidden matches is a finding,
// and a draft with a finding leaves the description at path as it stands.
// A failed commit puts back the description that stood at path, or removes the file when none stood.
func ReplaceBeamDescription(slug, draftPath, path string, forbidden []*regexp.Regexp, commit func() error) error {
	fail := func(step string, err error) error {
		return fmt.Errorf("landingshed: replace the beam description: %s: %w", step, err)
	}
	findings, err := summaryparser.ValidateDescription(draftPath, forbidden)
	if err != nil {
		return fail("validate the draft", err)
	}
	if len(findings) > 0 {
		parts := make([]string, len(findings))
		for i, finding := range findings {
			parts[i] = finding.Error()
		}
		return fail("validate the draft", fmt.Errorf("%s; the description at %s stands; way forward: edit it and run \"lym beam describe %s\"", strings.Join(parts, "; "), path, slug))
	}
	draft, err := os.ReadFile(draftPath)
	if err != nil {
		return fail("read the draft", err)
	}
	previous, err := os.ReadFile(path)
	stood := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fail("read the recorded description", err)
	}
	if err := fsx.AtomicWriteBytes(path, draft); err != nil {
		return fail("write the description", err)
	}
	if err := commit(); err != nil {
		var restoreErr error
		if stood {
			restoreErr = fsx.AtomicWriteBytes(path, previous)
		} else {
			restoreErr = os.Remove(path)
		}
		return fail("commit the description", errors.Join(err, restoreErr))
	}
	return nil
}

// RenderBeamChanges renders commits, oldest first, as a markdown list with one entry per commit.
// A pull request's merge writes its subject ending in ` (#<number>)`.
// Such a commit is listed by that pull request's number, title and merge time.
// Any other commit, a merge from the parent included, is listed by its object name, subject and commit time.
// Either entry carries the first sentence of the commit's body on an indented line, when the body has one.
// No commits render as "".
func RenderBeamChanges(commits []BeamCommit) string {
	entries := make([]string, len(commits))
	for i, commit := range commits {
		entries[i] = beamCommitEntry(commit)
	}
	return strings.Join(entries, "\n")
}

// beamDraft renders the draft: the title cut to beamDescriptionTitleMax characters as a heading.
// Then come the brief, the list of commits and the Merge danger placeholders, each set off by a blank line.
func beamDraft(title, brief string, commits []BeamCommit) string {
	title = strings.TrimSpace(title)
	if runes := []rune(title); len(runes) > beamDescriptionTitleMax {
		title = strings.TrimSpace(string(runes[:beamDescriptionTitleMax]))
	}
	var sections []string
	if brief = strings.TrimSpace(brief); brief != "" {
		sections = append(sections, brief)
	}
	if changes := RenderBeamChanges(commits); changes != "" {
		sections = append(sections, beamChangesHeading+"\n\n"+changes)
	}
	sections = append(sections, beamMergeDangerDraft)
	return "# " + title + "\n\n" + strings.Join(sections, "\n\n") + "\n"
}

// beamCommitEntry renders one commit as a list item.
// A pull request's merge renders as `#<number> <title>, merged <time>`.
// Any other commit renders as `<object name> <subject>, committed <time>`.
// The body's summary follows on the next line, indented, when there is one.
func beamCommitEntry(commit BeamCommit) string {
	subject, body, _ := strings.Cut(strings.TrimSpace(commit.Message), "\n")
	subject = strings.TrimSpace(subject)
	when := commit.Committed.UTC().Format(beamCommitTimeLayout)
	var entry string
	if match := pullRequestSubject.FindStringSubmatch(subject); match != nil {
		entry = fmt.Sprintf("- #%s %s, merged %s", match[2], match[1], when)
	} else {
		entry = fmt.Sprintf("- %s %s, committed %s", commit.SHA[:min(len(commit.SHA), beamCommitSHALength)], subject, when)
	}
	if summary := commitSummary(body); summary != "" {
		entry += "\n  " + summary
	}
	return entry
}

// commitSummary returns the first sentence of the body's first paragraph that is not a heading, on one line.
// It cuts the sentence to beamCommitSummaryMax characters with an ellipsis.
// It returns "" when body has no such paragraph.
func commitSummary(body string) string {
	for _, paragraph := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n\n") {
		text := strings.Join(strings.Fields(paragraph), " ")
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		if end := strings.Index(text, ". "); end >= 0 {
			text = text[:end+1]
		}
		if runes := []rune(text); len(runes) > beamCommitSummaryMax {
			text = strings.TrimSpace(string(runes[:beamCommitSummaryMax])) + "…"
		}
		return text
	}
	return ""
}
