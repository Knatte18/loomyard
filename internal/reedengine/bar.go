// bar.go declares the tmux format strings of reed's status bar, one per line.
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
// Line 2 ends with the hub's farm field and sync field, then the current session's check mark, before the clock.
// The farm field is the server-global @lym_farm_status, and the sync field the server-global @lym_sync_status.
// A click on the farm field turns the throttle of the hub's farm machine on, or off while the field shows it.
// The check mark is read from the session user options @lym_check, @lym_check_state and @lym_check_start.
// Line 3 is the follow button, the slack toggle, the RC button and the away toggle.
// The autonomy buttons and the tenting switch end it.
// Line 4 is the action row alone, so a long row never crowds the toggles off the bar.
// The slack toggle is the button of the orch whose session it is, drawn only in a prime's or a beam's session.
// The toggles read the Slack state from the session option @lym_slack_state.
// A task's session has no orch, so its state line holds no slack word and the bar draws the away toggle alone.
// The autonomy buttons are one per beam.autonomy level, off, halts and full, the orch's current level lit.
// They read it from the session option @lym_autonomy_state, so they too are drawn only in a prime's or a beam's session.
// The tenting switch is the hub's own: it reads the server-global @lym_tenting_state, whatever the session.
// It is an on and an off button, one of them lit, while the state line holds either word.
// It is a plain n/a with no click while the line holds the n/a word.
// The hub's watchdog computes the sync field and every state line and pushes each when it changes or may be missing,
// so the bar runs no `#()` job and a redraw starts no process.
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
// The state line is what the hub's watchdog pushes into @lym_slack_state.
const (
	SlackToggleLit   = "slack-on"
	SlackToggleUnlit = "slack-off"
	AwayToggleLit    = "away-on"
)

// autonomyButtonPrefix starts the word of each autonomy button.
const autonomyButtonPrefix = "autonomy-"

// The words of the autonomy buttons, one per beam.autonomy level.
// Each is the word of the autonomy state line that lights its button, and the name of its button's user range.
// A state line with none of them draws no autonomy button.
// The state line is what the hub's watchdog pushes into @lym_autonomy_state.
const (
	AutonomyButtonOff   = autonomyButtonPrefix + "off"
	AutonomyButtonHalts = autonomyButtonPrefix + "halts"
	AutonomyButtonFull  = autonomyButtonPrefix + "full"
)

// The words of the tenting state line the tenting switch reads.
// TentingButtonOn, TentingButtonShim and TentingButtonOff are each the word that lights its button,
// and the name of its button's user range.
// TentingNotApplicableWord draws a plain unlit n/a and no range.
// A state line with none of them draws no tenting switch.
// The state line is what the hub's watchdog pushes into @lym_tenting_state.
const (
	TentingButtonOn          = "tenting-on"
	TentingButtonShim        = "tenting-shim"
	TentingButtonOff         = "tenting-off"
	TentingNotApplicableWord = "tenting-n/a"
)

// TentingSetVerb is the name of the hidden `shuttle` verb a click on a tenting button runs.
// The click hands it the clicked button's word.
const TentingSetVerb = "tenting-set"

// RemoteControlOnVerb is the name of the `orch` verb a click on the RC button runs.
const RemoteControlOnVerb = "rc-on"

// AutonomySetVerb is the name of the hidden `beam` verb a click on an autonomy button runs.
// The click hands it the clicked button's word.
const AutonomySetVerb = "autonomy-set"

// The `gate farm` verb a click on the farm field runs, and its two leaves.
// The click runs FarmThrottleOffVerb while the field holds FarmThrottledWord, and FarmThrottleOnVerb otherwise.
const (
	FarmThrottleVerb    = "throttle"
	FarmThrottleOnVerb  = "on"
	FarmThrottleOffVerb = "off"
)

// FarmThrottledWord is the word of the farm field that says the hub's farm machine is throttled.
// The field is what the hub's watchdog pushes into @lym_farm_status.
const FarmThrottledWord = "throttled"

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

	// strandWarningFormat expands to " ⚠<warning>" while the pane's @lym_warn is set, and to nothing otherwise.
	strandWarningFormat = "#{?#{@lym_warn}, ⚠#{@lym_warn},}"

	// windowWaitFormat expands each pane's strandWaitFormat and strandWarningFormat for the window the #{W:} loop is on.
	// Every waiting or warned strand of an own window shows on its button.
	windowWaitFormat = "#{P:" + strandWaitFormat + strandWarningFormat + "}"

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

	// syncStatusOption is the server-global user option holding the hub's sync field, which the hub's watchdog pushes.
	// Like the bar's other options it is display only, and no Go decision reads it.
	syncStatusOption = "@lym_sync_status"

	// syncFieldFormat is the sync field and the space after it, drawing nothing while syncStatusOption is unset or empty.
	syncFieldFormat = "#{?#{" + syncStatusOption + "},#{" + syncStatusOption + "} ,}"

	// farmStatusOption is the server-global user option holding the hub's farm field, which the hub's watchdog pushes.
	// Like the bar's other options it is display only, and no Go decision reads it.
	farmStatusOption = "@lym_farm_status"

	// farmFieldRange names the user range of the farm field, which a click dispatches on.
	farmFieldRange = "farm"

	// farmThrottledCondition is true while the farm field holds FarmThrottledWord.
	// The field is lit while it holds, and a click on the field then ends the throttle.
	farmThrottledCondition = "#{m:*" + FarmThrottledWord + "*,#{" + farmStatusOption + "}}"

	// farmFieldFormat is the farm field, a user range, and the space after it.
	// It draws nothing while farmStatusOption is unset or empty, and is lit yellow while the farm machine is throttled.
	farmFieldFormat = "#{?#{" + farmStatusOption + "},#[range=user|" + farmFieldRange + " #{?" + farmThrottledCondition + ",bg=yellow fg=black bold," + unlitButtonStyle + "}] #{" + farmStatusOption + "} #[norange default] ,}"

	// statusFormatSessions is status-format[1]: the prime's session button, then one button per other session.
	// The hub's farm field and sync field, the current session's check mark and the time follow, right-aligned.
	// The first loop draws only a session matching both reedSessionFilter and the prime mark;
	// it draws nothing when no session is marked.
	// The second draws every other session matching reedSessionFilter, in the #{S:} loop's own order:
	// session name on tmux 3.4 and session id on newer tmux.
	// Each loop takes one format, the only shape tmux 3.4 accepts.
	statusFormatSessions = listPrologueFormat +
		"#{S:#{?#{&&:" + reedSessionFilter + ",#{==:#{" + primeSessionOption + "},1}}," + sessionButtonFormat + ",}}" +
		"#{S:#{?#{&&:" + reedSessionFilter + ",#{!=:#{" + primeSessionOption + "},1}}," + sessionButtonFormat + ",}}" +
		"#[nolist align=right]" + farmFieldFormat + syncFieldFormat + checkMarkFormat + "%H:%M "

	// slackStateOption is the session user option holding the Slack state line the toggles read.
	// The hub's watchdog pushes it.
	// Like the bar's other options it is display only, and no Go decision reads it.
	slackStateOption = "@lym_slack_state"

	// slackToggleRange and awayToggleRange name the user ranges of the two Slack toggles, which a click dispatches on.
	slackToggleRange = "slack"
	awayToggleRange  = "away"

	// slackState expands to the session's Slack state line.
	// It is only matched, never drawn, so an option not yet pushed draws no slack toggle and away unlit.
	slackState = "#{" + slackStateOption + "}"

	// slackToggleShownCondition is true while the state line holds SlackToggleLit or SlackToggleUnlit:
	// the session is the prime's or a beam's, whose orch has a slack button.
	slackToggleShownCondition = "#{||:#{m:*" + SlackToggleLit + "*," + slackState + "},#{m:*" + SlackToggleUnlit + "*," + slackState + "}}"

	// slackButtonFormat is the drawn slack toggle: a user range labelled slack.
	// It is lit green while the state line holds SlackToggleLit.
	slackButtonFormat = "#[range=user|" + slackToggleRange + " #{?#{m:*" + SlackToggleLit + "*," + slackState + "},bg=green fg=black bold," + unlitButtonStyle + "}] " + slackToggleRange + " #[norange list=on default] "

	// slackToggleFormat is the slack toggle, the button of the session's orch.
	// It is drawn only while slackToggleShownCondition holds.
	slackToggleFormat = "#{?" + slackToggleShownCondition + "," + slackButtonFormat + ",}"

	// awayToggleFormat is the away toggle: a user range labelled away, lit green while the state line holds AwayToggleLit.
	awayToggleFormat = "#[range=user|" + awayToggleRange + " #{?#{m:*" + AwayToggleLit + "*," + slackState + "},bg=green fg=black bold," + unlitButtonStyle + "}] " + awayToggleRange + " #[norange list=on default] "

	// autonomyStateOption is the session user option holding the autonomy state line the autonomy buttons read.
	// The hub's watchdog pushes it.
	// Like the bar's other options it is display only, and no Go decision reads it.
	autonomyStateOption = "@lym_autonomy_state"

	// autonomyState expands to the session's autonomy state line.
	// Like slackState it is only matched, never drawn.
	autonomyState = "#{" + autonomyStateOption + "}"

	// Each autonomy level's condition is true while the state line holds the word of that level's button.
	autonomyOffCondition   = "#{m:*" + AutonomyButtonOff + "*," + autonomyState + "}"
	autonomyHaltsCondition = "#{m:*" + AutonomyButtonHalts + "*," + autonomyState + "}"
	autonomyFullCondition  = "#{m:*" + AutonomyButtonFull + "*," + autonomyState + "}"

	// autonomyShownCondition is true while the state line holds any autonomy word:
	// the session is the prime's or a beam's, whose orch reads beam.autonomy.
	autonomyShownCondition = "#{||:" + autonomyOffCondition + ",#{||:" + autonomyHaltsCondition + "," + autonomyFullCondition + "}}"

	// autonomyOffButtonFormat, autonomyHaltsButtonFormat and autonomyFullButtonFormat are the autonomy buttons:
	// each a user range named by its word and labelled with its level.
	// Only the button of the current level is lit: off white, halts green and full red, so a hub left at full stands out.
	autonomyOffButtonFormat   = "#[range=user|" + AutonomyButtonOff + " #{?" + autonomyOffCondition + ",bg=white fg=black bold," + unlitButtonStyle + "}] off #[norange list=on default] "
	autonomyHaltsButtonFormat = "#[range=user|" + AutonomyButtonHalts + " #{?" + autonomyHaltsCondition + ",bg=green fg=black bold," + unlitButtonStyle + "}] halts #[norange list=on default] "
	autonomyFullButtonFormat  = "#[range=user|" + AutonomyButtonFull + " #{?" + autonomyFullCondition + ",bg=red fg=white bold," + unlitButtonStyle + "}] full #[norange list=on default] "

	// autonomyButtonsFormat is the autonomy buttons of the session's orch, after the plain label auto.
	// They are drawn only while autonomyShownCondition holds.
	autonomyButtonsFormat = "#{?" + autonomyShownCondition + ",auto " + autonomyOffButtonFormat + autonomyHaltsButtonFormat + autonomyFullButtonFormat + ",}"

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

	// tentingStateOption is the server-global user option holding the hub's tenting state line.
	// The hub's watchdog pushes it.
	// Like the bar's other options it is display only, and no Go decision reads it.
	tentingStateOption = "@lym_tenting_state"

	// tentingState expands to the hub's tenting state line.
	// It is only matched, never drawn.
	tentingState = "#{" + tentingStateOption + "}"

	// Each tenting word's condition is true while the state line holds that word.
	tentingOnCondition            = "#{m:*" + TentingButtonOn + "*," + tentingState + "}"
	tentingShimCondition          = "#{m:*" + TentingButtonShim + "*," + tentingState + "}"
	tentingOffCondition           = "#{m:*" + TentingButtonOff + "*," + tentingState + "}"
	tentingNotApplicableCondition = "#{m:*" + TentingNotApplicableWord + "*," + tentingState + "}"

	// tentingSwitchShownCondition is true while the state line holds any button word: tenting can be on here.
	tentingSwitchShownCondition = "#{||:" + tentingOnCondition + ",#{||:" + tentingShimCondition + "," + tentingOffCondition + "}}"

	// tentingOnButtonFormat, tentingShimButtonFormat and tentingOffButtonFormat are the tenting buttons:
	// each a user range named by its word and labelled with its state.
	// Only the button of the current state is lit: on green, shim yellow and off white.
	tentingOnButtonFormat   = "#[range=user|" + TentingButtonOn + " #{?" + tentingOnCondition + ",bg=green fg=black bold," + unlitButtonStyle + "}] on #[norange list=on default] "
	tentingShimButtonFormat = "#[range=user|" + TentingButtonShim + " #{?" + tentingShimCondition + ",bg=yellow fg=black bold," + unlitButtonStyle + "}] shim #[norange list=on default] "
	tentingOffButtonFormat  = "#[range=user|" + TentingButtonOff + " #{?" + tentingOffCondition + ",bg=white fg=black bold," + unlitButtonStyle + "}] off #[norange list=on default] "

	// tentingFormat is the tenting switch, after the plain label tenting.
	// While tentingSwitchShownCondition holds it is the on, shim and off buttons.
	// While the state line holds TentingNotApplicableWord it is a plain unlit n/a with no range.
	// A click on it then dispatches nothing.
	// It draws nothing while the state line is unset or empty.
	tentingFormat = "#{?" + tentingSwitchShownCondition + ",tenting " + tentingOnButtonFormat + tentingShimButtonFormat + tentingOffButtonFormat + ",#{?" + tentingNotApplicableCondition + ",tenting n/a ,}}"

	// statusFormatToggles is status-format[2].
	// It holds the follow button, the slack toggle, the RC button and the away toggle.
	// The autonomy buttons and the tenting switch end it.
	statusFormatToggles = listPrologueFormat + followButtonFormat + slackToggleFormat + remoteControlToggleFormat + awayToggleFormat + autonomyButtonsFormat + tentingFormat

	// statusFormatActions is status-format[3], the action row.
	// A window whose active pane carries @strand draws the row in buttonRowAgentOption;
	// every other window draws the row in buttonRowPlainOption.
	// Both options are unset until the render sets them, so the row is empty until then.
	statusFormatActions = listPrologueFormat + "#{?#{@strand},#{E:" + buttonRowAgentOption + "},#{E:" + buttonRowPlainOption + "}}"

	// statusIntervalSeconds is the bar's redraw interval in seconds.
	// Each redraw moves the clock, the wait marks' minutes and the check mark's seconds on.
	statusIntervalSeconds = "5"
)
