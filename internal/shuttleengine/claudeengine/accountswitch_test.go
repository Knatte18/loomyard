// accountswitch_test.go tests how a usage limit is recorded against the launched account and moves an auto row.

package claudeengine

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	// switchLimitWithReset is the message of a usage limit that states its reset, written at switchLimitWrittenAt.
	switchLimitWithReset = "You've hit your weekly limit · resets 2pm (Europe/Oslo)"
	// switchLimitWithoutReset is the message of a usage limit that states no reset.
	switchLimitWithoutReset = "You've hit your limit"
	// switchLimitWrittenAt is the time the switch tests' limit entry was written.
	switchLimitWrittenAt = "2026-10-28T11:03:42.000Z"
)

// switchRow is one case of the account switch test.
type switchRow struct {
	name string
	// registered is the registry's numbers.
	registered []int
	// launched names the account the run launched under: a number, `default`, or any other text a record may hold.
	launched string
	// row is the row worktree t holds;
	// nil holds none.
	row *accountRow
	// setting is the worktree's beam.account;
	// empty tells the worktree none, which reads as auto.
	setting string
	// pinnedMeanwhile is the pinned row the operator sets once the switch has read the row, under an auto setting;
	// nil sets none.
	pinnedMeanwhile *accountRow
	// blocked maps an account id to the time a stored limit blocks it until.
	blocked map[string]time.Time
	// message is the usage-limit text of the turn end.
	message string
	// wantRelaunch is the result the call must give.
	wantRelaunch bool
	// check judges the state after the calls;
	// nil judges nothing more.
	check func(t *testing.T, after switchState)
}

// switchState is what a switch left behind.
type switchState struct {
	rows map[string]accountRow
	// launched is the account the run directory's record names.
	launched launchedAccount
	// usage maps an account id, `default` included, to its stored record.
	usage map[string]usageRecord
	now   time.Time
}

// switchRig is a hub with the logged-in accounts 1 and 2 and a run launched under one of them.
type switchRig struct {
	accountDir, runDir string
	engine             *Claude
	turnEnd            shuttleengine.Event
	now                time.Time
	// moves counts the account changes the worktree was told of.
	moves *int
}

// newSwitchRig builds the rig row describes for the task worktree t.
// It seeds the hub's claude.yaml, the account file and usage, and the run's account.json.
// It writes a transcript whose newest turn end is a usage limit with row's message.
func newSwitchRig(t *testing.T, row switchRow) *switchRig {
	t.Helper()
	accountDir, runDir := t.TempDir(), t.TempDir()
	moves := new(int)
	worktree := shuttleengine.Worktree{Name: "t", Kind: shuttleengine.WorktreeTask, AccountDir: accountDir, AccountMoved: func() { *moves++ }}
	if row.setting != "" {
		worktree.Account = toldAccountSetting(row.setting)
	}
	if row.pinnedMeanwhile != nil {
		told := toldAccountSetting(beamsetting.AccountAuto)
		// The switch resolves the setting between its read of the row and its write.
		worktree.Account = func(pin string) (shuttleengine.WorktreeAccount, error) {
			if pin == "" {
				seedRows(t, accountDir, map[string]accountRow{"t": *row.pinnedMeanwhile})
			}
			return told(pin)
		}
	}
	engine, _ := engineWithAccounts(t, "", worktree, row.registered...)
	loginAccounts(t, engine.home, 1, 2)
	now := time.Date(2026, 10, 28, 10, 0, 0, 0, time.UTC)
	engine.now = func() time.Time { return now }

	if row.row != nil {
		seedRows(t, accountDir, map[string]accountRow{"t": *row.row})
	}
	for account, until := range row.blocked {
		if err := recordBlocked(machineDirOf(t, engine), account, until); err != nil {
			t.Fatalf("seed the block of account %s: %v", account, err)
		}
	}
	launched := launchedAccount{ConfigDir: filepath.Join(engine.home, "other"), Account: row.launched}
	switch number, numbered := parseAccountNumber(row.launched); {
	case numbered:
		launched.ConfigDir = numberedConfigDir(engine.home, number)
	case row.launched == beamsetting.AccountLegacyDefault:
		launched.ConfigDir = filepath.Join(engine.home, claudeConfigDirName)
	}
	if err := writeLaunchedAccount(runDir, launched); err != nil {
		t.Fatalf("write the run's account record: %v", err)
	}

	message := row.message
	if message == "" {
		message = switchLimitWithReset
	}
	entry := fmt.Sprintf(`{"type":"assistant","timestamp":%q,"isApiErrorMessage":true,"error":"rate_limit","message":{"stop_reason":"stop_sequence","content":[{"type":"text","text":%q}]}}`, switchLimitWrittenAt, message)
	transcript := filepath.Join(t.TempDir(), "transcript.jsonl")
	writeClaudeLayer(t, transcript, entry+"\n")
	raw, err := json.Marshal(map[string]string{"transcript_path": transcript})
	if err != nil {
		t.Fatalf("encode the turn end: %v", err)
	}
	return &switchRig{accountDir: accountDir, runDir: runDir, engine: engine, turnEnd: shuttleengine.Event{Kind: shuttleengine.EventStop, Raw: raw}, now: now, moves: moves}
}

// state returns the account file's rows, the run's account record and the machine-wide usage records the switches left.
func (rig *switchRig) state(t *testing.T) switchState {
	t.Helper()
	usage := map[string]usageRecord{}
	for _, id := range []string{"1", "2", beamsetting.AccountLegacyDefault} {
		record, err := readCacheRecord[usageRecord](usageFilePath(machineDirOf(t, rig.engine), id))
		if err != nil {
			t.Fatalf("read the usage record of %s: %v", id, err)
		}
		usage[id] = record
	}
	launched, _, err := readLaunchedAccount(rig.runDir)
	if err != nil {
		t.Fatalf("read the run's account record: %v", err)
	}
	return switchState{rows: readRows(t, rig.accountDir), launched: launched, usage: usage, now: rig.now}
}

func TestClaude_SwitchAccount(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	statedReset := time.Date(2026, 10, 28, 13, 0, 0, 0, time.UTC)
	// letters names the hub letter each registered number takes while the hub sets no list and maps none.
	letters := map[string]string{"1": "A", "2": "B"}
	autoOn := func(account string) *accountRow {
		return &accountRow{Value: beamsetting.AccountAuto, Letter: letters[account], Account: account}
	}
	fixedOn := func(account string) *accountRow {
		return &accountRow{Value: letters[account], Letter: letters[account], Account: account}
	}
	// blockedUntil fails unless account's stored block ends at want.
	blockedUntil := func(t *testing.T, after switchState, account string, want time.Time) {
		t.Helper()
		if got := after.usage[account].BlockedUntil; !got.Equal(want) {
			t.Errorf("account %s blocked until %v; want %v", account, got, want)
		}
	}
	// rowIs fails unless the worktree's rows are exactly want, an empty map for none.
	rowIs := func(t *testing.T, after switchState, want map[string]accountRow) {
		t.Helper()
		if !reflect.DeepEqual(after.rows, want) {
			t.Errorf("rows = %+v; want %+v", after.rows, want)
		}
	}

	tests := []switchRow{
		{
			name: "AHitWithAStatedResetBlocksTheLaunchedAccountAndMovesAnAutoRowToTheOtherNumber", registered: registeredOneTwo, launched: "1", row: autoOn("1"), wantRelaunch: true,
			check: func(t *testing.T, after switchState) {
				blockedUntil(t, after, "1", statedReset)
				rowIs(t, after, map[string]accountRow{"t": *autoOn("2")})
				if after.launched.Account != "2" {
					t.Errorf("run record = %+v; want it moved to account 2", after.launched)
				}
				if hasHeadroom(after.usage["1"], after.now) {
					t.Error("account 1 has headroom before its reset; want none")
				}
				if !hasHeadroom(after.usage["1"], statedReset) {
					t.Error("account 1 has no headroom at its reset; want some")
				}
			},
		},
		{
			name: "AHitWithNoStatedResetBlocksForThirtyMinutes", registered: registeredOneTwo, launched: "1", row: autoOn("1"), message: switchLimitWithoutReset, wantRelaunch: true,
			check: func(t *testing.T, after switchState) {
				blockedUntil(t, after, "1", after.now.Add(shuttleengine.UsageLimitFallback))
			},
		},
		{
			name: "AnEarlierHitNeverLowersAStoredLaterBlock", registered: registeredOneTwo, launched: "1", row: autoOn("1"), wantRelaunch: true,
			blocked: map[string]time.Time{"1": statedReset.Add(5 * time.Hour)},
			check:   func(t *testing.T, after switchState) { blockedUntil(t, after, "1", statedReset.Add(5*time.Hour)) },
		},
		{
			name: "NoOtherEligibleAccountLeavesTheRowAndReportsFalse", registered: registeredOneTwo, launched: "1", row: autoOn("1"),
			blocked: map[string]time.Time{"2": statedReset},
			check: func(t *testing.T, after switchState) {
				blockedUntil(t, after, "1", statedReset)
				rowIs(t, after, map[string]accountRow{"t": *autoOn("1")})
			},
		},
		{
			name: "ALetterSettingRecordsTheBlockLeavesTheRowAndTheRunRecordAndReportsFalse", registered: registeredOneTwo, launched: "2", row: fixedOn("2"), setting: "B",
			check: func(t *testing.T, after switchState) {
				blockedUntil(t, after, "2", statedReset)
				rowIs(t, after, map[string]accountRow{"t": *fixedOn("2")})
				if after.launched.Account != "2" {
					t.Errorf("run record = %+v; want it left on account 2", after.launched)
				}
			},
		},
		{
			name: "TheSettingDecidesNotTheRowsValueSoAnAutoRowUnderALetterSettingReportsFalse", registered: registeredOneTwo, launched: "1", row: autoOn("1"), setting: "A",
			check: func(t *testing.T, after switchState) {
				blockedUntil(t, after, "1", statedReset)
				rowIs(t, after, map[string]accountRow{"t": *autoOn("1")})
			},
		},
		{
			name: "APinSetWhileTheAccountsAreJudgedIsKeptAndReportsFalse", registered: registeredOneTwo, launched: "1", row: autoOn("1"),
			pinnedMeanwhile: &accountRow{Value: "B", Letter: "B", Account: "2", Pinned: true},
			check: func(t *testing.T, after switchState) {
				blockedUntil(t, after, "1", statedReset)
				rowIs(t, after, map[string]accountRow{"t": {Value: "B", Letter: "B", Account: "2", Pinned: true}})
				if after.launched.Account != "1" {
					t.Errorf("run record = %+v; want it left on account 1", after.launched)
				}
			},
		},
		{
			name: "ASettingThatResolvesToAutoSwitchesWhateverTheRowsValueAndTakesAutoAsItsValue", registered: registeredOneTwo, launched: "1", row: fixedOn("1"), wantRelaunch: true,
			check: func(t *testing.T, after switchState) { rowIs(t, after, map[string]accountRow{"t": *autoOn("2")}) },
		},
		{
			name: "ARunLaunchedOnTheLegacyDefaultRecordsNoBlockAndLeavesAnOldDefaultRowAsItWas", registered: registeredOneTwo, launched: beamsetting.AccountLegacyDefault, setting: "A",
			row: &accountRow{Value: beamsetting.AccountLegacyDefault, Account: beamsetting.AccountLegacyDefault},
			check: func(t *testing.T, after switchState) {
				blockedUntil(t, after, beamsetting.AccountLegacyDefault, time.Time{})
				rowIs(t, after, map[string]accountRow{"t": {Value: beamsetting.AccountLegacyDefault, Account: beamsetting.AccountLegacyDefault}})
			},
		},
		{
			name: "AWorktreeWithNoRowSwitchesUnderAnAutoSettingAndWritesTheRow", registered: registeredOneTwo, launched: "1", wantRelaunch: true,
			check: func(t *testing.T, after switchState) {
				blockedUntil(t, after, "1", statedReset)
				rowIs(t, after, map[string]accountRow{"t": *autoOn("2")})
			},
		},
		{
			name: "ARecordedAccountOfNoKnownFormBlocksNothingAndAnAutoRowSwitchesFromItsOwnAccount", registered: registeredOneTwo, launched: "work", row: autoOn("1"), wantRelaunch: true,
			check: func(t *testing.T, after switchState) {
				for account, record := range after.usage {
					if !record.BlockedUntil.IsZero() {
						t.Errorf("account %s blocked until %v; want no block", account, record.BlockedUntil)
					}
				}
				rowIs(t, after, map[string]accountRow{"t": *autoOn("2")})
			},
		},
		{
			name: "AnAutoRowWithNoLetterIsRewrittenWithTheNewPick", registered: registeredOneTwo, launched: "1",
			row: &accountRow{Value: beamsetting.AccountAuto, Account: "1"}, wantRelaunch: true,
			check: func(t *testing.T, after switchState) {
				blockedUntil(t, after, "1", statedReset)
				rowIs(t, after, map[string]accountRow{"t": *autoOn("2")})
			},
		},
		{
			name: "OneRegisteredNumberRecordsTheLimitAndLeavesTheAutoRow", registered: registeredOne, launched: "1", row: autoOn("1"),
			check: func(t *testing.T, after switchState) {
				blockedUntil(t, after, "1", statedReset)
				rowIs(t, after, map[string]accountRow{"t": *autoOn("1")})
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rig := newSwitchRig(t, tt)
			got, err := rig.engine.SwitchAccount(rig.runDir, rig.turnEnd)
			if err != nil {
				t.Fatalf("SwitchAccount() error: %v", err)
			}
			if got != tt.wantRelaunch {
				t.Errorf("SwitchAccount() = %v; want %v", got, tt.wantRelaunch)
			}
			// Every switch of the table takes the worktree to a number its row did not name.
			wantMoves := 0
			if tt.wantRelaunch {
				wantMoves = 1
			}
			if *rig.moves != wantMoves {
				t.Errorf("the worktree was told of %d account changes; want %d", *rig.moves, wantMoves)
			}
			if tt.check != nil {
				tt.check(t, rig.state(t))
			}
		})
	}

	t.Run("AfterASwitchAResumeLaunchesUnderTheNewAccountOnceItsTranscriptIsCarried", func(t *testing.T) {
		t.Parallel()

		rig := newSwitchRig(t, switchRow{registered: registeredOneTwo, launched: "1", row: autoOn("1")})
		if switched, err := rig.engine.SwitchAccount(rig.runDir, rig.turnEnd); err != nil || !switched {
			t.Fatalf("SwitchAccount() = %v, %v; want true", switched, err)
		}
		workdir := filepath.Join(t.TempDir(), "work")
		writeClaudeLayer(t, filepath.Join(projectDirUnder(filepath.Join(numberedConfigDir(rig.engine.home, 1), projectsDirName), workdir), resumeTestID+".jsonl"), "{}\n")

		resumeDir := t.TempDir()
		launch, err := rig.engine.Prepare(resumeDir, shuttleengine.Spec{Prompt: "carry on", PromptEngine: engineName, ResumeSessionID: resumeTestID, ResumeRunDir: rig.runDir}, shuttleengine.Config{})
		if err != nil {
			t.Fatalf("Prepare() error: %v", err)
		}
		wantDir := numberedConfigDir(rig.engine.home, 2)
		if want := configDirAssignment(wantDir); !strings.Contains(launch.ResumeCmd, want) {
			t.Errorf("Launch.ResumeCmd = %q; want it to hold %q", launch.ResumeCmd, want)
		}
		if got, found, err := readLaunchedAccount(resumeDir); err != nil || !found || got != (launchedAccount{ConfigDir: wantDir, Account: "2"}) {
			t.Errorf("account.json = %+v, found %v, err %v; want account 2", got, found, err)
		}
		settings, err := os.ReadFile(filepath.Join(resumeDir, settingsFileName))
		if err != nil {
			t.Fatalf("read settings.json: %v", err)
		}
		if !strings.Contains(string(settings), "claude statusline '2'") {
			t.Errorf("settings.json = %q; want the status line of account 2", settings)
		}

		if _, err := rig.engine.CheckResume(resumeTestID, workdir, rig.runDir); !errors.Is(err, shuttleengine.ErrNoTranscript) {
			t.Fatalf("CheckResume() before the carry = %v; want ErrNoTranscript", err)
		}
		if copied, err := rig.engine.CarryTranscript(resumeTestID, workdir, rig.runDir); err != nil || !copied {
			t.Fatalf("CarryTranscript() = %v, %v; want true", copied, err)
		}
		if _, err := rig.engine.CheckResume(resumeTestID, workdir, rig.runDir); err != nil {
			t.Errorf("CheckResume() after the carry error = %v; want nil", err)
		}
	})
}
