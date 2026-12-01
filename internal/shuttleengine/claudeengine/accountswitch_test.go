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
	// switchTwoAccounts registers the accounts 1 and 2.
	switchTwoAccounts = "registered_accounts:\n  1: {}\n  2: {}\n"
	// switchLimitWithReset is the message of a usage limit that states its reset, written at switchLimitWrittenAt.
	switchLimitWithReset = "You've hit your weekly limit · resets 2pm (Europe/Oslo)"
	// switchLimitWithoutReset is the message of a usage limit that states no reset.
	switchLimitWithoutReset = "You've hit your limit"
	// switchLimitWrittenAt is the time the switch tests' limit entry was written.
	switchLimitWrittenAt = "2026-10-28T11:03:42.000Z"
)

// switchRow is one case of TestClaude_SwitchAccount.
type switchRow struct {
	name    string
	machine string
	// launched names the account the run launched under: a number, `default`, or any other text a record may hold.
	launched string
	// row is the row worktree t holds; nil holds none.
	row *accountRow
	// blocked maps an account id to the time a stored limit blocks it until.
	blocked map[string]time.Time
	// message is the usage-limit text of the turn end.
	message string
	// calls is how many sessions of the worktree hit the limit; zero means one.
	calls int
	// wantRelaunch is the result each call must give.
	wantRelaunch bool
	// check judges the state after the calls; nil judges nothing more.
	check func(t *testing.T, after switchState)
}

// switchState is what a switch left behind.
type switchState struct {
	accounts []numberedAccount
	rows     map[string]accountRow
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
}

// newSwitchRig builds the rig row describes for the task worktree t.
// It seeds the hub's claude.yaml, the account file and usage, and the run's account.json.
// It writes a transcript whose newest turn end is a usage limit with row's message.
func newSwitchRig(t *testing.T, row switchRow) *switchRig {
	t.Helper()
	accountDir, runDir := t.TempDir(), t.TempDir()
	worktree := shuttleengine.Worktree{Name: "t", Kind: shuttleengine.WorktreeTask, AccountDir: accountDir}
	engine, _ := engineWithAccounts(t, row.machine, worktree)
	loginAccounts(t, engine.home, 1, 2)
	now := time.Date(2026, 10, 28, 10, 0, 0, 0, time.UTC)
	engine.now = func() time.Time { return now }

	if row.row != nil {
		seedRows(t, accountDir, map[string]accountRow{"t": *row.row})
	}
	for account, until := range row.blocked {
		if err := recordBlocked(accountDir, account, until); err != nil {
			t.Fatalf("seed the block of account %s: %v", account, err)
		}
	}
	launched := launchedAccount{ConfigDir: filepath.Join(engine.home, "other"), Account: row.launched}
	switch number, numbered := parseAccountNumber(row.launched); {
	case numbered:
		launched.ConfigDir = numberedConfigDir(engine.home, number)
	case row.launched == beamsetting.AccountDefault:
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
	return &switchRig{accountDir: accountDir, runDir: runDir, engine: engine, turnEnd: shuttleengine.Event{Kind: shuttleengine.EventStop, Raw: raw}, now: now}
}

// state reads the account file and the usage records the switches left.
func (rig *switchRig) state(t *testing.T) switchState {
	t.Helper()
	claude, err := LoadConfig(rig.engine.dirs)
	if err != nil {
		t.Fatalf("load claude.yaml: %v", err)
	}
	usage := map[string]usageRecord{}
	for _, id := range []string{"1", "2", beamsetting.AccountDefault} {
		record, err := readCacheRecord[usageRecord](usageFilePath(rig.accountDir, id))
		if err != nil {
			t.Fatalf("read the usage record of %s: %v", id, err)
		}
		usage[id] = record
	}
	return switchState{accounts: registeredAccounts(claude, rig.engine.home), rows: readRows(t, rig.accountDir), usage: usage, now: rig.now}
}

// TestClaude_SwitchAccount pins what a usage limit records and when it moves the worktree's row.
func TestClaude_SwitchAccount(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	statedReset := time.Date(2026, 10, 28, 13, 0, 0, 0, time.UTC)
	autoOn := func(account string) *accountRow { return &accountRow{Value: beamsetting.AccountAuto, Account: account} }
	fixedOn := func(account string) *accountRow { return &accountRow{Value: account, Account: account} }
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
			name: "AHitWithAStatedResetBlocksTheLaunchedAccountAndMovesAnAutoRowToTheOtherNumber", machine: switchTwoAccounts, launched: "1", row: autoOn("1"), wantRelaunch: true,
			check: func(t *testing.T, after switchState) {
				blockedUntil(t, after, "1", statedReset)
				rowIs(t, after, map[string]accountRow{"t": *autoOn("2")})
				if hasHeadroom(after.accounts[0], after.usage["1"], after.now) {
					t.Error("account 1 has headroom before its reset; want none")
				}
				if !hasHeadroom(after.accounts[0], after.usage["1"], statedReset) {
					t.Error("account 1 has no headroom at its reset; want some")
				}
			},
		},
		{
			name: "AHitWithNoStatedResetBlocksForThirtyMinutes", machine: switchTwoAccounts, launched: "1", row: autoOn("1"), message: switchLimitWithoutReset, wantRelaunch: true,
			check: func(t *testing.T, after switchState) {
				blockedUntil(t, after, "1", after.now.Add(shuttleengine.UsageLimitFallback))
			},
		},
		{
			name: "AnEarlierHitNeverLowersAStoredLaterBlock", machine: switchTwoAccounts, launched: "1", row: autoOn("1"), wantRelaunch: true,
			blocked: map[string]time.Time{"1": statedReset.Add(5 * time.Hour)},
			check:   func(t *testing.T, after switchState) { blockedUntil(t, after, "1", statedReset.Add(5*time.Hour)) },
		},
		{
			name: "NoOtherEligibleAccountLeavesTheRowAndReportsFalse", machine: switchTwoAccounts, launched: "1", row: autoOn("1"),
			blocked: map[string]time.Time{"2": statedReset},
			check: func(t *testing.T, after switchState) {
				blockedUntil(t, after, "1", statedReset)
				rowIs(t, after, map[string]accountRow{"t": *autoOn("1")})
			},
		},
		{
			name: "AFixedRowRecordsTheBlockWritesNoRowChangeAndReportsFalse", machine: switchTwoAccounts, launched: "2", row: fixedOn("2"),
			check: func(t *testing.T, after switchState) {
				blockedUntil(t, after, "2", statedReset)
				rowIs(t, after, map[string]accountRow{"t": *fixedOn("2")})
			},
		},
		{
			name: "ADefaultRowRecordsTheBlockOnTheDefaultAccountAndReportsFalse", machine: switchTwoAccounts, launched: beamsetting.AccountDefault,
			row: &accountRow{Value: beamsetting.AccountDefault, Account: beamsetting.AccountDefault},
			check: func(t *testing.T, after switchState) {
				blockedUntil(t, after, beamsetting.AccountDefault, statedReset)
				rowIs(t, after, map[string]accountRow{"t": {Value: beamsetting.AccountDefault, Account: beamsetting.AccountDefault}})
			},
		},
		{
			name: "AWorktreeWithNoRowRecordsTheBlockWritesNoRowAndReportsFalse", machine: switchTwoAccounts, launched: "1",
			check: func(t *testing.T, after switchState) {
				blockedUntil(t, after, "1", statedReset)
				rowIs(t, after, map[string]accountRow{})
			},
		},
		{
			name: "ARecordedAccountOfNoKnownFormBlocksNothingAndAnAutoRowSwitchesFromItsOwnAccount", machine: switchTwoAccounts, launched: "work", row: autoOn("1"), wantRelaunch: true,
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
			name: "AnAutoRowOnDefaultIsUnusableSoItRecordsTheBlockLeavesTheRowAndReportsFalse", machine: switchTwoAccounts, launched: "1",
			row: &accountRow{Value: beamsetting.AccountAuto, Account: beamsetting.AccountDefault},
			check: func(t *testing.T, after switchState) {
				blockedUntil(t, after, "1", statedReset)
				rowIs(t, after, map[string]accountRow{"t": {Value: beamsetting.AccountAuto, Account: beamsetting.AccountDefault}})
			},
		},
		{
			name: "OneRegisteredNumberRecordsTheLimitAndLeavesTheAutoRow", machine: "registered_accounts:\n  1: {}\n", launched: "1", row: autoOn("1"),
			check: func(t *testing.T, after switchState) {
				blockedUntil(t, after, "1", statedReset)
				rowIs(t, after, map[string]accountRow{"t": *autoOn("1")})
			},
		},
		{
			name: "TwoSessionsOfOneWorktreeMakeOneSwitch", machine: switchTwoAccounts, launched: "1", row: autoOn("1"), calls: 2, wantRelaunch: true,
			check: func(t *testing.T, after switchState) { rowIs(t, after, map[string]accountRow{"t": *autoOn("2")}) },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rig := newSwitchRig(t, tt)
			for call := 0; call < max(tt.calls, 1); call++ {
				got, err := rig.engine.SwitchAccount(rig.runDir, rig.turnEnd)
				if err != nil {
					t.Fatalf("SwitchAccount() call %d error: %v", call+1, err)
				}
				if got != tt.wantRelaunch {
					t.Errorf("SwitchAccount() call %d = %v; want %v", call+1, got, tt.wantRelaunch)
				}
			}
			if tt.check != nil {
				tt.check(t, rig.state(t))
			}
		})
	}

	t.Run("AfterASwitchAResumeLaunchesUnderTheNewAccountOnceItsTranscriptIsCarried", func(t *testing.T) {
		t.Parallel()

		rig := newSwitchRig(t, switchRow{machine: switchTwoAccounts, launched: "1", row: autoOn("1")})
		if switched, err := rig.engine.SwitchAccount(rig.runDir, rig.turnEnd); err != nil || !switched {
			t.Fatalf("SwitchAccount() = %v, %v; want true", switched, err)
		}
		workdir := filepath.Join(t.TempDir(), "work")
		writeClaudeLayer(t, filepath.Join(projectDirUnder(filepath.Join(numberedConfigDir(rig.engine.home, 1), projectsDirName), workdir), resumeTestID+".jsonl"), "{}\n")

		resumeDir := t.TempDir()
		launch, err := rig.engine.Prepare(resumeDir, shuttleengine.Spec{Prompt: "carry on", PromptEngine: engineName, ResumeSessionID: resumeTestID}, shuttleengine.Config{})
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

		if _, err := rig.engine.CheckResume(resumeTestID, workdir); !errors.Is(err, shuttleengine.ErrNoTranscript) {
			t.Fatalf("CheckResume() before the carry = %v; want ErrNoTranscript", err)
		}
		if copied, err := rig.engine.CarryTranscript(resumeTestID, workdir); err != nil || !copied {
			t.Fatalf("CarryTranscript() = %v, %v; want true", copied, err)
		}
		if _, err := rig.engine.CheckResume(resumeTestID, workdir); err != nil {
			t.Errorf("CheckResume() after the carry error = %v; want nil", err)
		}
	})
}
