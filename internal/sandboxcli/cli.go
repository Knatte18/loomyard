// cli.go builds the `lym sandbox` command, reads its command line into a request and runs the admitted row.

package sandboxcli

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/creelcli"
	"github.com/Knatte18/loomyard/internal/creelconfig"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/sandboxhub"
	"github.com/Knatte18/loomyard/internal/strandbroker"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// Command returns the `lym sandbox` verb, which takes every word unparsed and reads it against the verb table.
func Command() *cobra.Command {
	return &cobra.Command{
		Use:   "sandbox <shortname> <verb>... [<slug>] [<payload>]",
		Short: "run one admitted lym verb on a hub your hub owns as a sandbox",
		Long: fmt.Sprintf(`sandbox runs one row of a closed table of lym verbs on the sandbox hub
<shortname>, which %s of the caller's hub lists. Only a run
session of that hub may call it, never on its own hub; an orch of that hub,
numbered or not, may send the drift defer row alone.

Reads are admitted whatever the sandbox's tenting. Writes are admitted only
while the tenting of the sandbox's prime is on, bar the one write that turns it
on. A flag the row does not declare, a flag naming a file, and a slug that is
no started task's worktree are refused. Config writes of the creel and env
modules, of the engines' launch-prepared homes, of a value holding an
environment marker, and of any key a module classifies outside none are refused.

The row runs as a lym child on the host, in the sandbox's prime or in the task
worktree <slug> names, with no standard input, no terminal and a closed
environment; the records row reads the task's records and logs in process.
Inside a tent the verb sends the request to its own hub's creel daemon, which
places the caller by its pane and runs the row on the host.
The verb prints the child's output and exits with its status.

--help lists every row of the table and the refused config writes.`, creelconfig.KeyName(creelconfig.SandboxHubsKey)),
		Annotations:        map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceRole},
		DisableFlagParsing: true,
		Args:               cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			read, err := readCommandLine(args)
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(cmd.OutOrStdout(), err.Error()))
				return nil
			}
			if read.help {
				return showHelp(cmd, read.jsonValue)
			}
			clihelp.SetExit(cmd.Context(), run(cmd, read.request))
			return nil
		},
	}
}

// run judges request from the calling session and runs it, printing the answer; it returns the exit status.
// Inside a tent the strand broker of the session's own hub judges and runs it on the host.
func run(cmd *cobra.Command, request sandboxhub.Request) int {
	if tenting.Inside() {
		return runThroughBroker(cmd, request)
	}
	caller := os.Getenv(agentname.StrandNameEnv)
	admission, err := sandboxhub.Admit(caller, request)
	if err != nil {
		return output.Err(cmd.OutOrStdout(), err.Error())
	}
	result, err := sandboxhub.Run(cmd.Context(), caller, admission)
	if err != nil {
		return output.Err(cmd.OutOrStdout(), err.Error())
	}
	return printAnswer(cmd, result.Stdout, result.Stderr, result.ExitStatus)
}

// runThroughBroker sends request as a sandbox request to the strand broker of the hub of the session's worktree.
// The broker places the caller by its pane, never by the strand name this process holds.
func runThroughBroker(cmd *cobra.Command, request sandboxhub.Request) int {
	location, err := lymcwd.ResolveWorktree(os.Getenv(tenting.WorktreeEnv))
	if err != nil {
		return output.Err(cmd.OutOrStdout(), err.Error())
	}
	client, err := creelcli.BrokerClient(location)
	if err != nil {
		return output.Err(cmd.OutOrStdout(), err.Error())
	}
	answer, err := client.Sandbox(strandbroker.SandboxRequestOf(request))
	if err != nil {
		return output.Err(cmd.OutOrStdout(), err.Error())
	}
	return printAnswer(cmd, answer.Stdout, answer.Stderr, answer.ExitStatus)
}

// printAnswer prints a row's standard output and standard error to the command's own and returns the row's status.
func printAnswer(cmd *cobra.Command, stdout, stderr []byte, status int) int {
	_, _ = cmd.OutOrStdout().Write(stdout)
	_, _ = cmd.ErrOrStderr().Write(stderr)
	return status
}

// showHelp prints the command's help, as JSON when jsonValue is set, else followed by the table's help text.
func showHelp(cmd *cobra.Command, jsonValue string) error {
	if jsonValue != "" {
		if flag := cmd.Root().PersistentFlags().Lookup("json"); flag != nil {
			if err := flag.Value.Set(jsonValue); err != nil {
				return err
			}
			return cmd.Help()
		}
	}
	if err := cmd.Help(); err != nil {
		return err
	}
	_, err := fmt.Fprint(cmd.OutOrStdout(), sandboxhub.HelpText())
	return err
}

// commandLine is a `lym sandbox` command line read into a request, or a call for help.
type commandLine struct {
	request sandboxhub.Request
	// help asks for the help, as JSON when jsonValue is set.
	help      bool
	jsonValue string
}

// The words that ask for help, and the separator after which every word is a positional.
const (
	helpLong  = "--help"
	helpShort = "-h"
	jsonFlag  = "--json"
	separator = "--"
)

// readCommandLine reads words, the command line after `lym sandbox`, into a request.
// The first word is the shortname, and the next one or two the row's verb path.
// A flag takes its value after `=` or, unless it is a switch of the row, as the next word.
// A flag the row does not declare takes the next word when that word is no flag.
// The positionals fill the slug, when the row takes one, and then the payload.
// A help word in the place of the shortname or the verb path, or no words at all, asks for help.
func readCommandLine(words []string) (commandLine, error) {
	for i, word := range words {
		// Past the words that name a row, a help word is a flag of that row, which the judge refuses.
		if word == separator || i > verbPathWords || namesRow(words, i) {
			break
		}
		if word == helpLong || word == helpShort {
			return commandLine{help: true}, nil
		}
		if word == jsonFlag || strings.HasPrefix(word, jsonFlag+"=") {
			value := strings.TrimPrefix(strings.TrimPrefix(word, jsonFlag), "=")
			if value == "" {
				value = "true"
			}
			return commandLine{help: true, jsonValue: value}, nil
		}
	}
	if len(words) == 0 {
		return commandLine{help: true}, nil
	}
	request := sandboxhub.Request{Target: words[0]}
	rest := words[1:]
	request.Row, rest = verbPath(rest)
	var positionals []string
	for i := 0; i < len(rest); i++ {
		word := rest[i]
		if word == separator {
			positionals = append(positionals, rest[i+1:]...)
			break
		}
		if !strings.HasPrefix(word, "-") || word == "-" {
			positionals = append(positionals, word)
			continue
		}
		name, value, hasValue := strings.Cut(strings.TrimLeft(word, "-"), "=")
		if !hasValue {
			kind, declared := sandboxhub.FlagKindOf(request.Row, name)
			hasNext := i+1 < len(rest)
			switch {
			case !declared && hasNext && (rest[i+1] == "-" || !strings.HasPrefix(rest[i+1], "-")):
				i++
				value = rest[i]
			case !declared || kind == sandboxhub.FlagSwitch:
				value = "true"
			case hasNext:
				i++
				value = rest[i]
			default:
				return commandLine{}, fmt.Errorf("sandbox: --%s takes a value, and none follows it; way forward: give it as --%s=<value>", name, name)
			}
		}
		request.Flags = append(request.Flags, sandboxhub.FlagValue{Name: name, Value: value})
	}
	if err := placePositionals(&request, positionals); err != nil {
		return commandLine{}, err
	}
	return commandLine{request: request}, nil
}

// verbPathWords is the most words a row's verb path holds.
const verbPathWords = 2

// namesRow reports whether the words after the shortname and before index end name a row.
func namesRow(words []string, end int) bool {
	if end < 2 {
		return false
	}
	_, found := rowNamed(strings.Join(words[1:end], " "))
	return found
}

// verbPath takes the row's verb path off the front of words: the longest of one or two words that names a row.
// With no such row it takes the first word alone, which the judge then refuses.
func verbPath(words []string) (string, []string) {
	if len(words) >= verbPathWords {
		if _, found := rowNamed(words[0] + " " + words[1]); found {
			return words[0] + " " + words[1], words[2:]
		}
	}
	if len(words) >= 1 {
		return words[0], words[1:]
	}
	return "", nil
}

// rowNamed answers a row whose verb path is id; the config verb's two rows take the same positionals.
func rowNamed(id string) (sandboxhub.Row, bool) {
	for _, row := range sandboxhub.Rows() {
		if row.ID == id {
			return row, true
		}
	}
	return sandboxhub.Row{}, false
}

// errTooManyPositionals refuses a command line with more positionals than its row takes.
var errTooManyPositionals = errors.New("sandbox: the command line holds more positionals than the row takes; way forward: see `lym sandbox --help` for the row's form")

// placePositionals fills the request's slug, when its row takes one, and then its payload from positionals.
// A row the table lacks takes none, and the judge refuses it.
func placePositionals(request *sandboxhub.Request, positionals []string) error {
	row, found := rowNamed(request.Row)
	if !found {
		return nil
	}
	if row.Slug != sandboxhub.NeedNone && len(positionals) > 0 {
		request.Slug, positionals = positionals[0], positionals[1:]
	}
	if row.Payload != sandboxhub.NeedNone && len(positionals) > 0 {
		request.Payload, positionals = positionals[0], positionals[1:]
	}
	if len(positionals) > 0 {
		return errTooManyPositionals
	}
	return nil
}
