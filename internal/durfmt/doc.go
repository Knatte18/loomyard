// Package durfmt formats durations for the status panes and the timing report.
// FormatMinutes formats a time still growing in whole minutes, as 12m, 1h05m or 2d03h.
// A pane's text therefore changes at most once a minute.
// FormatSeconds formats a closed span, which never changes again.
// It renders 45s, 12m05s or 1h05m12s below a day and 2d03h from a day on.
// FormatTwoUnits formats a span inside a line of words in its two largest units, as 12m, 1h 5m or 5d 23h.
// It imports the standard library only.
package durfmt
