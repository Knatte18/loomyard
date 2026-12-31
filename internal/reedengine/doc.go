// doc.go carries the package-level godoc comment for reedengine: the package's role and contract.

// Package reedengine is the domain kernel for lym's tmux window manager.
// It holds the tmux subprocess overlay, strand bookkeeping, persisted state and config.
// Its operations layer holds the lifecycle verbs.
// It is the "dumb carrier" for its caller's strand data:
// it stores every field a caller writes into a strand and reads none of them semantically.
// A strand has no domain `type` field:
// `cmd`, `resumeCmd`, `Provider` and `CreelHooks` are opaque values that reedengine never parses or branches on.
// `--role` and `--round` are formatting-only inputs, consumed at add-time to fill the strand-name template.
//
// # Told inputs
//
// reedengine is told its geometry as a Geometry value (geometry.go) and derives none of it.
// internal/lymcwd is absent from its direct production imports (the Told-Geometry Invariant).
// reedengine's production files import no internal/fabricengine.
// The environment keys the tmux server spawn must not inherit are told as an EnvScrub passed to New;
// reedengine carries no provider's names itself.
// New reaches the real tmux binary, process table and systemd user manager, and mints random strand guids.
// NewOver takes an Outside that replaces any of them.
// The spawn order of a hub's worktrees is told as Geometry.SpawnOrder, nil in standalone mode.
//
// # Invariants
//
// Exactly one named tmux server per hub.
// The server name is derived from the hub path (ServerName), so every worktree under one hub shares that server.
// The op lock is per worktree, and a hub-wide server lock in Geometry.LogsDir orders the hub's session boots
// against the check that no session is left and the kill-server that check decides.
// One rule (serverprobe.go) says whether the server hosts a session, and these paths, which may end it, follow that rule:
// Down, EndSessionByName, and a boot that finds a stale server.
// StopServer ends the server whatever sessions it hosts.
// A server counts as empty only when it answered and listed no session, or is a standby server proven to be unclaimed.
// A failed listing is unknown, never empty, while a server of the key lives or the process table cannot be read.
// Such a server may have lost its socket file, or its socket may lie under another TMUX_TMPDIR.
// On Linux a process of the key whose open files cannot be read gets a short while to exit, and fails the scan after it.
// A boot asks a server whose socket file is gone to make it again with SIGUSR1.
// It refuses, and starts no second server, when the server still does not answer or its socket lies elsewhere.
// Down fails, and keeps the state file, when nothing answers its session kill while such a server may live.
//
// Every tmux call has a deadline, so a server that is alive but does not answer never holds an op lock without end.
// Such a call fails with an error that names the server and wraps context.DeadlineExceeded.
// The prompts of a status-bar button have none: they wait for the operator, and hold no lock.
//
// Every session carries exactly one permanent pane beyond its strands: Selvage (ReedState.SelvagePaneID).
// Selvage is never a Strand (Shared Decision header-is-not-a-strand).
// It is excluded from strand accounting and is never the preferred split target.
// Reconcile never kills it.
// Removing a session's last strand therefore never destroys the session.
// Selvage runs the operator's configured shell, which reed never writes to, clears or sends keys to.
// It is always the bottom-most pane of the shell window.
// A Selvage pane whose shell died stays as a corpse until the next Up or Resume heals it.
// When the operator closed the shell window, the next Up or Resume opens a new one;
// until then no window carries the shell window's mark @lym_strands.
// selvagepane_enforcement_test.go is the mechanical check of these Selvage rules.
//
// Every strand pane reed creates resolves `lym` to the binary that spawned it.
// The pane's PATH starts with that binary's directory,
// and the pane exports LYM_BIN, `proc.BuildServerOffEnv` and the variables Geometry.PaneEnv tells.
// A split-window or new-window call must not be added outside the one pane-creation chokepoint,
// since this holds for the panes created there;
// panebin_enforcement_test.go fails on such a call, and its named allowlist is the only exception.
// Every key binding that runs `lym` names the pinning binary's absolute path.
// So no prelude, binding, button or Slack line names a running test binary.
//
// Every strand pane runs in a memory-capped scope of the systemd user manager.
// So a runaway process it starts is killed inside that scope before the host runs out of memory.
// The scope is named `lym-pane-<pid>.scope`, and the fresh pane's shell is in it before anything is typed there.
// A tmux built with systemd support first moves a pane's process into a scope of its own,
// so the shell joins the capped scope only once it runs, after that move.
// The scope is capped at `reed.pane_memory_max_mib` with no swap.
// A kill at the cap ends the process the kernel picks, and the pane lives on.
// The scope is delegated, so a program in the pane may make child cgroups below it.
// A pane the cap cannot reach launches uncapped, with a Warn naming the cause.
// Such a pane runs on a host whose user manager holds no memory controller, or on Windows.
// On a host whose environment names no user bus the cause is logged at Info instead, since such a host never caps a pane.
//
// A strand's full name is formed once, in AddStrand, from the told prefix and the role.
// The name is a birth attribute and the only lookup key; a lookup matches the full name or its role segment.
// A role already held is numbered `-N`.
// An ordinary add reclaims the name it asks for only from a holder that is dead, not hidden, childless and not paused.
// A holder that is held for a relaunch, or whose pane sits in another session, is not dead and keeps its name.
// The name is mirrored outward, never read back as truth.
//
// # Strand lifecycle
//
// A strand's Retiring flag is reed's own bookkeeping: `reed remove --detach` sets it through Engine.MarkRetiring.
// A strand's DoneWhen list is the one place reed learns a strand finished.
// Resume drops a non-live strand whose list is non-empty and whose every path exists.
// It reports the drops as ResumeResult.Dropped.
// Resume relaunches nothing for a held strand or a pair under a live pause entry, and reports them as ResumeResult.Held.
// EndStrandProcess marks a strand held and keeps its record.
// RelaunchStrand, ReleaseStrandHold and RemoveStrand are the only ways to end the hold;
// reed never clears one on its own.
//
// Reed keeps a strand identity record (identity.go) under the per-user lym state directory, outside every worktree.
// It is filed as `<anchor hash>/<guid>` and holds the strand's GUID, name, worktree anchor, starter and server socket.
// It also holds the strand's pane binding: the pane id and the pid of the pane's process.
// The add writes it, and no resume, replay or relaunch creates one.
// Every path that binds the strand's pane binds the record too.
// Reconcile clearing a gone pane, a kill of the strand's pane, a hold and a server rebirth clear the binding.
// The removal of the strand deletes the record once the removal is saved.
// Down deletes every record of the anchor.
// When the hub is moved, MendMovedAnchor takes the records to the directory of the anchor's new path, with no binding.
//
// Every removal of a saved strand is recorded in the anchor's removal log (removallog.go), beside the identity records.
// A removal names the strand, the time, the reason, and the process that removed it by its strand, pid and command.
// The log keeps the newest removals up to a cap and outlives Down;
// the worktree's teardown and a move of the hub delete it.
// StrandLossCause quotes the recorded removal of a strand.
// With none recorded, an identity record that is left says that reed.json was lost or rebuilt.
//
// Apart from MendMovedAnchor, reed touches only a record of its own anchor and its own server,
// so a GUID a session writes into reed.json reaches no record of another worktree.
// The repair of a conflicting binding in reed.json leaves the record as it is.
// A record is rewritten atomically under the op lock and its own lock beside it; a reader reads it with no lock.
// ScanStrandIdentities lists the records of one server's strands across every anchor.
// Reconcile spares every pane a record binds live from the untracked-pane reap.
// A record binds a pane live when the pane's own pid matches.
// Reconcile also keeps an own window holding such a pane.
// A strand of this worktree that a record binds live is never relaunched over its own pane whatever reed.json says:
// Resume and the dead-name reclaim first restore its binding into reed.json.
//
// Strand liveness (StrandStatus.Live) holds only for a pane that is listed in this session and is not dead.
// The pane must also not show only the shell it was started with.
// Every pane on Windows reads live.
// An engine that never takes the foreground reads dead, and a shell-only pane younger than the launch grace reads live.
// StrandStatus.Down names which of these conditions a strand that is not live fails.
// ListServerPanes lists every pane of every session on the hub's server in one tmux call,
// and its SessionStrands reads any worktree's strand liveness from that listing as the status read judges it.
// A caller watching every worktree's strands lists the server once instead of reading each worktree's status.
//
// # Revival
//
// A restarted server's sessions come back in spawn order (revive.go).
// A boot of a session that reed.json records and that is not live
// first runs Revive for each earlier Geometry.SpawnOrder entry.
// No two op locks are ever held at once.
// Revival is for the booter's own recorded session only, never a first boot, and it starts no strand.
// An entry whose Revive fails is logged and skipped.
//
// A resume replays a strand's stored resume command, else its command.
// The caller's revival rewrite, installed by SetRevival, rewrites that line first.
// A launch writes the composed line to a script and types a statement that sources it.
// The script lies under the per-user lym state directory, outside every worktree.
// A launch whose script cannot be written types the composed line into the pane.
//
// # Placement and windows
//
// Every placed strand gets a window of its own, a group window or the overview.
// The shell window holds Selvage alone.
// The anchors are own-window, overview and hidden (internal/reedengine/render); a hidden strand never owns a pane.
// The anchors `below-parent` and `top` read as own-window on decode.
// Reed computes no layout in the shell window; the only layout it issues is the even layout of a group window.
// Windows sit in this index order:
//
//   - overview windows by ascending order key
//   - agents' own windows in start order
//   - the window named shell
//
// Reed ends only a window carrying @lym_own; a window opened by hand stays.
//
// Strands declaring a window group (Display.Window, Display.WindowSize) share one window.
// That holds while the declared size is at most reed.window_share_max.
// ReedState.WindowGroups records the choice until the group's last strand goes,
// so a later reed.window_share_max edit never splits a group.
// An invalid reed.window_share_max never refuses a removal;
// it is reported in Removed.ConfigWarning.
//
// OpenPausedWindow gives a paused worktree its session back after a server restart, and starts no strand.
// It opens a window named paused, marked @lym_paused, just before the shell window.
// The window runs a `lym` command that shows the pause, and closes when that command exits.
// It is no strand, so a resume never replays it.
//
// # Focus
//
// The follow state is the session option @lym_follow; it is off only while it reads off.
// An automatic window switch happens only at three points:
// attach, a new own-window strand's window, and a viewed window ending.
// No such switch depends on @lym_unseen or a wait mark.
// A new agent window takes a viewer who stands on the paused window, or on the shell window having typed nothing there.
// Neither the follow state nor the strand's KeepViewer changes that.
// Windows records no time of typing, so there a viewer on the shell window stays on it.
// Any other viewer moves only as the follow state and the strand's display decide.
// FollowRun is the one engine operation that turns follow on, beside the engine-less FollowSession.
// Opening a window never changes the follow state.
//
// # Engine-less functions
//
// Each of these addresses a told server by socket path and reads no reed state:
// SwitchClient, FollowSession, RunButton, EndSessionByName, ReapSession and StopServer.
// SwitchClient is the only reed code that issues switch-client.
// RunButton runs only the entry the session's @lym_button_spec holds at the clicked index,
// and its approval prompts re-call the verb with the entry's run-text hash, so no run text crosses tmux's parsing.
//
// # Display-only options
//
// The wait, check, @strand, @strand_color, @lym_unseen and @lym_orch_dir options are display only:
// no Go decision reads them.
// Go decisions read other options, among them:
//
//   - pane options: @lym_strand_name and @lym_rc
//   - session options: @lym_follow, @lym_button_spec, @lym_button_dir and @lym_button_answer
//
// The navigation bindings (bindings.go) are root-table bindings on the hub's reed server.
// They are pinned at boot and at every attach pre-flight, and every one is non-fatal.
// They take Alt+Up, Alt+Down, Alt+Left, Alt+Right and the left status click from every pane on the server.
// An older build never re-pins over a newer one's stamp in @lym_bindings_build.
//
// # Copying
//
// tmux takes a mouse marking itself, so the marking keeps to its pane.
// A pane program that takes the mouse gets the drag instead, and does its own marking and copying.
// Newer tmux releases also hand the drag to a program on the alternate screen.
// The bindings pin the drag-end keys in the root and copy-mode tables.
// When a marking is let go, in its pane or outside it, they pipe the text to `lym reed copy`.
// That call names the client that marked it.
// They take the marking from the active pane of the client's current window.
// The press that began the drag selected that pane.
// The keyboard and double and triple clicks pipe the text through tmux's `copy-command` instead.
// That line names no client, so CopyToClipboard then takes the most recently active one.
// CopyToClipboard has tmux send the text to that client's terminal as a clipboard sequence (OSC 52).
// The sequence also reaches the operator's own machine over SSH.
// The sequence tmux sends by itself for a marking is often lost.
// Some terminals ignore the sequence, so CopyToClipboard also writes the clipboard of the desktop the client runs on.
// It takes the tools and display from that client's own environment, never from the tmux server's.
// A client that came in over SSH gets the sequence only: its operator does not use this machine's clipboard.
// Neither line is pinned on Windows.
//
// # Daemon
//
// The hub watchdog daemon runs a name-repair tick (namerepair.go), gated by the `reed.watchdog` key.
// It checks the name of the session the pane runs now, since a resume may give a session a new id.
// It types a session-name rename only into an idle pane with no active operator.
// The discover signal DiscoverSignalFileName, at Geometry.DiscoverSignalPath, is touched by every cold session boot.
// `Down` writes DiscoverStopMarker into it before kill-server to ask the daemon to stop.
// The daemon also pushes the status bar's computed fields through PushBarState (barstate.go).
// They are the server-global @lym_sync_status and @lym_farm_status.
// They are also each session's @lym_slack_state and @lym_autonomy_state.
// The bar only draws those options and runs no `#()` job, so a redraw starts no process.
// The farm field says whether the hub's farm is up, the prime's beam.gate_host,
// and the throttle of a farm machine paired with this machine;
// a click on it runs `lym gate farm throttle on`, or `off` while the field shows the throttle.
// A click on a toggle writes the bar signal BarSignalFileName.
// So does a change of a farm machine's throttle, in every hub of this machine's record of hubs.
// Each writes it through RequestBarRefresh, and the push wakes on it.
// The push also wakes on the discover signal, after which it sets every field again.
//
// # Multiplexer contract surface
//
// This package assumes its configured binary honors the tmux-derived wire contract documented here.
// The binary is psmux on Windows and tmux elsewhere.
// contract_integration_test.go's TestMultiplexerContract exercises this surface against a running binary.
//
// Tmux floor: off Windows, tmux must be at least `toolfloor.TmuxFloor`.
// A below-floor tmux returns `*toolfloor.FloorError`.
// A tmux whose `-V` line holds no release number, such as `tmux master`, is admitted with a warning.
//
// Operator config: a server reed starts reads no `~/.tmux.conf` (`-f /dev/null`), except on Windows.
//
// Session targeting: every -t argument that names a session is passed in an exact-match form.
// Session targets use "=<name>"; window and pane targets use "=<name>:".
// set-option takes a pane target, so a session option is set and unset through "=<name>:".
// tmux falls back to prefix matching a bare name.
// On the shared per-hub server a bare name can therefore silently address a sibling worktree's session.
// contract_integration_test.go's TestExactSessionTargetsNeverPrefixMatchSiblings pins both grammars.
// Pane-id (-t %N) targets are already exact and stay bare.
//
// Load-bearing behavioral assumptions:
//
//   - Silent split failure: split-window against a pane too small to split exits 0 and prints an existing pane's id.
//     A returned pane id is a new pane only when it was absent from the pre-split live set.
//   - Dead panes under remain-on-exit: a pane whose command exits stays enumerable (pane_dead=1).
//     A corpse is never reused as a strand's pane, because send-keys into a dead pane exits 0 while running nothing.
//   - Untracked-pane reap gate: every pane in a reed session is either Selvage, a bound strand's pane
//     or a pane a live identity record binds.
//     A dead Selvage id never authorizes sparing the untracked set.
//   - Last-pane fate depends on the binary: killing a session's true last pane destroys the session on tmux
//     and corpses the pane on psmux.
//     A probe after a pane kill must therefore use has-session, never list-sessions.
//   - Told-geometry lifetime: a told Geometry is pinned for the process's life, so a `mv` of the worktree makes it stale.
//   - Silent session-name rewriting: tmux rewrites '.' and ':' to '_', doubles '\' and vis-encodes control
//     and invalid-UTF-8 bytes, with exit 0.
//     The session is then unreachable by the exact-match name that created it.
//     Such a session name must not be sanitized instead,
//     because sanitizing would map sibling worktrees "svc.v2" and "svc_v2" onto one session.
//     contract_integration_test.go's TestSessionNameRewriteIsSilentAndExactTargetsMissIt pins the wire behavior.
//     ServerName substitutes separators out of the server name it derives.
//   - The -l leading-dash send-keys bug: send-keys -l silently drops a '-'-prefixed literal,
//     so such a literal must be sent with a space before it.
//   - Pane ids are server-global and not stable across a server rebirth (generation.go):
//     the counter restarts at %0, so a persisted pane id identifies a pane only within one server generation.
//     reed.json records the generation (session_id, server pid, session_created),
//     and the engine discards every binding whose generation is not the live one.
//   - display-message does not exit 1 for an absent session (generation.go).
//     has-session and list-panes exit 1 for a `-t` target that names no session.
//     display-message exits 0 and expands every session-scoped format to empty, while the server-global #{pid} still fills.
//     It does not fall back to a current session when several exist.
//     A generation probe of an absent session therefore shows empty fields, not a tmux error.
//     An error from that probe means the round trip could not be run, never that the session is gone.
//   - display-message -c run from outside tmux expands its format against the most recently active client's session,
//     not the named client's (clientrow.go).
//     A read of a client's session, pane or pane option therefore takes that client's row of list-clients,
//     which tmux expands against each client's own session.
//   - Duplicate-pane-cell session destruction: select-layout accepts a layout that names one pane twice
//     and destroys every pane the short cell list no longer covers.
//     The engine clears such bindings from a corrupt persisted table when it loads it.
//   - Async kill-server: no probe distinguishes "no server" from "server dying asynchronously",
//     so no CLI exit code may be trusted as a death signal; Down waits on the OS process exiting.
//   - Mouse boot pin: "-g mouse" is pinned at boot to the configured value, default "on".
//     "off" is not neutral: the terminal's wheel translation then types arrow keys into the agent.
//   - Window size: window-size is "latest" and is not changed, made configurable or conditioned on the client count.
//     With two clients of different sizes some client is mismatched under every policy,
//     and "latest" gives the artifact to the client the operator is not using.
//     The dots are painted by tmux itself, so capture-pane never sees them.
//   - Geometry option pins are non-fatal, unlike the remain-on-exit and mouse pins,
//     which are correctness dependencies (Shared Decision geometry-tmux-failures-are-non-fatal-everywhere).
//     set-hook and list-clients are not required subcommands, for the same reason.
//   - The attach argv separates "; select-window" as a literal one-character ";" element, never "\;",
//     because exec.Command passes argv to the child with no shell to unescape it.
//
// StopServer stops a hub's whole tmux server from the hub's path alone, whether or not the hub's directory still exists.
// It reports false when no live server answered on the key.
package reedengine
