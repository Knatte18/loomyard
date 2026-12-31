// intake.go holds the `lym board intake` verbs, list, import, close and start, over the hub's own repository.
// They do the mechanics of intake and never triage: the caller decides what each issue becomes.
// No write waits on GitHub under the board lock.

package boardcli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/hubissues"
	"github.com/Knatte18/loomyard/internal/intakeagent"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/spf13/cobra"
)

// intakeImportPayload is the payload of `intake import`.
var intakeImportPayload = payloadKeys{
	required:  []string{"issue"},
	optional:  []string{"title", "brief", "labels", "vetted_comments", "reread_since"},
	exclusive: [][]string{{"slug", "into"}},
}

// intakeClosePayload is the payload of `intake close`.
var intakeClosePayload = payloadKeys{required: []string{"issue", "reason"}, optional: []string{"completed"}}

// intakeCommand builds the `intake` command group. It writes to the board that board returns,
// and it opens the hub's GitHub repository through hubRepo each time a verb runs.
// geometry places the intake agent's files under the prime, resolved only when a verb needs them.
func intakeCommand(board func() *boardengine.Board, hubRepo func() (*hubissues.Repo, error), geometry func() (intakeGeometry, error)) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "intake",
		Short: "bring the hub repository's GitHub issues onto the board",
		Long: `intake moves issues from the hub's own GitHub repository onto the board: the repository its
recorded binding names, else its origin remote. It does the mechanics and never
triages: list shows the open issues no entry records yet, import records one as a note or folds it
into an entry and closes it with a pointer, and close closes noise with a stated reason.
start starts the intake agent, which triages every open issue in its own window.`,
		RunE: clihelp.GroupRunE,
	}

	// Only an intake strand's verbs need the record's path, so for any other session caller resolves no geometry.
	caller := func() (intakeCaller, error) {
		strand := intakeCaller{strandName: strandNameFromEnv()}
		if !strand.isIntakeStrand() {
			return strand, nil
		}
		places, err := geometry()
		if err != nil {
			return intakeCaller{}, err
		}
		strand.recordPath, strand.waitingPath = places.recordPath, places.waitingPath
		return strand, nil
	}

	var listFull bool
	listCmd := &cobra.Command{
		Use:         "list",
		Short:       "list the hub repository's open issues no board entry records, to triage them",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to find the hub issues still to be triaged.
Pull requests are excluded. Takes no payload.

Prints {"issues":[...]} with the number and title of each issue.
With --full, each issue also carries body, labels, url, comments and created_at.
Its comments are each comment's body and created_at, oldest first and without lym's own import pointers:
the comments import carries into the entry's body.
The filtering is the same in both modes.
From the intake agent's strand it lists only the issues of the strand's listing,
and only once the read's trust verdicts are written into the intake record.
There an issue written to by an account that is neither the hub's own GitHub account nor one
` + boardKeyName(boardengine.IntakeTrustedLoginsKey) + ` lists prints no text:
its number stands in "waiting", since it waits for the operator's vetting.

Examples:
  lym board intake list
  lym board intake list --full`,
		Args: cobra.NoArgs,
		RunE: clihelp.WrapRun(func(out io.Writer, args []string) int {
			session, err := caller()
			if err != nil {
				return outputError(out, err.Error())
			}
			repo, err := hubRepo()
			if err != nil {
				return outputError(out, err.Error())
			}
			return intakeList(out, board(), repo, listFull, session)
		}),
	}
	listCmd.Flags().BoolVar(&listFull, "full", false, "print body, labels, url, the comments and created_at too")

	importCmd := &cobra.Command{
		Use:         "import {issue, slug|into, title?, brief?, labels?, vetted_comments?, reread_since?}",
		Short:       "import a hub repository issue as a note or fold it into an entry, then close it",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to get what a hub issue asks for onto the board, where it can be worked on.
The issue is commented on and closed as completed.

Fields:
  "issue"  integer — issue number (required)
  "slug"   string  — import as a new note with this slug (` + agentname.SlugGrammar + `)
  "title"  string  — note title; defaults to the issue title (with slug only)
  "brief"  string  — note brief (with slug only)
  "labels" array   — note labels replacing the carried-over ones (with slug only)
  "into"   string  — fold the issue into this existing entry instead
  "vetted_comments" integer — number of comments the operator read, 0 for none
  "reread_since"    string  — the time a refusal for an edit printed

A new note carries the issue's configured labels and needs exactly one type label. A fold appends the
issue to the entry's body and issues list. Either way the body carries the issue's comments, oldest first.
An issue already recorded only prints the recording entries, leaving GitHub untouched.
A success prints slug, issue, labels and dropped.
The board is written before GitHub; when the comment or close then fails,
the error carries the printout and the "close" payload to run.
An issue or comment by an account neither the hub's own nor in ` + boardKeyName(boardengine.IntakeTrustedLoginsKey) + ` is refused until the
operator vets it: then "vetted_comments" imports it. Only the operator, or an orch on their word, passes it.
Another number of comments, or an edit since the issue was named as waiting, refuses it.
After a refusal for an edit, an agent's session passes "reread_since", and only once the operator has read
the issue again.
From the intake agent's strand only an issue of the strand's listing is imported, into a note.

Examples:
  lym board intake import '{"issue":12,"slug":"retry-backoff"}'
  lym board intake import '{"issue":13,"into":"retry-backoff"}'
  lym board intake import '{"issue":16,"slug":"outside-report","vetted_comments":2}'` + slugLimitNote(),
		RunE: clihelp.WrapRun(func(out io.Writer, args []string) int {
			if len(args) == 0 {
				return outputError(out, "json payload required")
			}
			session, err := caller()
			if err != nil {
				return outputError(out, err.Error())
			}
			repo, err := hubRepo()
			if err != nil {
				return outputError(out, err.Error())
			}
			places, err := geometry()
			if err != nil {
				return outputError(out, err.Error())
			}
			session.waitingPath = places.waitingPath
			return intakeImport(out, board(), repo, args[0], session)
		}),
	}

	closeCmd := &cobra.Command{
		Use:         "close {issue, reason, completed?}",
		Short:       "close a hub repository issue that is noise or already fixed, with a stated reason",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to clear away an issue that asks for no work, such as noise or one already fixed.
It writes nothing to the board and never edits the issue's content. A pull request and an
already closed issue are refused. It also closes an issue left open by a failed import close.
From the intake agent's strand only a listed issue is closed,
and none that waits for the operator's vetting.

Fields:
  "issue"     integer — issue number (required)
  "reason"    string  — the comment posted before closing (required, non-empty)
  "completed" bool    — close as completed instead of not planned (optional)

An issue already fixed is closed as completed, its reason naming the fixing commit.

Examples:
  lym board intake close '{"issue":14,"reason":"Duplicate of #12."}'
  lym board intake close '{"issue":15,"reason":"Already fixed by 6fa7f1740 on main: it guards the nil fabric.","completed":true}'`,
		RunE: clihelp.WrapRun(func(out io.Writer, args []string) int {
			if len(args) == 0 {
				return outputError(out, "json payload required")
			}
			session, err := caller()
			if err != nil {
				return outputError(out, err.Error())
			}
			repo, err := hubRepo()
			if err != nil {
				return outputError(out, err.Error())
			}
			return intakeClose(out, board(), repo, args[0], session)
		}),
	}

	startCmd := &cobra.Command{
		Use:         "start {leave_out?, named_waiting?}",
		Short:       "start the intake agent over every open issue of the hub repository",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator, clihelp.SharedTraceAnnotation: clihelp.SharedTracePerCommand},
		Long: `Can be used to have the hub's open issues triaged by an agent while the caller does other work.
The agent runs in its own window over the open issues no entry records.

Optional payload fields:
  "leave_out" array     — issue numbers left out while they stand open, such as those an earlier agent reported failed
  "named_waiting" array — issue numbers already named as waiting for vetting, left out while they read untrusted

The agent takes each issue to a new note, a fold into a note, a close as noise or a close as already fixed,
writes its report under the prime's ` + lymdirs.DotLymDirName + `/` + lymdirs.BeamDirName + `/` + lymdirs.IntakeReportDirName + `/ directory, its last line done,
and sends no message. The board refuses every write of the strand those outcomes do not need.
An issue written to by an account that is neither the hub's own GitHub account nor one
` + boardKeyName(boardengine.IntakeTrustedLoginsKey) + ` lists is left open, kept off the board
and reported as waiting for the operator's vetting.
Refused while an intake agent is live, and on any machine but the one that owns the prime.

Prints {"strand":...,"report":...,"issues":[...],"waiting":[...],"waiting_summary":...,"left_out":[...]},
"waiting" naming the issues that wait for vetting, "waiting_summary" them by count and first numbers,
and "left_out" each left-out issue the listing shows open, as {"number","untrusted"}.
With no issue to take in it prints {"issues":[],"waiting":[...],"waiting_summary":...,"left_out":[...]} and starts nothing.
With more than ` + strconv.Itoa(intakeagent.FloodThreshold) + ` untrusted open issues, left-out ones included, it starts nothing,
trusted issues included, and prints "flood":true with only the first ` + strconv.Itoa(intakeagent.WaitingNamedFirst) + ` of them under "waiting".

Examples:
  lym board intake start
  lym board intake start '{"leave_out":[4],"named_waiting":[7]}'`,
		Args: cobra.MaximumNArgs(1),
		RunE: clihelp.WrapRun(func(out io.Writer, args []string) int {
			leave, err := readIntakeLeaveOut(args)
			if err != nil {
				return outputError(out, err.Error())
			}
			places, err := geometry()
			if err != nil {
				return outputError(out, err.Error())
			}
			repo, err := hubRepo()
			if err != nil {
				return outputError(out, err.Error())
			}
			return intakeStart(out, board(), repo, places, leave)
		}),
	}

	cmd.AddCommand(listCmd, importCmd, closeCmd, startCmd)
	return cmd
}

// importPointerFormat is the comment lym posts on an issue after importing it, with the entry slug in backticks.
const importPointerFormat = "Imported into the board as `%s`."

// importPointerPattern matches a whole comment body that is an import pointer for any slug.
var importPointerPattern = regexp.MustCompile(`^` + strings.Replace(regexp.QuoteMeta(importPointerFormat), "%s", "[^`]*", 1) + `$`)

// importPointer builds the comment lym posts on an issue after importing it as the entry named slug.
func importPointer(slug string) string {
	return fmt.Sprintf(importPointerFormat, slug)
}

// isImportPointer reports whether the whole of body, trimmed, is an import pointer for some slug.
// A comment that quotes the pointer sentence inside other text is not one.
func isImportPointer(body string) bool {
	return importPointerPattern.MatchString(strings.TrimSpace(body))
}

// intakeIssueSummary is the view of an issue that list prints by default.
type intakeIssueSummary struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
}

// intakeIssueView is the view of an issue that list --full prints.
type intakeIssueView struct {
	Number    int                 `json:"number"`
	Title     string              `json:"title"`
	Body      string              `json:"body"`
	Labels    []string            `json:"labels"`
	URL       string              `json:"url"`
	Comments  []intakeCommentView `json:"comments"`
	CreatedAt time.Time           `json:"created_at"`
}

// intakeCommentView is one comment of an issue as list --full prints it.
type intakeCommentView struct {
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
}

// intakeList prints the open issues of repo that no board entry records, as number and title unless full is set.
// With full set it also prints each issue's comments.
// For an intake strand it prints only the issues of the strand's listing, once their verdicts are in the intake record.
// It then names the issues that wait for the operator's vetting by number alone.
func intakeList(out io.Writer, b *boardengine.Board, repo *hubissues.Repo, full bool, caller intakeCaller) int {
	recorded, err := b.RecordedIssues()
	if err != nil {
		return outputError(out, err.Error())
	}
	fields := map[string]any{}
	var reads []hubissues.IssueRead
	if caller.isIntakeStrand() {
		var waiting []int
		reads, waiting, err = strandListing(repo, caller, recorded)
		fields["waiting"] = waiting
	} else {
		reads, err = unrecordedOpenIssues(repo, recorded, full)
	}
	if err != nil {
		return outputError(out, err.Error())
	}
	summaries := []intakeIssueSummary{}
	views := []intakeIssueView{}
	for _, read := range reads {
		issue := read.Issue
		if !full {
			summaries = append(summaries, intakeIssueSummary{Number: issue.Number, Title: issue.Title})
			continue
		}
		comments := []intakeCommentView{}
		for _, comment := range carriedComments(read.Comments) {
			comments = append(comments, intakeCommentView{Body: comment.Body, CreatedAt: comment.CreatedAt})
		}
		views = append(views, intakeIssueView{
			Number:    issue.Number,
			Title:     issue.Title,
			Body:      issue.Body,
			Labels:    issue.Labels,
			URL:       issue.URL,
			Comments:  comments,
			CreatedAt: issue.CreatedAt,
		})
	}
	fields["issues"] = views
	if !full {
		fields["issues"] = summaries
	}
	return output.Ok(out, fields)
}

// unrecordedOpenIssues reads the open issues of repo that no entry in recorded records.
// With withComments set, each issue comes with its comments.
func unrecordedOpenIssues(repo *hubissues.Repo, recorded map[int][]string, withComments bool) ([]hubissues.IssueRead, error) {
	issues, err := repo.ListOpenIssues()
	if err != nil {
		return nil, err
	}
	var reads []hubissues.IssueRead
	for _, issue := range issues {
		if _, done := recorded[issue.Number]; done {
			continue
		}
		read := hubissues.IssueRead{Issue: issue}
		if withComments && issue.Comments > 0 {
			if read.Comments, err = repo.ListIssueComments(issue.Number); err != nil {
				return nil, fmt.Errorf("issue #%d: %v", issue.Number, err)
			}
		}
		reads = append(reads, read)
	}
	return reads, nil
}

// strandListing reads the open issues of the intake strand's listing that no entry in recorded records.
// Each issue comes with its comments.
// An issue this read or an earlier one saw untrusted is returned in waiting, as its number alone,
// so the strand never sees an outsider's text.
// It writes the read's trust verdicts into the intake record before it returns any issue,
// so the strand never sees text whose verdict the record lacks.
func strandListing(repo *hubissues.Repo, caller intakeCaller, recorded map[int][]string) (reads []hubissues.IssueRead, waiting []int, err error) {
	record, err := caller.record()
	if err != nil {
		return nil, nil, err
	}
	open, err := repo.ReadOpenIssues()
	if err != nil {
		return nil, nil, err
	}
	reads, waiting, verdicts := splitStrandListing(open, record.Listed, recorded, record.Untrusted())
	var readAt time.Time
	if len(open) > 0 {
		readAt = open[0].ReadAt
	}
	if err := caller.recordVerdicts(verdicts, readAt); err != nil {
		return nil, nil, err
	}
	return reads, waiting, nil
}

// splitStrandListing sorts the open issues into those an intake strand reads and those that wait for vetting.
// An issue listed does not hold is skipped, and each listed one gets its untrusted verdict in verdicts.
// A listed issue recorded holds is then skipped.
// One read as untrusted, or in seenUntrusted, is named by number in waiting, which is empty rather than nil;
// the rest are returned in reads, in the order of open.
func splitStrandListing(open []hubissues.IssueRead, listed func(number int) bool, recorded map[int][]string, seenUntrusted map[int]bool) (reads []hubissues.IssueRead, waiting []int, verdicts map[int]bool) {
	verdicts = map[int]bool{}
	waiting = []int{}
	for _, read := range open {
		number := read.Issue.Number
		if !listed(number) {
			continue
		}
		verdicts[number] = read.Untrusted
		if _, done := recorded[number]; done {
			continue
		}
		if read.Untrusted || seenUntrusted[number] {
			waiting = append(waiting, number)
			continue
		}
		reads = append(reads, read)
	}
	return reads, waiting, verdicts
}

// decodeIntakePayload decodes payload, a JSON object holding only keys that keys declares, into a map.
func decodeIntakePayload(payload string, keys payloadKeys) (map[string]json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(payload), &fields); err != nil {
		return nil, fmt.Errorf("invalid json: %v", err)
	}
	if err := refuseUnknownKey(keys, fields); err != nil {
		return nil, err
	}
	return fields, nil
}

// decodeIntakeField decodes the value of key into target; an absent key leaves target untouched.
func decodeIntakeField(fields map[string]json.RawMessage, key string, target any) error {
	raw, ok := fields[key]
	if !ok {
		return nil
	}
	if err := json.Unmarshal(raw, target); err != nil {
		return fmt.Errorf("invalid %q: %v", key, err)
	}
	return nil
}

// decodeIssueNumber reads the required positive "issue" number.
func decodeIssueNumber(fields map[string]json.RawMessage) (int, error) {
	var number int
	if err := decodeIntakeField(fields, "issue", &number); err != nil {
		return 0, err
	}
	if number <= 0 {
		return 0, fmt.Errorf(`missing required field: issue, the number of an issue of the hub's repository (a positive integer)`)
	}
	return number, nil
}

// carriedComments returns comments, in order, without the import pointers among them.
// Lym posted those pointers, so they carry nothing.
func carriedComments(comments []hubissues.IssueComment) []hubissues.IssueComment {
	var carried []hubissues.IssueComment
	for _, comment := range comments {
		if !isImportPointer(comment.Body) {
			carried = append(carried, comment)
		}
	}
	return carried
}

// inboxIssue converts a fetched issue and its comments, oldest first, to the boardengine view of it.
// Import pointers are dropped from the comments and still counted.
func inboxIssue(issue hubissues.Issue, comments []hubissues.IssueComment) boardengine.InboxIssue {
	var carried []boardengine.IssueComment
	for _, comment := range carriedComments(comments) {
		carried = append(carried, boardengine.IssueComment{Body: comment.Body, CreatedAt: comment.CreatedAt})
	}
	return boardengine.InboxIssue{
		Comments:     carried,
		CommentCount: len(comments),
		Number:       issue.Number,
		Title:        issue.Title,
		Body:         issue.Body,
		URL:          issue.URL,
		Labels:       issue.Labels,
		Open:         issue.State == "open",
		PullRequest:  issue.PullRequest,
	}
}

// importStep is what an import does once the board has answered it.
type importStep int

const (
	// importAnswersRecorded answers with the entries that already record the issue and touches no GitHub.
	importAnswersRecorded importStep = iota
	// importClosesIssue comments on the issue and closes it.
	importClosesIssue
)

// importNextStep picks the step of an import.
// recorded is how many board entries record the issue.
func importNextStep(recorded int) importStep {
	if recorded > 0 {
		return importAnswersRecorded
	}
	return importClosesIssue
}

// closeRefusal words why the issue numbered number cannot be closed as issue reads, or returns "" when it can.
func closeRefusal(number int, issue hubissues.Issue) string {
	if issue.PullRequest {
		return fmt.Sprintf("#%d is a pull request, and only an issue can be closed here: pick an issue number", number)
	}
	if issue.State != "open" {
		return fmt.Sprintf("issue #%d is already closed (state %q, reason %q): nothing to close", number, issue.State, issue.StateReason)
	}
	return ""
}

// intakeImport records the issue of repo named by payload on the board, then comments on it and closes it as completed.
// An issue an entry already records is only answered with the recording entries, and GitHub is left untouched.
// For an issue an outsider wrote to, the payload must carry the number of comments the operator vetted.
// A number the payload carries must be the issue's number of comments as freshly read.
// No text of a vetted issue may have been edited since the operator can have read it.
// After an import refused for an edit, the operator's own import counts edits from that refusal,
// and another session's does so only when its payload's reread_since gives the refusal's time.
// For an intake strand the issue must be in its listing,
// and its trust verdict is written into the intake record before the board is written.
func intakeImport(out io.Writer, b *boardengine.Board, repo *hubissues.Repo, payload string, caller intakeCaller) int {
	fields, err := decodeIntakePayload(payload, intakeImportPayload)
	if err != nil {
		return outputError(out, err.Error())
	}
	number, err := decodeIssueNumber(fields)
	if err != nil {
		return outputError(out, err.Error())
	}
	req := boardengine.ImportRequest{}
	var rereadSince, latestEdit time.Time
	for key, target := range map[string]any{
		"slug": &req.Slug, "title": &req.Title, "brief": &req.Brief, "labels": &req.Labels, "into": &req.Into,
		"vetted_comments": &req.VettedComments, "reread_since": &rereadSince,
	} {
		if err := decodeIntakeField(fields, key, target); err != nil {
			return outputError(out, err.Error())
		}
	}
	if caller.isIntakeStrand() {
		if err := caller.checkListed(number); err != nil {
			return outputError(out, err.Error())
		}
	}

	read, err := repo.ReadIssue(number)
	if err != nil {
		return outputError(out, fmt.Sprintf("issue #%d was not read, so nothing is written: %v; way forward: retry the import", number, err))
	}
	switch {
	case caller.isIntakeStrand():
		err = caller.recordVerdicts(map[int]bool{number: read.Untrusted}, read.ReadAt)
	case read.Untrusted && req.VettedComments == nil:
		err = nameWaiting(caller.waitingPath, []int{number}, read.ReadAt)
	case read.Untrusted && !read.Issue.PullRequest:
		req.EditedSinceReading, latestEdit, err = editsSinceReading(repo, caller, number, rereadSince)
	}
	if err != nil {
		return outputError(out, err.Error())
	}
	req.Issue = inboxIssue(read.Issue, read.Comments)
	req.Untrusted = read.Untrusted

	result, err := b.ImportIssue(req)
	if errors.Is(err, boardengine.ErrVettingOutdated) && len(req.EditedSinceReading) > 0 {
		err = recordEditRefusal(err, caller, number, read.ReadAt, latestEdit)
	}
	if err != nil {
		return outputError(out, err.Error())
	}
	if importNextStep(len(result.Recorded)) == importAnswersRecorded {
		return output.Ok(out, map[string]any{"recorded": result.Recorded})
	}

	dropped := result.Dropped
	if dropped == nil {
		dropped = []string{}
	}
	short := map[string]any{
		"slug":    result.Entry.Slug,
		"issue":   number,
		"labels":  result.Entry.Labels,
		"dropped": dropped,
	}
	if result.EmptyBody {
		short["empty_body"] = true
	}
	if len(result.LocalPaths) > 0 {
		short["local_paths"] = result.LocalPaths
	}
	if result.RenderWarning != "" {
		short["warning"] = result.RenderWarning
	}
	comment := importPointer(result.Entry.Slug)
	if err := repo.CommentAndClose(number, comment, true); err != nil {
		short["close"] = map[string]any{"issue": number, "reason": comment, "completed": true}
		return output.ErrFields(out, err.Error(), short)
	}
	return output.Ok(out, short)
}

// editsSinceReading names each text of issue number of repo edited since the operator can have read it, with its time.
// It also returns the time of the latest of those edits.
// The caller's waiting record tells since when that is, and with no time there every edit is named.
// The time of a refusal counts instead for the operator, and for a session whose rereadSince equals it.
func editsSinceReading(repo *hubissues.Repo, caller intakeCaller, number int, rereadSince time.Time) (named []string, latest time.Time, err error) {
	since, refusedAt, err := intakeagent.ReadingTimes(caller.waitingPath, number)
	if err != nil {
		return nil, latest, fmt.Errorf("the record of the issues waiting for vetting at %s does not read, so nothing is written: %v; way forward: %s",
			caller.waitingPath, err, waitingRecordWayForward(caller.waitingPath, err))
	}
	if !refusedAt.IsZero() && (caller.strandName == "" || rereadSince.Equal(refusedAt)) {
		since = refusedAt
	}
	edits, err := repo.IssueEdits(number)
	if err != nil {
		return nil, latest, fmt.Errorf("the edits of issue #%d were not read, so nothing is written: %v; way forward: retry the import", number, err)
	}
	for _, edit := range edits {
		// GitHub's times are whole seconds, so an edit in the second of the naming may have come after it.
		if edit.At.Before(since) {
			continue
		}
		named = append(named, fmt.Sprintf("%s (%s)", edit.Text, edit.At.UTC().Format(time.RFC3339)))
		if edit.At.After(latest) {
			latest = edit.At
		}
	}
	return named, latest, nil
}

// recordEditRefusal records that caller's import of issue number was refused for an edit.
// The issue was read at readAt, and its latest edit was made at latestEdit.
// It returns refusal, with the value an agent's session passes after a new reading, or with why nothing was recorded.
func recordEditRefusal(refusal error, caller intakeCaller, number int, readAt, latestEdit time.Time) error {
	standing, err := intakeagent.RecordRefusal(caller.waitingPath, number, readAt, latestEdit)
	switch {
	case err != nil:
		return fmt.Errorf("%w; this refusal was not recorded at %s, so the next import is refused for the same edits: %v; way forward: %s",
			refusal, caller.waitingPath, err, waitingRecordWayForward(caller.waitingPath, err))
	case caller.strandName != "":
		return fmt.Errorf("%w; from an agent's session that import also carries \"reread_since\":%q, "+
			"and only once the operator has read the issue again after being told of this refusal", refusal, standing.UTC().Format(time.RFC3339Nano))
	}
	return refusal
}

// intakeClose comments on the open issue of repo named by payload with the reason and closes it.
// For an intake strand the issue must be in its listing and wait for no vetting.
// A close records one event in the hub's event record of b's board, with the reason as its why.
func intakeClose(out io.Writer, b *boardengine.Board, repo *hubissues.Repo, payload string, caller intakeCaller) int {
	fields, err := decodeIntakePayload(payload, intakeClosePayload)
	if err != nil {
		return outputError(out, err.Error())
	}
	number, err := decodeIssueNumber(fields)
	if err != nil {
		return outputError(out, err.Error())
	}
	var reason string
	var completed bool
	if err := decodeIntakeField(fields, "reason", &reason); err != nil {
		return outputError(out, err.Error())
	}
	if err := decodeIntakeField(fields, "completed", &completed); err != nil {
		return outputError(out, err.Error())
	}
	if reason == "" {
		return outputError(out, "missing required field: reason, the comment to post before closing: say why the issue is closed")
	}
	if caller.isIntakeStrand() {
		if err := caller.checkListed(number); err != nil {
			return outputError(out, err.Error())
		}
	}
	issue, err := issueToClose(repo, number, caller)
	if err != nil {
		return outputError(out, err.Error())
	}
	if refusal := closeRefusal(number, issue); refusal != "" {
		return outputError(out, refusal)
	}
	if err := repo.CommentAndClose(number, reason, completed); err != nil {
		return outputError(out, err.Error())
	}
	b.RecordIntakeClose(number, completed, reason)
	return output.Ok(out, map[string]any{"issue": number, "completed": completed})
}

// issueToClose reads the issue of repo a close by caller names.
// For an intake strand it also writes the issue's trust verdict into the intake record,
// and the issue must be one no outsider has written to, the time since the listing included.
func issueToClose(repo *hubissues.Repo, number int, caller intakeCaller) (hubissues.Issue, error) {
	if !caller.isIntakeStrand() {
		return repo.GetIssue(number)
	}
	read, err := repo.ReadIssue(number)
	if err != nil {
		return hubissues.Issue{}, err
	}
	if err := caller.recordVerdicts(map[int]bool{number: read.Untrusted}, read.ReadAt); err != nil {
		return hubissues.Issue{}, err
	}
	if read.Untrusted {
		return hubissues.Issue{}, boardengine.WaitsForVetting(number)
	}
	return read.Issue, nil
}
