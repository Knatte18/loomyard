// forecast.go forecasts each account's usage windows from the rates its sessions were measured at.
// The rates come from the account's sample log, and the burn from the launches active on it and its open reservations.
// An account admits one more session while its five-hour forecast with that session is at most the five-hour target,
// and its seven-day window is below its limit.
// A session whose expected time is known also needs room in each window to the end of that time.
// A window the session alone would outrun is exempt.
// It also forecasts the seven-day room the orch sessions on an account need until that window's reset.

package claudeengine

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/durfmt"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// The usage windows a status line or the account usage endpoint reports, by name.
const (
	fiveHourWindow = "five_hour"
	sevenDayWindow = "seven_day"
)

// usageLimitPercentage is the used percentage at which a window's usage limit stops the account's sessions.
const usageLimitPercentage = 100.0

// reservationLapse is how long a reservation stays open after it was written or last renewed.
const reservationLapse = 10 * time.Minute

// reservation is a session promised to an account before its launch stamps the session ledger.
// An open reservation counts in the account's burn as an active launch of its kind and model does.
type reservation struct {
	// Account is the account number the session is promised to, in decimal.
	Account string `json:"account"`
	// Kind is the kind of the promised session.
	Kind string `json:"kind"`
	// Model is the model key of the promised session.
	Model string `json:"model"`
	// At is when the reservation was written or last renewed.
	At time.Time `json:"at"`
	// Hub is the account directory of the hub whose worktree the session is promised for.
	Hub string `json:"hub,omitempty"`
	// Worktree is the name of the worktree the session is promised for.
	Worktree string `json:"worktree,omitempty"`
	// Taken reports that a launch took the reservation, which then lasts until the launch stamps activity or it lapses.
	Taken bool `json:"taken,omitempty"`
}

// open reports whether the reservation holds at now: it was written or renewed less than reservationLapse before.
func (r reservation) open(now time.Time) bool {
	return now.Sub(r.At) < reservationLapse
}

// openOn reports whether the reservation is promised to account and open at now.
func (r reservation) openOn(account string, now time.Time) bool {
	return r.Account == account && r.open(now)
}

// rateTally sums one rate key's measured use: the rise shared to its launches and their summed active time.
type rateTally struct {
	rise   float64
	active time.Duration
}

// add returns the tally with rise and active added.
func (t rateTally) add(rise float64, active time.Duration) rateTally {
	return rateTally{rise: t.rise + rise, active: t.active + active}
}

// windowRates holds one account's rate tallies in one usage window, by key.
type windowRates struct {
	byKindModel map[activeLaunch]rateTally
	byKind      map[string]rateTally
	account     rateTally
}

// measureRates tallies the rise of window over each pair of consecutive samples, oldest first.
// A pair counts only when its earlier sample lies at or after since.
// Both samples must also hold the window in one period, the same reset, and each must hold an active launch.
// Its rise is shared equally among the launches active at its later sample,
// and each of them adds the time between the two samples to the active time of its keys.
func measureRates(samples []usageSample, window string, since time.Time) windowRates {
	rates := windowRates{byKindModel: map[activeLaunch]rateTally{}, byKind: map[string]rateTally{}}
	for i := 1; i < len(samples); i++ {
		earlier, later := samples[i-1], samples[i]
		before, heldBefore := earlier.Windows[window]
		after, heldAfter := later.Windows[window]
		if earlier.At.Before(since) || !heldBefore || !heldAfter || before.ResetsAt != after.ResetsAt ||
			len(earlier.Active) == 0 || len(later.Active) == 0 {
			continue
		}
		span := later.At.Sub(earlier.At)
		share := max(after.UsedPercentage-before.UsedPercentage, 0) / float64(len(later.Active))
		for _, launch := range later.Active {
			rates.byKindModel[launch] = rates.byKindModel[launch].add(share, span)
			rates.byKind[launch.Kind] = rates.byKind[launch.Kind].add(share, span)
			rates.account = rates.account.add(share, span)
		}
	}
	return rates
}

// rateOf returns the rate of a launch of the given kind and model, in points an hour: a key's rise over its active time.
// It takes the rate of kind and model, else of kind.
// Either key gives a rate only when its active time reaches minimumActive and its launches saw the window rise.
// Else it takes the whole account's rate, which needs only the active time.
// An account whose percentage never ticked rates at one point over its active time:
// the tick it lacks bounds the rate rather than zeroing it.
// A key's rise is a share of the ticks, often under one point, so a key's share is never raised to one point.
// A key that reaches minimumActive and saw no rise caps the rate taken in its place.
// The cap is one point over the key's own active time.
// It applies because the rate taken instead may carry rise from times the key was not active.
// rated is false when the account's active time falls short too, and the launch then has no rate.
func (r windowRates) rateOf(launch activeLaunch, minimumActive time.Duration) (rate float64, rated bool) {
	quietCap := math.Inf(1)
	for _, tally := range []rateTally{r.byKindModel[launch], r.byKind[launch.Kind]} {
		if tally.active < minimumActive {
			continue
		}
		if tally.rise > 0 {
			return min(tally.rise/tally.active.Hours(), quietCap), true
		}
		quietCap = min(quietCap, 1/tally.active.Hours())
	}
	if r.account.active >= minimumActive {
		return min(max(r.account.rise, 1)/r.account.active.Hours(), quietCap), true
	}
	return 0, false
}

// windowForecast is one usage window of an account as the forecast judges it at one time.
type windowForecast struct {
	// window names the window, such as `five_hour`.
	window string
	// lacking reports that the account's record holds other windows but not this one,
	// so its plan lacks it and it never binds.
	lacking bool
	// used is the percentage used: the reading's, and 0 for a window whose reset passed or that the account never read.
	used float64
	// resetsIn is the time to the window's reset, the window's whole length for a fresh one.
	resetsIn time.Duration
	// horizon is how far the forecast reaches: resetsIn, capped at the pacing horizon.
	horizon time.Duration
	// burn is the summed rate of the account's active launches and open reservations, in points an hour.
	burn float64
	// rates are the account's measured rates in the window.
	rates windowRates
}

// forecast returns the percentage the window reaches at its horizon with extra points an hour burned besides its burn.
func (w windowForecast) forecast(extra float64) float64 {
	return w.forecastOver(extra, w.horizon)
}

// forecastOver returns the percentage the window reaches reach from now.
// extra points an hour burn besides its burn.
func (w windowForecast) forecastOver(extra float64, reach time.Duration) float64 {
	return w.used + (w.burn+extra)*reach.Hours()
}

// accountForecast is one account's usage windows, its sessions and its measured rates, judged at one time.
type accountForecast struct {
	account numberedAccount
	// usage is the account's usage record.
	usage usageRecord
	// windows holds each usage window, in accountWindows order.
	windows []windowForecast
	// active holds the kind and model of each launch active on the account.
	active []activeLaunch
	// reserved holds the kind and model of each open reservation on the account.
	reserved []activeLaunch
	// activePlaces names where each launch active on the account runs, sorted.
	activePlaces []string
	// reservedPlaces names where each open reservation on the account is promised for, sorted.
	reservedPlaces []string
	// rated reports that some window gives the whole account's launches a rate.
	rated bool
	// weekPerWindowPoint is how many seven-day points one five-hour point used over the sample log, 0 when not measured.
	weekPerWindowPoint float64
	// orchWeekRate is the seven-day points an hour of wall time the orch sessions on the account used over the sample log.
	orchWeekRate float64
	// orchWeekRated reports that the orch sessions ran long enough over the sample log for orchWeekRate to count.
	orchWeekRated bool
}

// forecastAccount judges account at now from its usage record, its sample log, oldest first, and the session ledger.
// The rates reach back the pacing rate span.
// A window whose reset passed counts as fresh: 0% used with its whole length left.
// So does every window of an account with no reading.
// A window missing from a record that holds other windows is one the account's plan lacks.
func forecastAccount(account numberedAccount, usage usageRecord, samples []usageSample, ledger sessionLedger, pacing pacingSettings, now time.Time) accountForecast {
	id := account.id()
	forecast := accountForecast{
		account: account, usage: usage,
		active: activeLaunches(ledger, id, now), reserved: openReservations(ledger, id, now),
		weekPerWindowPoint: weekPerWindowPoint(samples),
	}
	for _, entry := range ledger.Launches {
		if entry.activeOn(id, now) {
			forecast.activePlaces = append(forecast.activePlaces, placeText(entry.Kind, hubName(entry.Hub), ""))
		}
	}
	for _, held := range ledger.Reservations {
		if held.openOn(id, now) {
			forecast.reservedPlaces = append(forecast.reservedPlaces, placeText(held.Kind, hubNameOfAccountDir(held.Hub), held.Worktree))
		}
	}
	slices.Sort(forecast.activePlaces)
	slices.Sort(forecast.reservedPlaces)
	forecast.orchWeekRate, forecast.orchWeekRated = orchWeekRate(samples, pacing.minimumActiveTime, now)
	burning := slices.Concat(forecast.active, forecast.reserved)
	for _, name := range accountWindows {
		window := windowForecast{window: name, resetsIn: statusLineWindowLengths[name], rates: measureRates(samples, name, now.Add(-pacing.rateSpan))}
		reading, read := usage.Windows[name]
		switch reset := time.Unix(reading.ResetsAt, 0); {
		case !read && len(usage.Windows) > 0:
			window.lacking = true
		case read && reset.After(now):
			window.used, window.resetsIn = reading.UsedPercentage, reset.Sub(now)
		}
		window.horizon = min(window.resetsIn, pacing.horizon)
		for _, launch := range burning {
			rate, _ := window.rates.rateOf(launch, pacing.minimumActiveTime)
			window.burn += rate
		}
		if window.rates.account.active >= pacing.minimumActiveTime {
			forecast.rated = true
		}
		forecast.windows = append(forecast.windows, window)
	}
	return forecast
}

// window returns the forecast of the usage window named name.
func (f accountForecast) window(name string) windowForecast {
	index := slices.IndexFunc(f.windows, func(window windowForecast) bool { return window.window == name })
	return f.windows[index]
}

// blocked reports whether a usage limit blocks the account at now.
func (f accountForecast) blocked(now time.Time) bool {
	return f.usage.BlockedUntil.After(now)
}

// fallbackCapHolds reports whether the fallback cap limits the account's sessions at now.
// It holds while no window gives the account's launches a rate.
// Its five-hour reading must also be live and used to at least the fallback threshold.
// A reading whose reset passed, or one used less, shows room for sessions whose rate is not measured yet,
// and the forecast bounds them once it is.
// An account with no five-hour reading shows no room, so the cap holds it.
func (f accountForecast) fallbackCapHolds(pacing pacingSettings, now time.Time) bool {
	if f.rated {
		return false
	}
	reading, read := f.usage.Windows[fiveHourWindow]
	return !read || time.Unix(reading.ResetsAt, 0).After(now) && reading.UsedPercentage >= pacing.fallbackFrom
}

// weekSpent reports whether the account's plan has a seven-day window and that window is at its limit.
func (f accountForecast) weekSpent() bool {
	week := f.window(sevenDayWindow)
	return !week.lacking && week.used >= usageLimitPercentage
}

// orchReserveLimit returns the seven-day percentage past which the account is kept for the orchs that run on it.
// It is the limit less the room the orch sessions are forecast to use until the window's reset at their measured rate,
// so the reserve shrinks as the reset nears.
// It is never under the orch reserve, which is also the whole limit while no orch rate is measured.
func (f accountForecast) orchReserveLimit(pacing pacingSettings) float64 {
	if !f.orchWeekRated {
		return pacing.orchReserve
	}
	need := f.orchWeekRate * f.window(sevenDayWindow).resetsIn.Hours()
	return max(pacing.orchReserve, usageLimitPercentage-need)
}

// fitRefusal returns why the account has no room for session to run for expected from now; empty when it has room.
// Each window the account's plan holds is forecast to the session's expected end, or to its reset when that comes first.
// The session's rate is added to the burn of the account's active launches and open reservations.
// The five-hour window may reach at most the five-hour target, and the seven-day window at most its limit,
// so a session admitted late in a window does not meet the usage limit partway through its work.
// A window is skipped when the session alone would take it past its bound.
// That is its rate over the shorter of its expected time and the window's length.
// No account could ever have room in such a window, so the launch must not wait on it for ever.
// The forecast to the horizon alone judges that window.
// With pacing off every account has room.
func (f accountForecast) fitRefusal(session activeLaunch, expected time.Duration, pacing pacingSettings) string {
	if !pacing.enabled {
		return ""
	}
	for _, window := range f.windows {
		if window.lacking {
			continue
		}
		bound, boundName := usageLimitPercentage, "limit"
		if window.window == fiveHourWindow {
			bound, boundName = pacing.fiveHourTarget, "target"
		}
		rate, _ := window.rates.rateOf(session, pacing.minimumActiveTime)
		if rate*min(expected, statusLineWindowLengths[window.window]).Hours() > bound {
			continue
		}
		if forecast := window.forecastOver(rate, min(expected, window.resetsIn)); forecast > bound {
			return fmt.Sprintf("%s forecasts %s%% by the end of the session's expected %s, over the %s of %s%%",
				window.window, percentText(forecast), durfmt.FormatMinutes(expected), boundName, percentText(bound))
		}
	}
	return ""
}

// refusal returns why the account admits no more session of the kind and model session names at now.
// It is empty when the account admits one.
// A usage limit's block refuses it whatever the pacing.
// With pacing on, the five-hour window must forecast at most the five-hour target with the session's rate added.
// An account whose plan lacks that window is not held to this.
// The seven-day horizon forecast refuses no session.
// A day may spend as much of the week as the five-hour windows let it.
// A seven-day window already at its limit does refuse.
// An account none of whose keys gives a rate has a further limit.
// It applies while its live five-hour reading is used to at least the fallback threshold, or while it holds none.
// It admits a session only while its active launches and open reservations number fewer than the fallback cap,
// and the refusal names each by its kind and where it runs or is promised, running and reserved apart.
func (f accountForecast) refusal(session activeLaunch, pacing pacingSettings, now time.Time) string {
	reason, _ := f.refusalUntil(session, pacing, now)
	return reason
}

// refusalUntil returns the refusal's reason and the time it is blocked until.
// That time is the end of the usage limit's block, or the reset of the window that refuses.
// It is the zero time when the account admits the session.
// It is also the zero time when the fallback cap refuses the session, since no reset ends that refusal.
// It is also the zero time when the refusing five-hour window has no live reading.
// No known reset ends that refusal.
func (f accountForecast) refusalUntil(session activeLaunch, pacing pacingSettings, now time.Time) (string, time.Time) {
	if f.blocked(now) {
		return "a usage limit blocks it until " + f.usage.BlockedUntil.UTC().Format(time.RFC3339), f.usage.BlockedUntil
	}
	if !pacing.enabled {
		return "", time.Time{}
	}
	if five := f.window(fiveHourWindow); !five.lacking {
		rate, _ := five.rates.rateOf(session, pacing.minimumActiveTime)
		if forecast := five.forecast(rate); forecast > pacing.fiveHourTarget {
			var until time.Time
			if time.Unix(f.usage.Windows[fiveHourWindow].ResetsAt, 0).After(now) {
				until = now.Add(five.resetsIn)
			}
			return fmt.Sprintf("%s forecasts %s%% with the session, over the target of %s%%", fiveHourWindow, percentText(forecast), percentText(pacing.fiveHourTarget)), until
		}
	}
	if f.weekSpent() {
		week := f.window(sevenDayWindow)
		return fmt.Sprintf("%s is at its limit, %s%% used", sevenDayWindow, percentText(week.used)), now.Add(week.resetsIn)
	}
	if running := len(f.active) + len(f.reserved); f.fallbackCapHolds(pacing, now) && running >= pacing.fallbackCap {
		return fmt.Sprintf("no rate is measured on it yet, and %d sessions run or are reserved on it, the most an account without one takes: running %s and reserved %s",
			running, placesText(f.activePlaces), placesText(f.reservedPlaces)), time.Time{}
	}
	return "", time.Time{}
}

// kindCounts returns how many of launches each kind holds, by kind; nil for no launch.
func kindCounts(launches []activeLaunch) map[string]int {
	if len(launches) == 0 {
		return nil
	}
	counts := map[string]int{}
	for _, launch := range launches {
		counts[launch.Kind]++
	}
	return counts
}

// kindCountsText names each kind of counts with its count, in kind order, such as `build 2, orch 1`; `none` for no kind.
func kindCountsText(counts map[string]int) string {
	if len(counts) == 0 {
		return "none"
	}
	var parts []string
	for _, kind := range slices.Sorted(maps.Keys(counts)) {
		parts = append(parts, fmt.Sprintf("%s %d", cmp.Or(kind, "unnamed"), counts[kind]))
	}
	return strings.Join(parts, ", ")
}

// hubName returns the base name of the hub at path; empty for no path, which is a session outside any hub.
func hubName(path string) string {
	if path == "" {
		return ""
	}
	return filepath.Base(path)
}

// hubNameOfAccountDir returns the base name of the hub whose account directory is accountDir.
// It is empty for no account directory.
func hubNameOfAccountDir(accountDir string) string {
	return hubName(fabriclayout.HubOfClaudeAccountsDir(accountDir))
}

// placeText names a session by its kind, the name of its hub and its worktree, such as `build in models/t1`.
// A session with no hub name is named by its kind alone.
func placeText(kind, hub, worktree string) string {
	name := cmp.Or(kind, "unnamed")
	if hub == "" {
		return name
	}
	place := hub
	if worktree != "" {
		place += "/" + worktree
	}
	return name + " in " + place
}

// placesText joins places with commas; `none` for no place.
func placesText(places []string) string {
	if len(places) == 0 {
		return "none"
	}
	return strings.Join(places, ", ")
}

// openReservations returns the kind and model of each reservation in ledger on account that is open at now.
// They are ordered by kind, then model.
func openReservations(ledger sessionLedger, account string, now time.Time) []activeLaunch {
	var reserved []activeLaunch
	for _, held := range ledger.Reservations {
		if held.openOn(account, now) {
			reserved = append(reserved, activeLaunch{Kind: held.Kind, Model: held.Model})
		}
	}
	slices.SortFunc(reserved, func(a, b activeLaunch) int {
		return cmp.Or(strings.Compare(a.Kind, b.Kind), strings.Compare(a.Model, b.Model))
	})
	return reserved
}

// weekPerWindowPoint returns how many seven-day points one five-hour point used over samples, oldest first.
// Only pairs of consecutive samples holding both windows, each within one period, count.
// It is 0 while those pairs show no rise of both windows.
func weekPerWindowPoint(samples []usageSample) float64 {
	var five, week float64
	for i := 1; i < len(samples); i++ {
		earlier, later := samples[i-1], samples[i]
		fiveBefore, fiveHeld := earlier.Windows[fiveHourWindow]
		fiveAfter, fiveStill := later.Windows[fiveHourWindow]
		weekBefore, weekHeld := earlier.Windows[sevenDayWindow]
		weekAfter, weekStill := later.Windows[sevenDayWindow]
		if !fiveHeld || !fiveStill || !weekHeld || !weekStill || fiveBefore.ResetsAt != fiveAfter.ResetsAt || weekBefore.ResetsAt != weekAfter.ResetsAt {
			continue
		}
		five += max(fiveAfter.UsedPercentage-fiveBefore.UsedPercentage, 0)
		week += max(weekAfter.UsedPercentage-weekBefore.UsedPercentage, 0)
	}
	if five == 0 || week == 0 {
		return 0
	}
	return week / five
}

// orchWeekRate returns the seven-day points an hour of wall time the orch sessions used over samples, oldest first.
// It reads only the samples of the seven-day period the latest sample holding that window lies in.
// The whole log counts, not the rate span, since the seven-day percentage ticks far more slowly than the five-hour one.
// A pair of consecutive samples, each holding an active launch, gives the orchs their share of its rise:
// the rise over the launches active at its later sample, once per orch among them.
// The rate is the summed share over the time from the earlier sample of the first pair that counts an orch to now,
// so the hours after an orch first ran in which none ran count as hours the orchs used nothing,
// and the hours before it do not dilute the rate.
// A window that never rose over the pairs the orchs ran in counts one point, the tick it lacks.
// rated is false when the orchs' summed active time falls short of minimumActive.
func orchWeekRate(samples []usageSample, minimumActive time.Duration, now time.Time) (rate float64, rated bool) {
	var reset int64
	for _, sample := range samples {
		if window, held := sample.Windows[sevenDayWindow]; held {
			reset = window.ResetsAt
		}
	}
	period := slices.DeleteFunc(slices.Clone(samples), func(sample usageSample) bool {
		window, held := sample.Windows[sevenDayWindow]
		return !held || window.ResetsAt != reset
	})
	var rise float64
	var active time.Duration
	rose := false
	var orchsFirstRan time.Time
	for i := 1; i < len(period); i++ {
		earlier, later := period[i-1], period[i]
		orchs := 0
		for _, launch := range later.Active {
			if agentname.MatchesRole(launch.Kind, agentname.RoleOrch) {
				orchs++
			}
		}
		if orchs == 0 || len(earlier.Active) == 0 {
			continue
		}
		if orchsFirstRan.IsZero() {
			orchsFirstRan = earlier.At
		}
		step := max(later.Windows[sevenDayWindow].UsedPercentage-earlier.Windows[sevenDayWindow].UsedPercentage, 0)
		rose = rose || step > 0
		rise += step * float64(orchs) / float64(len(later.Active))
		active += later.At.Sub(earlier.At) * time.Duration(orchs)
	}
	if active < minimumActive {
		return 0, false
	}
	if !rose {
		rise = 1
	}
	return rise / now.Sub(orchsFirstRan).Hours(), true
}

// percentText renders a percentage rounded to one decimal, with no trailing zero, such as `82` or `82.5`.
func percentText(percentage float64) string {
	return strconv.FormatFloat(math.Round(percentage*10)/10, 'f', -1, 64)
}
