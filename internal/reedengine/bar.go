// bar.go declares the tmux format strings of reed's status bar, one per line.
// It also declares the format that finds the pane of a mouse marking, since every session loop stands here.
// The strings follow the default status-format shape of tmux 3.6:
// list mode, the #{W:}, #{P:} and #{S:} loops, and the < and > markers.
// They never read through the current window.
// Line 1 follows window index order:
// the overview windows first, then the agents in start order, then the shell button.
// Line 4 is the action row alone, so a long row never crowds the toggles off the bar.
// The slack, auto and away toggles are those of the orch whose session it is.
// They are drawn only in a prime's or a beam's session, since a task's session has no orch and empty state lines.
// The bar runs no `#()` job, so a redraw starts no process.
// @lym_rc is the mark set once the pane's session records its remote control connecting.
// @strand_color and @lym_unseen are display only.
// @lym_follow and @lym_rc are not: decisions read them, and a click on RC refuses a pane already carrying @lym_rc.
// The decision-bearing @lym_button_spec, @lym_button_dir and @lym_button_answer are not read here.
// A button click reads them to decide what to run and where.

package reedengine

// The words of the Slack state line the toggles read.
// SlackToggleLit draws the slack toggle lit and SlackToggleUnlit draws it unlit.
// A line with neither draws no slack toggle.
// AwayToggleLit and AwayToggleUnlit do the same for the away toggle.
// AwayInheritedWord says the away state in force is inherited, and draws that toggle's name in brackets.
// The state line is pushed into @lym_slack_state.
const (
	SlackToggleLit    = "slack-on"
	SlackToggleUnlit  = "slack-off"
	AwayToggleLit     = "away-on"
	AwayToggleUnlit   = "away-off"
	AwayInheritedWord = "away-inherited"
)

// The values a click on the auto toggle goes through, in this order.
// The first two are the beam.autonomy levels.
const (
	autonomyOffLevel = "off"
	autonomyOnLevel  = "on"
	// AutonomyInherit takes a beam's own level away, so it follows the level above it.
	// The prime's toggle leaves it out.
	AutonomyInherit = "inherit"
)

// The words of the autonomy state line the auto toggle reads.
// AutonomyOnWord draws the toggle lit and AutonomyOffWord draws it unlit.
// A line with neither draws no auto toggle.
// The state line is pushed into @lym_autonomy_state.
const (
	AutonomyOffWord = "autonomy-" + autonomyOffLevel
	AutonomyOnWord  = "autonomy-" + autonomyOnLevel
	// AutonomyBeamWord says the worktree has a level above it to inherit.
	AutonomyBeamWord = "autonomy-beam"
	// AutonomyInheritedWord says the level in force is inherited, and draws the toggle's name in brackets.
	AutonomyInheritedWord = "autonomy-inherited"
)

// RemoteControlOnVerb is the name of the `orch` verb a click on the RC button runs.
const RemoteControlOnVerb = "rc-on"

// AutonomySetVerb is the name of the hidden `beam` verb a click on the auto toggle runs.
// The click hands it the value after the one the toggle shows.
const AutonomySetVerb = "autonomy-set"

// The `gate farm` verb a click on the farm field runs, and its two leaves.
// The click runs FarmThrottleOffVerb while the field holds FarmThrottledWord, and FarmThrottleOnVerb otherwise.
const (
	FarmThrottleVerb    = "throttle"
	FarmThrottleOnVerb  = "on"
	FarmThrottleOffVerb = "off"
)

// FarmThrottledWord is the word of the farm field that says the hub's farm machine is throttled.
// The field is pushed into @lym_farm_status.
const FarmThrottledWord = "throttled"

const (
	// strandColorFormat expands to a strand pane's @strand_color, or white when the pane has none.
	strandColorFormat = "#{?#{@strand_color},#{@strand_color},white}"

	// strandWaitFormat expands to " ⏳<label> <minutes>m" while the pane's @lym_wait is set, and to nothing otherwise.
	// The minutes are those from @lym_wait_start to the strftime epoch (%s) of each status refresh.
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

	// windowWaitFormat expands each pane's wait mark for the window the #{W:} loop is on.
	// Every waiting strand of an own window shows on its button.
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
	// It is display only.
	primeSessionOption = "@lym_prime_session"

	// checkMarkOption, checkMarkStateOption and checkMarkStartOption are the session user options of a check mark:
	// its text, its state (running, green or failed), and the epoch seconds the step in flight started.
	// They are display only.
	checkMarkOption      = "@lym_check"
	checkMarkStateOption = "@lym_check_state"
	checkMarkStartOption = "@lym_check_start"

	// buttonRowPlainOption and buttonRowAgentOption are the session user options holding the rendered action row.
	// The plain one serves a window whose active pane is no strand pane;
	// the agent one serves a window whose active pane carries @strand.
	// They are display only.
	buttonRowPlainOption = "@lym_buttons_plain"
	buttonRowAgentOption = "@lym_buttons_agent"

	// checkMarkStyleFormat expands to a check mark's style by its state:
	// black on green for green, white on red for failed, and yellow on dark grey otherwise.
	checkMarkStyleFormat = "#{?#{==:#{" + checkMarkStateOption + "},green},bg=green fg=black bold,#{?#{==:#{" + checkMarkStateOption + "},failed},bg=red fg=white bold,bg=colour236 fg=yellow}}"

	// checkMarkFormat expands to the current session's check mark:
	// its text, then, while a start is set, the seconds since it, and to nothing when no mark is set.
	// The seconds are those from the start to the strftime epoch (%s) of each status refresh.
	checkMarkFormat = "#{?#{" + checkMarkOption + "},#[" + checkMarkStyleFormat + "] #{" + checkMarkOption + "}#{?#{" + checkMarkStartOption + "}, #{e|-:%s,#{" + checkMarkStartOption + "}}s,} #[default] ,}"

	// sessionButtonFormat is one session button, a session range.
	// The client's session shows its full name lit, every other session its name cut to 12 characters.
	sessionButtonFormat = "#{?#{==:#{session_name},#{client_session}},#[range=session|#{session_id} list=focus bg=yellow fg=black bold] #{session_name} #[norange list=on default] ,#[range=session|#{session_id} " + unlitButtonStyle + "] #{=12:session_name} #[norange list=on default] }"

	// followButtonFormat is the follow button, the first entry of line 3:
	// a user range labelled follow, lit green while the current session's @lym_follow is not off, and unlit while it is.
	followButtonFormat = "#[range=user|follow #{?#{!=:#{@lym_follow},off},bg=green fg=black bold," + unlitButtonStyle + "}] follow #[norange list=on default] "

	// syncStatusOption is the server-global user option holding the hub's pushed sync field.
	// It is display only.
	syncStatusOption = "@lym_sync_status"

	// syncFieldFormat is the sync field and the space after it, drawing nothing while the field is unset or empty.
	syncFieldFormat = "#{?#{" + syncStatusOption + "},#{" + syncStatusOption + "} ,}"

	// farmStatusOption is the server-global user option holding the hub's pushed farm field.
	// It is display only.
	farmStatusOption = "@lym_farm_status"

	// farmFieldRange names the user range of the farm field, which a click dispatches on.
	farmFieldRange = "farm"

	// farmThrottledCondition is true while the farm field holds FarmThrottledWord.
	// The field is lit while it holds, and a click on the field then ends the throttle.
	farmThrottledCondition = "#{m:*" + FarmThrottledWord + "*,#{" + farmStatusOption + "}}"

	// farmFieldFormat is the farm field, a user range, and the space after it.
	// It draws nothing while the field is unset or empty, and is lit yellow while the farm machine is throttled.
	farmFieldFormat = "#{?#{" + farmStatusOption + "},#[range=user|" + farmFieldRange + " #{?" + farmThrottledCondition + ",bg=yellow fg=black bold," + unlitButtonStyle + "}] #{" + farmStatusOption + "} #[norange default] ,}"

	// statusFormatSessions is status-format[1]: the prime's session button, then one button per other session.
	// The hub's farm field and sync field, the current session's check mark and the time follow, right-aligned.
	// Only a session that counts as reed's gets a button, and no prime button is drawn when no session is marked.
	// The other sessions stand in the #{S:} loop's own order: session name on tmux 3.4 and session id on newer tmux.
	// Each #{S:} loop must take one format only, the only shape tmux 3.4 accepts.
	statusFormatSessions = listPrologueFormat +
		"#{S:#{?#{&&:" + reedSessionFilter + ",#{==:#{" + primeSessionOption + "},1}}," + sessionButtonFormat + ",}}" +
		"#{S:#{?#{&&:" + reedSessionFilter + ",#{!=:#{" + primeSessionOption + "},1}}," + sessionButtonFormat + ",}}" +
		"#[nolist align=right]" + farmFieldFormat + syncFieldFormat + checkMarkFormat + "%H:%M "

	// slackStateOption is the session user option holding the pushed Slack state line the toggles read.
	// It is display only.
	slackStateOption = "@lym_slack_state"

	// slackToggleRange and awayToggleRange name the user ranges of the two Slack toggles, which a click dispatches on.
	slackToggleRange = "slack"
	awayToggleRange  = "away"

	// slackState expands to the session's Slack state line.
	// It is only matched, never drawn, so an option not yet pushed draws neither toggle.
	slackState = "#{" + slackStateOption + "}"

	// slackToggleShownCondition is true while the state line holds SlackToggleLit or SlackToggleUnlit:
	// the session is the prime's or a beam's, whose orch has a slack button.
	slackToggleShownCondition = "#{||:#{m:*" + SlackToggleLit + "*," + slackState + "},#{m:*" + SlackToggleUnlit + "*," + slackState + "}}"

	// slackButtonFormat is the drawn slack toggle: a user range labelled slack.
	// It is lit green while the state line holds SlackToggleLit.
	slackButtonFormat = "#[range=user|" + slackToggleRange + " #{?#{m:*" + SlackToggleLit + "*," + slackState + "},bg=green fg=black bold," + unlitButtonStyle + "}] " + slackToggleRange + " #[norange list=on default] "

	// slackToggleFormat is the slack toggle, the button of the session's orch.
	// It is drawn only while the state line holds SlackToggleLit or SlackToggleUnlit.
	slackToggleFormat = "#{?" + slackToggleShownCondition + "," + slackButtonFormat + ",}"

	// awayToggleShownCondition is true while the state line holds AwayToggleLit or AwayToggleUnlit:
	// the session is the prime's or a beam's, whose orch the operator can be away from.
	awayToggleShownCondition = "#{||:#{m:*" + AwayToggleLit + "*," + slackState + "},#{m:*" + AwayToggleUnlit + "*," + slackState + "}}"

	// awayLabelFormat is the text drawn on the away toggle, in brackets while the away state is inherited.
	awayLabelFormat = "#{?#{m:*" + AwayInheritedWord + "*," + slackState + "},[" + awayToggleRange + "]," + awayToggleRange + "}"

	// awayButtonFormat is the drawn away toggle: a user range labelled away.
	// It is lit green while the state line holds AwayToggleLit.
	awayButtonFormat = "#[range=user|" + awayToggleRange + " #{?#{m:*" + AwayToggleLit + "*," + slackState + "},bg=green fg=black bold," + unlitButtonStyle + "}] " + awayLabelFormat + " #[norange list=on default] "

	// awayToggleFormat is the away toggle of the session's orch.
	// It is drawn only while the state line holds AwayToggleLit or AwayToggleUnlit.
	awayToggleFormat = "#{?" + awayToggleShownCondition + "," + awayButtonFormat + ",}"

	// autonomyStateOption is the session user option holding the pushed autonomy state line the auto toggle reads.
	// It is display only.
	autonomyStateOption = "@lym_autonomy_state"

	// autonomyState expands to the session's autonomy state line.
	// It is only matched, never drawn.
	autonomyState = "#{" + autonomyStateOption + "}"

	// autonomyToggleRange names the user range of the auto toggle, which a click dispatches on, and is its name on the bar.
	autonomyToggleRange = "auto"

	// autonomyOnCondition is true while the state line holds AutonomyOnWord.
	autonomyOnCondition = "#{m:*" + AutonomyOnWord + "*," + autonomyState + "}"

	// autonomyShownCondition is true while the state line holds a level's word:
	// the session is the prime's or a beam's, whose orch reads beam.autonomy.
	autonomyShownCondition = "#{||:#{m:*" + AutonomyOffWord + "*," + autonomyState + "}," + autonomyOnCondition + "}"

	// autonomyBeamCondition is true while the state line holds AutonomyBeamWord.
	autonomyBeamCondition = "#{m:*" + AutonomyBeamWord + "*," + autonomyState + "}"

	// autonomyInheritedCondition is true while the state line holds AutonomyInheritedWord.
	autonomyInheritedCondition = "#{m:*" + AutonomyInheritedWord + "*," + autonomyState + "}"

	// autonomyNextValue expands to the value after the one the toggle shows: off, on and, in a beam, inherit.
	autonomyNextValue = "#{?" + autonomyInheritedCondition + "," + autonomyOffLevel +
		",#{?" + autonomyOnCondition + ",#{?" + autonomyBeamCondition + "," + AutonomyInherit + "," + autonomyOffLevel + "}," + autonomyOnLevel + "}}"

	// autonomyLabelFormat is the text drawn on the auto toggle, in brackets while the level is inherited.
	autonomyLabelFormat = "#{?" + autonomyInheritedCondition + ",[" + autonomyToggleRange + "]," + autonomyToggleRange + "}"

	// autonomyButtonFormat is the drawn auto toggle: a user range labelled auto.
	// It is lit red while the state line holds AutonomyOnWord, so an orch left with auto on stands out.
	autonomyButtonFormat = "#[range=user|" + autonomyToggleRange + " #{?" + autonomyOnCondition + ",bg=red fg=white bold," + unlitButtonStyle + "}] " + autonomyLabelFormat + " #[norange list=on default] "

	// autonomyToggleFormat is the auto toggle of the session's orch.
	// It is drawn only while the state line holds AutonomyOffWord or AutonomyOnWord.
	autonomyToggleFormat = "#{?" + autonomyShownCondition + "," + autonomyButtonFormat + ",}"

	// remoteControlRange names the user range of the RC button, which a click dispatches on.
	remoteControlRange = "rc"

	// remoteControlLabel is the text drawn on the RC button.
	remoteControlLabel = "RC"

	// remoteControlShownCondition is true while three things hold.
	// The window's active pane carries @lym_strand_name, so it is an agent's pane.
	// The RC click line is pinned.
	// The session carries @lym_button_dir, the directory the click runs from.
	// So a button that no click could serve is never drawn.
	remoteControlShownCondition = "#{&&:#{" + strandNamePaneOption + "},#{&&:#{" + remoteControlClickCommandOption + "},#{" + buttonDirOption + "}}}"

	// remoteControlButtonFormat is the drawn RC button: a user range labelled RC.
	// It is lit green while the window's active pane carries @lym_rc.
	remoteControlButtonFormat = "#[range=user|" + remoteControlRange + " #{?#{" + remoteControlPaneOption + "},bg=green fg=black bold," + unlitButtonStyle + "}] " + remoteControlLabel + " #[norange list=on default] "

	// remoteControlToggleFormat is the RC button of the agent in the window's active pane.
	// It is drawn only while that pane carries @lym_strand_name, the RC click line is pinned
	// and the session carries @lym_button_dir.
	remoteControlToggleFormat = "#{?" + remoteControlShownCondition + "," + remoteControlButtonFormat + ",}"

	// statusFormatToggles is status-format[2].
	// It holds the follow button, then the toggles RC, slack, auto and away.
	statusFormatToggles = listPrologueFormat + followButtonFormat + remoteControlToggleFormat + slackToggleFormat + autonomyToggleFormat + awayToggleFormat

	// statusFormatActions is status-format[3], the action row.
	// A window whose active pane carries @strand draws the row in @lym_buttons_agent;
	// every other window draws the row in @lym_buttons_plain.
	// Both options start unset, so the row is empty until they are set.
	statusFormatActions = listPrologueFormat + "#{?#{@strand},#{E:" + buttonRowAgentOption + "},#{E:" + buttonRowPlainOption + "}}"

	// statusIntervalSeconds is the bar's redraw interval in seconds.
	// Each redraw moves the clock, the wait marks' minutes and the check mark's seconds on.
	statusIntervalSeconds = "5"
)

// markedPaneID expands to the id of the marked pane: the client's active one, when it has a selection.
// Otherwise it expands to nothing.
// The session is the client's own: a release on another session's button makes that session the one under the mouse.
const markedPaneID = "#{S:#{?#{==:#{session_name},#{client_session}},#{W:,#{P:,#{?selection_present,#{pane_id},}}},}}"
