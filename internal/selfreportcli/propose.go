// propose.go implements `selfreport propose`, which puts an agent's report on its hub's board for the operator to file.

package selfreportcli

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/hubboard"
	"github.com/Knatte18/loomyard/internal/markdownquote"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/selfreportconfig"
	"github.com/Knatte18/loomyard/internal/selfreportengine"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/spf13/cobra"
)

// proposalSlugPrefix opens the slug of every note that proposes an issue.
const proposalSlugPrefix = "lym-issue-"

// proposeCommand returns the `selfreport propose` verb.
func proposeCommand() *cobra.Command {
	var cmd *cobra.Command
	cmd = &cobra.Command{
		Use:         "propose <title>",
		Short:       "put a LoomYard issue on the hub's board for the operator to file",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceRole},
		Long: `Can be used to hand the operator a report ready to file, where agents may not file one themselves.

It files a user note on the board of the calling agent's own
hub, with the exact title and text and the command that files it as an issue on
the ` + selfreportengine.TargetRepo + ` GitHub repository. It sends nothing to GitHub.

It is for an agent's session where ` + selfreportconfig.KeyName() + ` is "ask";
it takes create's flags. The same title, text and
labels give one note. A note the operator has closed stays closed until a board
prune removes it, and the report can be proposed anew after that.

The board refuses the note of an agent whose writes it bounds to other work, such as
the intake agent; such an agent gives the report to the operator in its final report.

Before you write a report, read what it may hold: ` + contentRuleCommand + `
A report that holds a secret, a home path, the login name or a name of the hub
is refused.`,
		Args: cobra.ExactArgs(1),
		RunE: clihelp.WrapRun(func(out io.Writer, args []string) int {
			return runPropose(out, args[0], cmd)
		}),
	}
	addReportFlags(cmd)
	return cmd
}

// runPropose files the report cmd's flags give under title as a note on the calling agent's board.
// It writes the note's slug to out and returns the exit code.
func runPropose(out io.Writer, title string, cmd *cobra.Command) int {
	strandName := os.Getenv(agentname.StrandNameEnv)
	if strandName == "" {
		return output.Err(out, fmt.Sprintf("selfreport: `%s` is for an agent's session; way forward: file the issue yourself with `%s`",
			selfreportconfig.ProposeCommand, selfreportconfig.CreateCommand))
	}
	session, err := readAgentSession(strandName)
	if err != nil {
		return output.Err(out, err.Error())
	}
	if err := session.requireMode(selfreportconfig.ModeAsk); err != nil {
		return output.Err(out, err.Error())
	}
	proposed, err := readReport(title, cmd)
	if err != nil {
		return output.Err(out, err.Error())
	}
	if err := session.requirePublicContent(proposed, cmd.Root()); err != nil {
		return output.Err(out, err.Error())
	}
	// The note's command sends the text with exactly one trailing newline.
	sent := utf8.RuneCountInString(strings.TrimRight(proposed.text(), "\n")) + 1
	if sent > maxIssueBodyRunes {
		return output.Err(out, fmt.Sprintf("selfreport: the command that files the issue would send a body of %d characters, over GitHub's limit of %d; "+
			"way forward: shorten the body or attach an excerpt", sent, maxIssueBodyRunes))
	}
	slug, err := fileProposal(session, proposed)
	if err != nil {
		return output.Err(out, fmt.Sprintf("selfreport: file the note that proposes the issue: %v", err))
	}
	return output.Ok(out, map[string]any{"note": slug})
}

// fileProposal puts proposed on the board of session's hub as a user note and returns the note's slug.
// A note that already proposes the same report is left as it stands.
func fileProposal(session agentSession, proposed report) (string, error) {
	prime, err := primeOf(session.hubPath)
	if err != nil {
		return "", err
	}
	board, err := hubboard.OpenSession(prime)
	if err != nil {
		return "", err
	}
	board = board.WithWhy("an agent proposes an issue on LoomYard's repository")
	slug := proposalSlug(proposed)
	if _, stands, err := board.GetTask(slug); err != nil || stands {
		return slug, err
	}
	if _, err := board.UpsertTask(map[string]any{
		"slug":   slug,
		"title":  "File on LoomYard's GitHub: " + proposed.title,
		"kind":   boardengine.KindNote,
		"labels": []string{boardengine.UserType},
		"body":   proposalBody(slug, session.name.String(), proposed),
		// Named so that the note of a run stays out of the run's project.
		"project": "",
	}); err != nil {
		return "", fmt.Errorf("the board did not take the note; way forward for the agent: %s; cause, for the operator to settle: %w",
			operatorFiles, err)
	}
	return slug, nil
}

// proposalSlug returns the slug of the note that proposes proposed, the same for the same title, text and labels.
func proposalSlug(proposed report) string {
	hashed := append([]string{proposed.title, proposed.text()}, proposed.labels...)
	sum := sha256.Sum256([]byte(strings.Join(hashed, "\x00")))
	return proposalSlugPrefix + hex.EncodeToString(sum[:4])
}

// proposalBody returns the text of the note slug, in which the agent strandName proposes proposed.
func proposalBody(slug, strandName string, proposed report) string {
	command := createCommandLine(proposed)
	fence := markdownquote.Fence(command)
	return fmt.Sprintf("The agent `%s` proposes an issue on the public GitHub repository %s. Nothing has been sent there.\n\n"+
		"Read the title and the text in the command below, since all of it becomes public.\n"+
		"To file the issue, run the command from a shell outside any lym session:\n\n"+
		"%sbash\n%s\n%s\n\n"+
		"Once it is filed, or if you do not want it filed, close this note from a worktree of the hub:\n\n"+
		"```bash\nlym board set-status '{\"slug\":\"%s\",\"status\":\"done\"}'\n```\n",
		strandName, selfreportengine.TargetRepo, fence, command, fence, slug)
}

// createCommandLine returns the POSIX shell command that files proposed, its text included.
func createCommandLine(proposed report) string {
	quote := shell.Posix().Quote
	words := []string{selfreportconfig.CreateCommand}
	for _, label := range proposed.labels {
		words = append(words, "--label", quote(label))
	}
	if proposed.body == nil {
		return strings.Join(append(words, "--", quote(proposed.title)), " ")
	}
	// A here-document always sends a newline, so it cannot give an empty body.
	if proposed.text() == "" {
		return strings.Join(append(words, "--"+bodyFlag, quote(""), "--", quote(proposed.title)), " ")
	}
	text := strings.TrimRight(proposed.text(), "\n")
	delimiter := "LYM_ISSUE"
	for slices.Contains(strings.Split(text, "\n"), delimiter) {
		delimiter += "_END"
	}
	words = append(words, "--"+bodyFileFlag, stdinArgument, "--", quote(proposed.title), "<<'"+delimiter+"'")
	return strings.Join(words, " ") + "\n" + text + "\n" + delimiter
}
