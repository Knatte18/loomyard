// rows.go declares the shell guard rows, the patterns they match and the steer and notice text each carries,
// and the check on that text.

package shellguard

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
)

// Switch names the config switch a row hangs on.
type Switch string

const (
	// SwitchNone marks a row installed for every run.
	SwitchNone Switch = ""
	// SwitchDenyPython marks the row installed for every run.
	// Its deny follows the hub's current shuttle.deny_python on each matching call.
	// Its notice follows shuttle.deny_python at launch.
	SwitchDenyPython Switch = "deny_python"
	// SwitchDenyPublish marks the row a launch spec turns on.
	// It refuses gh calls beyond reads, comments and title and body edits,
	// and a gh read of comments, reviews, a timeline or events.
	SwitchDenyPublish Switch = "deny_publish"
	// SwitchDenyPush marks a row installed and announced for every run whose launch spec does not exempt itself.
	// A spec exempts itself when its session pushes by hand.
	SwitchDenyPush Switch = "deny_push"
	// SwitchDenyRawTmux marks a row installed and announced for every run whose launch spec does not exempt itself.
	// A spec exempts itself when its session's task is to start tmux servers of its own.
	SwitchDenyRawTmux Switch = "deny_raw_tmux"
	// SwitchDenyForeignScripts marks a row installed and announced for every run that is not interactive.
	// A run session analyses in a language of its repository, while an interactive session keeps every interpreter.
	SwitchDenyForeignScripts Switch = "deny_foreign_scripts"
)

// Row is one guard against shell commands.
type Row struct {
	// Name identifies the row.
	Name string
	// Patterns are grep -E patterns;
	// the guard denies when every one of them matches the payload.
	// A pattern matches anywhere in the payload,
	// so an exception the row allows is spelled inside the pattern that matches the command.
	Patterns []string
	// Steer is the deny reason shown to the agent.
	Steer string
	// Notice is the system-prompt sentence announcing the guard.
	Notice string
	// Switch is the config switch the row hangs on.
	Switch Switch
	// Forms are the literal command forms the row denies, each a whole token sequence; empty for a pattern-shaped row.
	Forms [][]string
	// EngineTexts are the row's own steer and notice for an engine whose tools the plain text names wrongly,
	// keyed by the engine's registry name.
	EngineTexts map[string]EngineText
}

// EngineText is one engine's steer and notice for a row;
// an empty field takes the row's plain text.
type EngineText struct {
	Steer  string
	Notice string
}

// SteerFor returns the deny reason shown to an agent on the named engine:
// the engine's own steer when the row carries one, otherwise the plain steer.
func (row Row) SteerFor(engine string) string {
	if text := row.EngineTexts[engine].Steer; text != "" {
		return text
	}
	return row.Steer
}

// NoticeFor returns the system-prompt sentence announcing the row to an agent on the named engine:
// the engine's own notice when the row carries one, otherwise the plain notice.
func (row Row) NoticeFor(engine string) string {
	if text := row.EngineTexts[engine].Notice; text != "" {
		return text
	}
	return row.Notice
}

// engineCodex is the registry name of the Codex engine.
const engineCodex = "codex"

// editToolsRule is the way an agent changes and reads files.
const editToolsRule = "change a file by reading it with Read, whole or a span through offset and limit, and then editing it with Edit, all edits of one file in one message, or write a whole file with Write; move a declaration or a line span to another file, or within one, with lym quarry move, never by retyping it; convert a file that is not UTF-8 with lym quarry reencode, giving its path and its present encoding with --from, never by writing it again; search files with grep"

// codexEditToolsRule is the way an agent on Codex changes and reads files:
// Codex has no Read, Edit or Write tool and changes a file through its apply_patch tool.
const codexEditToolsRule = "change a file with the apply_patch tool, move a declaration or a line span to another file, or within one, with lym quarry move, never by retyping it, convert a file that is not UTF-8 with lym quarry reencode, giving its path and its present encoding with --from, never by writing it again, and read or search files with cat, sed -n, rg or grep"

// pythonRefusal states the python deny, why it stands and the way forward for work that needs Python itself.
// It names the version check, which agents otherwise run as a probe before choosing how to edit or parse.
const pythonRefusal = "python and python3 are refused in every lym session, a version check included, so never probe for Python: what it runs differs from machine to machine with the installed packages, venvs and installations, and it is often very slow; when the work itself needs Python, as OCR does, say so to the operator or your parent, who can set shuttle." + string(SwitchDenyPython) + ": false for the hub; that switch lifts this guard alone, and in a hub whose language rows all list source extensions and none is python, a run session stays refused Python by the foreign-script guard, so ask your parent about such a need and name it in your report; never work round the guard"

// pythonRoutes opens the python row's own steer text, which follows the shared whole-command clause.
// It holds the refusal and the parse routes in Python's place.
const pythonRoutes = pythonRefusal + "; for work that does not need Python itself, parse JSON with jq and text with grep or awk; "

// steerPythonDeny refuses a Bash python invocation and names the parse and edit routes in its place;
// it must contain no single/double quote or backslash (checked by a test).
const steerPythonDeny = pythonRoutes + editToolsRule

// codexSteerPythonDeny is steerPythonDeny with the Codex edit route.
const codexSteerPythonDeny = pythonRoutes + codexEditToolsRule

// noticePythonDeny announces the python deny;
// the edit rule its steer carries is announced by the shell-edit row's notice.
const noticePythonDeny = pythonRefusal + "."

// shellEditRefusal opens the shell-edit row's own steer text, which follows the shared whole-command clause.
// It names the commands the row refuses.
const shellEditRefusal = "sed -i, perl -i, ruby -i, a heredoc, redirect or tee into a source file, and a python, perl, ruby, node or php script given inline or by heredoc that writes files are refused here; "

// steerShellEditDeny refuses a Bash edit of a file;
// it must contain no single/double quote or backslash (checked by a test).
const steerShellEditDeny = shellEditRefusal + editToolsRule

// noticeShellEditDeny announces the shell-edit deny in the same wording as its steer.
const noticeShellEditDeny = steerShellEditDeny + "."

// codexSteerShellEditDeny is steerShellEditDeny with the Codex edit route.
const codexSteerShellEditDeny = shellEditRefusal + codexEditToolsRule

// pythonCommandPattern returns the grep -E pattern the python deny matches against the raw PreToolUse payload JSON.
// It matches python, python3 or python3.<minor>, optionally path-prefixed, as a whole word in command position.
var pythonCommandPattern = sync.OnceValue(func() string {
	return commandPositionPattern() + `python(3(\.[0-9]+)?)?([^A-Za-z0-9_./-]|$)`
})

// steerComputedRmDeny refuses a Bash rm on a computed path;
// it must contain no single/double quote or backslash (checked by a test).
// It names the literal relative path as the way forward and no scratch place.
const steerComputedRmDeny = "rm on a computed path, one built from a variable or a command substitution, is refused here because it raises a permission prompt that stalls the run; remove a file or folder by its literal path, relative to the working directory, since the permission settings of the operator can deny rm -rf on every absolute path"

// noticeComputedRmDeny announces the computed-path rm deny in the same wording as its steer.
const noticeComputedRmDeny = steerComputedRmDeny + "."

// inPlaceEditCommandIn returns the in-place edit alternatives after a command word in the scope, grouped:
// sed with an in-place flag, perl or ruby with an in-place switch, or tee writing a source file.
// The flag may follow any argument words, and -i may end a cluster of argument-free switches, such as -Ei or -pi.
// A cluster holding a switch that takes the rest of the word as its value, such as perl -Mstrict, is no in-place switch.
func inPlaceEditCommandIn(scope shellScope) string {
	argument := scope.argument()
	return `(sed([[:space:]]+` + argument + `)*[[:space:]]+(-[nsuzEr]*i|--in-place)` +
		`|perl([[:space:]]+` + argument + `)*[[:space:]]+-[nlpaswcTtWX0-9]*i` +
		`|ruby([[:space:]]+` + argument + `)*[[:space:]]+-[nlpaswcdvy0-9]*i` +
		`|tee([[:space:]]+` + argument + `)*[[:space:]]+` + sourceFilePattern() + `)`
}

// inPlaceEditCommandPattern matches an in-place edit command in command position.
var inPlaceEditCommandPattern = lazyCommandRowPattern(inPlaceEditCommandIn)

// redirectWritePattern matches a > or >> redirect, a >| clobbering one included, into a source file.
// A redirect on a heredoc operator's line counts, as in cat <<EOF > f.go;
// one inside a heredoc body or a quoted string does not.
// A redirect inside the script of a shell -c in command position counts, one on a heredoc operator's line included.
// A fd duplication such as 2>&1 and a quoted target that holds a space are no match.
var redirectWritePattern = sync.OnceValue(func() string { return redirectIntoPattern(sourceFilePattern()) })

// shellEditPattern returns the grep -E pattern the shell-edit deny matches against the raw PreToolUse payload JSON.
// It matches an in-place edit command or a redirect into a source file.
// It also matches an interpreter script given in the command that writes files.
var shellEditPattern = sync.OnceValue(func() string {
	return `(` + inPlaceEditCommandPattern() + `)|(` + redirectWritePattern() + `)|(` + interpreterWritePattern() + `)`
})

// steerSleepDeny refuses a Bash systemctl machine sleep command;
// it must contain no single/double quote or backslash (checked by a test).
const steerSleepDeny = "the machine sleep commands are refused here; a hibernate goes through lym hibernate request, which waits until every session is paused, and a pair agent asks its parent session to run it"

// noticeSleepDeny announces the sleep deny in the same wording as its steer.
const noticeSleepDeny = steerSleepDeny + "."

// sleepCommandPattern returns the grep -E pattern the sleep deny matches against the raw PreToolUse payload JSON.
// It matches systemctl in command position, optionally path-prefixed, followed by any flag words
// and then one of the verbs sleep, hibernate, suspend, hybrid-sleep or suspend-then-hibernate as a whole word,
// so hibernate.target is no verb.
// A word that is not a flag ends the match, so systemctl status and every other verb pass.
var sleepCommandPattern = lazyCommandRowPattern(func(scope shellScope) string {
	return `systemctl([[:space:]]+-` + scope.word() + `)*[[:space:]]+(sleep|hibernate|suspend|hybrid-sleep|suspend-then-hibernate)([^A-Za-z0-9_.-]|$)`
})

// headlessClaudeRefusal opens the headless claude row's own steer text, which follows the shared whole-command clause.
// It holds the refusal and its reason.
const headlessClaudeRefusal = "a headless claude launch, in print mode, is refused here because its work shows in no pane; "

// steerHeadlessClaudeDeny refuses a Bash launch of a headless claude and names the subagent route in its place;
// it must contain no single/double quote or backslash (checked by a test).
const steerHeadlessClaudeDeny = headlessClaudeRefusal + "hand the work to a subagent through the Agent tool instead, which runs inside this session and shows in its pane"

// noticeHeadlessClaudeDeny announces the headless claude deny in the same wording as its steer.
const noticeHeadlessClaudeDeny = steerHeadlessClaudeDeny + "."

// codexSteerHeadlessClaudeDeny names Codex's own subagents as the route, since Codex has no Agent tool.
const codexSteerHeadlessClaudeDeny = headlessClaudeRefusal + "hand the work to a subagent of your own instead, which runs inside this session"

// headlessClaudeCommandPattern returns the grep -E pattern the headless claude deny matches.
// It is matched against the raw PreToolUse payload JSON.
// It matches claude or claude.exe in command position, optionally path-prefixed, followed by any argument words
// and then the long print flag, or a single-dash flag word holding p such as -p or -pc, as a whole word,
// the long flag with an = value included.
// A word that crosses a separator ends the match, so a print flag of a later command passes.
var headlessClaudeCommandPattern = lazyCommandRowPattern(func(scope shellScope) string {
	return `claude(\.exe)?([[:space:]]+` + scope.argument() + `)*[[:space:]]+(-[a-z]*p[a-z]*|--print)([^A-Za-z0-9_./-]|$)`
})

// steerAdoptTakeHoldDeny refuses a Bash adopt that takes another machine hold over to this one.
// It must contain no single/double quote or backslash (checked by a test).
// It names the operator as the way forward and spells no flag.
const steerAdoptTakeHoldDeny = "a lym adopt that takes the hold of another machine over to this one is refused here; that takeover is the operator to decide, so ask the operator"

// noticeAdoptTakeHoldDeny announces the adopt takeover deny in the same wording as its steer.
const noticeAdoptTakeHoldDeny = steerAdoptTakeHoldDeny + "."

// lymWithFlagsIn returns a grep -E pattern matching lym, any flag words and the gap before the module word in the scope.
func lymWithFlagsIn(scope shellScope) string {
	return `lym([[:space:]]+-` + scope.word() + `)*[[:space:]]+`
}

// adoptTakeHoldCommandPattern returns the grep -E pattern the adopt takeover deny matches in the payload JSON.
// It matches lym, any flag words and adopt in command position, optionally path-prefixed.
// Any argument words on the same command may follow, then the --take-hold flag word.
// The flag with an = value is included.
// A word that crosses a separator ends the match, so a flag of a later command passes.
// It sees static text only.
// A written script and the flag spelled through a variable pass.
var adoptTakeHoldCommandPattern = lazyCommandRowPattern(func(scope shellScope) string {
	return lymWithFlagsIn(scope) + `adopt([[:space:]]+` + scope.argument() + `)*[[:space:]]+--take-hold` + wordEndPattern
})

// steerPeerGrantDeny refuses a Bash lym peer verb that grants a peer or changes a kept-off language row.
// A grant is a join, which opts a machine in, an admit, which lets a machine in over its SSH login,
// or a forget or a lifted block, since each lets a removed machine in again.
// It names the operator as the way forward and spells no flag.
// It must contain no single/double quote or backslash (checked by a test).
const steerPeerGrantDeny = "a lym peer verb that opts a machine in, admits a machine, lets a removed machine in again " +
	"or changes which language rows are kept off is refused here; " +
	"only the operator does so, from a shell outside any lym session, so ask the operator"

// noticePeerGrantDeny announces the peer grant deny in the same wording as its steer.
const noticePeerGrantDeny = steerPeerGrantDeny + "."

// peerGrantCommandPattern returns the grep -E pattern the peer grant deny matches in the payload JSON.
// It matches lym, any flag words and peer in command position, optionally path-prefixed.
// Any argument words on the same command may follow.
// Then comes the word join, keep-off, forget or admit, or the flag --remove, which lifts a block or a kept-off row.
// A word that crosses a separator ends the match, so a verb of a later command passes.
// It sees static text only.
// A written script and a verb spelled through a variable pass.
var peerGrantCommandPattern = lazyCommandRowPattern(func(scope shellScope) string {
	return lymWithFlagsIn(scope) + `peer([[:space:]]+` + scope.argument() + `)*[[:space:]]+(join|keep-off|forget|admit|--remove)` + wordEndPattern
})

// steerTentYesDeny refuses a Bash tenter command that says yes on the operator's behalf.
// Such a yes changes what a tent opens, or lets the tents use a login.
// It names the operator as the way forward.
// It must contain no single/double quote or backslash (checked by a test).
const steerTentYesDeny = "tenter approve, and a tenter up given its yes flag, are refused here: " +
	"what the tents open and which logins they use is for the operator to agree to, so ask the operator"

// noticeTentYesDeny announces the deny of a yes to tenter in the same wording as its steer.
const noticeTentYesDeny = steerTentYesDeny + "."

// tentYesCommandPattern returns the grep -E pattern the deny of a yes to tenter matches in the payload JSON.
// It matches tenter in command position, optionally path-prefixed, and any flag words.
// Then comes the word approve, or the word up with the flag --yes among the argument words after it.
// A word that crosses a separator ends the match, so a flag of a later command passes.
// It sees static text only.
// A written script and a word spelled through a variable pass.
var tentYesCommandPattern = lazyCommandRowPattern(func(scope shellScope) string {
	return `tenter([[:space:]]+-` + scope.word() + `)*[[:space:]]+(approve|up([[:space:]]+` + scope.argument() + `)*[[:space:]]+--yes)` + wordEndPattern
})

// steerTmuxScriptDeny refuses a raw tmux or script command and names a tmux-tier test under the gate as the way forward.
// It must contain no single/double quote or backslash (checked by a test).
const steerTmuxScriptDeny = "a raw tmux or script command is refused in this session: a tmux server or a script it starts outlives the command and runs outside every memory cap lym sets. To learn how tmux behaves, write a tmux-tier test in the repository and run that one test through lym gate test with --tier naming the tier the hub runs tmux tests in, the package that holds the test, and after -- a filter that selects it"

// noticeTmuxScriptDeny announces the tmux and script deny in the same wording as its steer.
const noticeTmuxScriptDeny = steerTmuxScriptDeny + "."

// tmuxScriptCommandPattern returns the grep -E pattern the tmux and script deny matches.
// It is matched against the raw PreToolUse payload JSON.
// It matches tmux or script, optionally path-prefixed, as a whole word in command position.
var tmuxScriptCommandPattern = sync.OnceValue(func() string {
	return commandPositionPattern() + `(tmux|script)` + wordEndPattern
})

// steerSessionBusDeny refuses a Bash command that reaches the user session bus.
// It names the operator or the parent as the way forward.
// It must contain no single/double quote or backslash (checked by a test).
const steerSessionBusDeny = "systemd-run, busctl --user, gdbus, and a dbus-send, qdbus or qdbus6 without --system are refused here: the user session bus they reach starts processes outside lym and every memory cap lym sets, and lym uses the bus itself where a run needs it. When the work needs the session bus, say so to the operator or your parent"

// noticeSessionBusDeny announces the session bus deny in the same wording as its steer.
const noticeSessionBusDeny = steerSessionBusDeny + "."

// sessionBusCommandPattern returns the grep -E pattern the session bus deny matches.
// It is matched against the raw PreToolUse payload JSON.
// In command position and optionally path-prefixed, it matches systemd-run or gdbus as a whole word.
// It also matches busctl followed by any argument words on the same command and then --user as a whole word.
// It also matches dbus-send, qdbus or qdbus6 unless a --system word is reached from it through unquoted words alone,
// so a quote, backslash, tab, redirect or substitution before --system leaves it matched.
// Any of the three with a --session, --bus or --peer flag word among its arguments is matched beside --system too.
var sessionBusCommandPattern = lazyCommandRowPattern(func(scope shellScope) string {
	arguments := `([[:space:]]+` + scope.argument() + `)*[[:space:]]+`
	return `((systemd-run|gdbus)` + wordEndPattern +
		`|busctl` + arguments + `--user` + wordEndPattern +
		`|(dbus-send|qdbus6?)` + arguments + `--(session|bus|peer)` + wordEndPattern +
		`|(dbus-send|qdbus6?)([[:space:]]+` + unquotedWordOtherThan("--system") + `)*[[:space:]]*` + unquotedWordRunEnd() + `)`
})

// unquotedWordBreakers is a grep -E bracket body.
// It lists the characters, whitespace aside, that an unquoted word cannot hold.
const unquotedWordBreakers = `"\\;&|()'<>` + "`"

// unquotedWordOtherThan returns a grep -E pattern matching an unquoted command-line word that is not word.
// To except word from a refused command, follow the command word with a run of these words and optional whitespace,
// and end the run at the payload's end or at any character, whitespace aside, that an unquoted word cannot hold.
// The run is fail-closed only with that end: a command the run cannot read is then refused.
// The match may cover only the opening of a longer word.
// word must hold only letters and dashes.
func unquotedWordOtherThan(word string) string {
	unit := func(excluded string) string {
		return `[^[:space:]` + unquotedWordBreakers + excluded + `]`
	}
	rest := unit("") + `+`
	for i := len(word) - 1; i >= 0; i-- {
		letter := word[i : i+1]
		rest = `(` + unit(letter) + unit("") + `*|` + letter + rest + `)`
		// A word may stop short of the whole of word, but not before its first character.
		if i > 0 {
			rest += "?"
		}
	}
	return rest
}

// unquotedWordRunEnd returns a grep -E pattern matching what ends a run of unquoted words:
// the payload's end, or any character, whitespace aside, that such a word cannot hold.
func unquotedWordRunEnd() string {
	return `([` + unquotedWordBreakers + `]|$)`
}

// hubTmuxServerPrefix opens the name of every lym hub's tmux server.
// That name is what tmux -L takes, and it is the file name of the server's socket.
const hubTmuxServerPrefix = "lym-"

// steerHubTmuxServerDeny refuses a Bash tmux command aimed at a lym hub's tmux server.
// It names lym's verbs as the way forward.
// It must contain no single/double quote or backslash (checked by a test).
const steerHubTmuxServerDeny = "a tmux command aimed at a lym hub server, through -L " + hubTmuxServerPrefix + " or an -S socket named " + hubTmuxServerPrefix + ", is refused here: a hub server runs the agents of that hub, so reach a hub only through lym and its verbs"

// noticeHubTmuxServerDeny announces the hub tmux server deny in the same wording as its steer.
const noticeHubTmuxServerDeny = steerHubTmuxServerDeny + "."

// hubTmuxServerCommandPattern returns the grep -E pattern the hub tmux server deny matches.
// It is matched against the raw PreToolUse payload JSON.
// In command position and optionally path-prefixed, it matches tmux, any argument words on the same command and a flag.
// The flag is -L with a server name opening with lym-, or -S with a socket path whose file name does.
// Either letter may end a cluster of tmux's flags that take no value, as in -uL.
// The name may follow the flag directly or after whitespace, and may open with a quote.
// A directory along the socket path that opens with lym- is no match.
var hubTmuxServerCommandPattern = lazyCommandRowPattern(func(scope shellScope) string {
	pathChars := `[^[:space:]"\\;&|()'<>` + "`" + `]`
	fileNameChars := `[^/[:space:]"\\;&|()'<>` + "`" + `]`
	cluster := `-[2CDlNuv]*`
	return `tmux([[:space:]]+` + scope.argument() + `)*[[:space:]]+(` + cluster + `L[[:space:]]*(\\"|')?|` + cluster + `S[[:space:]]*(\\"|')?(` + pathChars + `*/)?)` +
		hubTmuxServerPrefix + fileNameChars + `*([[:space:]"\\;&|()'<>` + "`" + `]|$)`
})

// wordEndPattern matches what ends a command-line word:
// a character no word, path or flag holds, or the end of the payload.
const wordEndPattern = `([^A-Za-z0-9_./-]|$)`

// notWordFrom returns a grep -E group matching the rest of a word, after a prefix already read.
// wordBreakers is the bracket body of the characters the word cannot hold.
// The rest is no suffix in suffixes.
// A non-empty firstExcluded marks the start of the word.
// It is the bracket body of what may not open the word, with any literal dash last.
// The empty rest matches only past the start and when suffixes holds no empty suffix.
func notWordFrom(wordBreakers string, suffixes []string, firstExcluded string) string {
	children := map[byte][]string{}
	terminal := false
	for _, suffix := range suffixes {
		if suffix == "" {
			terminal = true
			continue
		}
		children[suffix[0]] = append(children[suffix[0]], suffix[1:])
	}
	letters := slices.Sorted(maps.Keys(children))
	excluded := bracketBody(wordBreakers, string(letters), firstExcluded)
	alternatives := []string{`[^` + excluded + `][^` + wordBreakers + `]*`}
	for _, letter := range letters {
		alternatives = append(alternatives, regexp.QuoteMeta(string(letter))+notWordFrom(wordBreakers, children[letter], ""))
	}
	group := `(` + strings.Join(alternatives, "|") + `)`
	if !terminal && firstExcluded == "" {
		group += "?"
	}
	return group
}

// goCommandIn returns the raw go deny's go test, build and vet alternatives after the scope's position, grouped.
// The go word sits directly before the subcommand, with an optional -C <dir> between them.
// A word holding ... or the word all in the arguments, or a -tags value naming tier2 or tier3, denies.
// A single quote is a word end only in a single-quoted script, where it closes the script;
// at the top level it is part of a quoted argument, so go test -run 'TestA all' ./internal/x passes.
func goCommandIn(scope shellScope) string {
	subcommand := `go[[:space:]]+(-C[[:space:]=]+[^[:space:]` + scope.closing + `]+[[:space:]]+)?`
	word := scope.word()
	return `((` + subcommand + `(test|build|vet)[[:space:]]` + scope.goArguments() + `(` + word + `\.\.\.` + word + `|all)` + scope.goWordEnd() + `)` +
		`|(` + subcommand + `test[[:space:]]` + scope.goArguments() + `-{1,2}tags[[:space:]=]+[^[:space:];&|` + scope.closing + `]*(tier2|tier3)))`
}

// lymEnvNamesPattern matches the name of the slot-inheritance, strand-name, prebuilt-binary or own-call variable.
const lymEnvNamesPattern = `(` + gateslot.InheritEnv + `|` + agentname.StrandNameEnv + `|` + gateslot.PrebuiltLymEnv + `|` + gateslot.OwnCallEnv + `)`

// rawGoCommandPattern returns the grep -E pattern the raw go deny matches against the raw PreToolUse payload JSON.
// It matches a go test, build or vet whose arguments include a word holding ... or the word all,
// a go test whose -tags value names tier2 or tier3,
// and a command setting or reading the slot-inheritance, strand-name, prebuilt-binary or own-call variable.
// The variable counts when named outside quotes or expanded inside a double-quoted string,
// when named in the script of a shell -c outside a quoted string of the script,
// or when expanded inside a double-quoted string of a single-quoted script.
// A double-quoted string inside a double-quoted script is not read.
// It sees static text only, so it is a guardrail and not a barrier.
// A run hidden behind a script file passes.
// So do a cd plus a relative pattern it does not cover, a shell variable
// and a quote misread in finding command position.
// So do a command after a < before a quote and a module-wide run whose arguments stand on a continued line.
// So do any raw package-scoped go test and a variable read by printenv with its name quoted.
// It falsely denies a word holding ... or the word all inside a quoted argument of the go command itself, such as a -run filter.
var rawGoCommandPattern = sync.OnceValue(func() string {
	return commandRowPattern(goCommandIn) + `|(` + commandStartPattern() + `(` +
		lymEnvNameReachPattern(shellUnitPattern, commentPattern) +
		`|` + shellUnitPattern + `*` + doubleQuotedOpenPattern + `[$]\{?` +
		`|` + reachPattern(shellUnitPattern, shellLineUnitPattern, commentPattern) + topLevelPrefixPattern() + shellDashCPattern +
		`('` + singleQuotedScriptUnitPattern + `*` + singleQuotedScriptStringOpenPattern + `[$]\{?` +
		`|'` + lymEnvNameReachPattern(singleQuotedScriptUnitPattern, singleQuotedScriptCommentPattern) +
		`|\\"` + lymEnvNameReachPattern(doubleQuotedScriptUnitPattern, doubleQuotedScriptCommentPattern) + `))` + lymEnvNamesPattern + `)`
})

// lymEnvNameReachPattern returns a pattern matching a run of units up to where an unquoted name may open, or nothing.
// A name opens after any character but a letter, a digit, an underscore, a quote, a < or a #.
// It also opens after the # of a ${# length expansion, and after a comment's newline.
func lymEnvNameReachPattern(unit, comment string) string {
	return `(` + unit + `*([^A-Za-z0-9_"\\'<#]|\{#|\\[^"\\]|` + comment + `\\n))?`
}

// rawRunWordCharacters matches a run of characters of one word of a raw test run, a simple quoted string among them.
const rawRunWordCharacters = `([^[:space:]` + unquotedWordBreakers + `]|'[^'"]*'|\\"[^"\\]*\\")*`

// refuseRawPattern returns the grep -E pattern the refuse-raw deny matches against the raw PreToolUse payload JSON.
// It matches any listed prefix in command position, a launcher that a row of hub names, such as uv run, before it or not.
// Options may stand after a launcher and between the words of a launcher or a prefix, as may a +toolchain word.
// An option that hub's rows give a value takes the next word with it.
// A script interpreter one of hub's rows lists stands in a prefix for each other one of that row, with a version or none.
// The prefix's last word must end a word, so go testing is no go test.
// Each word of a prefix must hold only letters, digits, ., _ and -.
// A command which reaches a harmless option of hub's rows after the listed prefix through unquoted words is no match.
// It sees static text only, so it is a guardrail and not a barrier.
// It lets through a run behind a script file or a launcher no row names.
// It also lets through a run with an undeclared option's separate value between a prefix's words, such as go -C dir test.
// A run whose harmless option the runner hands on to the tests passes too.
// Another program behind an option whose value is a listed prefix is falsely denied.
// One such command is uv run --with pytest python x.py.
func refuseRawPattern(prefixes []string, hub []langtable.Row) string {
	var launchers, valueOptions, harmless []string
	for _, row := range hub {
		launchers = append(launchers, row.RawRuns.Launchers...)
		valueOptions = append(valueOptions, row.RawRuns.ValueOptions...)
		harmless = append(harmless, row.RawRuns.HarmlessOptions...)
	}
	option := `[-+]` + rawRunWordCharacters + `[[:space:]]+`
	if len(valueOptions) > 0 {
		option = `(` + strings.Join(valueOptions, "|") + `)[[:space:]]+` + rawRunWordCharacters + `[[:space:]]+|` + option
	}
	gap := wordGapPattern + `(` + option + `)*`
	alternatives := make([]string, len(prefixes))
	for i, prefix := range prefixes {
		words := strings.Fields(prefix)
		for j, word := range words {
			words[j] = rawRunWord(word, hub)
		}
		alternatives[i] = strings.Join(words, gap)
	}
	launched := ""
	if len(launchers) > 0 {
		for i, launcher := range launchers {
			launchers[i] = strings.Join(strings.Fields(regexp.QuoteMeta(launcher)), gap)
		}
		launched = `((` + strings.Join(launchers, "|") + `)` + gap + pathPrefixPattern + `)*`
	}
	// The last word may carry a suffix such as the @latest of vitest@latest.
	wordTail := `([^A-Za-z0-9_./[:space:]` + unquotedWordBreakers + `-]` + rawRunWordCharacters + `)?`
	otherWord := notWordFrom(`[:space:]`+unquotedWordBreakers, harmless, "")
	return commandPositionPattern() + launched + `(` + strings.Join(alternatives, "|") + `)` + wordTail +
		`([[:space:]]+` + otherWord + `)*[[:space:]]*` + unquotedWordRunEnd()
}

// rawRunWord returns a grep -E pattern matching one word of a refused prefix.
// A script interpreter of one of hub's rows matches every interpreter of that row, such as python3.12 for python.
func rawRunWord(word string, hub []langtable.Row) string {
	for _, row := range hub {
		if slices.Contains(row.Files.ScriptInterpreters, word) {
			return `(` + strings.Join(row.Files.ScriptInterpreters, "|") + `)(\.[0-9]+)*`
		}
	}
	return regexp.QuoteMeta(word)
}

// wholeCommandRefusal opens every steer, plain and per engine.
// A guard deny refuses the whole shell command, so none of its other parts ran either.
// The row's own text follows it and names the refused part, so the agent runs again only the parts it still needs.
const wholeCommandRefusal = "Nothing in this command ran: the guard refuses the whole command for one part, so run the parts you still need again without it. The refused part: "

// openSteersWithWholeCommandRefusal prefixes every steer of rows, plain and per engine, with wholeCommandRefusal.
// Notices stay as they are, since a notice announces a guard before any command runs.
func openSteersWithWholeCommandRefusal(rows []Row) []Row {
	for i := range rows {
		rows[i].Steer = wholeCommandRefusal + rows[i].Steer
		for engine, text := range rows[i].EngineTexts {
			if text.Steer != "" {
				text.Steer = wholeCommandRefusal + text.Steer
				rows[i].EngineTexts[engine] = text
			}
		}
	}
	return rows
}

// forbiddenSteerChars are characters that would corrupt steer text in JSON or shell quoting layers (checked by a test).
const forbiddenSteerChars = `'"\`

// forbiddenNoticeChars extends forbiddenSteerChars with line breaks,
// since the assembled notice rides one command-line argument that is typed with tmux send-keys.
const forbiddenNoticeChars = forbiddenSteerChars + "\n\r"

// gateRuleAnswers is the part of the gate rule that says what two answers of a gate call mean.
// Each of its sentences ends in a period.
// A result for a tree changed during the run, or for a project that ran no test, checks nothing of what it was run for.
const gateRuleAnswers = " A result whose stderr says the tree changed since the run started is for the earlier tree, so run the same command again for the current one. A gate line saying a tier ran no test of a project means none of the tests of that project ran, so a pass covers none of them: when your change needs those tests, take the way forward that line names."

// Rows returns a fresh slice of the shell guard rows in table order.
// foreground is the engine's phrase for running a long command in the foreground.
// refuseRaw lists the command prefixes the hub refuses to run raw;
// a non-empty list adds the refuse-raw row, which reads the launchers and options of the hub's rows.
// hub holds the rows of the hub's languages, in any order, each a row of the language table languages.
// A hub whose every row lists a source extension adds the foreign-script row,
// unless languages leaves the hub no interpreter to refuse.
// A stray naming a root adds the lym directory row.
func Rows(foreground string, refuseRaw []string, stray StrayLymDirs, languages langtable.Table, hub ...langtable.Row) []Row {
	rawGoSteer := "raw module-wide, tmux-tier and llm-tier go runs are refused here." + compileCheckSentence(refuseRaw) + " Gate rule: run lym gate test in the foreground " + foreground + ", never in the background, for example lym gate test ./internal/x, and use its --tier flag for a tier. When lym gate test or lym gate card-verify answers done: false, run the same command again in a turn that does nothing else, so the prompt cache stays warm between calls." + gateRuleAnswers + " Run every other check in the foreground too, and never cd into the directory you already work in. The slot, strand, prebuilt-binary and own-call environment variables belong to lym, and a command setting or reading any of them is refused"
	rows := rowsBeforeRefuseRaw(rawGoSteer)
	if len(refuseRaw) > 0 {
		rows = append(rows, refuseRawRow(foreground, refuseRaw, hub))
	}
	rows = append(rows, rowsAfterRawGo()...)
	if knowsEveryLanguage(hub) {
		rows = append(rows, foreignScriptRows(languages, hub)...)
	}
	rows = append(rows, readOnlyRows()...)
	rows = append(rows, forkTargetRow())
	if stray.Root != "" {
		rows = append(rows, strayLymDirsRow(stray))
	}
	return openSteersWithWholeCommandRefusal(rows)
}

// compileCheckForms are the package-scoped compile checks offered in place of a refused ./... or all run.
var compileCheckForms = []string{"go build ./internal/x", "go vet ./internal/x"}

// compileCheckSentence returns the raw go steer's sentence, with its leading space,
// naming each compile check no refuseRaw prefix refuses, so the steer never offers a refused command;
// it returns "" when the prefixes refuse every one.
func compileCheckSentence(refuseRaw []string) string {
	var allowed []string
	for _, form := range compileCheckForms {
		if !refusedRaw(form, refuseRaw) {
			allowed = append(allowed, form)
		}
	}
	if len(allowed) == 0 {
		return ""
	}
	return " A compile check names its packages, as in " + strings.Join(allowed, " or ") + ", never ./... or all."
}

// refusedRaw reports whether a refuseRaw prefix refuses command, that is whether the prefix's words open command's words.
func refusedRaw(command string, refuseRaw []string) bool {
	words := strings.Fields(command)
	for _, prefix := range refuseRaw {
		prefixWords := strings.Fields(prefix)
		if len(prefixWords) <= len(words) && slices.Equal(prefixWords, words[:len(prefixWords)]) {
			return true
		}
	}
	return false
}

// refuseRawRow returns the refuse-raw row over the listed prefixes, for a hub of the language rows hub.
func refuseRawRow(foreground string, refuseRaw []string, hub []langtable.Row) Row {
	forms := make([][]string, len(refuseRaw))
	for i, prefix := range refuseRaw {
		forms[i] = strings.Fields(prefix)
	}
	refused := "a raw " + strings.Join(refuseRaw, " or ") + " run is refused here"
	example := ""
	if targets := langtable.ExampleTargets(hub); len(targets) > 0 {
		example = ", for example lym gate test " + strings.Join(targets, " or ")
	}
	steer := refused + ". Gate rule: run lym gate test in the foreground " + foreground + ", never in the background, with --tier to name the tiers or --card to name a card" + example + ". When lym gate test or lym gate card-verify answers done: false, run the same command again in a turn that does nothing else, so the prompt cache stays warm between calls." + gateRuleAnswers
	return Row{
		// Installed for every run, the orch included, when the hub's gate config lists a prefix.
		// A guardrail, not a barrier: refuseRawPattern states what it lets through.
		Name:     "refuse-raw",
		Patterns: []string{refuseRawPattern(refuseRaw, hub)},
		Steer:    steer,
		// The notice names only what is refused and the scopes it adds.
		Notice: refused + "; run it through lym gate test, with --tier to name the tiers or --card to name a card.",
		Switch: SwitchNone,
		Forms:  forms,
	}
}

// rowsBeforeRefuseRaw returns the python and raw go rows, the rows that precede the refuse-raw row.
func rowsBeforeRefuseRaw(rawGoSteer string) []Row {
	return []Row{
		{
			// A guardrail, not a barrier.
			// The pattern lets through python as an argument and python behind eval.
			// It lets through python after a prefix it does not list (command, nice, setsid).
			// It lets through python launched by a launcher such as py or uv run.
			// It falsely denies python after a separator inside a quote commandPositionPattern misreads.
			Name:        "python",
			Patterns:    []string{pythonCommandPattern()},
			Steer:       steerPythonDeny,
			Notice:      noticePythonDeny,
			Switch:      SwitchDenyPython,
			Forms:       [][]string{{"python"}, {"python3"}},
			EngineTexts: map[string]EngineText{engineCodex: {Steer: codexSteerPythonDeny}},
		},
		{
			// Installed for every run, the orch included, so no session reaches the gate slots around lym gate test.
			// A guardrail, not a barrier: rawGoCommandPattern states what it lets through and what it falsely denies.
			Name:     "raw-go",
			Patterns: []string{rawGoCommandPattern()},
			Steer:    rawGoSteer,
			Notice:   rawGoSteer + ".",
			Switch:   SwitchNone,
		},
	}
}

// rowsAfterRawGo returns the rows that follow the raw go and refuse-raw rows.
func rowsAfterRawGo() []Row {
	return []Row{
		{
			// Installed for every run, the orch included, with no config key, so every session edits through the Edit tool, which takes only a file read with Read.
			// A guardrail, not a barrier.
			// An edit behind a script file, awk, cp or mv, or behind find -exec passes.
			// An interpreter script is refused only when given in the command and holding a call fileWriteCallPattern names.
			// One written to a file and run, piped in other than from a heredoc on its line, or run by another interpreter passes.
			// So does a heredoc piped into the interpreter inside a shell -c script.
			// So does one that writes through a call outside fileWriteCallPattern, such as a rename or a copy.
			// So does an open whose write mode follows parentheses nested more than one level deep.
			// A script writing to standard output through a write method, such as sys.stdout.write, is falsely denied.
			// Any single-dash flag word ending in c, e, r, p or E, such as node -r or perl -c, counts as an inline script flag.
			// A write-call spelling later in the command after such a word is thus falsely denied, a script-file run included.
			// A redirect into a quoted target that holds a space passes, and so does a double-quoted one in a double-quoted script.
			// So does a redirect into a file whose extension sourceFilePattern does not name.
			// So does an edit or a redirect after a heredoc with no closing line.
			// Inside a shell -c script, one on a later line of that script passes after a heredoc closed in it.
			// One also passes after two heredoc operators on one line, a delimiter word that opens with a digit or a dash,
			// a quoted delimiter word holding a space or a breaker of unquoted words,
			// or a closing word that holds anything but letters, digits, _, . and -.
			// It falsely denies a matching spelling after a separator inside a quote commandPositionPattern misreads.
			// For a delimiter word outside heredocDelimiterWords, a line holding a bare word alone is taken for the closing line.
			// A later body line or quoted text is then falsely denied, prose included, if an edit or source redirect opens it.
			// So is one after a tab-indented line holding the listed word of a << operator, and after a << that shifts by a name.
			Name:        "shell-edit",
			Patterns:    []string{shellEditPattern()},
			Steer:       steerShellEditDeny,
			Notice:      noticeShellEditDeny,
			Switch:      SwitchNone,
			Forms:       [][]string{{"sed", "-i"}, {"perl", "-i"}, {"perl", "-pi"}, {"ruby", "-i"}},
			EngineTexts: map[string]EngineText{engineCodex: {Steer: codexSteerShellEditDeny, Notice: codexSteerShellEditDeny + "."}},
		},
		{
			// Refuses before Claude Code raises its statically-unresolvable-target dialog,
			// which shows even in bypass mode and stalls an unwatched run.
			// Installed for every run, the orch included, with no config key.
			// A guardrail: find -delete, xargs rm with no $, a script file and the special parameters $$, $?, $# and $! pass.
			Name:     "computed-rm",
			Patterns: []string{computedRmPattern()},
			Steer:    steerComputedRmDeny,
			Notice:   noticeComputedRmDeny,
			Switch:   SwitchNone,
		},
		{
			// Installed for every run, the orch included, with no config key.
			// A guardrail, not a barrier.
			// Eval, a shell variable and systemctl start or isolate of a sleep target pass.
			// So do other sleep routes such as busctl or dbus-send on the system bus and rtcwake.
			// A matching spelling after a separator inside a quote commandPositionPattern misreads is falsely denied.
			Name:     "machine-sleep",
			Patterns: []string{sleepCommandPattern()},
			Steer:    steerSleepDeny,
			Notice:   noticeSleepDeny,
			Switch:   SwitchNone,
			Forms: [][]string{
				{"systemctl", "sleep"},
				{"systemctl", "hibernate"},
				{"systemctl", "suspend"},
				{"systemctl", "hybrid-sleep"},
				{"systemctl", "suspend-then-hibernate"},
			},
		},
		{
			// Installed for every run, the orch included, with no config key,
			// so no session hands work to an agent whose work shows in no pane.
			// A guardrail, not a barrier.
			// A launch behind a script file passes.
			// A claude subcommand, or a command launched through one,
			// taking a single-dash flag word holding p of its own is falsely denied.
			// So is a matching spelling after a separator inside a quote commandPositionPattern misreads.
			Name:        "headless-claude",
			Patterns:    []string{headlessClaudeCommandPattern()},
			Steer:       steerHeadlessClaudeDeny,
			Notice:      noticeHeadlessClaudeDeny,
			Switch:      SwitchNone,
			Forms:       [][]string{{"claude", "-p"}, {"claude", "--print"}},
			EngineTexts: map[string]EngineText{engineCodex: {Steer: codexSteerHeadlessClaudeDeny, Notice: codexSteerHeadlessClaudeDeny + "."}},
		},
		{
			// Installed for every run, the orch included, with no config key, so no agent moves another machine hold to this one.
			// A guardrail, not a barrier.
			// A written script and a variable-spelled flag pass.
			// A matching spelling after a separator inside a quote commandPositionPattern misreads is falsely denied.
			Name:     "adopt-take-hold",
			Patterns: []string{adoptTakeHoldCommandPattern()},
			Steer:    steerAdoptTakeHoldDeny,
			Notice:   noticeAdoptTakeHoldDeny,
			Switch:   SwitchNone,
			Forms:    [][]string{{"lym", "adopt", "--take-hold"}},
		},
		{
			// Installed for every run, the orch included, with no config key.
			// So no agent opts a machine in, admits one, lets a removed machine in again or changes a kept-off language row.
			// A guardrail, not a barrier.
			// A written script and a variable-spelled word pass.
			// A matching spelling after a separator inside a quote commandPositionPattern misreads is falsely denied.
			Name:     "peer-grant",
			Patterns: []string{peerGrantCommandPattern()},
			Steer:    steerPeerGrantDeny,
			Notice:   noticePeerGrantDeny,
			Switch:   SwitchNone,
			Forms: [][]string{
				{"lym", "peer", "join"}, {"lym", "peer", "keep-off"},
				{"lym", "peer", "forget"}, {"lym", "peer", "admit"}, {"lym", "peer", "block", "--remove"},
			},
		},
		{
			// Installed for every run, the orch included, with no config key.
			// So no agent widens what a tent opens, or agrees to a login or a command outside the tents.
			// A guardrail, not a barrier.
			// A written script, a variable-spelled word and a yes typed at the prompt of a terminal pass.
			// A tenter approve that only lists what waits is refused with the rest.
			// `lym tent status` lists that, bar a login or a command outside the tents added to a running camp's policy.
			// A matching spelling after a separator inside a quote commandPositionPattern misreads is falsely denied.
			Name:     "tent-yes",
			Patterns: []string{tentYesCommandPattern()},
			Steer:    steerTentYesDeny,
			Notice:   noticeTentYesDeny,
			Switch:   SwitchNone,
			Forms:    [][]string{{"tenter", "approve"}, {"tenter", "up", "--yes"}},
		},
		{
			// Installed for every run on every engine and for every role, interactive sessions included.
			// Only a launch spec that sets AllowRawTmux leaves it out.
			// A tmux server or a script started from the shell outlives the command.
			// It runs outside the memory scope lym gives each test binary.
			// A script with its input on an endless stream queues that input in memory without bound.
			// A guardrail, not a barrier.
			// A launch behind a script file, eval or setsid passes, and so does one spelled through a variable.
			// A program named script or tmux under another directory, such as tools/script, is falsely denied.
			// So is a matching spelling after a separator inside a quote commandPositionPattern misreads.
			Name:     "tmux-script",
			Patterns: []string{tmuxScriptCommandPattern()},
			Steer:    steerTmuxScriptDeny,
			Notice:   noticeTmuxScriptDeny,
			Switch:   SwitchDenyRawTmux,
		},
		{
			// Installed for every run, the orch included, with no config key.
			// The session bus starts units and scopes outside lym's process tree and its memory caps.
			// A guardrail, not a barrier.
			// A launch behind a script file, eval or a variable passes.
			// So do systemctl --user, and busctl, dbus-send, qdbus and qdbus6 on the system bus.
			// The dbus-send, qdbus and qdbus6 forms stand for the call without --system, which a token sequence cannot spell.
			// A matching spelling after a separator inside a quote commandPositionPattern misreads is falsely denied.
			Name:     "session-bus",
			Patterns: []string{sessionBusCommandPattern()},
			Steer:    steerSessionBusDeny,
			Notice:   noticeSessionBusDeny,
			Switch:   SwitchNone,
			Forms:    [][]string{{"systemd-run"}, {"busctl", "--user"}, {"dbus-send"}, {"gdbus"}, {"qdbus"}, {"qdbus6"}},
		},
		{
			// Installed for every run, the orch included, with no config key.
			// It refuses a hub's own server as well as another hub's, since a session reaches its hub through lym's verbs.
			// A guardrail, not a barrier.
			// A launch behind a script file, eval or a variable passes, and so does a socket reached through TMUX or a symlink.
			// So does a quoted socket path with a space in a directory name.
			// A matching spelling after a separator inside a quote commandPositionPattern misreads is falsely denied.
			Name:     "hub-tmux-server",
			Patterns: []string{hubTmuxServerCommandPattern()},
			Steer:    steerHubTmuxServerDeny,
			Notice:   noticeHubTmuxServerDeny,
			Switch:   SwitchNone,
		},
		{
			// Installed for every run, the orch included, with no config key.
			// A static pattern cannot tell a pushed commit from an unpushed one, so every amend is refused.
			// A guardrail, not a barrier.
			// A script file, a git alias, eval and a flag spelled through a variable pass.
			// A matching spelling after a separator inside a quote commandPositionPattern misreads is falsely denied.
			// So is --amend as the unquoted value of another flag, as in git commit -m --amend.
			Name:     "amend",
			Patterns: []string{amendCommandPattern()},
			Steer:    steerAmendDeny,
			Notice:   noticeAmendDeny,
			Switch:   SwitchNone,
			Forms:    [][]string{{"git", "commit", "--amend"}},
		},
		llmCreditRow(),
		pushRow(),
		handPushRow(),
		scratchCdRow(),
		{
			// Installed only for a launch spec that sets DenyPublish.
			// A guardrail, not a barrier.
			// A script file or hub passes.
			// So does a flag word between gh and its command.
			// So does a gh api call that writes by an implied POST with field flags.
			// So does a GraphQL mutation read from a file.
			// A gh spelling after a separator inside a quote commandPositionPattern misreads is falsely denied.
			// So is a gh pr review short-flag cluster whose attached body holds an a or an r.
			// So is a gh api, gh pr view or gh pr list call that holds a comment word for another reason, such as a file path.
			// A comment read behind a query file, a node id or another program, such as curl, passes.
			// A gh api call with an unbalanced apostrophe before its mutation or comment word passes.
			// A lym verb that pushes the task branch reaches origin from the session too.
			// lym fabric push is one, and so is the detached both-sides push a run-record commit fires.
			Name:     "publish",
			Patterns: []string{publishCommandPattern()},
			Steer:    steerPublishDeny(),
			Notice:   steerPublishDeny() + ".",
			Switch:   SwitchDenyPublish,
		},
	}
}

// checkTexts returns an error naming the first row whose steer, plain or an engine's,
// holds a character the JSON payload or the quoted hook command cannot carry,
// or whose notice holds one the one-line launch argument cannot.
func checkTexts(rows []Row) error {
	for _, row := range rows {
		texts := []EngineText{{Steer: row.Steer, Notice: row.Notice}}
		for _, engine := range slices.Sorted(maps.Keys(row.EngineTexts)) {
			texts = append(texts, row.EngineTexts[engine])
		}
		for _, text := range texts {
			if strings.ContainsAny(text.Steer, forbiddenSteerChars) {
				return fmt.Errorf("shellguard: row %q: steer text contains a forbidden character (one of %q), which would break the JSON payload or the echo hook command: %q", row.Name, forbiddenSteerChars, text.Steer)
			}
			if strings.ContainsAny(text.Notice, forbiddenNoticeChars) {
				return fmt.Errorf("shellguard: row %q: notice text contains a forbidden character (one of %q), which would break the one-line launch argument: %q", row.Name, forbiddenNoticeChars, text.Notice)
			}
		}
	}
	return nil
}
