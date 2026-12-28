// cli.go defines the cobra command tree for the selfreport module.

// Package selfreportcli provides the cobra command tree for filing LoomYard bugs and enhancements as GitHub issues.
//
// `lym selfreport create` files an issue.
// The operator's own shell may always run it.
// An agent's session may run it only when selfreport.agent_issues of the agent's own hub is send.
// Under ask and off it is refused, and the refusal says what to do instead.
//
// `lym selfreport propose` is for an agent's session under ask.
// It files the report as a user note on the hub's own board and sends nothing to GitHub.
// The note holds the exact title and text and the command that files the issue.
//
// The session is told by its strand name in the environment.
// That stops a mistaken call, not a determined agent.
//
// `lym selfreport content-rule` prints the rule on what a report may hold.
// Both verbs search the title, the text, the labels and the attachments before anything is sent or noted down.
// They look for secrets, for paths in a home directory and for the user's login name.
// They also look for the names of the hub's repository and its owner, and for the slugs of the hub's board.
// An agent's call that holds one is refused, with no flag to pass the check.
// In the operator's own shell a secret is refused, and any other find is a warning beside the filed issue.
// A name that is also a word of lym's own public texts passes, since a report on lym may be unable to do without it.
// The search finds only known forms, and the rule alone keeps private content in plain words out.
//
// Both verbs take the issue body as text through --body or from a file through --body-file.
// --attach appends a file's contents to the body under the file's base name.
// Evidence from a run directory therefore outlives the worktree that held it.
package selfreportcli

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/selfreportconfig"
	"github.com/Knatte18/loomyard/internal/selfreportengine"
	"github.com/spf13/cobra"
)

// stdinArgument is the --body or --body-file value that reads the body from stdin.
const stdinArgument = "-"

// bodyFlag is the name of the flag that gives the issue body as text.
const bodyFlag = "body"

// bodyFileFlag is the name of the flag that gives the issue body as a file path.
const bodyFileFlag = "body-file"

// attachFlag is the name of the flag that appends a file's contents to the issue body.
const attachFlag = "attach"

// labelFlag is the name of the flag that gives an issue label.
const labelFlag = "label"

// maxIssueBodyRunes is the most characters GitHub accepts in an issue body.
const maxIssueBodyRunes = 65536

// stdin is the source of the body content when --body or --body-file is "-".
// It is a variable so that a strings.Reader can stand in for OS input, which would block a test.
var stdin io.Reader = os.Stdin

// Command builds the cobra command tree for the selfreport module.
func Command() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "selfreport",
		Short: "self-report a LoomYard bug or enhancement to lym's own repo on GitHub",
		// ArbitraryArgs lets GroupRunE handle unknown subcommands when this group is the cobra root.
		Args: cobra.ArbitraryArgs,
		RunE: clihelp.GroupRunE,
	}

	// createCmd is declared before its literal so that the RunE closure can refer to it.
	var createCmd *cobra.Command
	createCmd = &cobra.Command{
		Use:         "create <title>",
		Short:       "file a self-report issue on the LoomYard repository via the GitHub API",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `create files a new issue on the ` + selfreportengine.TargetRepo + ` GitHub repository via the GitHub REST API.
The repository is public. An agent's session is refused unless its hub's
` + selfreportconfig.KeyName() + ` is "send"; the default is "off".

Before you write a report, read what it may hold: ` + contentRuleCommand + `
A secret is refused. So is an agent's report that holds a home path, the login
name or a name of its hub; the operator gets a warning for those.

It needs a GitHub token: GH_TOKEN, GITHUB_TOKEN or an authenticated gh CLI.

Examples:

  lym selfreport create "Crash on empty board" --body-file report.md
      Create a bug issue whose body is the contents of report.md.

  lym selfreport create "Crash on empty board" -b -
      Create a bug issue and read the issue body from stdin; "-" means read from stdin.

  lym selfreport create "Board hangs" -b "The board hangs on an empty hub."
      Create a bug issue whose body is the given text.
      Text that is one line naming an existing file is refused: pass that file with --body-file.

  lym selfreport create "Idle reading wrong" --body-file report.md --attach startup-capture.txt
      Append the capture to the body, under its base name in a code fence.
      A run directory is deleted with its worktree, so evidence a report rests on goes in the
      issue this way or quoted in the body, never as a path alone.
      A body the attachments push past GitHub's issue body limit is refused: attach an excerpt.

  lym selfreport create "Add dark mode" --label enhancement
      Create an enhancement issue; --label replaces the default "bug" label.

  lym selfreport create "Panic on nil pointer"
      Create a bug issue with no body; the default "bug" label is applied automatically.`,
		Args: cobra.ExactArgs(1),
		RunE: clihelp.WrapRunCtx(func(ctx context.Context, out io.Writer, args []string) int {
			return runCreate(ctx, out, args, createCmd)
		}),
	}
	addReportFlags(createCmd)
	cmd.AddCommand(createCmd)
	cmd.AddCommand(proposeCommand())
	cmd.AddCommand(contentRuleCmd())

	return cmd
}

// addReportFlags adds to cmd the flags that give a report's body, attachments and labels.
func addReportFlags(cmd *cobra.Command) {
	cmd.Flags().StringP(bodyFlag, "b", "", `issue body text; use "-" to read from stdin`)
	cmd.Flags().String(bodyFileFlag, "", `file whose contents are the issue body; use "-" to read from stdin`)
	cmd.MarkFlagsMutuallyExclusive(bodyFlag, bodyFileFlag)
	cmd.Flags().StringArray(attachFlag, []string{}, `file whose contents are appended to the body (repeatable)`)
	cmd.Flags().StringArray(labelFlag, []string{}, `label to apply (repeatable); defaults to "bug" when omitted`)
}

// report is one issue as its reporter gives it.
type report struct {
	title string
	// body is nil when the reporter gave none, which an empty body is not.
	body   *string
	labels []string
	// parts are the texts the report was put together from, each under the place its reporter gave it in.
	parts []reportPart
}

// text returns the report's body, empty when it has none.
func (r report) text() string {
	if r.body == nil {
		return ""
	}
	return *r.body
}

// readReport returns the report titled title that cmd's flags give, reading the files and the stdin they name.
// A report with no label gets the default one.
func readReport(title string, cmd *cobra.Command) (report, error) {
	body, err := resolveBody(cmd)
	if err != nil {
		return report{}, err
	}
	// The default label is "bug" because defect reports against LoomYard are the primary use of this command.
	labels, _ := cmd.Flags().GetStringArray(labelFlag)
	if len(labels) == 0 {
		labels = selfreportengine.DefaultLabels()
	}
	parts := []reportPart{{"title", title}}
	if body != nil {
		parts = append(parts, reportPart{"body", *body})
	}
	for _, label := range labels {
		parts = append(parts, reportPart{"label", label})
	}
	paths, _ := cmd.Flags().GetStringArray(attachFlag)
	attachments, err := readAttachments(paths)
	if err != nil {
		return report{}, err
	}
	for i, attached := range attachments {
		place := fmt.Sprintf("attachment %d", i+1)
		parts = append(parts, reportPart{place + " file name", attached.name}, reportPart{place, attached.content})
	}
	body, err = appendAttachments(body, attachments)
	if err != nil {
		return report{}, err
	}
	return report{title: title, body: body, labels: labels, parts: parts}, nil
}

// runCreate files the report cmd's flags give under the title in args.
// It writes the result to out and returns the exit code.
// It refuses an agent's session whose hub does not let agents file issues, and a report with private content.
// For the operator only a secret is refused, and the result lists the other private content as warnings.
func runCreate(ctx context.Context, out io.Writer, args []string, cmd *cobra.Command) int {
	strandName := os.Getenv(agentname.StrandNameEnv)
	var session agentSession
	if strandName != "" {
		var err error
		session, err = readAgentSession(strandName)
		if err != nil {
			return output.Err(out, err.Error())
		}
		if err := session.requireMode(selfreportconfig.ModeSend); err != nil {
			return output.Err(out, err.Error())
		}
	}
	filed, err := readReport(args[0], cmd)
	if err != nil {
		return output.Err(out, err.Error())
	}
	var warnings []string
	if strandName != "" {
		err = session.requirePublicContent(filed, cmd.Root())
	} else {
		warnings, err = checkOperatorContent(ctx, filed, cmd.Root())
	}
	if err != nil {
		return output.Err(out, err.Error())
	}
	url, number, err := selfreportengine.CreateIssue(filed.title, filed.body, filed.labels)
	if err != nil {
		return output.Err(out, err.Error())
	}

	fields := map[string]any{"url": url}
	if number != 0 {
		fields["number"] = number
	}
	if len(warnings) > 0 {
		fields["warnings"] = warnings
	}
	return output.Ok(out, fields)
}

// resolveBody returns the issue body that cmd's --body or --body-file flag gives.
// It returns nil when neither flag is set, which leaves the body to GitHub's own default;
// --body "" gives an empty body rather than none.
// It refuses --body text that is one line naming an existing regular file.
// Filing that text would file the path and lose the report the file holds.
func resolveBody(cmd *cobra.Command) (*string, error) {
	switch {
	case cmd.Flags().Changed(bodyFlag):
		bodyText, _ := cmd.Flags().GetString(bodyFlag)
		if bodyText == stdinArgument {
			return readBodySource(stdinArgument)
		}
		if path, ok := existingFileNamedBy(bodyText); ok {
			return nil, fmt.Errorf(
				"--body text %q names an existing file, so the issue body would be its path; "+
					"pass --body-file %q to file the file's contents", bodyText, path)
		}
		return &bodyText, nil
	case cmd.Flags().Changed(bodyFileFlag):
		bodyFile, _ := cmd.Flags().GetString(bodyFileFlag)
		return readBodySource(bodyFile)
	}
	return nil, nil
}

// readBodySource returns all of stdin when source is "-", and otherwise the contents of the file source names.
func readBodySource(source string) (*string, error) {
	var content []byte
	var err error
	if source == stdinArgument {
		content, err = io.ReadAll(stdin)
		if err != nil {
			return nil, fmt.Errorf("failed to read stdin: %w", err)
		}
	} else {
		content, err = os.ReadFile(source)
		if err != nil {
			return nil, fmt.Errorf("failed to read --body-file: %w", err)
		}
	}
	bodyText := string(content)
	return &bodyText, nil
}

// attachment is one attached file.
// It is named by its base name, which keeps a local directory such as a home path out of the public issue.
type attachment struct {
	name    string
	content string
}

// readAttachments returns the files at paths, in order, each of which must hold UTF-8 text.
func readAttachments(paths []string) ([]attachment, error) {
	var attachments []attachment
	for _, path := range paths {
		content, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("failed to read --%s %q: %w", attachFlag, path, err)
		}
		if !utf8.Valid(content) {
			return nil, fmt.Errorf("--%s %q is not valid UTF-8 text, so the issue would hold altered bytes: "+
				"attach a UTF-8 text excerpt of it", attachFlag, path)
		}
		attachments = append(attachments, attachment{filepath.Base(path), string(content)})
	}
	return attachments, nil
}

// appendAttachments returns body followed by one section per attachment, in order.
// It returns body unchanged when there are none.
func appendAttachments(body *string, attachments []attachment) (*string, error) {
	if len(attachments) == 0 {
		return body, nil
	}
	var sections []string
	if body != nil && *body != "" {
		sections = append(sections, strings.TrimRight(*body, "\n"))
	}
	for _, attached := range attachments {
		sections = append(sections, attachmentSection(attached.name, attached.content))
	}
	text := strings.Join(sections, "\n\n")
	if count := utf8.RuneCountInString(text); count > maxIssueBodyRunes {
		return nil, fmt.Errorf("the issue body with its attachments is %d characters, over GitHub's limit of %d: "+
			"attach an excerpt holding the lines the report rests on", count, maxIssueBodyRunes)
	}
	return &text, nil
}

// attachmentSection renders one attached file as a heading naming it and its contents in a code fence.
// The fence is longer than any backtick run in the contents, so the contents cannot close it early.
// The name is a code span delimited by more backticks than any run in the name, so the name cannot close it early.
func attachmentSection(name, content string) string {
	fence := codeFence(content)
	return fmt.Sprintf("## Attached %s\n\n%s\n%s\n%s", codeSpan(name), fence, strings.TrimRight(content, "\n"), fence)
}

// codeFence returns a markdown code fence longer than any backtick run in content.
func codeFence(content string) string {
	return strings.Repeat("`", max(3, longestBacktickRun(content)+1))
}

// longestBacktickRun returns the length of the longest run of consecutive backticks in text.
func longestBacktickRun(text string) int {
	longestRun, run := 0, 0
	for _, r := range text {
		if r != '`' {
			run = 0
			continue
		}
		run++
		longestRun = max(longestRun, run)
	}
	return longestRun
}

// codeSpan renders text as a markdown code span whose delimiter is longer than any backtick run in text.
// It pads text with a space on each side when text starts or ends with a backtick, which a delimiter would merge with.
func codeSpan(text string) string {
	delimiter := strings.Repeat("`", longestBacktickRun(text)+1)
	if strings.HasPrefix(text, "`") || strings.HasSuffix(text, "`") {
		text = " " + text + " "
	}
	return delimiter + text + delimiter
}

// existingFileNamedBy reports whether bodyText is one line naming an existing regular file.
// It returns that line as the path.
func existingFileNamedBy(bodyText string) (path string, ok bool) {
	path = strings.TrimSpace(bodyText)
	if path == "" || strings.Contains(path, "\n") {
		return "", false
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", false
	}
	return path, true
}
