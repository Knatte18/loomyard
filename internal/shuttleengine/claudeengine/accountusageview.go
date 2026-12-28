// accountusageview.go turns an account, its usage and its forecast into the names and texts that views and reports show.

package claudeengine

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/durfmt"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// forecastsOf returns the forecasts of forecasts whose account candidates holds, in their order.
func forecastsOf(forecasts []accountForecast, candidates []numberedAccount) []accountForecast {
	var kept []accountForecast
	for _, forecast := range forecasts {
		if _, held := findAccount(candidates, forecast.account.number); held {
			kept = append(kept, forecast)
		}
	}
	return kept
}

// accountLabel names an account by the hub letters that map to it and its number, such as `A, B [1]`.
// With no letter it names the number alone, as `[1]`.
func accountLabel(letters []string, number int) string {
	label := "[" + strconv.Itoa(number) + "]"
	if len(letters) == 0 {
		return label
	}
	return strings.Join(letters, ", ") + " " + label
}

// accountUsageOf shows forecast at now as a view outside the engine names it, its letters being letters.
// A window with a reading carries its use, reset and reading time.
// It is stale once the reading is older than the window.
// Every window the account's plan does not lack carries its forecast at its horizon.
// The block shows only while it holds at now.
func accountUsageOf(forecast accountForecast, letters []string, now time.Time) shuttleengine.AccountUsage {
	number := forecast.account.number
	shown := shuttleengine.AccountUsage{Name: accountLabel(letters, number), Number: number, Letters: letters, Active: kindCounts(forecast.active)}
	if forecast.blocked(now) {
		shown.BlockedUntil = forecast.usage.BlockedUntil.UTC()
	}
	for _, window := range forecast.windows {
		reading, read := forecast.usage.Windows[window.window]
		shownWindow := shuttleengine.UsageWindow{Label: statusBarWindowLabels[window.window], Read: read, Absent: window.lacking}
		if !window.lacking {
			shownWindow.Forecast = window.forecast(0)
		}
		if read {
			shownWindow.UsedPercentage = window.used
			shownWindow.ResetsAt = time.Unix(reading.ResetsAt, 0).UTC()
			if reading.ReadAt != 0 {
				shownWindow.ReadAt = time.Unix(reading.ReadAt, 0).UTC()
				shownWindow.Stale = now.Sub(shownWindow.ReadAt) > statusLineWindowLengths[window.window]
			}
		}
		shown.Windows = append(shown.Windows, shownWindow)
	}
	return shown
}

// windowFactText describes one window of an account for a report at now:
// its use, reset, reading age and forecast, or that the account's plan lacks it or it was never read.
func windowFactText(window shuttleengine.UsageWindow, now time.Time) string {
	switch {
	case window.Absent:
		return "absent, the account's plan has no such window"
	case !window.Read:
		return "not read, forecast " + percentText(window.Forecast) + "%"
	}
	text := fmt.Sprintf("%g%% used, resets %s", window.UsedPercentage, window.ResetsAt.Format(time.RFC3339))
	if !window.ReadAt.IsZero() {
		text += ", read " + durfmt.FormatMinutes(now.Sub(window.ReadAt)) + " ago"
	}
	if window.Stale {
		text += ", stale"
	}
	return text + ", forecast " + percentText(window.Forecast) + "%"
}
