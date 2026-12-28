// Package statuspane provides the mechanics of a status pane:
// a redraw-in-place pane loop and a cache of a polled state file.
// It takes every path and size it works on as values.
//
// A pane redraws only when the text or the terminal size changed.
// No line of an earlier, longer or wider frame survives on screen or in the scrollback that tmux pulls back.
// An unchanged pane wakes less and less often, as PATTERN-daemon-wakeups requires.
// A terminal resize redraws at once where the platform signals one, through the channel NotifyResize returns,
// and a value on Pane.Wake polls at once; the idle wake rate is unchanged by either.
// By default a pane re-execs onto a replaced lym binary without an extra wake,
// and keeps its pane, its strand binding and its TMUX_PANE.
//
// Sidecar and StrandCurrent let a bootstrap replace a status strand launched by an older build.
//
// Show every time still growing in minutes, so a pane's text changes at most once a minute.
// Show a closed span in seconds: it never changes again and so costs no redraw.
package statuspane
