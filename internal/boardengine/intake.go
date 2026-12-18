// intake.go — the board side of GitHub intake: importing a GitHub issue as a note or folding it into an entry.
//
// boardengine imports nothing GitHub-specific;
// the caller converts a fetched issue into InboxIssue and makes every network call outside the board lock.
// Every refusal happens before the save, so a refused import writes nothing.

package boardengine

import (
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
// Title, Brief and Labels apply to a new note only; a nil Labels means "not given".
type ImportRequest struct {
	Issue  InboxIssue
	Slug   string
	Title  string
	Brief  string
	Labels []string
	Into   string
	// Untrusted reports that an account the hub does not trust wrote to Issue.
	// It refuses the import unless VettedComments is set.
	// The caller judges it from the same read that fetched Issue, so the verdict always covers the text written.
	Untrusted bool
	// VettedComments is the number of comments Issue held when the operator vetted its text; nil means not vetted.
	// Only the operator's or an orch's session may set it.
	// A count other than Issue's own refuses the import, since the operator then read another thread than the one written.
	VettedComments *int
}

// ImportResult reports what an import did.
// Recorded is non-empty when the issue was already recorded and the import was a no-op;
// then it holds the recording entries' slugs.
// Dropped holds the issue labels that were not carried over.
// EmptyBody reports that the issue body was blank, so the entry holds only the title and the comments.
// LocalPaths lists the paths under a worktree's never-tracked directory that the issue body and comments name.
// Those files are deleted with their worktree, so the entry holds only what the issue quotes or attaches of them.
type ImportResult struct {
	Entry      Task
	Recorded   []string
	Dropped    []string
	EmptyBody  bool
	LocalPaths []string
	// RenderWarning is set when the import is saved but writing the board files failed;
	// it names the cause and `lym board rerender`.
	RenderWarning string
	// issue is the number of the issue the import wrote, which the write section judges an intake strand's import by.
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

// ImportIssue records req.Issue on the board under the write lock.
// An issue that an entry already records is a no-op that returns the recording slugs.
// An untrusted issue is refused unless the operator vetted it with the comments it holds now.
// A vetting from a session that may not state one is refused too.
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

// WaitsForVetting returns the refusal of an import or close of the issue numbered number.
// An account the hub does not trust wrote to that issue, and the operator has not vetted it.
func WaitsForVetting(number int) error {
	return fmt.Errorf("issue #%d holds text from an account that is neither the hub's own GitHub account nor one %s lists, "+
		"so it stays open and off the board until the operator vets it; "+
		"way forward: leave it open and report it `waiting`, and once the operator has vetted it, "+
		"the operator or an orch runs `lym board intake import` with \"vetted_comments\" set to the number of comments the operator read", number, intakeTrustedLoginsName())
}

// vettingOutdated returns the refusal of an import of issue, which the operator vetted when it held vetted comments.
// The issue now holds another number of them, so the operator has not read it as it stands.
func vettingOutdated(issue InboxIssue, vetted int) error {
	change, reread := "some were deleted since the vetting", "the issue again"
	if added := issue.CommentCount - vetted; added > 0 {
		change, reread = fmt.Sprintf("at least the newest %d came after the vetting", added), "the new comments"
	}
	return fmt.Errorf("issue #%d holds %d comments and the operator vetted it with %d, so %s and nothing is written; "+
		"way forward: the operator reads %s, and once the operator has vetted the issue as it now stands, "+
		"the operator or an orch runs the import again with \"vetted_comments\" set to the number of comments the operator then read",
		issue.Number, issue.CommentCount, vetted, change, reread)
}

// importIssue applies req to the store and checks it in a fixed order.
// A pull request is refused first; an already recorded issue is a no-op;
// a closed issue is refused, then an untrusted one that is not vetted, then one vetted with another number of comments;
// the into and slug choice is checked last.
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
	if req.VettedComments != nil && *req.VettedComments != issue.CommentCount {
		return ImportResult{}, vettingOutdated(issue, *req.VettedComments)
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
			case !vocab.Known(label):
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
			return ImportResult{}, fmt.Errorf("issue #%d carries no type label the board knows (%s): pass labels with one type label of %s in board.yaml", issue.Number, strings.Join(vocab.Types, ", "), typesName())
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

// foldIssue appends the issue to the entry named into:
// a section in its body, the issue number, and the issue labels the entry can take.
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
		case !vocab.Known(label), target.Kind == KindNote && vocab.IsType(label):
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
