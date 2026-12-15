// pickorder_test.go pins the order the account pick takes its candidates in, and the record a pick writes.

package claudeengine

import (
	"reflect"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestOrderCandidates pins the candidate order: an account a usage limit blocks after every other, by block end;
// of the rest an admitting one first, then the higher weighted total, then the lower number.
// Among refusing accounts, one whose seven-day window is at its limit comes last.
// A five-hour window the plan lacks counts as full room.
// More weekly headroom per hour to the weekly reset outweighs a little less five-hour room.
func TestOrderCandidates(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	in := func(d time.Duration) time.Time { return forecastNow.Add(d) }
	windows := func(fiveUsed float64, fiveReset time.Time, weekUsed float64, weekReset time.Time) usageRecord {
		return usageRecord{Windows: map[string]usageWindow{
			fiveHourWindow: {UsedPercentage: fiveUsed, ResetsAt: fiveReset.Unix()},
			sevenDayWindow: {UsedPercentage: weekUsed, ResetsAt: weekReset.Unix()},
		}}
	}
	// tenFivePointsPerWeekPoint measures one seven-day point per ten five-hour points.
	tenFivePointsPerWeekPoint := []usageSample{
		{At: in(-2 * time.Hour), Windows: map[string]sampleWindow{fiveHourWindow: {UsedPercentage: 70, ResetsAt: in(time.Hour).Unix()}, sevenDayWindow: {UsedPercentage: 39, ResetsAt: in(10 * time.Hour).Unix()}}},
		{At: in(-time.Hour), Windows: map[string]sampleWindow{fiveHourWindow: {UsedPercentage: 80, ResetsAt: in(time.Hour).Unix()}, sevenDayWindow: {UsedPercentage: 40, ResetsAt: in(10 * time.Hour).Unix()}}},
	}
	tests := []struct {
		name string
		// usage and samples map an account number to its usage record and sample log; numbers run from 1 to len(usage).
		usage     map[int]usageRecord
		samples   map[int][]usageSample
		pacingOff bool
		// want is the account numbers in order, and wantRefused the numbers that admit no session.
		want        []int
		wantRefused []int
	}{
		{
			name:  "AnAccountThatAdmitsRanksAboveOneThatRefuses",
			usage: map[int]usageRecord{1: windowsRecord(in(4*time.Hour), map[string]float64{fiveHourWindow: 97}), 2: windowsRecord(in(4*time.Hour), map[string]float64{fiveHourWindow: 50})},
			want:  []int{2, 1}, wantRefused: []int{1},
		},
		{
			name:  "ASpentWeekRanksAfterAnotherRefusingAccountWhateverItsTotal",
			usage: map[int]usageRecord{1: windows(0, in(4*time.Hour), 100, in(100*time.Hour)), 2: windows(96, in(5*time.Hour), 10, in(100*time.Hour))},
			want:  []int{2, 1}, wantRefused: []int{2, 1},
		},
		{
			name:  "TheEarlierWeeklyResetRanksFirst",
			usage: map[int]usageRecord{1: windowsRecord(in(100*time.Hour), map[string]float64{sevenDayWindow: 50}), 2: windowsRecord(in(20*time.Hour), map[string]float64{sevenDayWindow: 50})},
			want:  []int{2, 1},
		},
		{
			name:    "WeeklyHeadroomTheFiveHourWindowsCannotReachCountsAsLost",
			usage:   map[int]usageRecord{1: windows(85, in(5*time.Hour), 40, in(10*time.Hour)), 2: windows(85, in(5*time.Hour), 70, in(10*time.Hour))},
			samples: map[int][]usageSample{1: tenFivePointsPerWeekPoint},
			want:    []int{2, 1},
		},
		{
			name:  "AnAccountWhosePlanReportsNoFiveHourWindowWithLessWeeklyUseRanksFirst",
			usage: map[int]usageRecord{1: windowsRecord(in(29*time.Hour), map[string]float64{sevenDayWindow: 79}), 2: windows(1, in(4*time.Hour), 87, in(32*time.Hour))},
			want:  []int{1, 2},
		},
		{
			name:  "AnAccountWhoseFiveHourResetPassedWithLessWeeklyUseRanksFirst",
			usage: map[int]usageRecord{1: windows(97, in(-time.Hour), 79, in(29*time.Hour)), 2: windows(1, in(4*time.Hour), 87, in(32*time.Hour))},
			want:  []int{1, 2},
		},
		{
			name:  "MoreWeeklyHeadroomPerHourOutweighsALittleLessFiveHourRoom",
			usage: map[int]usageRecord{1: windows(20, in(4*time.Hour), 79, in(29*time.Hour)), 2: windows(1, in(4*time.Hour), 87, in(32*time.Hour))},
			want:  []int{1, 2},
		},
		{
			name:  "ABlockedAccountRanksLastWhateverItsTotal",
			usage: map[int]usageRecord{1: {BlockedUntil: in(time.Hour)}, 2: windowsRecord(in(4*time.Hour), map[string]float64{fiveHourWindow: 80})},
			want:  []int{2, 1}, wantRefused: []int{1},
		},
		{
			name:  "BlockedAccountsRankByTheirBlocksEnd",
			usage: map[int]usageRecord{1: {BlockedUntil: in(2 * time.Hour)}, 2: {BlockedUntil: in(time.Hour)}},
			want:  []int{2, 1}, wantRefused: []int{2, 1},
		},
		{
			name: "WithPacingOffEveryAccountAdmitsAndTheMostRoomRanksFirst", pacingOff: true,
			usage: map[int]usageRecord{1: windowsRecord(in(4*time.Hour), map[string]float64{fiveHourWindow: 95}), 2: windows(50, in(4*time.Hour), 97, in(100*time.Hour))},
			want:  []int{1, 2},
		},
		{name: "ATieGoesToTheLowerNumber", usage: map[int]usageRecord{1: {}, 2: {}}, want: []int{1, 2}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			pacing := templatePacing(t)
			pacing.enabled = !tt.pacingOff
			var forecasts []accountForecast
			for number := 1; number <= len(tt.usage); number++ {
				forecasts = append(forecasts, forecastAccount(numberedAccount{number: number}, tt.usage[number], tt.samples[number], sessionLedger{}, pacing, forecastNow))
			}

			var got, refused []int
			for _, candidate := range orderCandidates(forecasts, activeLaunch{}, pacing, forecastNow) {
				got = append(got, candidate.account.number)
				if candidate.refusal != "" {
					refused = append(refused, candidate.account.number)
				}
			}
			if !reflect.DeepEqual(got, tt.want) || !reflect.DeepEqual(refused, tt.wantRefused) {
				t.Errorf("orderCandidates() = %v, refused %v; want %v, refused %v", got, refused, tt.want, tt.wantRefused)
			}
		})
	}
}

// TestHoldOrchReserve pins when the account the orchs run on is held from a task session while another account admits it.
// It is held past 100 less the room the orchs' measured seven-day rate needs to the reset, never under the orch reserve;
// with no orch rate measured, past the orch reserve alone.
func TestHoldOrchReserve(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	orch := activeLaunch{Kind: agentname.RoleOrch, Model: "opus"}
	in := func(d time.Duration) time.Time { return forecastNow.Add(d) }
	week := func(used float64) map[string]float64 { return map[string]float64{sevenDayWindow: used} }
	// tenthAnHour has the orchs use one seven-day point over ten hours, which they share with a build session.
	tenthAnHour := func(reset time.Time) []usageSample {
		return []usageSample{sampleAt(10*time.Hour, reset, week(80), orch, buildOpus), sampleAt(0, reset, week(82), orch, buildOpus)}
	}
	tests := []struct {
		name string
		// used and resetsIn are the orchs' account's seven-day use and the time to its reset.
		used     float64
		resetsIn time.Duration
		samples  func(reset time.Time) []usageSample
		wantHeld bool
	}{
		{name: "WithNoOrchRateTheReserveHoldsTheAccount", used: 86, resetsIn: 20 * time.Hour, wantHeld: true},
		{name: "NearTheResetTheOrchsNeedLessRoomThanTheReserve", used: 86, resetsIn: 20 * time.Hour, samples: tenthAnHour},
		{name: "UsePastTheRoomTheOrchsNeedIsHeld", used: 99, resetsIn: 20 * time.Hour, samples: tenthAnHour, wantHeld: true},
		{name: "FarFromTheResetTheReserveIsTheLeastLimit", used: 84.5, resetsIn: 160 * time.Hour, samples: tenthAnHour},
		{
			name: "ANumberedOrchStrandCountsAsAnOrch", used: 86, resetsIn: 20 * time.Hour,
			samples: func(reset time.Time) []usageSample {
				numbered := activeLaunch{Kind: "orch-2", Model: "opus"}
				return []usageSample{sampleAt(10*time.Hour, reset, week(80), numbered, buildOpus), sampleAt(0, reset, week(82), numbered, buildOpus)}
			},
		},
		{
			name: "HoursBeforeTheFirstOrchPairDoNotDiluteTheRate", used: 99, resetsIn: 20 * time.Hour, wantHeld: true,
			samples: func(reset time.Time) []usageSample {
				return []usageSample{
					sampleAt(20*time.Hour, reset, week(80), buildOpus),
					sampleAt(10*time.Hour, reset, week(80), buildOpus),
					sampleAt(0, reset, week(82), orch, buildOpus),
				}
			},
		},
		{
			name: "AWindowThatNeverRoseCountsOnePointForTheOrchs", used: 99, resetsIn: 20 * time.Hour, wantHeld: true,
			samples: func(reset time.Time) []usageSample {
				return []usageSample{sampleAt(10*time.Hour, reset, week(82), orch), sampleAt(0, reset, week(82), orch)}
			},
		},
		{
			name: "OrchsActiveUnderTheMinimumGiveNoRate", used: 86, resetsIn: 20 * time.Hour, wantHeld: true,
			samples: func(reset time.Time) []usageSample {
				return []usageSample{
					sampleAt(10*time.Hour, reset, week(81), orch),
					sampleAt(10*time.Hour-10*time.Minute, reset, week(81), orch),
					sampleAt(0, reset, week(82), buildOpus),
				}
			},
		},
		{
			name: "SamplesOfAnEarlierWeekAddNoWallTime", used: 99, resetsIn: 20 * time.Hour, wantHeld: true,
			samples: func(reset time.Time) []usageSample {
				earlier := sampleAt(20*time.Hour, in(-time.Hour), week(97), orch)
				return append([]usageSample{earlier}, tenthAnHour(reset)...)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			pacing := templatePacing(t)
			reset := in(tt.resetsIn)
			var samples []usageSample
			if tt.samples != nil {
				samples = tt.samples(reset)
			}
			forecasts := []accountForecast{
				forecastAccount(numberedAccount{number: 1}, windowsRecord(reset, week(tt.used)), samples, sessionLedger{}, pacing, forecastNow),
				forecastAccount(numberedAccount{number: 2}, windowsRecord(in(100*time.Hour), week(90)), nil, sessionLedger{}, pacing, forecastNow),
			}
			order := holdOrchReserve(orderCandidates(forecasts, activeLaunch{}, pacing, forecastNow), map[int]bool{1: true}, 0, pacing,
				func(numberedAccount) bool { return true })

			held := false
			for _, candidate := range order {
				if candidate.account.number == 1 {
					held = candidate.refusal != ""
				}
			}
			if held != tt.wantHeld {
				t.Errorf("holdOrchReserve() = %+v; want account 1 held %v", order, tt.wantHeld)
			}
		})
	}
}

// TestPrepare_RecordsTheAutoPick pins the record an auto pick at a launch writes to the session ledger:
// the time, each candidate in order with its factors, total and admission, and the chosen account marked.
func TestPrepare_RecordsTheAutoPick(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	worktree := shuttleengine.Worktree{Name: "t", Kind: shuttleengine.WorktreeTask, Account: toldAccountSetting(beamsetting.AccountAuto)}
	engine, _ := verbsEngine(t, "", worktree, forecastNow, registeredOneTwo...)
	loginAccounts(t, engine.home, 1, 2)
	seedUsage(t, engine, map[string]usageRecord{"1": windowsRecord(forecastNow.Add(4*time.Hour), map[string]float64{fiveHourWindow: 97})})

	if _, err := engine.Prepare(t.TempDir(), shuttleengine.Spec{Prompt: "do the thing", PromptEngine: engineName}, shuttleengine.Config{}); err != nil {
		t.Fatalf("Prepare() error: %v", err)
	}
	ledger, err := readCacheRecord[sessionLedger](ledgerPath(machineDirOf(t, engine)))
	if err != nil || len(ledger.Picks) != 1 {
		t.Fatalf("session ledger = %+v, %v; want one pick record", ledger, err)
	}
	pick := ledger.Picks[0]
	if !pick.At.Equal(forecastNow) || len(pick.Candidates) != 2 {
		t.Fatalf("pick record = %+v; want one at %v with two candidates", pick, forecastNow)
	}
	first, second := pick.Candidates[0], pick.Candidates[1]
	if first.Account != 2 || !first.Chosen || !first.Admitted || second.Account != 1 || second.Chosen || second.Admitted {
		t.Errorf("candidates = %+v; want account 2 chosen and admitted, then account 1 refused", pick.Candidates)
	}
	var names []string
	for _, factor := range first.Factors {
		names = append(names, factor.Name)
	}
	if want := []string{"weekly_spend", "window_room"}; !reflect.DeepEqual(names, want) {
		t.Errorf("the chosen candidate's factors = %v; want %v", names, want)
	}
}
