// intake.go holds the `lym board intake` verb group: list, import and close against the hub's own repository, and start.
//
// It does the mechanics of intake and never triages: the caller decides what each issue becomes.
// boardengine owns the store side and hubissues the GitHub side; this file only wires the two.
// Every GitHub read runs before the board write and passes its trust verdict in.
// No write waits on GitHub under the board lock.
// The board is written before GitHub is touched again, and GitHub is touched after the board lock is released.
// For the intake agent's strand each verb is bounded to the strand's listing,
// and each read writes its verdicts into the intake record before any issue text prints or the board is written.

package boardcli

import (
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/hubissues"
	"github.com/Knatte18/loomyard/internal/intakeagent"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/spf13/cobra"
)

// intakeImportPayload is the payload of `intake import`.
var intakeImportPayload = payloadKeys{
	required:  []string{"issue"},
	optional:  []string{"title", "brief", "labels", "vetted_comments"},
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

	// caller resolves the session a verb runs for; only an intake strand's verbs need the record's path.
	caller := func() (intakeCaller, error) {
		strand := intakeCaller{strandName: strandNameFromEnv(), tented: tenting.Inside()}
		if !strand.isIntakeStrand() {
			return strand, nil
		}
		places, err := geometry()
		if err != nil {
			return intakeCaller{}, err
		}
		strand.recordPath = places.recordPath
		return strand, nil
	}

	var listFull bool
	listCmd := &cobra.Command{
		Use:         "list",
		Short:       "list the hub repository's open issues no board entry records, to triage them",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `List the open issues of the hub's repository that no board entry records, pull requests excluded.
Takes no payload.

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
		Use:         "import {issue, slug|into, title?, brief?, labels?, vetted_comments?}",
		Short:       "import a hub repository issue as a note or fold it into an entry, then close it",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Record an open issue of the hub's repository on the board, then comment on it and close it as completed.

Fields:
  "issue"  integer — issue number (required)
  "slug"   string  — import as a new note with this slug
  "title"  string  — note title; defaults to the issue title (with slug only)
  "brief"  string  — note brief (with slug only)
  "labels" array   — note labels replacing the carried-over ones (with slug only)
  "into"   string  — fold the issue into this existing entry instead
  "vetted_comments" integer — comments the operator vetted, 0 for none

A new note carries the issue's configured labels and needs exactly one type label. A fold appends the
issue to the entry's body and issues list. Either way the issue's comments, oldest first and without
lym's own import pointers, are carried in the body. An issue an entry already records is a no-op that prints the
recording entries and touches nothing on GitHub. A success prints slug, issue, labels and dropped.
The board is written before GitHub; when the comment or close then fails, or the call runs inside a tent,
the error carries the printout and the "close" payload to run.
An issue whose body is blank adds "empty_body": true, and one that names files under ` + lymdirs.DotLymDirName + `/ adds
"local_paths"; the entry body carries an import note for each.
An issue or comment by an account neither the hub's own nor in ` + boardKeyName(boardengine.IntakeTrustedLoginsKey) + ` is refused until the
operator vets it: then "vetted_comments", the number of comments the operator read, imports it. Only the operator,
or an orch on their word, passes it. Another number of comments on the issue refuses the import.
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
			return intakeImport(out, board(), repo, args[0], session)
		}),
	}

	closeCmd := &cobra.Command{
		Use:         "close {issue, reason, completed?}",
		Short:       "close a hub repository issue that is noise or already fixed, with a stated reason",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Comment on an open issue of the hub's repository with the reason and close it.
It writes nothing to the board and never edits the issue's content. A pull request and an
already closed issue are refused. It also closes an issue left open by a failed import close.
From the intake agent's strand only an issue of the strand's listing is closed,
and none that waits for the operator's vetting.
Inside a tent it refuses before any GitHub call:
the operator runs the same close from a host shell.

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
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Start the intake agent in its own window over every open issue of the hub's repository that no entry records.

Optional payload fields:
  "leave_out" array     — issue numbers left out while they stand open, such as those an earlier agent reported failed
  "named_waiting" array — issue numbers already named as waiting for vetting, left out while they read untrusted

The agent takes each issue to a new note, a fold into a note, a close as noise or a close as already fixed,
writes its report under the prime's ` + lymdirs.DotLymDirName + `/` + lymdirs.BeamDirName + `/` + lymdirs.IntakeReportDirName + `/ directory, its last line done,
and sends no message. The intake record names its strand and its issues while it runs,
and the board refuses every write of the strand those outcomes do not need.
An issue written to by an account that is neither the hub's own GitHub account nor one
` + boardKeyName(boardengine.IntakeTrustedLoginsKey) + ` lists is left open, kept off the board
and reported as waiting for the operator's vetting.
Refused while the record names a live strand, and on any machine but the one that owns the prime.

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

// tentedCloseRefusal words the refusal of an issue close inside a tent.
// Its way forward is the close the operator runs from a host shell, with payload as that close's JSON payload.
func tentedCloseRefusal(payload map[string]any) string {
	// A map of a number, a string and a bool always marshals.
	raw, _ := json.Marshal(payload)
	return fmt.Sprintf("closing an issue of the hub's repository is a GitHub write, which lym refuses inside a tent; "+
		"way forward: the operator runs lym board intake close from a host shell with this payload: %s", raw)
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
// With full set it also prints each issue's comments, fetching them only for an issue GitHub counts comments on.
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
// With withComments set it reads the comments of each one GitHub counts comments on.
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
	if err := caller.recordVerdicts(verdicts); err != nil {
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

// decodeIntakePayload decodes payload into a map, refusing any key keys does not declare.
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
	// importRefusesTented refuses a tented caller, with the board written and the close left to run.
	importRefusesTented
	// importClosesIssue comments on the issue and closes it.
	importClosesIssue
)

// importNextStep picks the step of an import.
// It reads how many board entries record the issue and whether the caller is tented.
// A recorded issue wins over a tented caller.
func importNextStep(recorded int, tented bool) importStep {
	switch {
	case recorded > 0:
		return importAnswersRecorded
	case tented:
		return importRefusesTented
	default:
		return importClosesIssue
	}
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
// One fresh read fetches the issue's text and judges its authors.
// An issue an outsider wrote to is refused unless the payload carries the number of comments the operator vetted.
// A number other than the fresh read's is refused too.
// For an intake strand the issue must be in its listing, and the read's verdict is written into the intake record first.
// A tented caller's import skips the comment and close, and answers the refusal with the close payload.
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
	for key, target := range map[string]any{
		"slug": &req.Slug, "title": &req.Title, "brief": &req.Brief, "labels": &req.Labels, "into": &req.Into,
		"vetted_comments": &req.VettedComments,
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
	if caller.isIntakeStrand() {
		if err := caller.recordVerdicts(map[int]bool{number: read.Untrusted}); err != nil {
			return outputError(out, err.Error())
		}
	}
	req.Issue = inboxIssue(read.Issue, read.Comments)
	req.Untrusted = read.Untrusted

	result, err := b.ImportIssue(req)
	if err != nil {
		return outputError(out, err.Error())
	}
	step := importNextStep(len(result.Recorded), caller.tented)
	if step == importAnswersRecorded {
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
	closePayload := map[string]any{"issue": number, "reason": comment, "completed": true}
	if step == importRefusesTented {
		short["close"] = closePayload
		return output.ErrFields(out, "the board is written, but "+tentedCloseRefusal(closePayload), short)
	}
	if err := repo.CommentAndClose(number, comment, true); err != nil {
		short["close"] = closePayload
		return output.ErrFields(out, err.Error(), short)
	}
	return output.Ok(out, short)
}

// intakeClose comments on the open issue of repo named by payload with the reason and closes it.
// For an intake strand the issue must be in its listing and wait for no vetting.
// A tented caller's close refuses before any GitHub call.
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
	if caller.tented {
		return outputError(out, tentedCloseRefusal(map[string]any{"issue": number, "reason": reason, "completed": completed}))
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
// For an intake strand the read judges the issue's authors too and writes the verdict into the intake record.
// It then refuses an issue an outsider has written to since the listing.
func issueToClose(repo *hubissues.Repo, number int, caller intakeCaller) (hubissues.Issue, error) {
	if !caller.isIntakeStrand() {
		return repo.GetIssue(number)
	}
	read, err := repo.ReadIssue(number)
	if err != nil {
		return hubissues.Issue{}, err
	}
	if err := caller.recordVerdicts(map[int]bool{number: read.Untrusted}); err != nil {
		return hubissues.Issue{}, err
	}
	if read.Untrusted {
		return hubissues.Issue{}, boardengine.WaitsForVetting(number)
	}
	return read.Issue, nil
}
