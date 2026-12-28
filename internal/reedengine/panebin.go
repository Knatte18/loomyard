// panebin.go owns the pane-binary seam: `lym` in a strand pane or detached window resolves to the binary that spawned it.
// It composes the strand launch line, the window command and the shell lines the key and mouse bindings run,
// and it owns the per-strand launch script, so a pane types a short source statement instead of the full line.

package reedengine

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/standalonestate"
)

// paneBinPrelude returns the statements that prepend exe's parent directory to PATH and export LYM_BIN as exe,
// on sh's dialect.
// The prepend is unconditional, with no guard against the directory already being on the pane's PATH:
// nothing accumulates across relaunches or resumes, because every strand pane is a fresh pane with a fresh shell.
// The one nesting case, a pane whose command itself spawns another strand pane,
// produces a duplicate PATH entry, which resolves identically.
func paneBinPrelude(sh shell.Shell, exe string) string {
	return sh.Chain(sh.PrependPathEntry(filepath.Dir(exe)), sh.ExportEnv(agentname.LymBinEnv, exe))
}

// nameExports returns the statements exporting the strand's full name on sh's dialect.
// It also exports the worktree's parent when parent is non-empty.
// An empty name exports nothing, so a strand with no formed name never sees an empty LYM_STRAND_NAME.
func nameExports(sh shell.Shell, name, parent string) string {
	var parts []string
	if name != "" {
		parts = append(parts, sh.ExportEnv(agentname.StrandNameEnv, name))
	}
	if parent != "" {
		parts = append(parts, sh.ExportEnv(agentname.ParentEnv, parent))
	}
	return sh.Chain(parts...)
}

// envExports returns the statements exporting vars in name order on sh's dialect, empty when vars holds none.
func envExports(sh shell.Shell, vars map[string]string) string {
	parts := make([]string, 0, len(vars))
	for _, name := range slices.Sorted(maps.Keys(vars)) {
		parts = append(parts, sh.ExportEnv(name, vars[name]))
	}
	return sh.Chain(parts...)
}

// paneEnvExports returns the statements exporting the variables from the geometry's PaneEnv, on sh's dialect.
// It returns empty when PaneEnv is nil or returns none.
// A failed read is only logged and exports nothing, so the strand still launches.
// A .NET build-server switch is left out.
// The launch line exports those switches itself, and a hub value must not undo them.
func (e *Engine) paneEnvExports(sh shell.Shell, strandGUID string) string {
	if e.geom.PaneEnv == nil {
		return ""
	}
	vars, err := e.geom.PaneEnv()
	if err != nil {
		logger.Warn("reed: could not read the hub's env variables, launching strand pane without them", "strand", strandGUID, "err", err)
		return ""
	}
	vars = maps.Clone(vars)
	for _, v := range proc.BuildServerOffEnv {
		delete(vars, v.Name)
	}
	return envExports(sh, vars)
}

// buildServerExports returns the statements exporting the .NET build-server switches on sh's dialect.
// They keep any .NET build the strand's process runs from leaving MSBuild servers behind.
func buildServerExports(sh shell.Shell) string {
	parts := make([]string, 0, len(proc.BuildServerOffEnv))
	for _, v := range proc.BuildServerOffEnv {
		parts = append(parts, sh.ExportEnv(v.Name, v.Value))
	}
	return sh.Chain(parts...)
}

// composePaneLaunchLine returns the launch script's content, on sh's dialect:
// the pane-binary prelude, the build-server exports, the name exports, then launchCmd.
// An empty launchCmd yields the statements alone, with no trailing separator and no empty command fragment.
// executablePath returns the running process's own path.
// When that path does not resolve, or names the running test binary, the line has no prelude,
// while the build-server and name exports stay.
func composePaneLaunchLine(sh shell.Shell, executablePath func() (string, error), launchCmd, strandGUID, name, parent string) string {
	prelude := ""
	exe, err := selfexec.ResolveLymBinary(executablePath)
	if err != nil {
		logger.Warn("reed: could not resolve this binary, launching strand pane with no lym-bin prelude", "strand", strandGUID, "err", err)
	} else {
		prelude = paneBinPrelude(sh, exe)
	}
	return sh.Chain(prelude, buildServerExports(sh), nameExports(sh, name, parent), launchCmd)
}

// composeWindowCommand returns the shell line a detached reed window runs:
// the pane-binary prelude, then `lym` invoked with lymArgs, each quoted, on sh's dialect.
// No strand name exports, since a window is not a strand.
// An executable path that does not resolve, or names the running test binary, is only logged,
// and the window then opens with no prelude.
func composeWindowCommand(sh shell.Shell, executablePath func() (string, error), lymArgs []string) string {
	prelude := ""
	exe, err := selfexec.ResolveLymBinary(executablePath)
	if err != nil {
		logger.Warn("reed: could not resolve this binary, opening window with no lym-bin prelude", "err", err)
	} else {
		prelude = paneBinPrelude(sh, exe)
	}
	words := make([]string, 0, len(lymArgs)+1)
	words = append(words, sh.Invoke("lym"))
	for _, arg := range lymArgs {
		words = append(words, sh.Quote(arg))
	}
	return sh.Chain(prelude, strings.Join(words, " "))
}

// pinnedLym is what a shell line pinned on a tmux server runs, and the dialect the line is written in.
// Its paths are absolute, so a line names the `lym` that pinned it, never the one PATH resolves.
type pinnedLym struct {
	sh shell.Shell
	// exe is the lym binary, socketPath the server's socket and tmuxPath the tmux binary.
	exe, socketPath, tmuxPath string
}

// escapeFormat doubles each # of text, which keeps tmux's format expansion from touching it.
func escapeFormat(text string) string {
	return strings.ReplaceAll(text, "#", "##")
}

// invocation returns the word that runs the binary, for a line tmux format-expands.
func (l pinnedLym) invocation() string {
	return escapeFormat(l.sh.Invoke(l.exe))
}

// quoted returns token quoted as one word, for a line tmux format-expands.
func (l pinnedLym) quoted(token string) string {
	return escapeFormat(l.sh.Quote(token))
}

// clientCommand returns the line that runs the binary with args, then the socket, the tmux path and the acting client.
// tmux format-expands the line, so an argument may hold a format, and the client's name is one.
func (l pinnedLym) clientCommand(args ...string) string {
	words := append([]string{l.invocation()}, args...)
	words = append(words,
		"--socket", l.quoted(l.socketPath),
		"--tmux", l.quoted(l.tmuxPath),
		"--client", "#{q:client_name}",
	)
	return strings.Join(words, " ")
}

// quietAfter returns the line that runs changeDir and then command, whose output it discards.
// The line ends with status zero, so tmux opens no view mode whatever command does.
func (l pinnedLym) quietAfter(changeDir, command string) string {
	return l.sh.Chain(changeDir, l.sh.DiscardOutput(command), l.sh.ExitSuccess())
}

// changeDir returns the statement that changes into the directory the session option dirOption holds, without output.
// The option holds the directory already quoted in the line's dialect, so its word stays unquoted.
func (l pinnedLym) changeDir(dirOption string) string {
	return l.sh.DiscardOutput(l.sh.ChangeDirToWord("#{" + dirOption + "}"))
}

// changeDirOrEnd returns the same statement, which ends the line with status zero when the directory cannot be entered.
func (l pinnedLym) changeDirOrEnd(dirOption string) string {
	return l.sh.OrElse(l.changeDir(dirOption), l.sh.ExitSuccess())
}

// composeSwitchCommand returns the shell line a key binding's run-shell runs to move the client one session along:
// to the next one when next is true, else to the previous one.
// The line runs `reed switch` with the socket and tmux paths and the key-press client.
func composeSwitchCommand(lym pinnedLym, next bool) string {
	direction := "--prev"
	if next {
		direction = "--next"
	}
	words := []string{
		lym.invocation(), "reed", "switch", direction,
		"--socket", lym.quoted(lym.socketPath),
		"--client", "#{q:client_name}",
		"--tmux", lym.quoted(lym.tmuxPath),
	}
	return strings.Join(words, " ")
}

// composeFollowCommand returns the shell line the follow button's run-shell runs to jump back to the run.
// The line runs `reed follow` with the socket and tmux paths and the clicking client's session.
// #{q:session_name} is its own unquoted word, so the session reaches the verb as one quoted argument.
func composeFollowCommand(lym pinnedLym) string {
	words := []string{
		lym.invocation(), "reed", "follow",
		"--socket", lym.quoted(lym.socketPath),
		"--session", "#{q:session_name}",
		"--tmux", lym.quoted(lym.tmuxPath),
	}
	return strings.Join(words, " ")
}

// composeButtonCommand returns the shell line the click binding runs for a button range.
// The line changes into the session's run directory, then runs `reed button`.
// It carries the socket and tmux paths and the clicked session, range and client.
// The run directory rides in the line because run-shell format-expands its command but not its start directory.
// tmux opens no view mode whatever the line does, a gone run directory included.
func composeButtonCommand(lym pinnedLym) string {
	words := []string{
		lym.invocation(), "reed", "button",
		"--socket", lym.quoted(lym.socketPath),
		"--tmux", lym.quoted(lym.tmuxPath),
		"--session", "#{q:session_name}",
		"--range", "#{q:mouse_status_range}",
		"--client", "#{q:client_name}",
	}
	return lym.quietAfter(lym.changeDir(buttonDirOption), strings.Join(words, " "))
}

// composeSlackToggleCommand returns the shell line the click binding runs for a Slack toggle.
// The line changes into the session's run directory, then runs `slack toggle` with the clicked range, slack or away.
// It also carries the clicking client, so the verb can redraw its bar.
func composeSlackToggleCommand(lym pinnedLym) string {
	return lym.quietAfter(lym.changeDir(buttonDirOption), lym.clientCommand("slack", "toggle", "#{q:mouse_status_range}"))
}

// composeRemoteControlClickCommand returns the shell line the click binding runs for the RC button.
// The line changes into the session's run directory, then runs `orch rc-on`.
// That verb turns remote control on for the agent of the clicking client's active pane.
// The line also carries the clicking client, so the verb can find the pane and redraw.
func composeRemoteControlClickCommand(lym pinnedLym) string {
	return lym.quietAfter(lym.changeDir(buttonDirOption), lym.clientCommand("orch", RemoteControlOnVerb))
}

// composeAutonomyClickCommand returns the shell line the click binding runs for the auto toggle.
// The line changes into the session's orch directory, the worktree whose level the toggle shows,
// then runs the level-setting `beam` verb.
// The click's expansion picks the value after the one the toggle shows: off, on and, in a beam, inherit.
// Naming the value keeps a second click, made before the bar shows the first one's value, from going one further.
// The line also carries the clicking client, so the verb can redraw its bar.
// A failed directory change ends the line before the verb, which writes the level of whatever worktree it starts in.
func composeAutonomyClickCommand(lym pinnedLym) string {
	return lym.quietAfter(lym.changeDirOrEnd(orchDirOption), lym.clientCommand("beam", AutonomySetVerb, autonomyNextValue))
}

// composeFarmClickCommand returns the shell line the click binding runs for the farm field.
// The line changes into the session's run directory, then runs the throttle verb of `gate farm`.
// The verb names no farm machine, and so acts only while one is paired with this machine.
// The click's expansion picks the leaf: off while the field shows the throttle, else on.
// The line also carries the clicking client, so the verb can redraw its bar.
// A failed directory change ends the line before the verb.
func composeFarmClickCommand(lym pinnedLym) string {
	leaf := "#{?" + farmThrottledCondition + "," + FarmThrottleOffVerb + "," + FarmThrottleOnVerb + "}"
	return lym.quietAfter(lym.changeDirOrEnd(buttonDirOption), lym.clientCommand("gate", "farm", FarmThrottleVerb, leaf))
}

// composeCopyCommand returns the shell line tmux pipes copied text to.
// The line runs `reed copy` with the socket and tmux paths.
// No # is doubled, since tmux expands no format in the option that holds the line.
func composeCopyCommand(lym pinnedLym) string {
	words := []string{
		lym.sh.Invoke(lym.exe), "reed", "copy",
		"--socket", lym.sh.Quote(lym.socketPath),
		"--tmux", lym.sh.Quote(lym.tmuxPath),
	}
	return strings.Join(words, " ")
}

// composeMarkingCopyCommand returns the shell line the end of a mouse drag pipes the marked text to.
// The line runs `reed copy` with the socket and tmux paths and the marking client.
func composeMarkingCopyCommand(lym pinnedLym) string {
	return lym.clientCommand("reed", "copy")
}

// The flags a button's prompt re-enters the click verb with.
// buttonStageAnswered is passed after the ask prompt, and buttonStageConfirmed after a yes to the confirm prompt.
const (
	buttonStageAnswered  = "--answered"
	buttonStageConfirmed = "--confirmed"
)

// composeButtonReentryLine returns the shell line a button's prompt runs once answered, on sh's dialect.
// The line changes into dir, then runs `reed button` on exe with req's socket, tmux, session, range and client,
// the stage and `--hash <hash>`, and `--strand` and `--answer` with their values when values holds them.
// Every value is quoted as one word.
// The line opens with the directory change because run-shell does not format-expand its start directory,
// so the re-entered verb starts in the run directory.
// The output of the directory change and of the verb is discarded,
// and the line ends with status zero, so tmux opens no view mode on the target pane whatever either does.
func composeButtonReentryLine(sh shell.Shell, exe string, req ButtonRequest, dir, stage, hash string, values map[string]string) string {
	words := []string{
		sh.Invoke(exe), "reed", "button",
		"--socket", sh.Quote(req.SocketPath),
		"--tmux", sh.Quote(req.TmuxPath),
		"--session", sh.Quote(req.Session),
		"--range", sh.Quote(req.Range),
		"--client", sh.Quote(req.Client),
		stage, "--hash", sh.Quote(hash),
	}
	for _, name := range []string{buttonStrandKey, buttonAnswerKey} {
		if value, ok := values[name]; ok {
			words = append(words, "--"+name, sh.Quote(value))
		}
	}
	return sh.Chain(sh.DiscardOutput(sh.ChangeDir(dir)), sh.DiscardOutput(strings.Join(words, " ")), sh.ExitSuccess())
}

// launchScriptDir returns the directory that holds this engine's per-strand launch scripts.
func (e *Engine) launchScriptDir() (string, error) {
	return LaunchScriptDir(e.geom.AnchorPath)
}

// LaunchScriptDir returns the launch script directory of the anchor at anchorPath.
// It sits under the per-user lym state directory, in a directory of its own per anchor, named by the anchor's hash.
// The pane shell sources a script outside any confinement, and a confined session can write its own worktree,
// so the directory lies outside every worktree and hub.
func LaunchScriptDir(anchorPath string) (string, error) {
	userStateDir, err := standalonestate.UserStateDir()
	if err != nil {
		return "", fmt.Errorf("resolve the launch script directory: %w", err)
	}
	anchorHash, err := standalonestate.Hash8(anchorPath)
	if err != nil {
		return "", fmt.Errorf("resolve the launch script directory of %s: %w", anchorPath, err)
	}
	return filepath.Join(userStateDir, lymdirs.ReedLaunchDirName, anchorHash), nil
}

// RemoveLaunchScriptDir deletes every launch script of the anchor at anchorPath, which may no longer exist.
// An anchor with no scripts is no error.
// A gone anchor is found only when anchorPath is spelled with its symlinks already resolved.
func RemoveLaunchScriptDir(anchorPath string) error {
	launchDir, err := LaunchScriptDir(anchorPath)
	if err != nil {
		return err
	}
	if err := os.RemoveAll(launchDir); err != nil {
		return fmt.Errorf("delete the launch script directory %s: %w", launchDir, err)
	}
	return nil
}

// launchScriptPath returns the path of strandGUID's launch script under launchDir, on sh's dialect.
func launchScriptPath(sh shell.Shell, launchDir, strandGUID string) string {
	return filepath.Join(launchDir, strandGUID+sh.ScriptExt())
}

// isPlainFileName reports whether name is one path element, so that joining it onto a directory stays inside it.
// A strand GUID is read back from a record a session can edit, so it is checked before it names a file.
func isPlainFileName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, `/\`)
}

// stageLaunchScript writes composedLine plus a trailing newline to the strand's launch script under launchDir.
// It returns sh's source statement for that script.
// A strandGUID that is no plain file name writes nothing.
// That case and a failed write are only logged and return composedLine unchanged, so a launch can still type the line.
func stageLaunchScript(sh shell.Shell, launchDir, strandGUID, composedLine string) string {
	if !isPlainFileName(strandGUID) {
		logger.Warn("reed: strand GUID is no plain file name, sending the full launch line", "strand", strandGUID)
		return composedLine
	}
	path := launchScriptPath(sh, launchDir, strandGUID)
	if err := writeLaunchScript(path, composedLine+"\n"); err != nil {
		logger.Warn("reed: could not write launch script, sending the full launch line", "strand", strandGUID, "path", path, "err", err)
		return composedLine
	}
	return sh.Source(path)
}

// removeLaunchScripts deletes the launch script of every GUID in guids.
// Deletion is best-effort: a missing file is silent,
// and any other failure is only logged, so a cosmetic file never fails a removal.
func (e *Engine) removeLaunchScripts(guids []string) {
	launchDir, err := e.launchScriptDir()
	if err != nil {
		logger.Warn("reed: could not delete launch scripts", "strands", guids, "err", err)
		return
	}
	sh := shell.ForGOOS()
	for _, guid := range guids {
		if !isPlainFileName(guid) {
			logger.Warn("reed: strand GUID is no plain file name, deleting no launch script for it", "strand", guid)
			continue
		}
		path := launchScriptPath(sh, launchDir, guid)
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			logger.Warn("reed: could not delete launch script", "strand", guid, "path", path, "err", err)
		}
	}
}

// writeLaunchScript atomically writes content to path with mode 0o644, creating the directory when it is missing.
// The file is sourced, never executed, so it carries no exec bit.
func writeLaunchScript(path, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return fsx.AtomicWriteInExistingDir(path, []byte(content), 0o644)
}
