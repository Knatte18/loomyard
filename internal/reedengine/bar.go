// bar.go declares the tmux format strings of reed's three-line status bar.
// The strings follow the default status-format shape of tmux 3.6:
// list mode, the #{W:}, #{P:} and #{S:} loops, and the < and > markers.
// They read strands through the pane user options @strand and @strand_color and the window user option @lym_strands.
// They never read through the current window.
// They read own windows through the window user options @lym_own, @strand_color and @lym_unseen.
// The overview windows are among them.
// Line 1 follows window index order:
// the overview windows first, then the agents in start order, then the shell button.
// A window carrying @lym_hidden gets no window or own-window button.
// Line 2 lists the session carrying @lym_prime_session first, then every other session in the #{S:} loop's own order.
// Line 2 ends with the hub's sync field, then the current session's check mark, before the clock.
// The server-global @lym_sync_status_command holds the line of the sync field's `#()` job, beside the Slack state line.
// The check mark is read from the session user options @lym_check, @lym_check_state and @lym_check_start.
// Line 3 is the follow button, the slack toggle, the RC button, the away toggle and the autonomy toggle.
// The action row comes after them.
// The slack toggle is the button of the orch whose session it is, drawn only in a prime's or a beam's session.
// The toggles read the Slack state from a `#()` job, which the session option @lym_orch_dir names the orch to.
// A task's session holds an empty @lym_orch_dir, so its job names no orch and the bar draws the away toggle alone.
// The server-global @lym_slack_state_command holds the job's line.
// The autonomy toggle shows the beam.autonomy level of the orch @lym_orch_dir names, read by a `#()` job of its own,
// so it too is drawn only in a prime's or a beam's session.
// The server-global @lym_autonomy_state_command holds that job's line.
// The RC button belongs to the agent of the window's active pane.
// It is drawn only while that pane carries @lym_strand_name and the session carries @lym_button_dir.
// It is lit while that pane carries @lym_rc, the mark set once the pane's session records its remote control connecting.
// The action row is read from the session user options @lym_buttons_plain and @lym_buttons_agent.
// No Go decision reads @strand_color, @lym_unseen or @lym_prime_session.
// Neither does one read a check mark's options or the action row's options.
// @lym_follow is the exception: the follow button shows it, and followingLocked reads it.
// So is @lym_rc: a click on RC reads it to refuse a pane already marked.
// The decision-bearing @lym_button_spec, @lym_button_dir and @lym_button_answer are not read here.
// A button click reads them to decide what to run and where.

package reedengine

// The words of the Slack state line the toggles read.
// SlackToggleLit draws the slack toggle lit and SlackToggleUnlit draws it unlit.
// A line with neither draws no slack toggle.
// AwayToggleLit lights away.
// The state line is what the command in @lym_slack_state_command prints.
const (
	SlackToggleLit   = "slack-on"
	SlackToggleUnlit = "slack-off"
	AwayToggleLit    = "away-on"
)

// The words of the autonomy state line the autonomy toggle reads, one per beam.autonomy level.
// A line with none of them draws no autonomy toggle.
// The state line is what the command in @lym_autonomy_state_command prints.
const (
	AutonomyToggleOff   = "autonomy-off"
	AutonomyToggleHalts = "autonomy-halts"
	AutonomyToggleFull  = "autonomy-full"
)

// RemoteControlOnVerb is the name of the hidden `orch` verb a click on the RC button runs.
const RemoteControlOnVerb = "rc-on"

// The hidden `beam` verbs behind the autonomy toggle.
// AutonomyBarVerb prints the state line the toggle draws, and AutonomyStepVerb is what a click on it runs.
const (
	AutonomyBarVerb  = "autonomy-bar"
	AutonomyStepVerb = "autonomy-step"
)

const (
	// strandColorFormat expands to a strand pane's @strand_color, or white when the pane has none.
	strandColorFormat = "#{?#{@strand_color},#{@strand_color},white}"

	// strandWaitFormat expands to " ⏳<label> <minutes>m" while the pane's @lym_wait is set, and to nothing otherwise.
	// The minutes are the status refresh's own strftime epoch (%s) minus @lym_wait_start;
	// tmux computes them at each refresh.
	strandWaitFormat = "#{?#{@lym_wait}, ⏳#{@lym_wait} #{e|/:#{e|-:%s,#{@lym_wait_start}},60}m,}"

	// listPrologueFormat opens a left-aligned scrolling list with the < and > markers.
	listPrologueFormat = "#[list=on align=left]#[list=left-marker]<#[list=right-marker]>#[list=on]"

	// statusBarStyle is the base style of the status bar, filling every gap between the buttons:
	// white text on colour235, a shade darker than the unlit button grey.
	statusBarStyle = "bg=colour235,fg=white"

	// unlitButtonStyle is the style of a button that is not the selected one: white text on dark grey.
	unlitButtonStyle = "bg=colour236 fg=white"

	// shellButtonFormat is the shell button, a user range labelled shell, lit while the window the #{W:} loop is on is active.
	shellButtonFormat = "#[range=user|shell #{?window_active,list=focus bg=white fg=black bold," + unlitButtonStyle + "}] shell #[norange list=on default] "

	// windowButtonFormat is one window button, a window range labelled with the window name and lit while that window is current.
	windowButtonFormat = "#[range=window|#{window_index} #{?window_active,list=focus bg=white fg=black bold," + unlitButtonStyle + "}] #{window_name} #[norange list=on default] "

	// windowWaitFormat expands, for the window the #{W:} loop is on, each of its panes' strandWaitFormat:
	// every waiting strand of an own window shows on its button.
	windowWaitFormat = "#{P:" + strandWaitFormat + "}"

	// ownWindowButtonFormat is one own-window button, a window range labelled with the window name and its panes' wait marks.
	// It is lit in the window's @strand_color while the window is current;
	// otherwise it is that color on dark grey, underscored while @lym_unseen is set.
	ownWindowButtonFormat = "#[range=window|#{window_index} #{?window_active,list=focus bg=" + strandColorFormat + " fg=black bold,bg=colour236 fg=" + strandColorFormat + "#{?#{@lym_unseen}, underscore,}}] #{window_name}" + windowWaitFormat + " #[norange list=on default] "

	// statusFormatButtons is status-format[0]: one run of buttons per window, in window index order.
	// A window carrying @lym_strands gives the shell button alone.
	// A window carrying @lym_own and not @lym_hidden gives one own-window button, with or without other windows.
	// An overview window is an own window with no @strand_color, so its button takes the plain window style.
	// When the session has more than one window:
	// a window carrying none of @lym_strands, @lym_own and @lym_hidden gives one window button.
	statusFormatButtons = listPrologueFormat +
		"#{W:#{?#{@lym_strands}," + shellButtonFormat + ",#{?#{&&:#{@lym_own},#{!=:#{@lym_hidden},1}}," + ownWindowButtonFormat + ",#{?#{&&:#{>:#{session_windows},1},#{!=:#{@lym_hidden},1}}," + windowButtonFormat + ",}}}}"

	// unseenClearHookName is the session hook that fires when the client moves to another window.
	unseenClearHookName = "session-window-changed"

	// unseenClearHookCommand clears @lym_unseen on the window the client moved to, which is the hook's context window.
	unseenClearHookCommand = "set-option -w -u @lym_unseen"

	// primeSessionOption is the session user option that marks the prime's session, which line 2 lists first.
	// Like the bar's other options it is display only, and no Go decision reads it.
	primeSessionOption = "@lym_prime_session"

	// checkMarkOption, checkMarkStateOption and checkMarkStartOption are the session user options of a check mark:
	// its text, its state (running, green or failed), and the epoch seconds the step in flight started.
	// Like the bar's other options they are display only, and no Go decision reads them.
	checkMarkOption      = "@lym_check"
	checkMarkStateOption = "@lym_check_state"
	checkMarkStartOption = "@lym_check_start"

	// buttonRowPlainOption and buttonRowAgentOption are the session user options holding the rendered action row.
	// The plain one serves a window whose active pane is no strand pane;
	// the agent one serves a window whose active pane carries @strand.
	// Like the bar's other options they are display only, and no Go decision reads them.
	buttonRowPlainOption = "@lym_buttons_plain"
	buttonRowAgentOption = "@lym_buttons_agent"

	// checkMarkStyleFormat expands to a check mark's style by its state:
	// black on green for green, white on red for failed, and yellow on dark grey otherwise.
	checkMarkStyleFormat = "#{?#{==:#{" + checkMarkStateOption + "},green},bg=green fg=black bold,#{?#{==:#{" + checkMarkStateOption + "},failed},bg=red fg=white bold,bg=colour236 fg=yellow}}"

	// checkMarkFormat expands to the current session's check mark:
	// its text, then, while a start is set, the seconds since it, and to nothing when no mark is set.
	// The seconds are the status refresh's own strftime epoch (%s) minus the start, computed by tmux at each refresh.
	checkMarkFormat = "#{?#{" + checkMarkOption + "},#[" + checkMarkStyleFormat + "] #{" + checkMarkOption + "}#{?#{" + checkMarkStartOption + "}, #{e|-:%s,#{" + checkMarkStartOption + "}}s,} #[default] ,}"

	// sessionButtonFormat is one session button, a session range.
	// The client's session shows its full name lit, every other session its name cut to 12 characters.
	sessionButtonFormat = "#{?#{==:#{session_name},#{client_session}},#[range=session|#{session_id} list=focus bg=yellow fg=black bold] #{session_name} #[norange list=on default] ,#[range=session|#{session_id} " + unlitButtonStyle + "] #{=12:session_name} #[norange list=on default] }"

	// followButtonFormat is the follow button, the first entry of line 3:
	// a user range labelled follow, lit green while the current session's @lym_follow is not off, and unlit while it is.
	followButtonFormat = "#[range=user|follow #{?#{!=:#{@lym_follow},off},bg=green fg=black bold," + unlitButtonStyle + "}] follow #[norange list=on default] "

	// syncStatusCommandOption is the server-global user option holding the shell line the sync field's job runs.
	// Like the bar's other options it is display only, and no Go decision reads it.
	syncStatusCommandOption = "@lym_sync_status_command"

	// syncStatusFormat is the `#()` job of the sync field, drawing what the line in syncStatusCommandOption prints.
	syncStatusFormat = "#(#{E:" + syncStatusCommandOption + "})"

	// syncFieldFormat is the sync field and the space after it, drawing nothing while syncStatusCommandOption is unset.
	syncFieldFormat = "#{?#{" + syncStatusCommandOption + "}," + syncStatusFormat + " ,}"

	// statusFormatSessions is status-format[1]: the prime's session button, then one button per other session.
	// The hub's sync field, the current session's check mark and the time follow, right-aligned.
	// The first loop draws only a session matching both reedSessionFilter and the prime mark;
	// it draws nothing when no session is marked.
	// The second draws every other session matching reedSessionFilter, in the #{S:} loop's own order:
	// session name on tmux 3.4 and session id on newer tmux.
	// Each loop takes one format, the only shape tmux 3.4 accepts.
	statusFormatSessions = listPrologueFormat +
		"#{S:#{?#{&&:" + reedSessionFilter + ",#{==:#{" + primeSessionOption + "},1}}," + sessionButtonFormat + ",}}" +
		"#{S:#{?#{&&:" + reedSessionFilter + ",#{!=:#{" + primeSessionOption + "},1}}," + sessionButtonFormat + ",}}" +
		"#[nolist align=right]" + syncFieldFormat + checkMarkFormat + "%H:%M "

	// slackStateCommandOption is the server-global user option holding the shell line the Slack toggles' state job runs.
	// Like the bar's other options it is display only, and no Go decision reads it.
	slackStateCommandOption = "@lym_slack_state_command"

	// slackToggleRange and awayToggleRange name the user ranges of the two Slack toggles, which a click dispatches on.
	slackToggleRange = "slack"
	awayToggleRange  = "away"

	// slackStateJob is the `#()` job the Slack toggles read: the line slackStateCommandOption holds.
	// tmux expands the option's value as a format, so the session's options in the line resolve per session.
	// It runs the job again at a redraw a second or more after its last run.
	// Its output is only matched, never drawn, so an unset option or a job not yet run draws no slack toggle and away unlit.
	slackStateJob = "#(#{E:" + slackStateCommandOption + "})"

	// slackToggleShownCondition is true while the state line holds SlackToggleLit or SlackToggleUnlit:
	// the session is the prime's or a beam's, whose orch has a slack button.
	slackToggleShownCondition = "#{||:#{m:*" + SlackToggleLit + "*," + slackStateJob + "},#{m:*" + SlackToggleUnlit + "*," + slackStateJob + "}}"

	// slackButtonFormat is the drawn slack toggle: a user range labelled slack.
	// It is lit green while the state line holds SlackToggleLit.
	slackButtonFormat = "#[range=user|" + slackToggleRange + " #{?#{m:*" + SlackToggleLit + "*," + slackStateJob + "},bg=green fg=black bold," + unlitButtonStyle + "}] " + slackToggleRange + " #[norange list=on default] "

	// slackToggleFormat is the slack toggle, the button of the session's orch.
	// It is drawn only while slackToggleShownCondition holds.
	slackToggleFormat = "#{?" + slackToggleShownCondition + "," + slackButtonFormat + ",}"

	// awayToggleFormat is the away toggle: a user range labelled away, lit green while the state line holds AwayToggleLit.
	awayToggleFormat = "#[range=user|" + awayToggleRange + " #{?#{m:*" + AwayToggleLit + "*," + slackStateJob + "},bg=green fg=black bold," + unlitButtonStyle + "}] " + awayToggleRange + " #[norange list=on default] "

	// autonomyStateCommandOption is the server-global user option holding the autonomy toggle's state job line.
	// Like the bar's other options it is display only, and no Go decision reads it.
	autonomyStateCommandOption = "@lym_autonomy_state_command"

	// autonomyToggleRange names the user range of the autonomy toggle, which a click dispatches on.
	autonomyToggleRange = "autonomy"

	// autonomyStateJob is the `#()` job the autonomy toggle reads: the line autonomyStateCommandOption holds.
	// Like slackStateJob it resolves the session's options per session and is only matched, never drawn.
	autonomyStateJob = "#(#{E:" + autonomyStateCommandOption + "})"

	// autonomyFullCondition is true while the state line holds AutonomyToggleFull.
	// autonomyHaltsCondition is true while it holds AutonomyToggleHalts.
	autonomyFullCondition  = "#{m:*" + AutonomyToggleFull + "*," + autonomyStateJob + "}"
	autonomyHaltsCondition = "#{m:*" + AutonomyToggleHalts + "*," + autonomyStateJob + "}"

	// autonomyToggleShownCondition is true while the state line holds any autonomy word:
	// the session is the prime's or a beam's, whose orch reads beam.autonomy.
	autonomyToggleShownCondition = "#{||:#{m:*" + AutonomyToggleOff + "*," + autonomyStateJob + "},#{||:" + autonomyHaltsCondition + "," + autonomyFullCondition + "}}"

	// autonomyButtonFormat is the drawn autonomy toggle: a user range labelled auto and the level, off, halts or full.
	// It is lit green at halts and red at full, so a hub left at full stands out.
	autonomyButtonFormat = "#[range=user|" + autonomyToggleRange +
		" #{?" + autonomyFullCondition + ",bg=red fg=white bold,#{?" + autonomyHaltsCondition + ",bg=green fg=black bold," + unlitButtonStyle + "}}]" +
		" auto #{?" + autonomyFullCondition + ",full,#{?" + autonomyHaltsCondition + ",halts,off}} #[norange list=on default] "

	// autonomyToggleFormat is the autonomy toggle of the session's orch.
	// It is drawn only while autonomyToggleShownCondition holds.
	autonomyToggleFormat = "#{?" + autonomyToggleShownCondition + "," + autonomyButtonFormat + ",}"

	// remoteControlRange names the user range of the RC button, which a click dispatches on.
	remoteControlRange = "rc"

	// remoteControlLabel is the text drawn on the RC button.
	remoteControlLabel = "RC"

	// remoteControlShownCondition is true while three things hold.
	// The window's active pane carries strandNamePaneOption, so it is an agent's pane.
	// The RC click line is pinned.
	// The session carries buttonDirOption, the directory the click runs from.
	// So a button that no click could serve is never drawn.
	remoteControlShownCondition = "#{&&:#{" + strandNamePaneOption + "},#{&&:#{" + remoteControlClickCommandOption + "},#{" + buttonDirOption + "}}}"

	// remoteControlButtonFormat is the drawn RC button: a user range labelled RC.
	// It is lit green while the window's active pane carries remoteControlPaneOption.
	remoteControlButtonFormat = "#[range=user|" + remoteControlRange + " #{?#{" + remoteControlPaneOption + "},bg=green fg=black bold," + unlitButtonStyle + "}] " + remoteControlLabel + " #[norange list=on default] "

	// remoteControlToggleFormat is the RC button of the agent in the window's active pane.
	// It is drawn only while remoteControlShownCondition holds.
	remoteControlToggleFormat = "#{?" + remoteControlShownCondition + "," + remoteControlButtonFormat + ",}"

	// statusFormatActions is status-format[2].
	// It holds the follow button, the slack toggle, the RC button, the away toggle and the autonomy toggle.
	// The action row comes after them.
	// A window whose active pane carries @strand draws the row in buttonRowAgentOption;
	// every other window draws the row in buttonRowPlainOption.
	// Both options are unset until the render sets them, so the row is empty until then.
	statusFormatActions = listPrologueFormat + followButtonFormat + slackToggleFormat + remoteControlToggleFormat + awayToggleFormat + autonomyToggleFormat +
		"#{?#{@strand},#{E:" + buttonRowAgentOption + "},#{E:" + buttonRowPlainOption + "}}"

	// statusIntervalSeconds is the bar's redraw interval in seconds.
	// The toggles' state jobs run again at each redraw, so a change made by any route shows within it.
	statusIntervalSeconds = "5"
)
