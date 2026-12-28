// accountrow_test.go tests the row a launch settles in the account file, and that the transcript readers only read it.
// It also holds the fixtures the other account tests build their account files and logins with.

package claudeengine

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// oldWorktreesDocument is an account file an older build wrote: a worktrees map and a picked map, and no rows.
const oldWorktreesDocument = `{"worktrees":{"task":"1","prime":"1","beam":"1"},"picked":{"task":"2026-01-01T00:00:00Z"}}`

var (
	// registeredOneTwo is the registry of a machine that registers the accounts 1 and 2.
	registeredOneTwo = []int{1, 2}
	// registeredOne is the registry of a machine that registers the account 1 alone.
	registeredOne = []int{1}
)

// registerNumbers sets the machine-wide registry of engine to exactly numbers, whatever it held or the home holds.
func registerNumbers(t testing.TB, engine *Claude, numbers ...int) {
	t.Helper()
	if err := engine.updateRegistry(func([]int) []int { return numbers }); err != nil {
		t.Fatalf("register the accounts %v: %v", numbers, err)
	}
}

// toldAccountSetting returns the Account of a worktree whose beam.account is value, which a pin decides over.
func toldAccountSetting(value string) func(pin string) (shuttleengine.WorktreeAccount, error) {
	return func(pin string) (shuttleengine.WorktreeAccount, error) {
		if pin != "" {
			return shuttleengine.WorktreeAccount{Value: pin, Place: "the pin"}, nil
		}
		return shuttleengine.WorktreeAccount{Value: value, Place: "/hub/beam.yaml"}, nil
	}
}

// loginAccounts gives each numbered account a credentials file in its config directory under home.
func loginAccounts(t testing.TB, home string, numbers ...int) {
	t.Helper()
	for _, number := range numbers {
		writeClaudeLayer(t, filepath.Join(numberedConfigDir(home, number), credentialsFileName), "{}")
	}
}

// useLoggedInAccount gives engine a temp home and a temp registry holding the logged-in account 1 alone.
// A launch of an engine told no worktree then resolves to that account and never reads the machine's own.
func useLoggedInAccount(t testing.TB, engine *Claude) {
	t.Helper()
	engine.home = t.TempDir()
	engine.stateDir = t.TempDir()
	registerNumbers(t, engine, 1)
	loginAccounts(t, engine.home, 1)
}

// machineDirOf returns engine's machine-wide Claude account directory.
// It holds the usage records, the ledger and the sample logs.
func machineDirOf(t testing.TB, engine *Claude) string {
	t.Helper()
	dir, err := engine.machineDir()
	if err != nil {
		t.Fatalf("resolve the machine-wide Claude account directory: %v", err)
	}
	return dir
}

// seedRows sets the rows of the account file in dir, keeping every other key the file holds.
func seedRows(t testing.TB, dir string, rows map[string]accountRow) {
	t.Helper()
	if err := updateAccountFile(dir, func(file accountFile) (accountFile, error) {
		file.Rows = rows
		return file, nil
	}); err != nil {
		t.Fatalf("seed the account file's rows: %v", err)
	}
}

// readRows returns the rows of the account file in dir, an empty map when it holds none.
func readRows(t testing.TB, dir string) map[string]accountRow {
	t.Helper()
	file, err := readAccountFile(dir)
	if err != nil {
		t.Fatalf("read the account file: %v", err)
	}
	if file.Rows == nil {
		return map[string]accountRow{}
	}
	return file.Rows
}

// seedUsage stores each usage record under its account id in engine's machine-wide usage records.
func seedUsage(t testing.TB, engine *Claude, usage map[string]usageRecord) {
	t.Helper()
	dir := machineDirOf(t, engine)
	for id, record := range usage {
		if err := updateCacheRecord(usageFilePath(dir, id), func(usageRecord) (usageRecord, error) { return record, nil }); err != nil {
			t.Fatalf("seed the usage of account %s: %v", id, err)
		}
	}
}

func TestPrepare_SettlesTheRowAtLaunch(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	clock := time.Unix(2_000_000, 0)
	sevenDayIn := func(percentage float64, resetsIn time.Duration) usageRecord {
		return usageRecord{Windows: map[string]usageWindow{"seven_day": {UsedPercentage: percentage, ResetsAt: clock.Add(resetsIn).Unix()}}}
	}
	sevenDay := func(percentage float64) usageRecord { return sevenDayIn(percentage, time.Hour) }
	// orchOnA is a beam's row on account A, which the hub's orchs therefore run on.
	orchOnA := map[string]accountRow{"orch-beam": {Value: "A", Letter: "A", Account: "1", Orch: true}}
	// orchsAccountPastReserve puts account A past the orch reserve, ranking first by its nearer weekly reset.
	orchsAccountPastReserve := map[string]usageRecord{"1": sevenDay(94), "2": sevenDayIn(90, 100*time.Hour)}
	const (
		task, prime, beam = shuttleengine.WorktreeTask, shuttleengine.WorktreePrime, shuttleengine.WorktreeBeam
		registerTwo       = "lym claude account register 2"
		registerThree     = "lym claude account register 3"
	)

	tests := []struct {
		name string
		// registered is the registry's numbers.
		registered []int
		kind       shuttleengine.WorktreeKind
		// setting is the worktree's beam.account; empty tells the worktree no setting.
		setting string
		// held is the row the worktree holds before the launch; nil holds none.
		held *accountRow
		// others are the rows of other worktrees the account file holds, which the launch keeps.
		others map[string]accountRow
		usage  map[string]usageRecord
		// withoutLogin lists the numbers whose account directory holds no login.
		withoutLogin []int
		// wantErr lists the texts the refusal holds, {dir2} standing for account 2's directory; empty means the launch resolves.
		wantErr []string
		// wantRow is the row the worktree holds after a launch that resolves.
		wantRow accountRow
		// list is the hub's account_letters as a YAML flow sequence; empty sets none.
		list string
		// twice launches a second time, which must resolve to the same row.
		twice bool
		// staysPut marks a launch on the account the worktree already runs on, which tells the worktree of no change.
		// Any other launch that resolves tells it of one, and a second launch of none.
		staysPut bool
	}{
		{name: "ATaskWithNoRowResolvesItsLetterBesideAnOldWorktreesEntry", registered: registeredOneTwo, kind: task, setting: "B", wantRow: accountRow{Value: "B", Letter: "B", Account: "2"}},
		{name: "ALegacyNumberSettingReadsAsItsLetter", registered: registeredOneTwo, kind: task, setting: "2", wantRow: accountRow{Value: "2", Letter: "B", Account: "2"}},
		{
			name: "ALegacyNumberOutsideTheHubsListStaysLaunchableAtEveryLaunch", registered: registeredOneTwo, kind: task, setting: "2", list: "[A]", twice: true,
			wantRow: accountRow{Value: "2", Letter: "B", Account: "2"},
		},
		{name: "ATaskWithNoRowAndAutoTakesTheAccountWithTheMostQuotaLeft", registered: registeredOneTwo, kind: task, setting: "auto", usage: map[string]usageRecord{"1": sevenDay(60), "2": sevenDay(10)}, wantRow: accountRow{Value: "auto", Letter: "B", Account: "2"}},
		{
			name: "ATaskOnAutoPassesOverTheOrchsAccountPastItsReserve", registered: registeredOneTwo, kind: task, setting: "auto",
			others: orchOnA, usage: orchsAccountPastReserve, wantRow: accountRow{Value: "auto", Letter: "B", Account: "2"},
		},
		{
			name: "AnOrchOnAutoTakesItsAccountPastTheReserveAndMarksItsRow", registered: registeredOneTwo, kind: prime, setting: "auto",
			others: orchOnA, usage: orchsAccountPastReserve, wantRow: accountRow{Value: "auto", Letter: "A", Account: "1", Orch: true},
		},
		{name: "ATaskToldNoSettingTakesAutoOnANumberedAccount", registered: registeredOneTwo, kind: task, wantRow: accountRow{Value: "auto", Letter: "A", Account: "1"}},
		{name: "TheLegacyDefaultSettingReadsAsAuto", registered: registeredOneTwo, kind: task, setting: "default", wantRow: accountRow{Value: "auto", Letter: "A", Account: "1"}},
		{
			name: "ALegacyDefaultRowReadsAsNoRowSoATaskResolvesItsSetting", registered: registeredOneTwo, kind: task, setting: "B",
			held: &accountRow{Value: "default", Account: "default"}, wantRow: accountRow{Value: "B", Letter: "B", Account: "2"},
		},
		{
			name: "ARowThatPairsItsValueWithAnotherLetterCountsAsNone", registered: registeredOneTwo, kind: task, setting: "B",
			held: &accountRow{Value: "B", Letter: "A", Account: "1"}, wantRow: accountRow{Value: "B", Letter: "B", Account: "2"},
		},
		{
			name: "ATaskRowThatIsNoPinFollowsTheSetting", registered: registeredOneTwo, kind: task, setting: "B",
			held: &accountRow{Value: "A", Letter: "A", Account: "1"}, wantRow: accountRow{Value: "B", Letter: "B", Account: "2"},
		},
		{
			name: "ATasksPinWinsOverTheSettingAndStaysPinned", registered: registeredOneTwo, kind: task, setting: "B", twice: true, staysPut: true,
			held:    &accountRow{Value: "A", Letter: "A", Account: "1", Pinned: true},
			wantRow: accountRow{Value: "A", Letter: "A", Account: "1", Pinned: true},
		},
		{
			name: "ThePrimeIsNeverPinned", registered: registeredOneTwo, kind: prime, setting: "B",
			held: &accountRow{Value: "A", Letter: "A", Account: "1", Pinned: true}, wantRow: accountRow{Value: "B", Letter: "B", Account: "2", Orch: true},
		},
		{
			name: "ATaskRowOnADroppedNumberIsRefusedNamingTheWaysForward", registered: registeredOne, kind: task, setting: "B",
			held: &accountRow{Value: "B", Letter: "B", Account: "2"}, wantErr: []string{"lym claude account set", registerTwo, "claude.account_numbers"},
		},
		{
			name: "ATaskAutoRowOnADroppedNumberTakesANewPick", registered: registeredOne, kind: task, setting: "auto",
			held: &accountRow{Value: "auto", Letter: "B", Account: "2"}, wantRow: accountRow{Value: "auto", Letter: "A", Account: "1"},
		},
		{
			name: "ATaskRowOnANumberWithNoLoginIsRefusedNamingItsDirectory", registered: registeredOneTwo, kind: task, setting: "B",
			held: &accountRow{Value: "B", Letter: "B", Account: "2"}, withoutLogin: []int{2}, wantErr: []string{"{dir2}"},
		},
		{name: "ATaskWithNoRowAndALetterOnAnUnregisteredNumberIsRefused", registered: registeredOneTwo, kind: task, setting: "C", wantErr: []string{"lym claude account set", registerThree}},
		{name: "AutoWithNoAccountHoldingALoginIsRefused", registered: registeredOneTwo, kind: task, setting: "auto", withoutLogin: []int{1, 2}, wantErr: []string{"runs on auto", "lym claude login <letter>", "lym claude account register <n>"}},
		{name: "ASettingOfNoKnownFormIsRefused", registered: registeredOneTwo, kind: task, setting: "work", wantErr: []string{`"work"`}},
		{
			name: "ThePrimeRewritesAFixedRowToTheProjectsNewValue", registered: registeredOneTwo, kind: prime, setting: "B",
			held: &accountRow{Value: "A", Letter: "A", Account: "1"}, wantRow: accountRow{Value: "B", Letter: "B", Account: "2", Orch: true},
		},
		{
			name: "ThePrimePicksAnAutoRowsAccountAnewAtEveryLaunch", registered: registeredOneTwo, kind: prime, setting: "auto",
			held: &accountRow{Value: "auto", Letter: "B", Account: "2"}, usage: map[string]usageRecord{"1": sevenDay(10), "2": sevenDay(60)},
			wantRow: accountRow{Value: "auto", Letter: "A", Account: "1", Orch: true},
		},
		{
			name: "ThePrimeTakesANewPickForAnAutoRowOnADroppedNumber", registered: registeredOne, kind: prime, setting: "auto",
			held: &accountRow{Value: "auto", Letter: "B", Account: "2"}, wantRow: accountRow{Value: "auto", Letter: "A", Account: "1", Orch: true},
		},
		{
			name: "ThePrimeRefusesALetterOnAnUnregisteredNumberNamingTheSetting", registered: registeredOne, kind: prime, setting: "B",
			held: &accountRow{Value: "B", Letter: "B", Account: "2"}, wantErr: []string{"beam.account", registerTwo},
		},
		{
			name: "AnAutoRowOnARegisteredNumberWithNoLoginPicksAnAccountThatHoldsOne", registered: registeredOneTwo, kind: prime, setting: "auto",
			held: &accountRow{Value: "auto", Letter: "B", Account: "2"}, withoutLogin: []int{2}, wantRow: accountRow{Value: "auto", Letter: "A", Account: "1", Orch: true},
		},
		{
			name: "ABeamFollowsItsSettingAtEveryLaunch", registered: registeredOneTwo, kind: beam, setting: "B",
			held: &accountRow{Value: "A", Letter: "A", Account: "1"}, wantRow: accountRow{Value: "B", Letter: "B", Account: "2", Orch: true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			accountDir := t.TempDir()
			name := string(tt.kind)
			moves := 0
			worktree := shuttleengine.Worktree{Name: name, Kind: tt.kind, AccountDir: accountDir, AccountMoved: func() { moves++ }}
			if tt.setting != "" {
				worktree.Account = toldAccountSetting(tt.setting)
			}
			engine, board := engineWithAccounts(t, "", worktree, tt.registered...)
			if tt.list != "" {
				writeClaudeLayer(t, configengine.ConfigFile(board, "claude"), strings.Replace(ConfigTemplate(), "account_letters: []", "account_letters: "+tt.list, 1))
			}
			engine.now = func() time.Time { return clock }
			for _, number := range []int{1, 2} {
				if !containsNumber(tt.withoutLogin, number) {
					loginAccounts(t, engine.home, number)
				}
			}
			// Every account file starts with the old worktrees map, which a launch never reads and never drops.
			if err := os.WriteFile(accountFilePath(accountDir), []byte(oldWorktreesDocument), 0o644); err != nil {
				t.Fatalf("write the old account file: %v", err)
			}
			wantRows := map[string]accountRow{}
			maps.Copy(wantRows, tt.others)
			if tt.held != nil {
				wantRows[name] = *tt.held
			}
			if len(wantRows) > 0 {
				seedRows(t, accountDir, wantRows)
			}
			seedUsage(t, engine, tt.usage)

			runDir := t.TempDir()
			_, err := engine.Prepare(runDir, shuttleengine.Spec{Prompt: "do the thing", PromptEngine: engineName}, shuttleengine.Config{})
			if len(tt.wantErr) > 0 {
				for _, want := range tt.wantErr {
					want = strings.ReplaceAll(want, "{dir2}", numberedConfigDir(engine.home, 2))
					if err == nil || !strings.Contains(err.Error(), want) {
						t.Errorf("Prepare() error = %v; want it to hold %q", err, want)
					}
				}
			} else {
				if err != nil {
					t.Fatalf("Prepare() error: %v", err)
				}
				wantRows[name] = tt.wantRow
				if got, found, readErr := readLaunchedAccount(runDir); readErr != nil || !found || got.Account != tt.wantRow.Account {
					t.Errorf("account.json = %+v, found %v, err %v; want account %q", got, found, readErr, tt.wantRow.Account)
				}
				if tt.twice {
					if _, err := engine.Prepare(t.TempDir(), shuttleengine.Spec{Prompt: "do the thing", PromptEngine: engineName}, shuttleengine.Config{}); err != nil {
						t.Fatalf("second Prepare() error: %v", err)
					}
				}
			}

			wantMoves := 1
			if tt.staysPut || len(tt.wantErr) > 0 {
				wantMoves = 0
			}
			if moves != wantMoves {
				t.Errorf("the worktree was told of %d account changes; want %d", moves, wantMoves)
			}
			if got := readRows(t, accountDir); !reflect.DeepEqual(got, wantRows) {
				t.Errorf("rows = %+v; want %+v", got, wantRows)
			}
			data, readErr := os.ReadFile(accountFilePath(accountDir))
			var raw map[string]any
			if readErr != nil || json.Unmarshal(data, &raw) != nil {
				t.Fatalf("account file = %s, %v; want a JSON object", data, readErr)
			}
			if want := map[string]any{"task": "1", "prime": "1", "beam": "1"}; !reflect.DeepEqual(raw["worktrees"], want) {
				t.Errorf("worktrees key = %v; want the old map kept as it was", raw["worktrees"])
			}
		})
	}
}

// containsNumber reports whether numbers holds number.
func containsNumber(numbers []int, number int) bool {
	for _, held := range numbers {
		if held == number {
			return true
		}
	}
	return false
}

func TestClaude_ReadersOfTheRowWriteNothing(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// held is the row the worktree holds; nil holds none.
		held *accountRow
		// wantAccountDir is the number whose directory the transcript reads resolve; 0 is the default directory.
		wantAccountDir int
		// wantResumeDir is the number whose directory the resume probe resolves.
		wantResumeDir int
	}{
		{name: "AWorktreeWithNoRowIsReadWithoutWritingAnyFile", wantAccountDir: 0, wantResumeDir: 1},
		{name: "ALegacyDefaultRowReadsAsNoRowAndIsNotRewritten", held: &accountRow{Value: "default", Account: "default"}, wantAccountDir: 0, wantResumeDir: 1},
		{name: "ARowNamingAnAccountReadsItsDirectoryWithNoLoginCheckAndNoRewrite", held: &accountRow{Value: "B", Letter: "B", Account: "2", Pinned: true}, wantAccountDir: 2, wantResumeDir: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			accountDir := t.TempDir()
			worktree := shuttleengine.Worktree{Name: "t", Kind: shuttleengine.WorktreeTask, AccountDir: accountDir, Account: toldAccountSetting("A")}
			engine, _ := engineWithAccounts(t, "", worktree, registeredOneTwo...)
			loginAccounts(t, engine.home, 1)
			if tt.held != nil {
				seedRows(t, accountDir, map[string]accountRow{"t": *tt.held})
			}
			before, readErr := os.ReadFile(accountFilePath(accountDir))
			if tt.held != nil && readErr != nil {
				t.Fatalf("read the seeded account file: %v", readErr)
			}

			// The transcript reads read a worktree with no row as the default directory.
			wantDir := filepath.Join(engine.home, claudeConfigDirName)
			if tt.wantAccountDir != 0 {
				wantDir = numberedConfigDir(engine.home, tt.wantAccountDir)
			}
			if got, ok := engine.resolvedConfigDir(); !ok || got != wantDir {
				t.Errorf("resolvedConfigDir() = %q, %v; want %q, true", got, ok, wantDir)
			}
			// The resume probe reads the account the next launch settles to,
			// which for a worktree with no row is its setting's.
			// A launch that would refuse, as account 2 holds no login here, reads as the row as it stands.
			wantResume := numberedConfigDir(engine.home, tt.wantResumeDir)
			if got, err := engine.resumeConfigDir(""); err != nil || got != wantResume {
				t.Errorf("resumeConfigDir() = %q, %v; want %q, nil", got, err, wantResume)
			}
			engine.knownConfigDirs()

			after, afterErr := os.ReadFile(accountFilePath(accountDir))
			if tt.held == nil {
				if !errors.Is(afterErr, os.ErrNotExist) {
					t.Errorf("account file after the reads = %q, %v; want no file", after, afterErr)
				}
				return
			}
			if afterErr != nil || string(after) != string(before) {
				t.Errorf("account file after the reads = %q, %v; want %q unchanged", after, afterErr, before)
			}
		})
	}
}
