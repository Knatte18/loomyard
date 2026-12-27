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
// It also returns the executable path the prelude exports.
// When that path does not resolve, or names the running test binary, exe is empty and the line has no prelude,
// while the build-server and name exports stay.
func composePaneLaunchLine(sh shell.Shell, executablePath func() (string, error), launchCmd, strandGUID, name, parent string) (line, exe string) {
	prelude := ""
	exe, err := selfexec.ResolveLymBinary(executablePath)
	if err != nil {
		exe = ""
		logger.Warn("reed: could not resolve this binary, launching strand pane with no lym-bin prelude", "strand", strandGUID, "err", err)
	} else {
		prelude = paneBinPrelude(sh, exe)
	}
	return sh.Chain(prelude, buildServerExports(sh), nameExports(sh, name, parent), launchCmd), exe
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

// composeSwitchCommand returns the shell line a key binding's run-shell runs to move the client one session along,
// on sh's dialect: to the next one when next is true, else to the previous one.
// The line runs `reed switch` on the absolute path of this binary,
// with the told socket and tmux paths and the key-press client.
// executablePath returns the running process's own path,
// so the binding names the `lym` that pinned it, never the one PATH resolves.
// Every pinned token is quoted once and then has each # doubled,
// which keeps run-shell's format expansion at key press from touching it.
// #{q:client_name} is the one value left for that expansion, as its own unquoted word.
// It returns false when the executable path does not resolve or names the running test binary.
func composeSwitchCommand(sh shell.Shell, executablePath func() (string, error), next bool, socketPath, tmuxPath string) (string, bool) {
	exe, err := selfexec.ResolveLymBinary(executablePath)
	if err != nil {
		logger.Warn("reed: could not resolve this binary, pinning no session-switch binding", "err", err)
		return "", false
	}
	direction := "--prev"
	if next {
		direction = "--next"
	}
	pinned := func(token string) string { return strings.ReplaceAll(token, "#", "##") }
	words := []string{
		pinned(sh.Invoke(exe)), "reed", "switch", direction,
		"--socket", pinned(sh.Quote(socketPath)),
		"--client", "#{q:client_name}",
		"--tmux", pinned(sh.Quote(tmuxPath)),
	}
	return strings.Join(words, " "), true
}

// composeFollowCommand returns the shell line the follow button's run-shell runs to jump back to the run,
// on sh's dialect.
// The line runs `reed follow` on the absolute path of this binary,
// with the told socket and tmux paths and the clicking client's session.
// executablePath returns the running process's own path,
// so the button names the `lym` that pinned it, never the one PATH resolves.
// Every pinned token is quoted once and then has each # doubled,
// which keeps the format expansion at the click from touching it.
// #{q:session_name} is the one value left for that expansion, as its own unquoted word,
// so the session reaches the verb as one quoted argument.
// It returns false when the executable path does not resolve or names the running test binary.
func composeFollowCommand(sh shell.Shell, executablePath func() (string, error), socketPath, tmuxPath string) (string, bool) {
	exe, err := selfexec.ResolveLymBinary(executablePath)
	if err != nil {
		logger.Warn("reed: could not resolve this binary, pinning no follow jump", "err", err)
		return "", false
	}
	pinned := func(token string) string { return strings.ReplaceAll(token, "#", "##") }
	words := []string{
		pinned(sh.Invoke(exe)), "reed", "follow",
		"--socket", pinned(sh.Quote(socketPath)),
		"--session", "#{q:session_name}",
		"--tmux", pinned(sh.Quote(tmuxPath)),
	}
	return strings.Join(words, " "), true
}

// composeButtonCommand returns the shell line the click binding runs for a button range, on sh's dialect.
// The line changes into the session's run directory, then runs `reed button` on the absolute path of this binary,
// with the told socket and tmux paths and the clicked session, range and client.
// The run directory rides in the line because run-shell format-expands its command but not its start directory.
// It comes from the session option #{@lym_button_dir}, which holds it already quoted in sh's dialect,
// so that word must stay unquoted.
// Every pinned token is quoted once and then has each # doubled,
// which keeps the format expansion at the click from touching it.
// #{q:session_name}, #{q:mouse_status_range} and #{q:client_name} are left for that expansion, each as its own word.
// The output of the directory change and of the verb is discarded,
// and the line ends with status zero, so tmux opens no view mode whatever either does, a gone run directory included.
// It returns false when the executable path does not resolve or names the running test binary.
func composeButtonCommand(sh shell.Shell, executablePath func() (string, error), socketPath, tmuxPath string) (string, bool) {
	exe, err := selfexec.ResolveLymBinary(executablePath)
	if err != nil {
		logger.Warn("reed: could not resolve this binary, pinning no button click", "err", err)
		return "", false
	}
	pinned := func(token string) string { return strings.ReplaceAll(token, "#", "##") }
	words := []string{
		pinned(sh.Invoke(exe)), "reed", "button",
		"--socket", pinned(sh.Quote(socketPath)),
		"--tmux", pinned(sh.Quote(tmuxPath)),
		"--session", "#{q:session_name}",
		"--range", "#{q:mouse_status_range}",
		"--client", "#{q:client_name}",
	}
	return sh.Chain(sh.DiscardOutput(sh.ChangeDirToWord("#{"+buttonDirOption+"}")), sh.DiscardOutput(strings.Join(words, " ")), sh.ExitSuccess()), true
}

// composeSlackToggleCommand returns the shell line the click binding runs for a Slack toggle, on sh's dialect.
// The line changes into the session's run directory,
// then runs `slack toggle` on the absolute path of this binary with the clicked range, slack or away.
// It also carries the told socket and tmux paths and the clicking client, so the verb can redraw its bar.
// Every pinned token is quoted once and then has each # doubled, since the click format-expands the line.
// #{q:mouse_status_range} and #{q:client_name} are left for that expansion, each as its own word.
// The output of both steps is discarded and the line ends with status zero, so tmux opens no view mode.
// It returns false when the executable path does not resolve or names the running test binary.
func composeSlackToggleCommand(sh shell.Shell, executablePath func() (string, error), socketPath, tmuxPath string) (string, bool) {
	exe, err := selfexec.ResolveLymBinary(executablePath)
	if err != nil {
		logger.Warn("reed: could not resolve this binary, pinning no Slack toggle click", "err", err)
		return "", false
	}
	pinned := func(token string) string { return strings.ReplaceAll(token, "#", "##") }
	words := []string{
		pinned(sh.Invoke(exe)), "slack", "toggle", "#{q:mouse_status_range}",
		"--socket", pinned(sh.Quote(socketPath)),
		"--tmux", pinned(sh.Quote(tmuxPath)),
		"--client", "#{q:client_name}",
	}
	return sh.Chain(sh.DiscardOutput(sh.ChangeDirToWord("#{"+buttonDirOption+"}")), sh.DiscardOutput(strings.Join(words, " ")), sh.ExitSuccess()), true
}

// composeRemoteControlClickCommand returns the shell line the click binding runs for the RC button, on sh's dialect.
// The line changes into the session's run directory, then runs `orch rc-on` on the absolute path of this binary,
// which turns remote control on for the agent of the clicking client's active pane.
// It also carries the told socket and tmux paths and the clicking client, so the verb can find the pane and redraw.
// Every pinned token is quoted once and then has each # doubled, since the click format-expands the line.
// #{q:client_name} is left for that expansion as its own word.
// The output of both steps is discarded and the line ends with status zero, so tmux opens no view mode.
// It returns false when the executable path does not resolve or names the running test binary.
func composeRemoteControlClickCommand(sh shell.Shell, executablePath func() (string, error), socketPath, tmuxPath string) (string, bool) {
	exe, err := selfexec.ResolveLymBinary(executablePath)
	if err != nil {
		logger.Warn("reed: could not resolve this binary, pinning no RC click", "err", err)
		return "", false
	}
	pinned := func(token string) string { return strings.ReplaceAll(token, "#", "##") }
	words := []string{
		pinned(sh.Invoke(exe)), "orch", RemoteControlOnVerb,
		"--socket", pinned(sh.Quote(socketPath)),
		"--tmux", pinned(sh.Quote(tmuxPath)),
		"--client", "#{q:client_name}",
	}
	return sh.Chain(sh.DiscardOutput(sh.ChangeDirToWord("#{"+buttonDirOption+"}")), sh.DiscardOutput(strings.Join(words, " ")), sh.ExitSuccess()), true
}

// composeAutonomyClickCommand returns the shell line the click binding runs for the auto toggle, on sh's dialect.
// The line changes into the session's orch directory, the worktree whose level the toggle shows,
// then runs the level-setting `beam` verb on the absolute path of this binary.
// The click's expansion picks the value after the one the toggle shows: off, on and, in a beam, inherit.
// Naming the value keeps a second click, made before the bar shows the first one's value, from going one further.
// The line also carries the told socket and tmux paths and the clicking client, so the verb can redraw its bar.
// Every pinned token is quoted once and then has each # doubled, since the click format-expands the line.
// The value's condition and #{q:client_name} are left for that expansion, each as its own word.
// A failed directory change ends the line before the verb, which writes the level of whatever worktree it starts in.
// The output of both steps is discarded and the line ends with status zero, so tmux opens no view mode.
// It returns false when the executable path does not resolve or names the running test binary.
func composeAutonomyClickCommand(sh shell.Shell, executablePath func() (string, error), socketPath, tmuxPath string) (string, bool) {
	exe, err := selfexec.ResolveLymBinary(executablePath)
	if err != nil {
		logger.Warn("reed: could not resolve this binary, pinning no autonomy click", "err", err)
		return "", false
	}
	pinned := func(token string) string { return strings.ReplaceAll(token, "#", "##") }
	words := []string{
		pinned(sh.Invoke(exe)), "beam", AutonomySetVerb,
		autonomyNextValue,
		"--socket", pinned(sh.Quote(socketPath)),
		"--tmux", pinned(sh.Quote(tmuxPath)),
		"--client", "#{q:client_name}",
	}
	changeDir := sh.OrElse(sh.DiscardOutput(sh.ChangeDirToWord("#{"+orchDirOption+"}")), sh.ExitSuccess())
	return sh.Chain(changeDir, sh.DiscardOutput(strings.Join(words, " ")), sh.ExitSuccess()), true
}

// composeFarmClickCommand returns the shell line the click binding runs for the farm field, on sh's dialect.
// The line changes into the session's run directory,
// then runs the throttle verb of `gate farm` on the absolute path of this binary.
// Run there, the verb names the farm machine of that worktree's hub.
// The click's expansion picks the leaf: off while the field shows the throttle, else on.
// The line also carries the told socket and tmux paths and the clicking client, so the verb can redraw its bar.
// Every pinned token is quoted once and then has each # doubled, since the click format-expands the line.
// The leaf's condition and #{q:client_name} are left for that expansion, each as its own word.
// A failed directory change ends the line before the verb, which picks the farm machine of the hub it starts in.
// The output of both steps is discarded and the line ends with status zero, so tmux opens no view mode.
// It returns false when the executable path does not resolve or names the running test binary.
func composeFarmClickCommand(sh shell.Shell, executablePath func() (string, error), socketPath, tmuxPath string) (string, bool) {
	exe, err := selfexec.ResolveLymBinary(executablePath)
	if err != nil {
		logger.Warn("reed: could not resolve this binary, pinning no farm click", "err", err)
		return "", false
	}
	pinned := func(token string) string { return strings.ReplaceAll(token, "#", "##") }
	words := []string{
		pinned(sh.Invoke(exe)), "gate", "farm", FarmThrottleVerb,
		"#{?" + farmThrottledCondition + "," + FarmThrottleOffVerb + "," + FarmThrottleOnVerb + "}",
		"--socket", pinned(sh.Quote(socketPath)),
		"--tmux", pinned(sh.Quote(tmuxPath)),
		"--client", "#{q:client_name}",
	}
	changeDir := sh.OrElse(sh.DiscardOutput(sh.ChangeDirToWord("#{"+buttonDirOption+"}")), sh.ExitSuccess())
	return sh.Chain(changeDir, sh.DiscardOutput(strings.Join(words, " ")), sh.ExitSuccess()), true
}

// composeCopyCommand returns the shell line tmux pipes copied text to, on sh's dialect.
// The line runs `reed copy` on the absolute path of this binary, with the told socket and tmux paths.
// No # is doubled, since tmux expands no format in the option that holds the line.
// It returns false when the executable path does not resolve or names the running test binary.
func composeCopyCommand(sh shell.Shell, executablePath func() (string, error), socketPath, tmuxPath string) (string, bool) {
	exe, err := selfexec.ResolveLymBinary(executablePath)
	if err != nil {
		logger.Warn("reed: could not resolve this binary, pinning no copy line", "err", err)
		return "", false
	}
	words := []string{
		sh.Invoke(exe), "reed", "copy",
		"--socket", sh.Quote(socketPath),
		"--tmux", sh.Quote(tmuxPath),
	}
	return strings.Join(words, " "), true
}

// composeMarkingCopyCommand returns the shell line the end of a mouse drag pipes the marked text to, on sh's dialect.
// The line runs `reed copy` on the absolute path of this binary,
// with the told socket and tmux paths and the marking client.
// Every pinned token is quoted once and then has each # doubled, since the key press format-expands the line.
// #{q:client_name} is left for that expansion as its own word.
// It returns false when the executable path does not resolve or names the running test binary.
func composeMarkingCopyCommand(sh shell.Shell, executablePath func() (string, error), socketPath, tmuxPath string) (string, bool) {
	exe, err := selfexec.ResolveLymBinary(executablePath)
	if err != nil {
		logger.Warn("reed: could not resolve this binary, pinning no copy line for a mouse marking", "err", err)
		return "", false
	}
	pinned := func(token string) string { return strings.ReplaceAll(token, "#", "##") }
	words := []string{
		pinned(sh.Invoke(exe)), "reed", "copy",
		"--socket", pinned(sh.Quote(socketPath)),
		"--tmux", pinned(sh.Quote(tmuxPath)),
		"--client", "#{q:client_name}",
	}
	return strings.Join(words, " "), true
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

// writeLaunchScript atomically writes content to path with mode 0o644.
// The file is sourced, never executed, so it carries no exec bit.
func writeLaunchScript(path, content string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".tmp*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	renamed := false
	defer func() {
		if !renamed {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.WriteString(content); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	// os.CreateTemp creates the file with mode 0o600.
	if err := os.Chmod(tmpName, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	renamed = true
	return nil
}
