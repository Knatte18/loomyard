// Package shellguard is the one neutral table of every guard lym installs against shell commands an agent runs.
// A row carries what the guard matches and the deny reason shown to the agent.
// It also carries the sentence announcing it in the session's system prompt and the config switch it hangs on.
// A new guard on a shell command is a new row here, never a check of an engine's own, and every engine renders every row.
//
// The payload contract is part of the table's interface:
// every pattern is a grep -E pattern matched against a JSON payload, as the PreToolUse payloads of Claude and Codex are.
// The payload's shell command is a JSON string value under a "command" key.
// An engine renders the rows against a payload of that shape, or the table and this contract change with it.
// A pattern may hold a single quote.
// An engine therefore quotes each pattern for its shell rather than wrapping it in bare single quotes.
// Most patterns open with the same long text;
// SharedPatterns returns it, so an engine whose launch bounds the size of its hooks can pass it once.
//
// Most processes that import the package render no row, so loading it builds no pattern and checks no text.
// A pattern put together from others is a function that builds it once, at its first call.
// Calls at the same time are safe.
//
// A command-shaped row reads the command from the start of the "command" value as the shell would, one unit at a time:
// unquoted text, an escaped character, a single-quoted string, a double-quoted string, a comment and a closed heredoc.
// It matches its command word only in command position reached that way.
// The start of a case arm's commands and of a $( substitution in a double-quoted string are such positions.
// The words of the refused command may stand on lines a backslash continues.
// Not every gap crosses such a line.
// The gap between two words of a shell -c before its script crosses none.
// Nor does the one between git -C and its directory.
// The same holds after an option in the refuse-raw row, and between a > and its target.
// An assignment, a shell keyword that opens a command, such as do and then, and !, { or a common wrapper may come first.
// The wrappers are env, exec, nohup, sudo, time, timeout and xargs, with flags and their values.
// The script of a sh, bash, dash, ksh or zsh -c in command position is read the same way, one level deep.
// A guard thus refuses inside the script what it refuses outside it,
// and the agent gets the row's way forward rather than an engine dialog.
// Text inside other quotes, a comment, a heredoc body or another payload field does not trip it.
// The exception is a quote the scan misreads.
// Every row skips a closed heredoc's body and reads the lines after its closing line, a shell -c script there included.
// A guard thus refuses a command on the line after a heredoc that writes its script or its message.
// It does not read the later lines of a shell -c script after a heredoc closed inside that script.
// It reads nothing after two heredoc operators on one line.
// Nor does it read after a delimiter word that opens with a digit or a dash.
// The same holds for a quoted delimiter word with a space in it.
// So it does for a closing word holding anything but letters, digits, _, . and -.
// It ties the closing line to the operator's word for a closed set of common words, such as EOF.
// For another word a line holding a bare word alone closes the body,
// so a later body line that opens with a refused spelling is falsely denied.
// A substitution inside a double-quoted string is not read when backticks spell it or a < stands before it there,
// so the text of a heredoc given as a commit message trips no row.
// Nor is one read in a double-quoted string of a shell -c script.
// A command after a < before a quote or a backslash, as in <"f" or <<<"f", passes too.
// The shell-edit row also refuses a python, perl, ruby, node or php run given its script in the command:
// through an inline script flag such as -c or -e, or a heredoc or here-string on its command.
// At the top level only, it also refuses a heredoc whose operator line pipes into such a run.
// It refuses such a run only when the rest of the command string holds a file write call from a closed list.
// The list holds calls such as .write(, writeFileSync and an open with a write mode.
// The rest of the string is read past every quote and line, so a write call in a later command is falsely denied.
// A single-dash flag word ending in c, e, r, p or E counts as an inline script flag, node -r and perl -c included.
// Such a later write call is thus denied even when the interpreter runs a script file.
// Every row is a guardrail over static text and not a barrier;
// each pattern's comment states what it lets through and what it falsely denies.
//
// A row's patterns combine by AND alone, and grep -E has no negation.
// A row states an exception inside the pattern that matches the command.
// One such exception refuses a command unless it carries a flag.
// A separate pattern that must not match would be matched anywhere in the payload,
// so a second command carrying the flag would let a refused first command through.
// Under that exception, only the flag, reached through unquoted words of the same command, stops the match,
// so a command the pattern cannot read is refused.
//
// Every steer, plain and per engine, opens with one shared clause:
// nothing in the command ran, since a deny refuses the whole command for one part,
// so the agent runs again only the parts it still needs.
// The row's own text follows the clause and names the refused part.
// No notice carries the clause, since a notice announces a guard before any command runs.
//
// The gate rule says how to run lym gate test and what its answers mean.
// It is stated once in the system prompt, in the raw go row's notice;
// the refuse-raw row's notice names only what it refuses.
// The steers of the raw go and refuse-raw rows each carry the full rule, so a denied call has the way forward at hand.
// The refuse-raw row refuses each prefix the hub lists, also behind a launcher the hub's language rows name.
// It lets a call through that carries one of those rows' harmless options, such as --help.
// Such a call runs no test a gate runs.
// The raw go row's steer and notice also name a package-scoped go build or go vet as the compile check.
// Each is named only while no refuse-raw prefix refuses it.
// The edit rule, reading a file with Read and changing it with Edit or Write, is stated likewise:
// once in the system prompt, in the shell-edit row's notice;
// and in full in the steers of the shell-edit and python rows.
// It also names lym quarry reencode for a file that is not UTF-8, which the edit tools refuse.
// The python row's notice names a version check as refused.
// Agents otherwise probe for Python before choosing how to edit.
// Its steer and notice both give the reason: Python differs from machine to machine and is often slow.
// They also give the way forward for work that needs Python itself:
// the agent says so to the operator or its parent, who can turn the switch off for the hub.
// The switch lifts the python row alone;
// where the foreign-script row refuses Python, the steer has the session ask its parent and name the need in its report.
// The computed-path rm row's steer and notice name a literal path relative to the working directory as the way forward.
// An operator's permission settings can deny rm -rf on every absolute path, which no row here decides.
// The headless claude row's steer and notice name a subagent through the Agent tool as the way to hand work off.
// A subagent's work shows in the session's own pane, and a headless session's shows in none.
//
// The plain steer and notice name Claude's tools.
// A row whose text names a tool another engine lacks carries that engine's own text in EngineTexts.
// EngineTexts is keyed by the engine's registry name.
// SteerFor and NoticeFor return that text, or the plain text for an engine without one.
//
// A row hangs on a Switch.
// A SwitchNone row is installed for every run, and so is a SwitchDenyPython row.
// The hub's current shuttle config applies to it on each matching call, and its notice follows the config at launch.
// SwitchDenyPublish, which the publish row hangs on, is turned on only by a launch spec.
// Only the session that sets it cannot run a gh call outside what the row's table lets through:
// reads, comments, and title and body edits.
// It also refuses a gh read of comments, reviews, a timeline or events, whose authors gh leaves unsorted.
// The way forward is lym loom pr-comments, which sorts them by whether the hub trusts the author.
// A new gh subcommand is refused until listed.
// The push row, a SwitchNone row, refuses git push whatever the destination.
// A raw push passes no check for secrets.
// Its way forward is a plain commit:
// lym pushes the commits of a run after that check, and one made outside a run may stay unpushed.
// A session that pushes by hand runs lym fabric git-push, which makes the same check.
// The hand push row refuses that verb, and hangs on SwitchDenyPush.
// That switch is on for every run whose launch spec does not set `AllowPush`.
// SwitchReadOnly, which the read-only rows hang on, is turned on only by a launch spec.
// The session that sets it may only read and write its one output file.
// The read-only lym row refuses every lym verb but the listed reads, and lym config unless it carries --resolved.
// The read-only git row refuses every git subcommand but the listed reads.
// It also refuses a git branch that creates, moves, copies or deletes.
// The read-only write row refuses an output redirect to anything but /dev/null or a fd duplication.
// It also refuses in-place sed, perl and ruby, and the commands that change files.
// A new lym verb or git subcommand is refused until listed.
// These rows do not cover an engine's edit tools.
// SwitchForkTarget, which the fork target row hangs on, is on for a launch spec that sets `ForkTargetDir`.
// The row refuses a write into any path without a `.scratch` directory in it, and a git write in the current repository.
// It refuses only a call whose payload names a fork as the caller, so the session itself and a fresh subagent pass.
// An engine whose payload names no caller leaves the switch off.
// A SwitchDenyRawTmux row is installed and announced for every run whose launch spec does not set `AllowRawTmux`.
// The tmux and script row hangs on it, so an interactive session carries it too.
// A tmux server or a script an agent starts outlives the command and every memory cap,
// and the row's way forward is a tmux-tier test run through `lym gate test --tier`.
//
// The foreign-script row hangs on SwitchDenyForeignScripts.
// It is added only when Rows is told the hub's language rows and each lists source extensions;
// a hub with a row that lists none holds a language the table does not know, and keeps every interpreter.
// Rows is told the language table those rows belong to as well.
// It refuses a run session a script interpreter of a language other than the repository's:
// every one the table lists, a row's or an unrowed one, that no row of the hub lists.
// Its way forward is lym's verbs, jq, grep or awk, or a helper in a language of the repository,
// and a figure no lym verb reports goes into the run's report for the orch to file as a note.
// A task that names a refused program lifts nothing:
// the steer has the session ask its parent to record that the step is dropped or run outside the run.
//
// The scratch cd row, a SwitchNone row, refuses a cd or pushd through a `.scratch` directory.
// That directory is a link into lym's records, where the shell would stay for every later relative command.
// Its way forward is git -C or env -C with the path.
//
// The peer grant row, a SwitchNone row, refuses lym peer join, keep-off, forget, admit and block --remove.
// Only the operator opts a machine in, admits one, lets a removed machine in again or changes a kept-off row.
// The operator does so from a shell outside any lym session.
// A plain lym peer block and lym peer leave pass, since they only close.
//
// The tent-yes row, a SwitchNone row, refuses tenter approve and tenter up with --yes.
// It refuses tenter approve also when that would only list what waits.
// Only the operator agrees to what a tent opens.
// A plain tenter up passes.
// lym tent status lists what waits,
// but no login or command outside the tents that was added to the policy of a running camp.
//
// The LLM credit row, a SwitchNone row, refuses a git commit whose command text holds an LLM credit line.
// Such a line is a Co-Authored-By line naming Claude, Anthropic, Codex or OpenAI, or a Claude-Session line.
// The line may stand anywhere in the commit's command string.
// A Co-Authored-By line naming a person passes, and so does a message file the command only names.
// Its notice tells the agent never to add such a line.
//
// SwitchNone rows close the routes out of lym's process tree that a session's own tmux servers leave open.
// The session bus row refuses systemd-run, busctl --user, gdbus, and a dbus-send, qdbus or qdbus6 without --system.
// The user session bus they reach starts processes outside every memory cap.
// lym's own use of the bus never meets a row.
// The hub tmux server row refuses a tmux -L or -S aimed at a server named as lym names every hub's,
// so a session that may start tmux servers of its own still reaches no hub's agents.
//
// The lym directory row, a SwitchNone row, is added only when Rows is told a worktree root that is not its anchor.
// lym keeps its _lym and .lym directories under the anchor alone,
// so the row refuses a shell write, create or move into either directory at that root.
// Its way forward names the same path under the anchor.
// A remove, and a move out of such a directory, pass, since either clears the misplaced path.
package shellguard
