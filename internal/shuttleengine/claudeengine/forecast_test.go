// forecast_test.go pins the forecast.
// It covers the rates measured from an account's samples and the admission of one more session.

package claudeengine

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// forecastNow is the time the forecast tests judge at.
var forecastNow = time.Unix(5_000_000, 0)

// buildOpus is the kind and model of the session most forecast rows weigh.
var buildOpus = activeLaunch{Kind: "build", Model: "opus"}

// sampleAt returns a sample taken ago before forecastNow, with active the launches active then.
// Each window of windows is used to its percentage and resets at reset.
func sampleAt(ago time.Duration, reset time.Time, windows map[string]float64, active ...activeLaunch) usageSample {
	sample := usageSample{At: forecastNow.Add(-ago), Windows: map[string]sampleWindow{}, Active: active}
	for name, percentage := range windows {
		sample.Windows[name] = sampleWindow{UsedPercentage: percentage, ResetsAt: reset.Unix()}
	}
	return sample
}

// windowsRecord returns a usage record whose windows are used to their percentage of windows and reset at reset.
func windowsRecord(reset time.Time, windows map[string]float64) usageRecord {
	record := usageRecord{Windows: map[string]usageWindow{}}
	for name, percentage := range windows {
		record.Windows[name] = usageWindow{UsedPercentage: percentage, ResetsAt: reset.Unix()}
	}
	return record
}

// templatePacing returns the pacing settings the shipped template resolves to.
func templatePacing(t testing.TB) pacingSettings {
	t.Helper()
	pacing, err := New().pacing()
	if err != nil {
		t.Fatalf("resolve the template's pacing: %v", err)
	}
	return pacing
}

// TestMeasureRates pins a key's rate.
// A pair's rise is shared among the launches active at its later sample.
// The rate is over their summed active time within the rate span.
// It falls back from kind and model to kind to the account, past a key short of time or whose launches saw no rise.
// Only the account's rate is bounded below by one point.
// A key with enough time and no rise caps the rate it falls back to at one point over its own active time.
func TestMeasureRates(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	reset := forecastNow.Add(4 * time.Hour)
	five := func(percentage float64) map[string]float64 { return map[string]float64{fiveHourWindow: percentage} }
	buildSonnet, orchOpus := activeLaunch{Kind: "build", Model: "sonnet"}, activeLaunch{Kind: "orch", Model: "opus"}
	hourAtTen := []usageSample{sampleAt(time.Hour, reset, five(10), buildOpus), sampleAt(0, reset, five(20), buildOpus)}
	tests := []struct {
		name    string
		samples []usageSample
		session activeLaunch
		// wantRate is the session's rate in points an hour;
		// wantRated is false when no key gives one.
		wantRate  float64
		wantRated bool
	}{
		{
			name:    "TwoLaunchesOfOneKeyActiveTogetherForAnHourOverASixteenPointRiseRateItAtEight",
			samples: []usageSample{sampleAt(time.Hour, reset, five(10), buildOpus, buildOpus), sampleAt(0, reset, five(26), buildOpus, buildOpus)},
			session: buildOpus, wantRate: 8, wantRated: true,
		},
		{
			name:    "AShareUnderOnePointRatesAtTheShareNotAtOnePoint",
			samples: []usageSample{sampleAt(time.Hour, reset, five(10), buildOpus, orchOpus), sampleAt(0, reset, five(11), buildOpus, orchOpus)},
			session: buildOpus, wantRate: 0.5, wantRated: true,
		},
		{
			name: "AKeyWhoseLaunchesSawNoRiseTakesTheAccountsRate",
			samples: []usageSample{
				sampleAt(time.Hour, reset, five(10), buildOpus), sampleAt(30*time.Minute, reset, five(10), buildOpus), sampleAt(0, reset, five(11), orchOpus),
			},
			session: buildOpus, wantRate: 1, wantRated: true,
		},
		{
			name:    "AKeyActiveTwentyMinutesWithNoRiseRatesASessionAtThreeNotZero",
			samples: []usageSample{sampleAt(20*time.Minute, reset, five(10), buildOpus), sampleAt(0, reset, five(10), buildOpus)},
			session: buildOpus, wantRate: 3, wantRated: true,
		},
		{
			name: "AQuietKeyTakesNoMoreThanOnePointOverItsOwnTimeFromABusyAccount",
			samples: []usageSample{
				sampleAt(time.Hour, reset, five(10), orchOpus), sampleAt(20*time.Minute, reset, five(10), orchOpus), sampleAt(0, reset, five(16), buildOpus),
			},
			session: orchOpus, wantRate: 1.5, wantRated: true,
		},
		{
			name:    "ARiseBetweenSamplesOneOfWhichHoldsNoActiveLaunchIsAttributedToNoKey",
			samples: []usageSample{sampleAt(30*time.Minute, reset, five(10)), sampleAt(0, reset, five(30), buildOpus)},
			session: buildOpus,
		},
		{name: "AKindAndModelWithNoTimeTakesItsKindsRate", samples: hourAtTen, session: buildSonnet, wantRate: 10, wantRated: true},
		{name: "AKindWithNoTimeTakesTheAccountsRate", samples: hourAtTen, session: orchOpus, wantRate: 10, wantRated: true},
		{
			name:    "ActiveTimeUnderTheMinimumGivesNoRate",
			samples: []usageSample{sampleAt(10*time.Minute, reset, five(10), buildOpus), sampleAt(0, reset, five(20), buildOpus)},
			session: buildOpus,
		},
		{
			name:    "APairAcrossAResetCountsNothing",
			samples: []usageSample{sampleAt(time.Hour, forecastNow, five(80), buildOpus), sampleAt(0, reset, five(5), buildOpus)},
			session: buildOpus,
		},
		{
			name:    "APairBeforeTheRateSpanCountsNothing",
			samples: []usageSample{sampleAt(3*time.Hour, reset, five(10), buildOpus), sampleAt(2*time.Hour, reset, five(20), buildOpus)},
			session: buildOpus,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rates := measureRates(tt.samples, fiveHourWindow, forecastNow.Add(-time.Hour))
			rate, rated := rates.rateOf(tt.session, 15*time.Minute)
			if math.Abs(rate-tt.wantRate) > 1e-9 || rated != tt.wantRated {
				t.Errorf("rateOf(%+v) = %g, %v; want %g, %v", tt.session, rate, rated, tt.wantRate, tt.wantRated)
			}
		})
	}
}

// TestAccountForecast_Refusal pins the admission of one more session.
// The five-hour window, when the plan has one, must forecast at most the five-hour target with the session added.
// The seven-day window refuses no session on its forecast, only once it is at its limit.
// A window's forecast reaches the shipped horizon, or its reset when that comes sooner.
// The burn counts active launches and open reservations.
// An account with no rate takes at most the fallback cap, and its refusal names the sessions counted.
// The cap lifts while its five-hour reading is used under the fallback threshold or has reset since it was taken.
func TestAccountForecast_Refusal(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	fiveReset, weekReset := forecastNow.Add(4*time.Hour), forecastNow.Add(120*time.Hour)
	five := func(percentage float64) map[string]float64 { return map[string]float64{fiveHourWindow: percentage} }
	week := func(percentage float64) map[string]float64 { return map[string]float64{sevenDayWindow: percentage} }
	// eightAnHour rates buildOpus at 8 points an hour in the five-hour window, twoAnHour at 2 in the seven-day window.
	eightAnHour := []usageSample{sampleAt(time.Hour, fiveReset, five(10), buildOpus, buildOpus), sampleAt(0, fiveReset, five(26), buildOpus, buildOpus)}
	twoAnHour := []usageSample{sampleAt(time.Hour, weekReset, week(10), buildOpus, buildOpus), sampleAt(0, weekReset, week(14), buildOpus, buildOpus)}
	noRise := []usageSample{sampleAt(10*time.Minute, fiveReset, five(10), buildOpus), sampleAt(0, fiveReset, five(10), buildOpus)}
	reserved := func(age time.Duration) map[string]reservation {
		return map[string]reservation{"r": {Account: "1", Kind: buildOpus.Kind, Model: buildOpus.Model, At: forecastNow.Add(-age), Hub: fabriclayout.ClaudeAccountsDir("/hubs/models"), Worktree: "t1"}}
	}
	tests := []struct {
		name    string
		usage   usageRecord
		samples []usageSample
		// active is how many launches of buildOpus are active on the account.
		active       int
		reservations map[string]reservation
		pacingOff    bool
		// wantRefusal is a text the refusal holds;
		// empty means the account admits the session.
		wantRefusal string
		// wantForecast maps a window to its forecast with the session added.
		wantForecast map[string]float64
	}{
		{
			name:  "AFirstRunWithFourHoursLeftForecastsOnlyTheNextHourAndAdmitsAtFiftyEight",
			usage: windowsRecord(fiveReset, five(50)), samples: eightAnHour, wantForecast: map[string]float64{fiveHourWindow: 58},
		},
		{
			name:  "ASixthRunRefusesForecastingNinetyEight",
			usage: windowsRecord(fiveReset, five(50)), samples: eightAnHour, active: 5,
			wantRefusal: "five_hour forecasts 98%", wantForecast: map[string]float64{fiveHourWindow: 98},
		},
		{
			name:  "HalfAnHourBeforeTheResetASixthRunForecastsOnlyToTheResetAndAdmitsAtSeventyFour",
			usage: windowsRecord(forecastNow.Add(30*time.Minute), five(50)), samples: eightAnHour, active: 5,
			wantForecast: map[string]float64{fiveHourWindow: 74},
		},
		{
			name:  "AnOpenReservationCountsInTheBurn",
			usage: windowsRecord(fiveReset, five(50)), samples: eightAnHour, active: 4, reservations: reserved(5 * time.Minute),
			wantRefusal: "five_hour forecasts 98%",
		},
		{
			name:  "ALapsedReservationCountsNothing",
			usage: windowsRecord(fiveReset, five(50)), samples: eightAnHour, active: 4, reservations: reserved(11 * time.Minute),
			wantForecast: map[string]float64{fiveHourWindow: 90},
		},
		{
			name:  "ASevenDayWindowForecastsOnlyToTheHorizonAndAdmitsAFirstRunAtFiftyTwo",
			usage: windowsRecord(weekReset, week(50)), samples: twoAnHour, wantForecast: map[string]float64{sevenDayWindow: 52},
		},
		{
			name:  "ASecondSevenDayRunAdmitsAtFiftyFour",
			usage: windowsRecord(weekReset, week(50)), samples: twoAnHour, active: 1, wantForecast: map[string]float64{sevenDayWindow: 54},
		},
		{
			name:  "ASevenDayForecastOverEveryTargetRefusesNothing",
			usage: windowsRecord(weekReset, week(94)), samples: twoAnHour, active: 1, wantForecast: map[string]float64{sevenDayWindow: 98},
		},
		{name: "ASevenDayWindowAtItsLimitRefuses", usage: windowsRecord(weekReset, week(100)), wantRefusal: "seven_day is at its limit, 100% used"},
		{
			name:  "AReadingWhoseResetPassedReadsFresh",
			usage: windowsRecord(forecastNow.Add(-time.Minute), five(95)), wantForecast: map[string]float64{fiveHourWindow: 0},
		},
		{
			name:  "AWindowTheAccountNeverReportedNeverBinds",
			usage: windowsRecord(weekReset, week(50)), wantForecast: map[string]float64{sevenDayWindow: 50},
		},
		{name: "ARiseOfZeroUnderTheMinimumAdmitsASecondSession", usage: windowsRecord(fiveReset, five(60)), samples: noRise, active: 1},
		{
			name: "ARiseOfZeroUnderTheMinimumRefusesAThirdSessionNamingTheSessionsCounted", usage: windowsRecord(fiveReset, five(60)), samples: noRise, active: 2,
			wantRefusal: "no rate is measured on it yet, and 2 sessions run or are reserved on it, the most an account without one takes: running build in models, build in models and reserved none",
		},
		{
			name: "AnAccountWithNoReadingAndNoRateRefusesAThirdSessionCountingItsReservation", active: 1, reservations: reserved(5 * time.Minute),
			wantRefusal: "2 sessions run or are reserved on it, the most an account without one takes: running build in models and reserved build in models/t1",
		},
		{
			name:   "AFiveHourReadingNearlyEmptyAfterItsResetLiftsTheCapOfAnAccountWithNoRate",
			usage:  windowsRecord(fiveReset, map[string]float64{fiveHourWindow: 1, sevenDayWindow: 0}),
			active: 4, wantForecast: map[string]float64{fiveHourWindow: 1, sevenDayWindow: 0},
		},
		{
			name: "AFiveHourReadingAtTheFallbackThresholdKeepsTheCap", usage: windowsRecord(fiveReset, five(50)), active: 2,
			wantRefusal: "no rate is measured",
		},
		{
			name: "AFiveHourReadingWhoseResetPassedLiftsTheCapOfAnAccountWithNoRate",
			usage: usageRecord{Windows: map[string]usageWindow{
				fiveHourWindow: {UsedPercentage: 40, ResetsAt: forecastNow.Add(-8 * time.Hour).Unix()},
				sevenDayWindow: {UsedPercentage: 27, ResetsAt: weekReset.Unix()},
			}},
			active: 4, wantForecast: map[string]float64{fiveHourWindow: 0, sevenDayWindow: 27},
		},
		{name: "AFiveHourForecastAtTheTargetAdmits", usage: windowsRecord(fiveReset, five(95))},
		{name: "NinetySixPercentWithNoRateRefuses", usage: windowsRecord(fiveReset, five(96)), wantRefusal: "five_hour forecasts 96% with the session, over the target of 95%"},
		{name: "PacingOffAdmitsAll", usage: windowsRecord(fiveReset, five(95)), active: 2, pacingOff: true},
		{
			name: "AUsageLimitsBlockRefusesWhateverThePacing", usage: usageRecord{BlockedUntil: forecastNow.Add(time.Hour)}, pacingOff: true,
			wantRefusal: "a usage limit blocks it",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			pacing := templatePacing(t)
			pacing.enabled = !tt.pacingOff
			ledger := sessionLedger{Launches: map[string]ledgerEntry{}, Reservations: tt.reservations}
			for i := range tt.active {
				ledger.Launches[string(rune('a'+i))] = ledgerEntry{Account: "1", Hub: "/hubs/models", Kind: buildOpus.Kind, Model: buildOpus.Model, LastActivity: forecastNow.Add(-time.Minute)}
			}
			forecast := forecastAccount(numberedAccount{number: 1}, tt.usage, tt.samples, ledger, pacing, forecastNow)

			refusal := forecast.refusal(buildOpus, pacing, forecastNow)
			if tt.wantRefusal == "" && refusal != "" || !strings.Contains(refusal, tt.wantRefusal) {
				t.Errorf("refusal() = %q; want it to hold %q", refusal, tt.wantRefusal)
			}
			for name, want := range tt.wantForecast {
				window := forecast.window(name)
				rate, _ := window.rates.rateOf(buildOpus, pacing.minimumActiveTime)
				if got := window.forecast(rate); math.Abs(got-want) > 1e-9 {
					t.Errorf("%s forecast with the session = %g; want %g", name, got, want)
				}
			}
		})
	}
}

// TestAccountForecast_FitRefusal pins the room an account has for a session expected to run for a known time.
// Each window is forecast to the session's expected end, or to its reset when that comes first.
// The session's rate is added to the burn.
// The five-hour window may reach at most the five-hour target and the seven-day window at most its limit.
func TestAccountForecast_FitRefusal(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	fiveReset, weekReset := forecastNow.Add(4*time.Hour), forecastNow.Add(120*time.Hour)
	// eightAnHour rates buildOpus at 8 points an hour in the five-hour window.
	eightAnHour := []usageSample{
		sampleAt(time.Hour, fiveReset, map[string]float64{fiveHourWindow: 10}, buildOpus, buildOpus),
		sampleAt(0, fiveReset, map[string]float64{fiveHourWindow: 26}, buildOpus, buildOpus),
	}
	// weekFourAnHour rates buildOpus at 4 points an hour in the seven-day window.
	weekFourAnHour := []usageSample{
		sampleAt(time.Hour, weekReset, map[string]float64{sevenDayWindow: 10}, buildOpus),
		sampleAt(0, weekReset, map[string]float64{sevenDayWindow: 14}, buildOpus),
	}
	tests := []struct {
		name     string
		usage    usageRecord
		samples  []usageSample
		expected time.Duration
		// active is how many launches of buildOpus are active on the account.
		active    int
		pacingOff bool
		// wantRefusal is the refusal;
		// empty means the account has room for the session.
		wantRefusal string
	}{
		{
			name:  "ASessionOfFourHoursForecastsEightyTwoAndFits",
			usage: windowsRecord(fiveReset, map[string]float64{fiveHourWindow: 50}), samples: eightAnHour, expected: 4 * time.Hour,
		},
		{
			name:  "ASessionOfFourHoursBesideAnotherForecastsOneHundredFourteenAndHasNoRoom",
			usage: windowsRecord(fiveReset, map[string]float64{fiveHourWindow: 50}), samples: eightAnHour, expected: 4 * time.Hour, active: 1,
			wantRefusal: "five_hour forecasts 114% by the end of the session's expected 4h00m, over the target of 95%",
		},
		{
			name:  "AWindowThatResetsBeforeTheSessionEndsIsForecastOnlyToItsReset",
			usage: windowsRecord(forecastNow.Add(time.Hour), map[string]float64{fiveHourWindow: 80}), samples: eightAnHour, expected: 4 * time.Hour,
		},
		{
			name:  "ASevenDayWindowMayReachItsLimit",
			usage: windowsRecord(weekReset, map[string]float64{sevenDayWindow: 84}), samples: weekFourAnHour, expected: 4 * time.Hour,
		},
		{
			name:  "ASevenDayWindowPastItsLimitAtTheSessionsEndHasNoRoom",
			usage: windowsRecord(weekReset, map[string]float64{sevenDayWindow: 85}), samples: weekFourAnHour, expected: 4 * time.Hour,
			wantRefusal: "seven_day forecasts 101% by the end of the session's expected 4h00m, over the limit of 100%",
		},
		{
			// Alone the session takes 24 points an hour over five hours to 120%, so no account could ever have room for it.
			name:  "ASessionThatAloneOutrunsAnEmptyWindowIsNotHeldToItsFit",
			usage: windowsRecord(forecastNow.Add(5*time.Hour), map[string]float64{fiveHourWindow: 0}), expected: 5 * time.Hour,
			samples: []usageSample{
				sampleAt(time.Hour, forecastNow.Add(5*time.Hour), map[string]float64{fiveHourWindow: 0}, buildOpus),
				sampleAt(0, forecastNow.Add(5*time.Hour), map[string]float64{fiveHourWindow: 24}, buildOpus),
			},
		},
		{
			name:  "PacingOffHasRoomForEverySession",
			usage: windowsRecord(fiveReset, map[string]float64{fiveHourWindow: 50}), samples: eightAnHour, expected: 4 * time.Hour, active: 1, pacingOff: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			pacing := templatePacing(t)
			pacing.enabled = !tt.pacingOff
			ledger := sessionLedger{Launches: map[string]ledgerEntry{}}
			for i := range tt.active {
				ledger.Launches[string(rune('a'+i))] = ledgerEntry{Account: "1", Hub: "/hubs/models", Kind: buildOpus.Kind, Model: buildOpus.Model, LastActivity: forecastNow.Add(-time.Minute)}
			}
			forecast := forecastAccount(numberedAccount{number: 1}, tt.usage, tt.samples, ledger, pacing, forecastNow)

			if got := forecast.fitRefusal(buildOpus, tt.expected, pacing); got != tt.wantRefusal {
				t.Errorf("fitRefusal(%v) = %q; want %q", tt.expected, got, tt.wantRefusal)
			}
		})
	}
}
