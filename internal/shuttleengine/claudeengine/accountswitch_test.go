// accountswitch_test.go tests how a usage limit is recorded against the launched account and moves the worktree's entry.

package claudeengine

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
	// launched names the account the run launched under: a number, `default`, or empty for a directory no account names.
	launched string
	file     accountFile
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
	worktree shuttleengine.Worktree
	file     accountFile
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
	worktree           shuttleengine.Worktree
}

// newSwitchRig builds the rig row describes for the task worktree t.
// It seeds the hub's claude.yaml, the account file and usage, and the run's account.json.
// It writes a transcript whose newest turn end is a usage limit with row's message.
func newSwitchRig(t *testing.T, row switchRow) *switchRig {
	t.Helper()
	accountDir, runDir := t.TempDir(), t.TempDir()
	worktree := shuttleengine.Worktree{Name: "t", Kind: shuttleengine.WorktreeTask, AccountDir: accountDir}
	engine, _ := engineWithAccounts(t, row.machine, worktree)
	for _, number := range []int{1, 2} {
		writeClaudeLayer(t, filepath.Join(numberedConfigDir(engine.home, number), credentialsFileName), "{}")
	}
	now := time.Date(2026, 10, 28, 10, 0, 0, 0, time.UTC)
	engine.now = func() time.Time { return now }

	if err := updateAccountFile(accountDir, func(accountFile) (accountFile, error) { return row.file, nil }); err != nil {
		t.Fatalf("seed the account file: %v", err)
	}
	for account, until := range row.blocked {
		if err := recordBlocked(accountDir, account, until); err != nil {
			t.Fatalf("seed the block of account %s: %v", account, err)
		}
	}
	launched := launchedAccount{ConfigDir: filepath.Join(engine.home, "other")}
	switch number, numbered := parseAccountNumber(row.launched); {
	case numbered:
		launched = launchedAccount{ConfigDir: numberedConfigDir(engine.home, number), Account: row.launched}
	case row.launched == beamsetting.AccountDefault:
		launched = launchedAccount{ConfigDir: filepath.Join(engine.home, claudeConfigDirName), Account: beamsetting.AccountDefault}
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
	return &switchRig{accountDir: accountDir, runDir: runDir, engine: engine, turnEnd: shuttleengine.Event{Kind: shuttleengine.EventStop, Raw: raw}, now: now, worktree: worktree}
}

// state reads the account file and the usage records the switches left.
func (rig *switchRig) state(t *testing.T) switchState {
	t.Helper()
	file, err := readAccountFile(rig.accountDir)
	if err != nil {
		t.Fatalf("read the account file: %v", err)
	}
	claude, err := LoadConfig(rig.engine.dirs)
	if err != nil {
		t.Fatalf("load claude.yaml: %v", err)
	}
	accounts := registeredAccounts(claude, rig.engine.home)
	usage := map[string]usageRecord{}
	for _, id := range []string{"1", "2", beamsetting.AccountDefault} {
		record, err := readCacheRecord[usageRecord](usageFilePath(rig.accountDir, id))
		if err != nil {
			t.Fatalf("read the usage record of %s: %v", id, err)
		}
		usage[id] = record
	}
	return switchState{accounts: accounts, worktree: rig.worktree, file: file, usage: usage, now: rig.now}
}

// TestClaude_SwitchAccount pins what a usage limit records and when it moves the worktree's entry.
func TestClaude_SwitchAccount(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	statedReset := time.Date(2026, 10, 28, 13, 0, 0, 0, time.UTC)
	entryOn := func(account string) accountFile {
		return accountFile{Worktrees: map[string]string{"t": account}, Picked: map[string]time.Time{"t": time.Unix(1_000, 0)}}
	}
	// blockedUntil fails unless account's stored block ends at want.
	blockedUntil := func(t *testing.T, after switchState, account string, want time.Time) {
		t.Helper()
		if got := after.usage[account].BlockedUntil; !got.Equal(want) {
			t.Errorf("account %s blocked until %v; want %v", account, got, want)
		}
	}
	// entryIs fails unless the worktree's entry names account.
	entryIs := func(t *testing.T, after switchState, account string) {
		t.Helper()
		if got := after.file.Worktrees["t"]; got != account {
			t.Errorf("worktree t's entry = %q; want %q", got, account)
		}
	}

	tests := []switchRow{
		{
			name: "AHitWithAStatedResetBlocksTheLaunchedAccountAndMovesTheEntry", machine: switchTwoAccounts, launched: "1", file: entryOn("1"), wantRelaunch: true,
			check: func(t *testing.T, after switchState) {
				blockedUntil(t, after, "1", statedReset)
				entryIs(t, after, "2")
				if !after.file.Picked["t"].Equal(after.now) {
					t.Errorf("picked = %v; want t picked at %v", after.file.Picked, after.now)
				}
				if account, _ := resolveAccount(after.accounts, after.worktree, after.file); account.number != 2 {
					t.Errorf("the worktree resolves to account %d; want 2", account.number)
				}
				if hasHeadroom(after.accounts[0], after.usage["1"], after.now) {
					t.Error("account 1 has headroom before its reset; want none")
				}
				if !hasHeadroom(after.accounts[0], after.usage["1"], statedReset) {
					t.Error("account 1 has no headroom at its reset; want some")
				}
			},
		},
		{
			name: "AHitWithNoStatedResetBlocksForThirtyMinutes", machine: switchTwoAccounts, launched: "1", file: entryOn("1"), message: switchLimitWithoutReset, wantRelaunch: true,
			check: func(t *testing.T, after switchState) { blockedUntil(t, after, "1", after.now.Add(usageLimitFallback)) },
		},
		{
			name: "AnEarlierHitNeverLowersAStoredLaterBlock", machine: switchTwoAccounts, launched: "1", file: entryOn("1"), wantRelaunch: true,
			blocked: map[string]time.Time{"1": statedReset.Add(5 * time.Hour)},
			check:   func(t *testing.T, after switchState) { blockedUntil(t, after, "1", statedReset.Add(5*time.Hour)) },
		},
		{
			name: "NoOtherEligibleAccountLeavesTheEntryAndReportsFalse", machine: switchTwoAccounts, launched: "1", file: entryOn("1"),
			blocked: map[string]time.Time{"2": statedReset},
			check: func(t *testing.T, after switchState) {
				blockedUntil(t, after, "1", statedReset)
				entryIs(t, after, "1")
			},
		},
		{
			name: "AWorktreeWithNoEntryOnARegisteredDirectorySwitchesToTheOtherAccount", machine: switchTwoAccounts, launched: "1", wantRelaunch: true,
			check: func(t *testing.T, after switchState) { entryIs(t, after, "2") },
		},
		{
			name: "TwoSessionsOfOneWorktreeMakeOneSwitch", machine: switchTwoAccounts, launched: "1", file: entryOn("1"), calls: 2, wantRelaunch: true,
			check: func(t *testing.T, after switchState) { entryIs(t, after, "2") },
		},
		{
			name: "ALaunchedDirectoryNoAccountNamesRecordsNothing", machine: switchTwoAccounts, file: entryOn("1"),
			check: func(t *testing.T, after switchState) {
				for account, record := range after.usage {
					if !record.BlockedUntil.IsZero() {
						t.Errorf("account %s blocked until %v; want no block", account, record.BlockedUntil)
					}
				}
				entryIs(t, after, "1")
			},
		},
		{
			name: "ADefaultLaunchRecordsTheLimitAndReportsFalse", machine: switchTwoAccounts, launched: beamsetting.AccountDefault,
			check: func(t *testing.T, after switchState) {
				blockedUntil(t, after, beamsetting.AccountDefault, statedReset)
				entryIs(t, after, "")
			},
		},
		{
			name: "OneRegisteredNumberRecordsTheLimitAndReportsFalse", machine: "registered_accounts:\n  1: {}\n", launched: "1", file: entryOn("1"),
			check: func(t *testing.T, after switchState) {
				blockedUntil(t, after, "1", statedReset)
				entryIs(t, after, "1")
			},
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

		rig := newSwitchRig(t, switchRow{machine: switchTwoAccounts, launched: "1", file: entryOn("1")})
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
