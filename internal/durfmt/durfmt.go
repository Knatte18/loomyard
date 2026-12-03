// durfmt.go holds the duration formats the status panes, the account usage lines and the timing report print.

package durfmt

import (
	"fmt"
	"time"
)

// FormatMinutes renders d in whole minutes as `12m`, `1h05m` or `2d03h`, so a pane line changes at most once a minute.
// A negative d renders as `0m`.
func FormatMinutes(d time.Duration) string {
	minutes := max(int(d/time.Minute), 0)
	switch {
	case minutes < 60:
		return fmt.Sprintf("%dm", minutes)
	case minutes < 24*60:
		return fmt.Sprintf("%dh%02dm", minutes/60, minutes%60)
	default:
		return fmt.Sprintf("%dd%02dh", minutes/(24*60), minutes/60%24)
	}
}

// FormatTwoUnits renders d in whole minutes in its largest unit and the next one down, as `12m`, `1h 5m` or `5d 23h`.
// A next unit of zero is left out, as in `6h` or `5d`, and a negative d renders as `0m`.
func FormatTwoUnits(d time.Duration) string {
	minutes := max(int(d/time.Minute), 0)
	switch {
	case minutes < 60:
		return fmt.Sprintf("%dm", minutes)
	case minutes < 24*60:
		return joinUnits(minutes/60, "h", minutes%60, "m")
	default:
		return joinUnits(minutes/(24*60), "d", minutes/60%24, "h")
	}
}

// joinUnits renders a count of a large unit followed by a count of the next unit down, leaving out a small count of zero.
func joinUnits(large int, largeUnit string, small int, smallUnit string) string {
	if small == 0 {
		return fmt.Sprintf("%d%s", large, largeUnit)
	}
	return fmt.Sprintf("%d%s %d%s", large, largeUnit, small, smallUnit)
}

// FormatSeconds renders a closed span in whole seconds as `45s`, `12m05s` or `1h05m12s`.
// From one day on it renders days and hours only, as `2d03h`.
// A negative d renders as `0s`.
func FormatSeconds(d time.Duration) string {
	seconds := max(int(d/time.Second), 0)
	switch {
	case seconds < 60:
		return fmt.Sprintf("%ds", seconds)
	case seconds < 60*60:
		return fmt.Sprintf("%dm%02ds", seconds/60, seconds%60)
	case seconds < 24*60*60:
		return fmt.Sprintf("%dh%02dm%02ds", seconds/3600, seconds/60%60, seconds%60)
	default:
		return FormatMinutes(d)
	}
}
