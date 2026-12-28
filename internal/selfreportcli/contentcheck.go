// contentcheck.go checks a report for private content before it leaves, for an agent's session and for the operator.
// It gathers the names the report is searched for, and lym's own public words, which always pass.
// It also builds the verb that prints the rule on what a report may hold.

package selfreportcli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/Knatte18/loomyard/contracts/specs"
	"github.com/Knatte18/loomyard/contracts/stencils"
	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/selfreportengine"
	"github.com/Knatte18/loomyard/internal/specverb"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/spf13/cobra"
)

// contentRuleVerb names the verb that prints what a report may hold.
const contentRuleVerb = "content-rule"

// contentRuleCommand is the full command that prints what a report may hold.
const contentRuleCommand = "lym selfreport " + contentRuleVerb

// contentRuleCmd builds `lym selfreport content-rule`.
func contentRuleCmd() *cobra.Command {
	return specverb.Command(contentRuleVerb,
		"print the rule on what a report to LoomYard's public repository may hold",
		`Can be used to learn what must stay out of a report before writing one that becomes public.

It prints the hub's copy of the spec `+specs.SelfreportContentSpecName+`, which create and
propose follow. It prints as markdown, not JSON; an error prints as JSON.
It runs from any directory of a hub, and from anywhere in an agent's session, and writes nothing.`,
		specs.SelfreportContentSpecName, hubOfContentRule)
}

// hubOfContentRule returns the hub whose rule the caller follows:
// an agent's session's own, and otherwise the one that holds the cwd carried by ctx.
func hubOfContentRule(ctx context.Context) (string, error) {
	if strandName := os.Getenv(agentname.StrandNameEnv); strandName != "" {
		_, hubPath, err := findAgentHub(strandName)
		if err != nil {
			return "", fmt.Errorf("selfreport: the hub of the agent session %s cannot be found; way forward for the agent: %s; cause, for the operator to settle: %w",
				strandName, operatorFiles, err)
		}
		return hubPath, nil
	}
	hubPath, inHub, err := hubOfCwd(ctx)
	if err == nil && !inHub {
		err = errors.New("selfreport: the directory is in no hub")
	}
	if err != nil {
		return "", fmt.Errorf("%w; way forward: run it inside a worktree of the hub", err)
	}
	return hubPath, nil
}

// requirePublicContent refuses checked when it holds private content of a known form.
// It refuses too when a name to search for cannot be read.
// root is the command tree whose words are public.
func (s agentSession) requirePublicContent(checked report, root *cobra.Command) error {
	home, names, err := userNames()
	if err == nil {
		err = names.addHub(s.hubPath)
	}
	if err != nil {
		return fmt.Errorf("selfreport: the names a report from the agent session %s must not hold cannot be read, so nothing is filed; way forward for the agent: %s; cause, for the operator to settle: %w",
			s.name, operatorFiles, err)
	}
	return refuseFinds(findPrivate(checked.parts, home, names, publicWords(root)))
}

// checkOperatorContent refuses checked when it holds a secret.
// It returns a warning for every other find, and for names it could not read.
// The hub is the one ctx's cwd is in, if any, and root is the command tree whose words are public.
func checkOperatorContent(ctx context.Context, checked report, root *cobra.Command) (warnings []string, err error) {
	home, names, namesErr := userNames()
	hubPath, inHub, hubErr := hubOfCwd(ctx)
	namesErr = errors.Join(namesErr, hubErr)
	if inHub {
		namesErr = errors.Join(namesErr, names.addHub(hubPath))
	}
	if namesErr != nil {
		warnings = append(warnings, fmt.Sprintf("the report was not searched for every private name: %v", namesErr))
	}
	var secrets []contentFind
	for _, find := range findPrivate(checked.parts, home, names, publicWords(root)) {
		if find.secret {
			secrets = append(secrets, find)
			continue
		}
		warnings = append(warnings, "the public issue holds private content: "+find.describe())
	}
	return warnings, refuseFinds(secrets)
}

// refuseFinds returns the refusal of a report that holds finds, nil for none.
func refuseFinds(finds []contentFind) error {
	if len(finds) == 0 {
		return nil
	}
	described := make([]string, len(finds))
	for i, find := range finds {
		described[i] = find.describe()
	}
	return fmt.Errorf("selfreport: the report goes to a public repository and holds private content, so nothing is filed: %s; "+
		"way forward: rewrite each place in general terms and run the command again; `%s` prints what a report may hold",
		strings.Join(described, "; "), contentRuleCommand)
}

// userNames returns the user's home directory and the names the user logs in by.
func userNames() (home string, names privateNames, err error) {
	home, err = os.UserHomeDir()
	if err != nil {
		return "", nil, err
	}
	names.add(loginKind, filepath.Base(home))
	// An account with no entry in the system's user list still has its home directory's name.
	if account, err := user.Current(); err == nil {
		// Windows puts the machine or domain before the login name.
		names.add(loginKind, account.Username[strings.LastIndex(account.Username, `\`)+1:])
	}
	return home, names, nil
}

// addHub adds the names of the hub at hubPath: its repository, that repository's owner and every slug of its board.
func (n *privateNames) addHub(hubPath string) error {
	prime, err := lymcwd.NamedWorktree(hubPath, strings.TrimSuffix(filepath.Base(hubPath), fabriclayout.HubSuffix))
	if err != nil {
		return err
	}
	url, err := fabricengine.HubRepoURL(prime)
	if err != nil {
		return err
	}
	owners, repository := repositoryNames(url)
	n.add(repositoryKind, repository, prime.RepoName)
	n.add(ownerKind, owners...)
	board, err := boardengine.OpenHub(hubPath)
	if err != nil {
		return err
	}
	entries, err := board.ListTasksFull()
	if err != nil {
		return err
	}
	for _, entry := range entries {
		// The records worktree and branch of a run carry its slug with a suffix.
		// That reads as a longer slug, which a slug of one word is not found in.
		n.add(slugKind, entry.Slug, fabriclayout.RecordsBranchName(entry.Slug))
	}
	return nil
}

// hubOfCwd returns the hub that holds the cwd carried by ctx, and whether there is one.
// A hub holds its own directory and every directory below it, one in no git repository included.
func hubOfCwd(ctx context.Context) (hubPath string, inHub bool, err error) {
	cwd, err := lymcwd.CwdFrom(ctx)
	if err != nil {
		return "", false, err
	}
	// The resolved path comes first: a link can lead into a hub, from outside every hub or from another one.
	resolved, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return "", false, err
	}
	if hubPath, inHub = enclosingHub(resolved); inHub {
		return hubPath, true, nil
	}
	// A directory linked out of a hub, such as a scratch link, stays in that hub.
	hubPath, inHub = enclosingHub(cwd)
	return hubPath, inHub, nil
}

// enclosingHub returns the nearest of dir and its parents that is named as a hub, and whether there is one.
func enclosingHub(dir string) (hubPath string, found bool) {
	for !strings.HasSuffix(filepath.Base(dir), fabriclayout.HubSuffix) {
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
	return dir, true
}

// blankLinePattern matches the break between two paragraphs.
var blankLinePattern = regexp.MustCompile(`\n\s*\n`)

// publicCheck reports whether words stand in a public text with no rune beside them that continues accepts.
// Case and the amount of white space within a paragraph do not matter.
// Words of two paragraphs are not found together.
type publicCheck func(words string, continues func(r rune) bool) bool

// publicWords returns the check of words against lym's own public texts:
// the name of its repository, the texts it ships to agents, and the help of the command tree under root.
// Words found there say nothing about the hub, and a report on lym may be unable to do without them.
func publicWords(root *cobra.Command) publicCheck {
	normalize := func(text string) string { return strings.Join(strings.Fields(strings.ToLower(text)), " ") }
	texts := sync.OnceValue(func() string {
		var all strings.Builder
		all.WriteString(selfreportengine.TargetRepo + "\n\n")
		for _, registry := range []stencilstore.Registry{specs.Registry(), stencils.Registry()} {
			for _, name := range registry.Names() {
				text, _ := registry.Default(name)
				all.Write(text)
				all.WriteString("\n\n")
			}
		}
		writeHelp(&all, root)
		// The lines of a paragraph are joined, since it may break between two of the words.
		// Words of two paragraphs stay apart: normalized words hold no newline.
		paragraphs := blankLinePattern.Split(all.String(), -1)
		for i, paragraph := range paragraphs {
			paragraphs[i] = normalize(paragraph)
		}
		return strings.Join(paragraphs, "\n")
	})
	return func(words string, continues func(r rune) bool) bool {
		return holdsWord(texts(), normalize(words), continues)
	}
}

// writeHelp writes the usage lines and help texts of cmd and every command below it to all.
func writeHelp(all *strings.Builder, cmd *cobra.Command) {
	all.WriteString(cmd.Use + "\n\n" + cmd.Short + "\n\n" + cmd.Long + "\n\n")
	for _, child := range cmd.Commands() {
		writeHelp(all, child)
	}
}
