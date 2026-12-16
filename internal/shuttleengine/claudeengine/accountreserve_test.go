// accountreserve_test.go tests the reservation of a session on an account ahead of its launch:
// its admission under the ledger's lock, and its taking by the worktree's next fresh launch.

package claudeengine

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// accountFileHoldWait bounds how long a holder of the account file's lock waits for the session ledger's.
const accountFileHoldWait = 5 * time.Second

// accountFileHolder stands for another process that writes the told worktree's row:
// it holds the account file's lock and then waits for the session ledger's.
type accountFileHolder struct {
	// started reports that the holder took the account file's lock.
	started atomic.Bool
	// tookLedger receives whether the holder took the ledger's lock within accountFileHoldWait.
	tookLedger chan bool
}

// holdAccountFileWhileLedgerHeld wraps engine's clock.
// Its first reading under a hold of the session ledger's lock starts an accountFileHolder before it returns.
// The holder lets both locks go once it took the ledger's lock or its wait ran out.
func holdAccountFileWhileLedgerHeld(t *testing.T, engine *Claude) *accountFileHolder {
	t.Helper()
	ledgerLock := lockPathOf(ledgerPath(machineDirOf(t, engine)))
	accountLock := lockPathOf(accountFilePath(engine.worktree.AccountDir))
	clock := engine.now
	holder := &accountFileHolder{tookLedger: make(chan bool, 1)}
	var once sync.Once
	engine.now = func() time.Time {
		probe, free, err := lock.TryAcquireReadLock(ledgerLock)
		if err != nil {
			t.Errorf("probe the session ledger's lock: %v", err)
			return clock()
		}
		if free {
			_ = probe.Release()
			return clock()
		}
		once.Do(func() {
			held, err := lock.AcquireWriteLock(accountLock)
			if err != nil {
				t.Errorf("take the account file's lock: %v", err)
				return
			}
			holder.started.Store(true)
			go func() {
				defer func() { _ = held.Release() }()
				ledger, took, err := lock.AcquireWriteLockWithin(ledgerLock, accountFileHoldWait)
				if took {
					_ = ledger.Release()
				}
				holder.tookLedger <- took && err == nil
			}()
		})
		return clock()
	}
	return holder
}

// reservingEngine returns an engine told the auto task worktree name, with the logged-in accounts 1 and 2.
// Its clock reads forecastNow and its registry and ledger are its own.
func reservingEngine(t *testing.T, machineDocument, name string) *Claude {
	t.Helper()
	worktree := shuttleengine.Worktree{Name: name, Kind: shuttleengine.WorktreeTask, Account: toldAccountSetting("auto")}
	engine, _ := verbsEngine(t, machineDocument, worktree, forecastNow, registeredOneTwo...)
	loginAccounts(t, engine.home, 1, 2)
	return engine
}

// readLedger returns engine's machine-wide session ledger.
func readLedger(t *testing.T, engine *Claude) sessionLedger {
	t.Helper()
	ledger, err := readCacheRecord[sessionLedger](ledgerPath(machineDirOf(t, engine)))
	if err != nil {
		t.Fatalf("read the session ledger: %v", err)
	}
	return ledger
}

// TestClaude_ReserveAccount pins a reservation's admission: the account it takes, what it writes and when it refuses.
func TestClaude_ReserveAccount(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	reset := forecastNow.Add(4 * time.Hour)
	fiveHourUse := func(percentage float64) usageRecord {
		return windowsRecord(reset, map[string]float64{fiveHourWindow: percentage})
	}

	t.Run("AnAccountWithRoomIsAdmittedAndReservedForTheWorktree", func(t *testing.T) {
		t.Parallel()

		engine := reservingEngine(t, "", "t")
		seedUsage(t, engine, map[string]usageRecord{"1": fiveHourUse(95), "2": fiveHourUse(50)})

		got, err := engine.ReserveAccount("build", "opus")
		if err != nil {
			t.Fatalf("ReserveAccount() error: %v", err)
		}
		if !got.Admitted || got.ID == "" || got.Reason != "" || got.Account != (shuttleengine.AccountPick{Letter: "B", Number: 2}) || got.Forecast != "5h 50%" {
			t.Errorf("ReserveAccount() = %+v; want account B admitted under an id, forecasting 5h 50%%", got)
		}
		ledger := readLedger(t, engine)
		held := ledger.Reservations[got.ID]
		if !held.At.Equal(forecastNow) {
			t.Errorf("reservation written at %v; want %v", held.At, forecastNow)
		}
		held.At = forecastNow
		want := reservation{Account: "2", Kind: "build", Model: "opus", At: forecastNow, Hub: engine.worktree.AccountDir, Worktree: "t"}
		if len(ledger.Reservations) != 1 || held != want || len(ledger.Picks) != 1 {
			t.Errorf("ledger = %+v; want the reservation %+v under %s and one pick record", ledger, want, got.ID)
		}
	})

	t.Run("EveryAccountOverTheTargetRefusesAndWritesNothing", func(t *testing.T) {
		t.Parallel()

		engine := reservingEngine(t, "", "t")
		seedUsage(t, engine, map[string]usageRecord{"1": fiveHourUse(98), "2": fiveHourUse(97)})

		got, err := engine.ReserveAccount("build", "opus")
		if err != nil {
			t.Fatalf("ReserveAccount() error: %v", err)
		}
		if got.Admitted || got.ID != "" || !strings.Contains(got.Reason, "five_hour forecasts") || got.Account.Number != 2 || got.Forecast != "5h 97%" {
			t.Errorf("ReserveAccount() = %+v; want a refusal naming account 2, the one the order takes first, at 5h 97%%", got)
		}
		if ledger := readLedger(t, engine); len(ledger.Reservations) != 0 || len(ledger.Picks) != 0 {
			t.Errorf("ledger = %+v; want nothing written by a refusal", ledger)
		}
	})

	t.Run("TheOrchsAccountPastItsReserveIsReservedOnlyWhenNoOtherAccountAdmits", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name string
			// other is the usage of account B; account A, the orchs', is past the reserve and ranks first.
			other usageRecord
			want  int
		}{
			{name: "AnotherAccountAdmitsSoItTakesTheReservation", other: windowsRecord(forecastNow.Add(100*time.Hour), map[string]float64{sevenDayWindow: 90}), want: 2},
			{name: "NoOtherAccountAdmitsSoTheOrchsAccountTakesIt", other: windowsRecord(reset, map[string]float64{fiveHourWindow: 97, sevenDayWindow: 90}), want: 1},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()

				engine := reservingEngine(t, "", "t")
				seedRows(t, engine.worktree.AccountDir, map[string]accountRow{"prime": {Value: "A", Letter: "A", Account: "1", Orch: true}})
				seedUsage(t, engine, map[string]usageRecord{"1": windowsRecord(forecastNow.Add(time.Hour), map[string]float64{sevenDayWindow: 94}), "2": tt.other})

				got, err := engine.ReserveAccount("build", "opus")
				if err != nil {
					t.Fatalf("ReserveAccount() error: %v", err)
				}
				if !got.Admitted || got.Account.Number != tt.want {
					t.Errorf("ReserveAccount() = %+v; want account %d admitted", got, tt.want)
				}
			})
		}
	})

	t.Run("ASecondWorktreesReservationCountsTheFirstInItsForecast", func(t *testing.T) {
		t.Parallel()

		first := reservingEngine(t, "pacing:\n  fallback_cap: 1\n", "t")
		registerNumbers(t, first, 1)
		second := *first
		second.worktree = shuttleengine.Worktree{Name: "u", Kind: shuttleengine.WorktreeTask, AccountDir: t.TempDir(), Account: toldAccountSetting("auto")}

		if got, err := first.ReserveAccount("build", "opus"); err != nil || !got.Admitted {
			t.Fatalf("first ReserveAccount() = %+v, %v; want admitted", got, err)
		}
		got, err := second.ReserveAccount("build", "opus")
		if err != nil {
			t.Fatalf("second ReserveAccount() error: %v", err)
		}
		if got.Admitted || !strings.Contains(got.Reason, "1 sessions run or are reserved") {
			t.Errorf("second ReserveAccount() = %+v; want a refusal counting the first reservation", got)
		}
	})

	t.Run("TwoAdmissionsThatInterleaveOnOneAccountAdmitNoMoreThanTheForecastAllows", func(t *testing.T) {
		t.Parallel()

		first := reservingEngine(t, "pacing:\n  fallback_cap: 1\n", "t")
		registerNumbers(t, first, 1)
		second := *first
		second.worktree = shuttleengine.Worktree{Name: "u", Kind: shuttleengine.WorktreeTask, AccountDir: t.TempDir(), Account: toldAccountSetting("auto")}

		engines := []*Claude{first, &second}
		results := make([]shuttleengine.AccountReservation, len(engines))
		errs := make([]error, len(engines))
		var admissions sync.WaitGroup
		for i, engine := range engines {
			admissions.Add(1)
			go func() {
				defer admissions.Done()
				results[i], errs[i] = engine.ReserveAccount("build", "opus")
			}()
		}
		admissions.Wait()

		admitted := 0
		for i, result := range results {
			if errs[i] != nil {
				t.Fatalf("ReserveAccount() of engine %d error: %v", i, errs[i])
			}
			if result.Admitted {
				admitted++
			}
		}
		if admitted != 1 {
			t.Errorf("admitted reservations = %d, results %+v; want exactly 1 under a fallback cap of 1", admitted, results)
		}
		if ledger := readLedger(t, first); len(ledger.Reservations) != 1 {
			t.Errorf("reservations = %+v; want the one admitted", ledger.Reservations)
		}
	})

	t.Run("ARepeatedReservationOfOneWorktreeReplacesItsPendingOne", func(t *testing.T) {
		t.Parallel()

		engine := reservingEngine(t, "pacing:\n  fallback_cap: 1\n", "t")
		registerNumbers(t, engine, 1)
		for call := 0; call < 2; call++ {
			if got, err := engine.ReserveAccount("build", "opus"); err != nil || !got.Admitted {
				t.Fatalf("ReserveAccount() call %d = %+v, %v; want admitted", call+1, got, err)
			}
		}
		if ledger := readLedger(t, engine); len(ledger.Reservations) != 1 {
			t.Errorf("reservations = %+v; want the second to have replaced the first", ledger.Reservations)
		}
	})

	t.Run("AnAdmissionUnderTheLedgersLockLeavesTheAccountFileToItsWriter", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name    string
			reserve func(engine *Claude) error
		}{
			{name: "ReserveAccount", reserve: func(engine *Claude) error {
				_, err := engine.ReserveAccount("build", "opus")
				return err
			}},
			{name: "ReserveLaunchRoom", reserve: func(engine *Claude) error {
				_, err := engine.ReserveLaunchRoom(shuttleengine.Spec{RowName: "Build", ModelChoice: shuttleengine.ModelChoice{Model: "opus"}}, 0)
				return err
			}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()

				engine := reservingEngine(t, "", "t")
				seedUsage(t, engine, map[string]usageRecord{"1": fiveHourUse(50), "2": fiveHourUse(50)})
				holder := holdAccountFileWhileLedgerHeld(t, engine)

				if err := tt.reserve(engine); err != nil {
					t.Fatalf("%s() error: %v", tt.name, err)
				}
				if !holder.started.Load() {
					t.Fatalf("%s() read no clock under the session ledger's lock; want the admission judged there", tt.name)
				}
				if !<-holder.tookLedger {
					t.Errorf("%s() held the session ledger's lock until a holder of the account file's lock gave up after %v; want the ledger's lock let go without the account file's",
						tt.name, accountFileHoldWait)
				}
			})
		}
	})

	t.Run("AnEngineToldNoWorktreeIsRefused", func(t *testing.T) {
		t.Parallel()

		engine, _ := verbsEngine(t, "", shuttleengine.Worktree{}, forecastNow, registeredOneTwo...)
		if _, err := engine.ReserveAccount("build", "opus"); err == nil {
			t.Error("ReserveAccount() = nil error; want a refusal for a worktree told none")
		}
	})
}

// TestPrepare_ResumeLeavesTheWorktreesReservationOpen pins that a resume takes no reservation:
// the reservation stays open for the worktree's next fresh launch.
// The resume's status line carries its own launch id.
func TestPrepare_ResumeLeavesTheWorktreesReservationOpen(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	engine := reservingEngine(t, "", "t")
	reset := forecastNow.Add(4 * time.Hour)
	seedUsage(t, engine, map[string]usageRecord{"1": windowsRecord(reset, map[string]float64{fiveHourWindow: 95})})
	reserved, err := engine.ReserveAccount("session", "default")
	if err != nil || !reserved.Admitted {
		t.Fatalf("ReserveAccount() = %+v, %v; want admitted", reserved, err)
	}

	runDir := t.TempDir()
	launch, err := engine.Prepare(runDir, shuttleengine.Spec{Prompt: "carry on", PromptEngine: engineName, ResumeSessionID: resumeTestID}, shuttleengine.Config{})
	if err != nil {
		t.Fatalf("Prepare() error: %v", err)
	}
	settings, err := os.ReadFile(filepath.Join(runDir, settingsFileName))
	if err != nil {
		t.Fatalf("read settings.json: %v", err)
	}
	if want := "--launch '" + launch.SessionID + "'"; !strings.Contains(string(settings), want) || strings.Contains(string(settings), reserved.ID) {
		t.Errorf("settings.json = %q; want the status line to hold %q and not the reservation id", settings, want)
	}
	if held, found := readLedger(t, engine).Reservations[reserved.ID]; !found || held.Taken {
		t.Errorf("reservation after the resume = %+v, found %v; want it still open", held, found)
	}
}

// TestPrepare_TakesTheWorktreesReservation pins that a fresh launch runs on the account its worktree reserved,
// and that its status line carries the reservation's id as the launch.
// A reservation that lapsed before the launch is not taken, and the launch picks afresh.
func TestPrepare_TakesTheWorktreesReservation(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// wait is how long after the reservation the launch runs.
		wait time.Duration
		// wantAccount is the account the launch runs on; the reservation is on account 2, a fresh pick takes account 1.
		wantAccount string
		// wantReserved reports that the launch carries the reservation's id.
		wantReserved bool
	}{
		{name: "AReservationOpenAtTheLaunchIsTakenAndItsIdIsTheLaunch", wait: time.Minute, wantAccount: "2", wantReserved: true},
		{name: "ALapsedReservationIsNotTakenAndTheLaunchPicksAfresh", wait: reservationLapse + time.Minute, wantAccount: "1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			engine := reservingEngine(t, "", "t")
			reset := forecastNow.Add(4 * time.Hour)
			seedUsage(t, engine, map[string]usageRecord{"1": windowsRecord(reset, map[string]float64{fiveHourWindow: 95})})
			reserved, err := engine.ReserveAccount("session", "default")
			if err != nil || !reserved.Admitted || reserved.Account.Number != 2 {
				t.Fatalf("ReserveAccount() = %+v, %v; want account 2 admitted", reserved, err)
			}
			seedUsage(t, engine, map[string]usageRecord{"1": {}, "2": windowsRecord(reset, map[string]float64{fiveHourWindow: 95})})
			launchAt := forecastNow.Add(tt.wait)
			engine.now = func() time.Time { return launchAt }

			runDir := t.TempDir()
			launch, err := engine.Prepare(runDir, shuttleengine.Spec{Prompt: "do the thing", PromptEngine: engineName}, shuttleengine.Config{})
			if err != nil {
				t.Fatalf("Prepare() error: %v", err)
			}
			if got, found, err := readLaunchedAccount(runDir); err != nil || !found || got.Account != tt.wantAccount {
				t.Errorf("account.json = %+v, found %v, err %v; want account %s", got, found, err, tt.wantAccount)
			}
			settings, err := os.ReadFile(filepath.Join(runDir, settingsFileName))
			if err != nil {
				t.Fatalf("read settings.json: %v", err)
			}
			launchID := launch.SessionID
			if tt.wantReserved {
				launchID = reserved.ID
			}
			if want := "--launch '" + launchID + "'"; !strings.Contains(string(settings), want) {
				t.Errorf("settings.json = %q; want the status line to hold %q", settings, want)
			}
			held, taken := readLedger(t, engine).Reservations[reserved.ID]
			if tt.wantReserved && (!taken || !held.Taken || !held.At.Equal(launchAt)) {
				t.Errorf("reservation after the launch = %+v, held %v; want it taken and renewed at %v", held, taken, launchAt)
			}
			if !tt.wantReserved {
				return
			}

			nextDir := t.TempDir()
			nextLaunch, err := engine.Prepare(nextDir, shuttleengine.Spec{Prompt: "do it again", PromptEngine: engineName}, shuttleengine.Config{})
			if err != nil {
				t.Fatalf("second Prepare() error: %v", err)
			}
			nextSettings, err := os.ReadFile(filepath.Join(nextDir, settingsFileName))
			if err != nil {
				t.Fatalf("read the second settings.json: %v", err)
			}
			if want := "--launch '" + nextLaunch.SessionID + "'"; !strings.Contains(string(nextSettings), want) {
				t.Errorf("second settings.json = %q; want the status line to hold %q", nextSettings, want)
			}
			if strings.Contains(string(nextSettings), reserved.ID) {
				t.Errorf("second settings.json = %q; want a taken reservation never carried again", nextSettings)
			}
		})
	}
}
