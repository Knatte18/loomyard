// accountverbs_test.go tests the operator verbs of the account keeper: set, show and the status line reading.
// It runs on a temporary hub and a temporary home holding the account directories.

package claudeengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// verbsEngine returns an engine over a temp hub holding machineDocument, told worktree with a fresh account directory.
// The engine's clock reads now, and its registry holds exactly numbers.
func verbsEngine(t *testing.T, machineDocument string, worktree shuttleengine.Worktree, now time.Time, numbers ...int) (engine *Claude, accountDir string) {
	t.Helper()
	accountDir = t.TempDir()
	worktree.AccountDir = accountDir
	engine, _ = engineWithAccounts(t, machineDocument, worktree, numbers...)
	engine.now = func() time.Time { return now }
	return engine, accountDir
}

// listHubLetters sets the account_letters of engine's hub to list, a YAML flow sequence.
func listHubLetters(t *testing.T, engine *Claude, list string) {
	t.Helper()
	writeClaudeLayer(t, configengine.ConfigFile(engine.dirs.Board, "claude"), strings.Replace(ConfigTemplate(), "account_letters: []", "account_letters: "+list, 1))
}

func TestClaude_RecordStatusLine(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	now := time.Unix(3_000_000, 0)
	window := func(percentage float64, resetsIn time.Duration) string {
		return fmt.Sprintf(`{"used_percentage":%g,"resets_at":%d}`, percentage, now.Add(resetsIn).Unix())
	}
	limits := func(windows ...string) string {
		return `{"rate_limits":{` + strings.Join(windows, ",") + `}}`
	}
	stored := func(percentage float64, resetsIn time.Duration) usageWindow {
		return usageWindow{UsedPercentage: percentage, ResetsAt: now.Add(resetsIn).Unix(), ReadAt: now.Unix()}
	}
	// endpointFigure is the window the usage endpoint gave five minutes before now.
	endpointReadAt := now.Add(-5 * time.Minute).Unix()
	endpointFigure := map[string]usageWindow{"seven_day": {UsedPercentage: 5, ResetsAt: now.Add(72 * time.Hour).Unix(), ReadAt: endpointReadAt}}
	entryLine := func(ago time.Duration, inputTokens int) string {
		return fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"usage":{"input_tokens":%d}}}`+"\n",
			now.Add(-ago).UTC().Format(time.RFC3339), inputTokens)
	}
	tests := []struct {
		name string
		// machine is the hub's machine file of claude.yaml.
		machine string
		// outsideHub tells the engine no config directories, as for a call from outside every hub.
		outsideHub bool
		// registered is the registry's numbers.
		registered []int
		account    string
		input      string
		// blocked seeds the account's record with a block until an hour after now.
		blocked bool
		// answeredAgo, when set, seeds the account's record with endpointFigure and gives the session a transcript.
		// The transcript's last answer is that long before now, with an API error's entry after it.
		answeredAgo time.Duration
		// subagentAnsweredAgo, when set, gives that session a subagent whose last answer is that long before now.
		subagentAnsweredAgo time.Duration
		wantErr             bool
		// wantWindows is the stored record's windows;
		// nil means no record is written.
		wantWindows map[string]usageWindow
		wantLine    string
	}{
		{
			name: "ANumberedAccountShowsBothWindows", registered: registeredOneTwo, account: "2",
			input:       limits(`"five_hour":`+window(1, 2*time.Hour), `"seven_day":`+window(0, 72*time.Hour)),
			wantWindows: map[string]usageWindow{"five_hour": stored(1, 2*time.Hour), "seven_day": stored(0, 72*time.Hour)},
			wantLine:    "Account B [2]: [5h: 1%] [7d: 0%]",
		},
		{
			name: "EveryHubLetterMappedToTheNumberNamesTheAccount", machine: "account_numbers:\n  C: 2\n", registered: registeredOneTwo, account: "2",
			input:       limits(`"five_hour":` + window(1, 2*time.Hour)),
			wantWindows: map[string]usageWindow{"five_hour": stored(1, 2*time.Hour)}, wantLine: "Account B, C [2]: [5h: 1%]",
		},
		{
			name: "OutsideEveryHubTheNumberNamesTheAccountAlone", outsideHub: true, registered: registeredOneTwo, account: "1",
			input:       limits(`"five_hour":` + window(40, 2*time.Hour)),
			wantWindows: map[string]usageWindow{"five_hour": stored(40, 2*time.Hour)}, wantLine: "Account [1]: [5h: 40%]",
		},
		{
			name: "TheDefaultAccountShowsItsWindowAndWritesNoRecord", registered: registeredOneTwo, account: beamsetting.AccountLegacyDefault,
			input:    limits(`"five_hour":` + window(3, 2*time.Hour)),
			wantLine: "default: [5h: 3%]",
		},
		{
			name: "TheDefaultAccountShowsItsWindowOnAMachineRegisteringNone", account: beamsetting.AccountLegacyDefault,
			input:    limits(`"seven_day":` + window(12.5, 72*time.Hour)),
			wantLine: "default: [7d: 12.5%]",
		},
		{name: "AReadingWithNoWindowShowsTheAccountAloneAndWritesNothing", registered: registeredOneTwo, account: "1", input: `{"model":{"id":"m"}}`, wantLine: "Account A [1]"},
		{name: "AnUnregisteredNumberIsRefusedAndWritesNothing", registered: registeredOneTwo, account: "3", input: limits(`"five_hour":` + window(1, time.Hour)), wantErr: true},
		{name: "ANameIsRefusedAndWritesNothing", registered: registeredOneTwo, account: "work", input: limits(`"five_hour":` + window(1, time.Hour)), wantErr: true},
		{
			name: "APercentageOf101IsDroppedAndTheOtherWindowWritten", registered: registeredOneTwo, account: "1",
			input:       limits(`"five_hour":`+window(101, 2*time.Hour), `"seven_day":`+window(10, 72*time.Hour)),
			wantWindows: map[string]usageWindow{"seven_day": stored(10, 72*time.Hour)}, wantLine: "Account A [1]: [7d: 10%]",
		},
		{
			name: "AResetEightDaysAheadIsDroppedAndTheOtherWindowWritten", registered: registeredOneTwo, account: "1",
			input:       limits(`"five_hour":`+window(40, 2*time.Hour), `"seven_day":`+window(10, 8*24*time.Hour)),
			wantWindows: map[string]usageWindow{"five_hour": stored(40, 2*time.Hour)}, wantLine: "Account A [1]: [5h: 40%]",
		},
		{
			name: "TheStoredBlockedUntilSurvivesAWrite", registered: registeredOneTwo, account: "1", blocked: true,
			input:       limits(`"five_hour":` + window(40, 2*time.Hour)),
			wantWindows: map[string]usageWindow{"five_hour": stored(40, 2*time.Hour)}, wantLine: "Account A [1]: [5h: 40%]",
		},
		{
			name: "ASessionWithNoAnswerSinceTheEndpointReadingLeavesItsLowerFigure", registered: registeredOneTwo, account: "1", answeredAgo: time.Hour,
			input: limits(`"seven_day":` + window(26, 72*time.Hour)), wantWindows: endpointFigure, wantLine: "Account A [1]: [7d: 26%]",
		},
		{
			name: "AnAnswerSinceTheEndpointReadingRaisesTheFigure", registered: registeredOneTwo, account: "1", answeredAgo: time.Minute,
			input:       limits(`"seven_day":` + window(6, 72*time.Hour)),
			wantWindows: map[string]usageWindow{"seven_day": stored(6, 72*time.Hour)}, wantLine: "Account A [1]: [7d: 6%]",
		},
		{
			name: "ASubagentsAnswerSinceTheEndpointReadingRaisesTheFigure", registered: registeredOneTwo, account: "1",
			answeredAgo: time.Hour, subagentAnsweredAgo: time.Minute,
			input:       limits(`"seven_day":` + window(6, 72*time.Hour)),
			wantWindows: map[string]usageWindow{"seven_day": stored(6, 72*time.Hour)}, wantLine: "Account A [1]: [7d: 6%]",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			engine, _ := verbsEngine(t, tt.machine, shuttleengine.Worktree{Name: "t", Kind: shuttleengine.WorktreeTask}, now, tt.registered...)
			if tt.outsideHub {
				engine.dirs = configengine.Dirs{}
			}
			usageDir := machineDirOf(t, engine)
			blockedUntil := now.Add(time.Hour)
			if tt.blocked {
				if err := recordBlocked(usageDir, tt.account, blockedUntil); err != nil {
					t.Fatalf("seed the block: %v", err)
				}
			}

			input := tt.input
			if tt.answeredAgo != 0 {
				seedUsage(t, engine, map[string]usageRecord{tt.account: {Windows: endpointFigure, EndpointReadAt: endpointReadAt}})
				session := filepath.Join(t.TempDir(), "session")
				writeClaudeLayer(t, session+".jsonl", entryLine(tt.answeredAgo, 100)+entryLine(30*time.Second, 0))
				if tt.subagentAnsweredAgo != 0 {
					writeClaudeLayer(t, filepath.Join(session, subagentsDirName, "agent-fork.jsonl"), entryLine(tt.subagentAnsweredAgo, 100))
				}
				input = strings.Replace(input, "{", fmt.Sprintf(`{"transcript_path":%q,`, session+".jsonl"), 1)
			}

			line, err := engine.RecordStatusLine(shuttleengine.StatusLineCall{Account: tt.account, Input: []byte(input)})
			if (err != nil) != tt.wantErr {
				t.Fatalf("RecordStatusLine(%q) error = %v; want error %v", tt.account, err, tt.wantErr)
			}
			if line != tt.wantLine {
				t.Errorf("RecordStatusLine(%q) = %q; want %q", tt.account, line, tt.wantLine)
			}
			for _, path := range []string{ledgerPath(usageDir), samplePath(usageDir, tt.account)} {
				if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
					t.Errorf("stat %s error = %v; want nothing written by a call naming no launch", path, statErr)
				}
			}
			path := usageFilePath(usageDir, tt.account)
			if tt.wantWindows == nil && !tt.blocked {
				if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
					t.Errorf("usage record stat error = %v; want no record written", statErr)
				}
				return
			}
			record, err := readCacheRecord[usageRecord](path)
			if err != nil {
				t.Fatalf("read the stored record: %v", err)
			}
			if !reflect.DeepEqual(record.Windows, tt.wantWindows) {
				t.Errorf("stored windows = %+v; want %+v", record.Windows, tt.wantWindows)
			}
			if tt.blocked && !record.BlockedUntil.Equal(blockedUntil) {
				t.Errorf("stored BlockedUntil = %v; want %v kept", record.BlockedUntil, blockedUntil)
			}
		})
	}
}

func TestClaude_SetAccount(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	now := time.Unix(3_000_000, 0)
	seven := func(percentage float64) usageRecord {
		return usageRecord{Windows: map[string]usageWindow{"seven_day": {UsedPercentage: percentage, ResetsAt: now.Add(time.Hour).Unix()}}}
	}
	held := accountRow{Value: "A", Letter: "A", Account: "1", Pinned: true}
	tests := []struct {
		name  string
		kind  shuttleengine.WorktreeKind
		value string
		// unnamed tells the engine a worktree with no name.
		unnamed bool
		usage   map[string]usageRecord
		// withoutLogin lists the numbers whose account directory holds no login.
		withoutLogin []int
		// wantErr lists the texts the refusal holds, {dir2} standing for account 2's directory;
		// empty means the set succeeds.
		wantErr []string
		// wantRow is the row the worktree holds after a set that succeeds.
		wantRow accountRow
	}{
		{name: "ALetterPinsTheWorktreeWithItsNumber", kind: shuttleengine.WorktreeTask, value: "B", wantRow: accountRow{Value: "B", Letter: "B", Account: "2", Pinned: true}},
		{name: "ALegacyNumberPinsAsItsNumberWithItsLetter", kind: shuttleengine.WorktreeTask, value: "2", wantRow: accountRow{Value: "2", Letter: "B", Account: "2", Pinned: true}},
		{
			name: "TheLegacyDefaultClearsThePinAsAutoDoes", kind: shuttleengine.WorktreeTask, value: "default",
			wantRow: accountRow{Value: "auto", Letter: "A", Account: "1"},
		},
		{
			name: "AutoClearsThePinAndResolvesTheSettingUpTheHub", kind: shuttleengine.WorktreeTask, value: "auto",
			usage: map[string]usageRecord{"1": seven(95), "2": seven(10)}, wantRow: accountRow{Value: "auto", Letter: "B", Account: "2"},
		},
		{
			name: "ALetterOnAnUnregisteredNumberIsRefusedNamingTheRegisteredOnesAndTheMap", kind: shuttleengine.WorktreeTask, value: "C",
			wantErr: []string{"account C", "the registered numbers are 1, 2", "lym claude account register 3", "claude.account_numbers"},
		},
		{name: "ALetterOnANumberWithNoLoginIsRefusedNamingItsDirectory", kind: shuttleengine.WorktreeTask, value: "B", withoutLogin: []int{2}, wantErr: []string{"{dir2}"}},
		{name: "ANameIsRefused", kind: shuttleengine.WorktreeTask, value: "work", wantErr: []string{`"work"`, "a letter A to Z"}},
		{name: "ALeadingZeroIsRefused", kind: shuttleengine.WorktreeTask, value: "02", wantErr: []string{`"02"`}},
		{name: "ThePrimeIsRefusedNamingItsSetting", kind: shuttleengine.WorktreePrime, value: "2", wantErr: []string{"beam.account"}},
		{name: "ABeamIsRefusedNamingItsSetting", kind: shuttleengine.WorktreeBeam, value: "2", wantErr: []string{"beam.account"}},
		{name: "AnEngineToldNoWorktreeIsRefused", kind: shuttleengine.WorktreeTask, value: "2", unnamed: true, wantErr: []string{"no worktree is told"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			name := string(tt.kind)
			if tt.unnamed {
				name = ""
			}
			engine, accountDir := verbsEngine(t, "", shuttleengine.Worktree{Name: name, Kind: tt.kind}, now, registeredOneTwo...)
			for _, number := range []int{1, 2} {
				if !containsNumber(tt.withoutLogin, number) {
					loginAccounts(t, engine.home, number)
				}
			}
			wantRows := map[string]accountRow{}
			if !tt.unnamed {
				wantRows[name] = held
				seedRows(t, accountDir, wantRows)
			}
			seedUsage(t, engine, tt.usage)

			err := engine.SetAccount(tt.value)
			for _, want := range tt.wantErr {
				want = strings.ReplaceAll(want, "{dir2}", numberedConfigDir(engine.home, 2))
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("SetAccount(%q) error = %v; want it to hold %q", tt.value, err, want)
				}
			}
			if len(tt.wantErr) == 0 {
				if err != nil {
					t.Fatalf("SetAccount(%q) error: %v", tt.value, err)
				}
				wantRows[name] = tt.wantRow
			}
			if got := readRows(t, accountDir); !reflect.DeepEqual(got, wantRows) {
				t.Errorf("rows = %+v; want %+v", got, wantRows)
			}
		})
	}
}

func TestClaude_AccountOverview(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	now := time.Unix(3_000_000, 0)
	resets, weekResets, weekRead := now.Add(30*time.Minute), now.Add(time.Hour), now.Add(-8*24*time.Hour)
	reading := fmt.Sprintf(`{"rate_limits":{"five_hour":{"used_percentage":40,"resets_at":%d}}}`, resets.Unix())
	absent := func(label string) shuttleengine.UsageWindow {
		return shuttleengine.UsageWindow{Label: label, Absent: true}
	}
	loginEnds := now.Add(50 * time.Hour).UTC()
	first := shuttleengine.AccountUsage{Name: "A [1]", Number: 1, Letters: []string{"A"}, Windows: []shuttleengine.UsageWindow{
		{Label: "5h", Read: true, UsedPercentage: 40, ResetsAt: resets.UTC(), ReadAt: now.UTC(), Forecast: 40}, absent("7d"),
	}, LoginEndsAt: loginEnds, LoginStep: "`lym claude login A`"}
	tests := []struct {
		name    string
		machine string
		// list is the hub's account_letters as a YAML flow sequence;
		// empty sets none.
		list string
		// registered is the registry's numbers.
		registered []int
		want       shuttleengine.AccountOverview
	}{
		{
			name: "EachRegisteredAccountShowsItsWindowsAndAWarningNamesARetiredKey", machine: "account_pins:\n  hub: a\n", registered: registeredOneTwo,
			want: shuttleengine.AccountOverview{
				Accounts: []shuttleengine.AccountUsage{
					first,
					{Name: "B [2]", Number: 2, Letters: []string{"B"}, Windows: []shuttleengine.UsageWindow{
						absent("5h"), {Label: "7d", Read: true, Stale: true, UsedPercentage: 20, ResetsAt: weekResets.UTC(), ReadAt: weekRead.UTC(), Forecast: 20},
					}, LoginStep: "`lym claude login B`"},
				},
				Next:       "B [2]",
				NextReason: "admits the session; total 135.4: weekly_spend 134.4 × 1, window_room 1 × 1",
				Warnings: []string{
					"the machine file holds the retired keys claude.account_pins, which read as absent; " +
						"the accounts are registered with `lym claude account register <n>`; " +
						"way forward: lym config claude --layer machine --unset account_pins",
				},
			},
		},
		{
			name: "WhileTheHubListsLettersAnAccountNoneMapsToIsLeftOut", list: "[A]", registered: registeredOneTwo,
			want: shuttleengine.AccountOverview{
				Accounts:   []shuttleengine.AccountUsage{first},
				Next:       "A [1]",
				NextReason: "admits the session; total 1.16: weekly_spend 0 × 1, window_room 1.16 × 1",
			},
		},
		{
			name: "AListMappingToNoRegisteredAccountIsAWarning", list: "[C]", registered: registeredOneTwo,
			want: shuttleengine.AccountOverview{
				NextReason: "no registered account is one the hub's letters map to",
				Warnings: []string{
					"no registered account is the hub's: the hub's letters map to C on 3; the registered numbers are 1, 2; " +
						"way forward: register a mapped number with `lym claude account register <n>`, " +
						"or map C to a registered number in claude.account_numbers with " +
						"`lym config claude --layer machine --set 'account_numbers={C: <n>}'` from the prime, which sets the whole map",
				},
			},
		},
		{
			name: "NoRegisteredAccountIsAWarning",
			want: shuttleengine.AccountOverview{Warnings: []string{
				"no account is registered on this machine, so a worktree on auto is refused; " +
					"way forward: register one with `lym claude account register <n>`",
			}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			engine, _ := verbsEngine(t, tt.machine, shuttleengine.Worktree{Name: "t", Kind: shuttleengine.WorktreeTask}, now, tt.registered...)
			loginAccounts(t, engine.home, 1, 2)
			// Account 1's credentials name when its login runs out;
			// account 2's lack the field, so its end is not known.
			writeClaudeLayer(t, filepath.Join(numberedConfigDir(engine.home, 1), credentialsFileName),
				fmt.Sprintf(`{"claudeAiOauth":{"refreshTokenExpiresAt":%d}}`, loginEnds.UnixMilli()))
			if tt.list != "" {
				listHubLetters(t, engine, tt.list)
			}
			if len(tt.want.Accounts) > 0 {
				if _, err := engine.RecordStatusLine(shuttleengine.StatusLineCall{Account: "1", Input: []byte(reading)}); err != nil {
					t.Fatalf("RecordStatusLine: %v", err)
				}
				week := usageRecord{Windows: map[string]usageWindow{sevenDayWindow: {UsedPercentage: 20, ResetsAt: weekResets.Unix(), ReadAt: weekRead.Unix()}}}
				if err := writeUsage(machineDirOf(t, engine), "2", week); err != nil {
					t.Fatalf("seed the stale reading of account 2: %v", err)
				}
			}

			got, err := engine.AccountOverview()
			if err != nil {
				t.Fatalf("AccountOverview() error: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("AccountOverview() = %+v; want %+v", got, tt.want)
			}
		})
	}
}

func TestClaude_ShowAccounts(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	now := time.Unix(3_000_000, 0)
	task := shuttleengine.Worktree{Name: "t", Kind: shuttleengine.WorktreeTask}

	t.Run("ItNamesTheRowTheSettingAndEachRegisteredAccount", func(t *testing.T) {
		t.Parallel()

		worktree := task
		worktree.Account = toldAccountSetting("auto")
		engine, _ := verbsEngine(t, "", worktree, now, registeredOneTwo...)
		loginAccounts(t, engine.home, 1, 2)
		// Account 2's login runs out in 50 hours;
		// account 1's credentials lack the field.
		loginEnds := now.Add(50 * time.Hour)
		writeClaudeLayer(t, filepath.Join(numberedConfigDir(engine.home, 2), credentialsFileName),
			fmt.Sprintf(`{"claudeAiOauth":{"refreshTokenExpiresAt":%d}}`, loginEnds.UnixMilli()))
		if err := engine.SetAccount("1"); err != nil {
			t.Fatalf("SetAccount: %v", err)
		}
		usageDir := machineDirOf(t, engine)
		reset := now.Add(time.Hour)
		if err := writeUsage(usageDir, "1", usageRecord{Windows: map[string]usageWindow{"five_hour": {UsedPercentage: 90, ResetsAt: reset.Unix()}}}); err != nil {
			t.Fatalf("seed usage: %v", err)
		}
		blockedFirst := now.Add(time.Hour)
		if err := recordBlocked(usageDir, "1", blockedFirst); err != nil {
			t.Fatalf("seed the block of account 1: %v", err)
		}
		blocked := now.Add(2 * time.Hour)
		if err := recordBlocked(usageDir, "2", blocked); err != nil {
			t.Fatalf("seed the block: %v", err)
		}

		got, err := engine.ShowAccounts()
		if err != nil {
			t.Fatalf("ShowAccounts() error: %v", err)
		}
		want := strings.Join([]string{
			"worktree t (task): row 1 (pinned), running on account A, number 1",
			"account 1, set in the pin",
			"the hub's letters map to A on 1, B on 2; the registered numbers are 1, 2",
			"A [1] (" + numberedConfigDir(engine.home, 1) + "): admits no session: a usage limit blocks it until " +
				blockedFirst.UTC().Format(time.RFC3339) + ", blocked until " + blockedFirst.UTC().Format(time.RFC3339),
			"  five_hour: 90% used, resets " + reset.UTC().Format(time.RFC3339) + ", forecast 90%",
			"  seven_day: absent, the account's plan has no such window",
			"  login: not known when it needs a new login",
			"  active: none",
			"B [2] (" + numberedConfigDir(engine.home, 2) + "): admits no session: a usage limit blocks it until " +
				blocked.UTC().Format(time.RFC3339) + ", blocked until " + blocked.UTC().Format(time.RFC3339),
			"  five_hour: not read, forecast 0%",
			"  seven_day: not read, forecast 0%",
			"  login: needs a new login in 2d 2h, at " + loginEnds.UTC().Format(time.RFC3339),
			"  active: none",
			"a fresh auto session gets A [1]: every account is blocked by a usage limit, and its block ends first",
		}, "\n")
		if got != want {
			t.Errorf("ShowAccounts() =\n%s\nwant\n%s", got, want)
		}
	})

	t.Run("ASettingThatDoesNotResolveIsNamedWithItsError", func(t *testing.T) {
		t.Parallel()

		worktree := task
		worktree.Account = func(string) (shuttleengine.WorktreeAccount, error) {
			return shuttleengine.WorktreeAccount{}, errors.New("the prime does not read")
		}
		engine, _ := verbsEngine(t, "", worktree, now, registeredOneTwo...)

		got, err := engine.ShowAccounts()
		if err != nil {
			t.Fatalf("ShowAccounts() error: %v", err)
		}
		lines := strings.Split(got, "\n")
		if want := "account does not resolve: the prime does not read"; len(lines) < 2 || lines[1] != want {
			t.Errorf("ShowAccounts() =\n%s\nwant its second line %q", got, want)
		}
	})

	t.Run("TheOrchsAccountNamesItsReserveAndATaskSessionPassesItOver", func(t *testing.T) {
		t.Parallel()

		engine, accountDir := verbsEngine(t, "", task, now, registeredOneTwo...)
		loginAccounts(t, engine.home, 1, 2)
		seedRows(t, accountDir, map[string]accountRow{"prime": {Value: "A", Letter: "A", Account: "1", Orch: true}})
		usageDir := machineDirOf(t, engine)
		weeks := map[string]usageWindow{
			"1": {UsedPercentage: 94, ResetsAt: now.Add(time.Hour).Unix()},
			"2": {UsedPercentage: 90, ResetsAt: now.Add(100 * time.Hour).Unix()},
		}
		for id, week := range weeks {
			if err := writeUsage(usageDir, id, usageRecord{Windows: map[string]usageWindow{"seven_day": week}}); err != nil {
				t.Fatalf("seed the usage of account %s: %v", id, err)
			}
		}

		got, err := engine.ShowAccounts()
		if err != nil {
			t.Fatalf("ShowAccounts() error: %v", err)
		}
		reserve := "\n  orch reserve: kept for the hub's orchs past 85% of its seven-day window, claude.pacing.orch_reserve; " +
			"a task session takes it past that only when no other account admits one\n"
		at := strings.Index(got, reserve)
		if strings.Count(got, reserve) != 1 || at < strings.Index(got, "\nA [1] (") || at > strings.Index(got, "\nB [2] (") {
			t.Errorf("ShowAccounts() =\n%s\nwant the orch reserve named once, under account A", got)
		}
		lines := strings.Split(got, "\n")
		if want := "a fresh auto session gets B [2]: admits the session"; !strings.HasPrefix(lines[len(lines)-1], want) {
			t.Errorf("ShowAccounts() last line = %q; want it to start %q", lines[len(lines)-1], want)
		}
	})

	t.Run("AnAccountThatAdmitsNoSessionIsTakenWhenNoOtherHoldsALogin", func(t *testing.T) {
		t.Parallel()

		engine, _ := verbsEngine(t, "", task, now, registeredOneTwo...)
		loginAccounts(t, engine.home, 1)
		used := usageRecord{Windows: map[string]usageWindow{"five_hour": {UsedPercentage: 100, ResetsAt: now.Add(time.Hour).Unix()}}}
		if err := writeUsage(machineDirOf(t, engine), "1", used); err != nil {
			t.Fatalf("seed usage: %v", err)
		}

		got, err := engine.ShowAccounts()
		if err != nil {
			t.Fatalf("ShowAccounts() error: %v", err)
		}
		lines := strings.Split(got, "\n")
		want := "a fresh auto session gets A [1]: no account with a login admits the session, and it ranks first of them though " +
			"five_hour forecasts 100% with the session, over the target of 95%; total -0.05: weekly_spend 0 × 1, window_room -0.05 × 1"
		if lines[len(lines)-1] != want {
			t.Errorf("ShowAccounts() last line = %q; want %q", lines[len(lines)-1], want)
		}
	})

	refusingTests := []struct {
		name    string
		windows map[string]usageWindow
		// want is the account's line after its directory.
		want string
	}{
		{
			name:    "AFiveHourRefusalIsBlockedUntilItsResetNotAPassedBlock",
			windows: map[string]usageWindow{"five_hour": {UsedPercentage: 99.5, ResetsAt: now.Add(time.Hour).Unix()}},
			want: "admits no session: five_hour forecasts 99.5% with the session, over the target of 95%, blocked until " +
				now.Add(time.Hour).UTC().Format(time.RFC3339),
		},
		{
			name: "ASpentWeekIsBlockedUntilTheWeekResets",
			windows: map[string]usageWindow{
				"five_hour": {UsedPercentage: 10, ResetsAt: now.Add(time.Hour).Unix()},
				"seven_day": {UsedPercentage: 100, ResetsAt: now.Add(48 * time.Hour).Unix()},
			},
			want: "admits no session: seven_day is at its limit, 100% used, blocked until " + now.Add(48*time.Hour).UTC().Format(time.RFC3339),
		},
	}
	for _, tt := range refusingTests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			engine, _ := verbsEngine(t, "", task, now, registeredOneTwo...)
			usageDir := machineDirOf(t, engine)
			if err := writeUsage(usageDir, "1", usageRecord{Windows: tt.windows}); err != nil {
				t.Fatalf("seed usage: %v", err)
			}
			if err := recordBlocked(usageDir, "1", now.Add(-24*time.Hour)); err != nil {
				t.Fatalf("seed the passed block: %v", err)
			}

			got, err := engine.ShowAccounts()
			if err != nil {
				t.Fatalf("ShowAccounts() error: %v", err)
			}
			lines := strings.Split(got, "\n")
			want := "A [1] (" + numberedConfigDir(engine.home, 1) + "): " + tt.want
			if len(lines) < 3 || lines[2] != want {
				t.Errorf("ShowAccounts() =\n%s\nwant its third line %q", got, want)
			}
		})
	}

	noRowTests := []struct {
		name string
		// list is the hub's account_letters as a YAML flow sequence;
		// empty sets none.
		list string
		// want returns the report's lines for an engine whose account directories lie under home.
		want func(home string) []string
	}{
		{
			name: "AWorktreeWithNoRowAndNoSettingShowsNoRow",
			want: func(home string) []string {
				return []string{
					"worktree t (task): no row",
					"the hub's letters map to A on 1, B on 2; the registered numbers are 1, 2",
					"A [1] (" + numberedConfigDir(home, 1) + "): admits a session, blocked until none",
					"  five_hour: not read, forecast 0%",
					"  seven_day: not read, forecast 0%",
					"  login: not known when it needs a new login",
					"  active: none",
					"B [2] (" + numberedConfigDir(home, 2) + "): admits a session, blocked until none",
					"  five_hour: not read, forecast 0%",
					"  seven_day: not read, forecast 0%",
					"  login: not known when it needs a new login",
					"  active: none",
					"a fresh auto session gets no account: no registered account holds a login",
				}
			},
		},
		{
			name: "AnAccountNoListedLetterMapsToIsMarkedAsNotTheHubs", list: "[A]",
			want: func(home string) []string {
				return []string{
					"worktree t (task): no row",
					"the hub's letters map to A on 1; the registered numbers are 1, 2",
					"A [1] (" + numberedConfigDir(home, 1) + "): admits a session, blocked until none",
					"  five_hour: not read, forecast 0%",
					"  seven_day: not read, forecast 0%",
					"  login: not known when it needs a new login",
					"  active: none",
					"[2] (" + numberedConfigDir(home, 2) + "): no letter of the hub maps to it, so no session of the hub runs on it, blocked until none",
					"  five_hour: not read, forecast 0%",
					"  seven_day: not read, forecast 0%",
					"  login: not known when it needs a new login",
					"  active: none",
					"a fresh auto session gets no account: no registered account holds a login",
				}
			},
		},
	}
	for _, tt := range noRowTests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			engine, _ := verbsEngine(t, "", task, now, registeredOneTwo...)
			if tt.list != "" {
				listHubLetters(t, engine, tt.list)
			}

			got, err := engine.ShowAccounts()
			if err != nil {
				t.Fatalf("ShowAccounts() error: %v", err)
			}
			if want := strings.Join(tt.want(engine.home), "\n"); got != want {
				t.Errorf("ShowAccounts() =\n%s\nwant\n%s", got, want)
			}
		})
	}
}
