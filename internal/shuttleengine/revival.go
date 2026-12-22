// revival.go rewrites the stored pane line a resume or relaunch of a strand replays.

package shuttleengine

import "github.com/Knatte18/loomyard/internal/tenting"

// Revival returns the rewrite of a stored pane line that a resume or relaunch of a strand replays.
// A tenter wrap the line opens with is removed, so the line it held runs outside every tent.
// filter then drops from that line what the current configuration no longer allows.
func Revival(filter func(line string) string) func(line string) string {
	return func(line string) string {
		// Inside a wrap the line is quoted, and an edit there can break the quoting, so the wrap goes first.
		unwrapped, _ := tenting.Unwrap(line)
		return filter(unwrapped)
	}
}
