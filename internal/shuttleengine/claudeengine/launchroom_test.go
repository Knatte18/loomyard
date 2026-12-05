// launchroom_test.go tests the hold of a fresh launch until an account has room:
// which launches wait, what the session ledger keeps while one waits, and the overview's list of waits.

package claudeengine

import (
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestClaude_ReserveLaunchRoom pins which launches wait for account room, the wait the ledger keeps,
// and the reservation an admitted launch gets.
func TestClaude_ReserveLaunchRoom(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	reset := forecastNow.Add(4 * time.Hour)
	full := map[string]usageRecord{
		"1": windowsRecord(reset, map[string]float64{fiveHourWindow: 98}),
		"2": windowsRecord(reset, map[string]float64{fiveHourWindow: 97}),
	}
	spec := shuttleengine.Spec{RowName: "Darn-Write", ModelChoice: shuttleengine.ModelChoice{Model: "opus"}}

	// askExpecting asks engine for room at at for a session expected to run for expected.
	askExpecting := func(t *testing.T, engine *Claude, at time.Time, expected time.Duration) shuttleengine.LaunchRoom {
		t.Helper()
		engine.now = func() time.Time { return at }
		room, err := engine.ReserveLaunchRoom(spec, expected)
		if err != nil {
			t.Fatalf("ReserveLaunchRoom() at %v error: %v", at, err)
		}
		return room
	}
	// ask asks engine for room at at for a session whose time is unknown.
	ask := func(t *testing.T, engine *Claude, at time.Time) shuttleengine.LaunchRoom {
		t.Helper()
		return askExpecting(t, engine, at, 0)
	}
	// waits returns the waits engine's overview lists at at.
	waits := func(t *testing.T, engine *Claude, at time.Time) []shuttleengine.LaunchWait {
		t.Helper()
		engine.now = func() time.Time { return at }
		overview, err := engine.AccountOverview()
		if err != nil {
			t.Fatalf("AccountOverview() at %v error: %v", at, err)
		}
		return overview.Waits
	}

	t.Run("ALaunchNoAccountAdmitsWaitsUntilOneHasRoomAndThenReservesIt", func(t *testing.T) {
		t.Parallel()

		engine := reservingEngine(t, "", "t")
		seedUsage(t, engine, full)

		refused := ask(t, engine, forecastNow)
		if refused.Admitted || refused.Account != (shuttleengine.AccountPick{Letter: "B", Number: 2}) || refused.Forecast != "5h 97%" || refused.Reason == "" {
			t.Fatalf("first ReserveLaunchRoom() = %+v; want a refusal naming B [2] at 5h 97%% with its reason", refused)
		}
		later := forecastNow.Add(time.Minute)
		ask(t, engine, later)
		want := shuttleengine.LaunchWait{Worktree: "t", Kind: "Darn-Write", Account: refused.Account, Forecast: "5h 97%", Reason: refused.Reason, Since: forecastNow.UTC()}
		if got := waits(t, engine, later); len(got) != 1 || got[0] != want {
			t.Errorf("overview waits after a second refused ask = %+v; want [%+v], started at the first ask", got, want)
		}
		if got := waits(t, engine, later.Add(launchWaitLapse+time.Second)); len(got) != 0 {
			t.Errorf("overview waits once the launch stopped asking = %+v; want none", got)
		}

		seedUsage(t, engine, map[string]usageRecord{"1": windowsRecord(reset, map[string]float64{fiveHourWindow: 40}), "2": full["2"]})
		admittedAt := later.Add(time.Minute)
		if room := ask(t, engine, admittedAt); room != (shuttleengine.LaunchRoom{Admitted: true}) {
			t.Fatalf("ReserveLaunchRoom() once account 1 has room = %+v; want admitted", room)
		}
		ledger := readLedger(t, engine)
		if len(ledger.LaunchWaits) != 0 || len(ledger.Reservations) != 1 {
			t.Fatalf("ledger once admitted = %+v; want the wait dropped and one reservation", ledger)
		}
		for _, held := range ledger.Reservations {
			if !held.At.Equal(admittedAt) {
				t.Errorf("reservation written at %v; want %v", held.At, admittedAt)
			}
			held.At = admittedAt
			want := reservation{Account: "1", Kind: "Darn-Write", Model: "opus", At: admittedAt, Hub: engine.worktree.AccountDir, Worktree: "t"}
			if held != want {
				t.Errorf("reservation = %+v; want %+v", held, want)
			}
		}
	})

	t.Run("ASessionExpectedToOutrunTheFirstAccountsWindowIsReservedOnOneWithRoom", func(t *testing.T) {
		t.Parallel()

		// Account 1 is at 60% and rates a Darn-Write session at 10 points an hour; account 2 is at 80% with no rate.
		// By the forecast to the one-hour horizon account 1 ranks first, at 70% against 80%.
		// Over a four-hour session account 1 reaches 100%, past the target, while account 2 stays at 80%.
		session := activeLaunch{Kind: "Darn-Write", Model: "opus"}
		samples := []usageSample{
			sampleAt(time.Hour, reset, map[string]float64{fiveHourWindow: 50}, session),
			sampleAt(0, reset, map[string]float64{fiveHourWindow: 60}, session),
		}
		tests := []struct {
			name        string
			expected    time.Duration
			wantAccount string
		}{
			{name: "AnUnknownTimeTakesTheFirstByTheForecast", wantAccount: "1"},
			{name: "AFourHourSessionTakesTheAccountWithRoom", expected: 4 * time.Hour, wantAccount: "2"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()

				engine := reservingEngine(t, "", "t")
				seedUsage(t, engine, map[string]usageRecord{
					"1": windowsRecord(reset, map[string]float64{fiveHourWindow: 60}),
					"2": windowsRecord(reset, map[string]float64{fiveHourWindow: 80}),
				})
				for _, sample := range samples {
					if err := appendSample(samplePath(machineDirOf(t, engine), "1"), sample); err != nil {
						t.Fatalf("seed a sample of account 1: %v", err)
					}
				}

				if room := askExpecting(t, engine, forecastNow, tt.expected); !room.Admitted {
					t.Fatalf("ReserveLaunchRoom(%v) = %+v; want admitted", tt.expected, room)
				}
				ledger := readLedger(t, engine)
				for _, held := range ledger.Reservations {
					if held.Account != tt.wantAccount {
						t.Errorf("reservation on account %s; want %s", held.Account, tt.wantAccount)
					}
				}
				if len(ledger.Reservations) != 1 {
					t.Errorf("ledger reservations = %+v; want one", ledger.Reservations)
				}
			})
		}
	})

	t.Run("AReservationNoLaunchTookIsTheLaunchsRoom", func(t *testing.T) {
		t.Parallel()

		engine := reservingEngine(t, "", "t")
		if reserved, err := engine.ReserveAccount("Darn-Write", "opus"); err != nil || !reserved.Admitted {
			t.Fatalf("ReserveAccount() = %+v, %v; want admitted", reserved, err)
		}
		seedUsage(t, engine, full)

		if room := ask(t, engine, forecastNow.Add(time.Minute)); !room.Admitted {
			t.Errorf("ReserveLaunchRoom() = %+v; want admitted on the open reservation", room)
		}
		if ledger := readLedger(t, engine); len(ledger.Reservations) != 1 || len(ledger.LaunchWaits) != 0 {
			t.Errorf("ledger = %+v; want the one reservation and no wait", ledger)
		}

		refused := askExpecting(t, engine, forecastNow.Add(2*time.Minute), 4*time.Hour)
		if refused.Admitted || refused.Reason == "" {
			t.Errorf("ReserveLaunchRoom() with a known time = %+v; want a refusal, the open reservation unjudged no more", refused)
		}
		if ledger := readLedger(t, engine); len(ledger.Reservations) != 1 || len(ledger.LaunchWaits) != 1 {
			t.Errorf("ledger = %+v; want the reservation kept and one wait", ledger)
		}
	})

	t.Run("AnOperatorAgentSessionDoesNotWait", func(t *testing.T) {
		t.Parallel()

		engine := reservingEngine(t, "", "t")
		seedUsage(t, engine, full)
		engine.now = func() time.Time { return forecastNow }

		agentSpec := spec
		agentSpec.ConfigRole = agentconfig.RoleAgent
		room, err := engine.ReserveLaunchRoom(agentSpec, 0)
		if err != nil || room != (shuttleengine.LaunchRoom{Admitted: true}) {
			t.Errorf("ReserveLaunchRoom() = %+v, %v; want admitted at once", room, err)
		}
		if ledger := readLedger(t, engine); len(ledger.Reservations) != 0 || len(ledger.LaunchWaits) != 0 {
			t.Errorf("ledger = %+v; want nothing written", ledger)
		}
	})

	tests := []struct {
		name     string
		worktree shuttleengine.Worktree
	}{
		{name: "ALaunchUnderALetterDoesNotWait", worktree: shuttleengine.Worktree{Name: "t", Kind: shuttleengine.WorktreeTask, Account: toldAccountSetting("A")}},
		{name: "ALaunchInThePrimeDoesNotWait", worktree: shuttleengine.Worktree{Name: "prime", Kind: shuttleengine.WorktreePrime, Account: toldAccountSetting("auto")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			engine, _ := verbsEngine(t, "", tt.worktree, forecastNow, registeredOneTwo...)
			loginAccounts(t, engine.home, 1, 2)
			seedUsage(t, engine, full)

			if room := ask(t, engine, forecastNow); room != (shuttleengine.LaunchRoom{Admitted: true}) {
				t.Errorf("ReserveLaunchRoom() = %+v; want admitted at once", room)
			}
			if ledger := readLedger(t, engine); len(ledger.Reservations) != 0 || len(ledger.LaunchWaits) != 0 {
				t.Errorf("ledger = %+v; want nothing written", ledger)
			}
		})
	}
}
