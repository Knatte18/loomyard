// intake.go implements importing a GitHub issue onto the board, as a new note or as a fold into an existing entry.
// A failed import writes nothing.

package boardengine

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// InboxIssue is the part of a GitHub issue that intake reads.
type InboxIssue struct {
	Number      int
	Title       string
	Body        string
	URL         string
	Labels      []string
	Open        bool
	PullRequest bool
	// Comments are the issue's comments to carry onto the board, already filtered and ordered oldest first.
	Comments []IssueComment
	// CommentCount is the number of comments the issue held when it was read, those filtered out of Comments included.
	CommentCount int
}

// IssueComment is one comment on a GitHub issue, its author not recorded.
type IssueComment struct {
	Body      string
	CreatedAt time.Time
}

// ImportRequest asks to record Issue on the board, as a new note named Slug or as a fold into the entry named Into.
// Title, Brief and Labels apply to a new note only.
// A nil Labels means "not given".
type ImportRequest struct {
	Issue  InboxIssue
	Slug   string
	Title  string
	Brief  string
	Labels []string
	Into   string
	// Untrusted reports that an account the hub does not trust wrote to Issue.
	// An untrusted Issue needs VettedComments to be imported.
	// It must be judged from the same read that fetched Issue, so the verdict covers the text written.
	Untrusted bool
	// VettedComments is the number of comments Issue held when the operator vetted its text.
	// nil means not vetted.
	// Only the operator's or an orch's session may set it.
	// A count other than Issue's own refuses the import, since the operator then read another thread than the one written.
	VettedComments *int
	// EditedSinceReading names each text of Issue changed at a time the operator may already have read it.
	// Any refuses an import with VettedComments, since the operator may have read another text than the one written.
	EditedSinceReading []string
}

// ErrVettingOutdated is wrapped by the refusal of an import whose issue changed since the operator read it.
var ErrVettingOutdated = errors.New("the vetting is outdated")

// ImportResult reports what an import did.
type ImportResult struct {
	Entry Task
	// Recorded holds the slugs of the entries that already record the issue.
	// The import then wrote nothing, and Entry is zero.
	Recorded []string
	// Dropped holds the issue labels that were not carried over.
	Dropped   []string
	EmptyBody bool
	// LocalPaths lists the paths under a worktree's never-tracked directory that the issue body and comments name.
	// Those files are deleted with their worktree, so the entry holds only what the issue quotes or attaches of them.
	LocalPaths []string
	// RenderWarning is set when the import is saved but writing the board files failed.
	// It names the cause and `lym board rerender`.
	RenderWarning string
	// issue is the number of the issue the import wrote.
	issue int
}

// RecordingEntries returns the slugs of the entries whose issues list number, in board order.
func (s *Store) RecordingEntries(number int) []string {
	var slugs []string
	for _, t := range s.tasks {
		if slices.Contains(t.Issues, number) {
			slugs = append(slugs, t.Slug)
		}
	}
	return slugs
}

// RecordedIssues maps every recorded issue number to the slugs of its recording entries.
func (s *Store) RecordedIssues() map[int][]string {
	recorded := map[int][]string{}
	for _, t := range s.tasks {
		for _, n := range t.Issues {
			recorded[n] = append(recorded[n], t.Slug)
		}
	}
	return recorded
}

// RecordedIssues reads every recorded issue number and its recording entries' slugs, persisting nothing.
func (b *Board) RecordedIssues() (map[int][]string, error) {
	store, err := b.loadStore()
	if err != nil {
		return nil, err
	}
	return store.RecordedIssues(), nil
}

// ImportIssue records req.Issue on the board and is safe for concurrent use.
// An issue an entry already records changes nothing and returns the slugs of the entries that record it.
func (b *Board) ImportIssue(req ImportRequest) (ImportResult, error) {
	if req.VettedComments != nil && !isOperatorOrOrchSession(b.strandName) {
		return ImportResult{}, fmt.Errorf("the session %s cannot vet issue #%d: only the operator vets an issue, and only the operator's or an orch's session says so; "+
			"way forward: leave the issue open and report it `waiting`", b.strandName, req.Issue.Number)
	}
	result, renderWarning, err := b.boardCriticalSection(func(store *Store) (any, error) {
		res, err := store.importIssue(req)
		if err != nil {
			return nil, err
		}
		if len(res.Recorded) > 0 {
			return noWrite{result: res}, nil
		}
		return res, nil
	}, nil)
	if err != nil {
		return ImportResult{}, err
	}
	imported := result.(ImportResult)
	imported.RenderWarning = renderWarning
	return imported, nil
}

// WaitsForVetting returns the error refusing an import or close of issue number, since an untrusted account wrote to it and the operator has not vetted it.
func WaitsForVetting(number int) error {
	return fmt.Errorf("issue #%d holds text from an account that is neither the hub's own GitHub account nor one %s lists, "+
		"so it stays open and off the board until the operator vets it; "+
		"way forward: leave it open and report it `waiting`; a reading from before it was first named as waiting does not count, "+
		"so the operator reads the issue as it now stands, and once the operator has vetted it, "+
		"the operator or an orch runs `lym board intake import` with \"vetted_comments\" set to the number of comments the operator read", number, intakeTrustedLoginsName())
}

// vettingChanges describes how issue differs from what the operator vetted, or returns nil when the vetting holds.
// vetted is the number of comments the operator read, and edited names the texts changed since.
func vettingChanges(issue InboxIssue, vetted int, edited []string) []string {
	var changes []string
	if issue.CommentCount != vetted {
		change := "some were deleted since the vetting"
		if added := issue.CommentCount - vetted; added > 0 {
			change = fmt.Sprintf("at least the newest %d came after the vetting", added)
		}
		changes = append(changes, fmt.Sprintf("it holds %d comments and the operator vetted it with %d, so %s", issue.CommentCount, vetted, change))
	}
	if len(edited) > 0 {
		changes = append(changes, "changed since the operator can have read it: "+strings.Join(edited, ", "))
	}
	return changes
}

// vettingOutdated returns the error refusing an import of issue number.
// changes says how the issue differs from what the operator vetted.
func vettingOutdated(number int, changes []string) error {
	return fmt.Errorf("%w for issue #%d, and nothing is written: %s; "+
		"way forward: the operator reads the issue again, and once the operator has vetted it as it now stands, "+
		"the operator or an orch runs the import again with \"vetted_comments\" set to the number of comments the operator then read",
		ErrVettingOutdated, number, strings.Join(changes, "; "))
}

// importIssue applies req to the store and returns the import's result.
func (s *Store) importIssue(req ImportRequest) (ImportResult, error) {
	issue := req.Issue
	if issue.PullRequest {
		return ImportResult{}, fmt.Errorf("#%d is a pull request, and only an issue can be imported: pick an issue number", issue.Number)
	}
	if recorded := s.RecordingEntries(issue.Number); len(recorded) > 0 {
		return ImportResult{Recorded: recorded}, nil
	}
	if !issue.Open {
		return ImportResult{}, fmt.Errorf("issue #%d is closed and no entry records it: reopen it on GitHub to import it, or leave it closed", issue.Number)
	}
	if req.Untrusted && req.VettedComments == nil {
		return ImportResult{}, WaitsForVetting(issue.Number)
	}
	if req.VettedComments != nil {
		if changes := vettingChanges(issue, *req.VettedComments, req.EditedSinceReading); len(changes) > 0 {
			return ImportResult{}, vettingOutdated(issue.Number, changes)
		}
	}

	var res ImportResult
	var err error
	if req.Into != "" {
		if req.Title != "" || req.Brief != "" || req.Labels != nil {
			return ImportResult{}, fmt.Errorf("into folds issue #%d into an existing entry and takes no title, brief or labels: drop them, or import as a new note with slug", issue.Number)
		}
		if req.Slug != "" {
			return ImportResult{}, fmt.Errorf("slug and into both given for issue #%d: pass slug to import as a new note, or into to fold into an existing entry", issue.Number)
		}
		res, err = s.foldIssue(issue, req.Into)
	} else {
		if req.Slug == "" {
			return ImportResult{}, fmt.Errorf("neither slug nor into given for issue #%d: pass slug to import as a new note, or into to fold into an existing entry", issue.Number)
		}
		res, err = s.importNote(req)
	}
	if err != nil {
		return ImportResult{}, err
	}
	res.EmptyBody = issueBodyEmpty(issue)
	res.LocalPaths = localPathsNamed(issue)
	res.issue = issue.Number
	return res, nil
}

// pathStopChars are the characters that end a path mentioned in markdown text, as a regexp character-class body.
const pathStopChars = "\\s`'\"()\\[\\]<>|={}"

// pathLeadChars are the characters that may precede a path: the stop characters and the emphasis and key-value markers.
// They may also occur inside a path, so they end no path.
const pathLeadChars = pathStopChars + "*_:"

// localPathPattern matches a path that starts with, or has as a component, a worktree's never-tracked directory.
// A path separates its components with a slash or a backslash.
// Its first group is the path.
var localPathPattern = regexp.MustCompile(`(?:^|[` + pathLeadChars + `])((?:[^` + pathStopChars + `]*[/\\])?` +
	regexp.QuoteMeta(lymdirs.DotLymDirName) + `[/\\][^` + pathStopChars + `]*)`)

// issueBodyEmpty reports whether the issue body holds nothing but white space.
func issueBodyEmpty(issue InboxIssue) bool {
	return strings.TrimSpace(issue.Body) == ""
}

// localPathsNamed returns the distinct local paths that the issue body and comments name.
// A local path lies under a worktree's never-tracked directory.
// They come in first-mention order, each without trailing sentence punctuation or emphasis markers.
func localPathsNamed(issue InboxIssue) []string {
	texts := []string{issue.Body}
	for _, comment := range issue.Comments {
		texts = append(texts, comment.Body)
	}
	var paths []string
	for _, text := range texts {
		for _, match := range localPathPattern.FindAllStringSubmatch(text, -1) {
			path := strings.TrimRight(match[1], ".,;:!?*_")
			if !slices.Contains(paths, path) {
				paths = append(paths, path)
			}
		}
	}
	return paths
}

// vocabulary returns the store's vocabulary, the zero value when it has none.
func (s *Store) vocabulary() Vocabulary {
	if s.vocab == nil {
		return Vocabulary{}
	}
	return *s.vocab
}

// issueContent is the link-back line followed by the issue body, then one section per comment, in order.
// An import note follows the link-back line when the body is blank, naming the title the body leaves as the only content.
// Another follows when the issue names paths under a worktree's never-tracked directory,
// so a reader knows those files may be gone and the board holds only what the issue quotes.
// Each comment section is a commentHeading-prefixed heading naming the comment's UTC creation date;
// the comment body follows verbatim.
func issueContent(issue InboxIssue, commentHeading string) string {
	content := fmt.Sprintf("Imported from [issue #%d](%s).", issue.Number, issue.URL)
	if issueBodyEmpty(issue) {
		content += fmt.Sprintf("\n\nImport note: the issue body was empty; the title \"%s\" and any comments below are all the issue carried.", issue.Title)
	}
	if paths := localPathsNamed(issue); len(paths) > 0 {
		content += fmt.Sprintf("\n\nImport note: the issue names files under `%s/`, which is deleted with its worktree,"+
			" so only what the issue quotes of them reached the board: `%s`.", lymdirs.DotLymDirName, strings.Join(paths, "`, `"))
	}
	if !issueBodyEmpty(issue) {
		content += "\n\n" + issue.Body
	}
	for _, comment := range issue.Comments {
		content += fmt.Sprintf("\n\n%sIssue comment, %s\n\n%s", commentHeading, comment.CreatedAt.UTC().Format(time.DateOnly), comment.Body)
	}
	return content
}

// importNote writes a new note recording the issue.
func (s *Store) importNote(req ImportRequest) (ImportResult, error) {
	issue := req.Issue
	if _, taken := s.slugIndex()[req.Slug]; taken {
		return ImportResult{}, fmt.Errorf("entry %q already exists: pick another slug, or fold the issue into it with into", req.Slug)
	}

	vocab := s.vocabulary()
	labels := req.Labels
	var dropped []string
	if labels == nil {
		labels = []string{}
		for _, label := range issue.Labels {
			switch {
			// An import sets no recur, which a chore needs.
			case !vocab.Known(label), label == ChoreType:
				dropped = append(dropped, label)
			case !slices.Contains(labels, label):
				labels = append(labels, label)
			}
		}
		var typeLabels []string
		for _, label := range labels {
			if vocab.IsType(label) {
				typeLabels = append(typeLabels, label)
			}
		}
		switch {
		case len(typeLabels) > 1:
			return ImportResult{}, fmt.Errorf("issue #%d carries more than one type label (%s), and a note takes exactly one: pass labels naming the one to use", issue.Number, strings.Join(typeLabels, ", "))
		case len(typeLabels) == 0:
			offered := slices.DeleteFunc(slices.Clone(vocab.Types), func(label string) bool { return label == ChoreType })
			return ImportResult{}, fmt.Errorf("issue #%d carries no type label an import takes (%s): pass labels with one type label of %s in board.yaml", issue.Number, strings.Join(offered, ", "), typesName())
		}
	}

	title := req.Title
	if title == "" {
		title = issue.Title
	}
	entry, err := s.UpsertTask(map[string]any{
		"slug":   req.Slug,
		"title":  title,
		"brief":  req.Brief,
		"body":   issueContent(issue, "## "),
		"kind":   KindNote,
		"labels": labels,
		"issues": []int{issue.Number},
	})
	if err != nil {
		return ImportResult{}, err
	}
	return ImportResult{Entry: entry, Dropped: dropped}, nil
}

// foldIssue appends the issue to the entry named into.
// The issue gets its own section in the entry's body.
// Its number is added to the entry's issues.
// Labels the entry can take are added to its labels.
func (s *Store) foldIssue(issue InboxIssue, into string) (ImportResult, error) {
	target, found := s.GetTask(into)
	if !found {
		return ImportResult{}, fmt.Errorf("no entry %q to fold issue #%d into: pick an existing slug, or import as a new note with slug", into, issue.Number)
	}

	vocab := s.vocabulary()
	labels := slices.Clone(target.Labels)
	var dropped []string
	for _, label := range issue.Labels {
		switch {
		case slices.Contains(target.Labels, label), slices.Contains(labels, label):
		case !vocab.Known(label), label == ChoreType, target.Kind == KindNote && vocab.IsType(label):
			dropped = append(dropped, label)
		default:
			labels = append(labels, label)
		}
	}

	body := fmt.Sprintf("## From issue #%d\n\n%s", issue.Number, issueContent(issue, "### "))
	if target.Body != "" {
		body = target.Body + "\n\n" + body
	}
	entry, err := s.UpsertTask(map[string]any{
		"slug":   target.Slug,
		"body":   body,
		"labels": labels,
		"issues": append(slices.Clone(target.Issues), issue.Number),
	})
	if err != nil {
		return ImportResult{}, err
	}
	return ImportResult{Entry: entry, Dropped: dropped}, nil
}
