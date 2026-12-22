// resume_test.go covers checkResumable, sessionHolder and CarryTranscript.
// It uses a temp project directory, a fixture session registry and a fake liveness probe.
// The carry runs on fake config directories under a temp hub.
// A malformed id, a missing or unstattable transcript and a live holder refuse.
// A live holder whose start time cannot be compared refuses as unproven.
// A dead, non-matching or pid-reused holder proceeds;
// an absent registry directory proceeds silently;
// an unreadable registry or an undecodable entry proceeds with a warning.

package claudeengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const resumeTestID = "01234567-89ab-4cde-8f01-23456789abcd"

// resumeFixture builds a project dir holding the transcript (when withTranscript) and a registry dir.
func resumeFixture(t *testing.T, withTranscript bool) (projectDir, registryDir string) {
	t.Helper()
	root := t.TempDir()
	projectDir = filepath.Join(root, "project")
	registryDir = filepath.Join(root, "sessions")
	if err := os.MkdirAll(projectDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(registryDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if withTranscript {
		if err := os.WriteFile(filepath.Join(projectDir, resumeTestID+".jsonl"), []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return projectDir, registryDir
}

func writeRegistryEntry(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCheckResumable(t *testing.T) {
	tiergate.Require(t, 0)
	aliveAll := func(int) bool { return true }
	aliveNone := func(int) bool { return false }

	tests := []struct {
		name       string
		id         string
		transcript bool
		setup      func(t *testing.T, registryDir string) string // returns the registry dir to use
		// secondEntry, when set, is the one file of a second registry directory read after the first.
		secondEntry string
		alive       func(int) bool
		start       func(int) (string, bool) // nil reads "100" for every pid
		wantErr     string
		wantWarning bool
		// wantNoTranscript expects the refusal to wrap shuttleengine.ErrNoTranscript.
		wantNoTranscript bool
		// wantHolder is the pid a *shuttleengine.SessionHeldError refusal names, zero for any other outcome.
		wantHolder int
	}{
		{
			name:       "malformed id refuses before any file is read",
			id:         "not-a-uuid",
			transcript: true,
			alive:      aliveAll,
			wantErr:    "/status",
		},
		{
			name:             "missing transcript refuses",
			id:               resumeTestID,
			transcript:       false,
			alive:            aliveAll,
			wantErr:          "only a session run from this directory",
			wantNoTranscript: true,
		},
		{
			name:       "live matching pid refuses",
			id:         resumeTestID,
			transcript: true,
			setup: func(t *testing.T, dir string) string {
				writeRegistryEntry(t, dir, "a.json", fmt.Sprintf(`{"pid":4242,"sessionId":%q,"procStart":"100"}`, resumeTestID))
				return dir
			},
			alive:      aliveAll,
			wantErr:    "live process 4242",
			wantHolder: 4242,
		},
		{
			name:        "live entry in the second registry refuses",
			id:          resumeTestID,
			transcript:  true,
			secondEntry: `{"pid":4242,"sessionId":%q,"procStart":"100"}`,
			alive:       aliveAll,
			wantErr:     "live process 4242",
			wantHolder:  4242,
		},
		{
			name:       "live pid with a mismatching start time is reused and proceeds",
			id:         resumeTestID,
			transcript: true,
			setup: func(t *testing.T, dir string) string {
				writeRegistryEntry(t, dir, "a.json", fmt.Sprintf(`{"pid":4242,"sessionId":%q,"procStart":"99"}`, resumeTestID))
				return dir
			},
			alive: aliveAll,
		},
		{
			name:       "live pid with an unreadable start time refuses as unproven",
			id:         resumeTestID,
			transcript: true,
			setup: func(t *testing.T, dir string) string {
				writeRegistryEntry(t, dir, "a.json", fmt.Sprintf(`{"pid":4242,"sessionId":%q,"procStart":"99"}`, resumeTestID))
				return dir
			},
			alive:      aliveAll,
			start:      func(int) (string, bool) { return "", false },
			wantErr:    "could not be proven reused",
			wantHolder: 4242,
		},
		{
			name:       "live pid with no procStart refuses as unproven",
			id:         resumeTestID,
			transcript: true,
			setup: func(t *testing.T, dir string) string {
				writeRegistryEntry(t, dir, "a.json", fmt.Sprintf(`{"pid":4242,"sessionId":%q}`, resumeTestID))
				return dir
			},
			alive:      aliveAll,
			wantErr:    "and the pid could not be proven reused",
			wantHolder: 4242,
		},
		{
			name:       "dead matching pid proceeds silently",
			id:         resumeTestID,
			transcript: true,
			setup: func(t *testing.T, dir string) string {
				writeRegistryEntry(t, dir, "a.json", fmt.Sprintf(`{"pid":4242,"sessionId":%q}`, resumeTestID))
				return dir
			},
			alive: aliveNone,
		},
		{
			name:       "non-matching live entry proceeds",
			id:         resumeTestID,
			transcript: true,
			setup: func(t *testing.T, dir string) string {
				writeRegistryEntry(t, dir, "a.json", `{"pid":4242,"sessionId":"ffffffff-ffff-4fff-8fff-ffffffffffff"}`)
				return dir
			},
			alive: aliveAll,
		},
		{
			name:       "absent registry directory proceeds silently",
			id:         resumeTestID,
			transcript: true,
			setup: func(t *testing.T, dir string) string {
				return filepath.Join(dir, "missing")
			},
			alive: aliveAll,
		},
		{
			name:       "unreadable registry proceeds with a warning",
			id:         resumeTestID,
			transcript: true,
			setup: func(t *testing.T, dir string) string {
				writeRegistryEntry(t, dir, "notadir", "x")
				return filepath.Join(dir, "notadir")
			},
			alive:       aliveAll,
			wantWarning: true,
		},
		{
			name:       "undecodable entry proceeds with a warning",
			id:         resumeTestID,
			transcript: true,
			setup: func(t *testing.T, dir string) string {
				writeRegistryEntry(t, dir, "bad.json", "{not json")
				return dir
			},
			alive:       aliveAll,
			wantWarning: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			projectDir, registryDir := resumeFixture(t, tt.transcript)
			if tt.setup != nil {
				registryDir = tt.setup(t, registryDir)
			}
			start := tt.start
			if start == nil {
				start = func(int) (string, bool) { return "100", true }
			}
			registryDirs := []string{registryDir}
			if tt.secondEntry != "" {
				_, second := resumeFixture(t, false)
				writeRegistryEntry(t, second, "c.json", fmt.Sprintf(tt.secondEntry, resumeTestID))
				registryDirs = append(registryDirs, second)
			}
			warning, err := checkResumable(tt.id, projectDir, registryDirs, tt.alive, start)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, tt.wantErr)
				}
				if got := errors.Is(err, shuttleengine.ErrNoTranscript); got != tt.wantNoTranscript {
					t.Errorf("errors.Is(err, ErrNoTranscript) = %v; want %v", got, tt.wantNoTranscript)
				}
				holder := 0
				var held *shuttleengine.SessionHeldError
				if errors.As(err, &held) {
					holder = held.PID
				}
				if holder != tt.wantHolder {
					t.Errorf("SessionHeldError pid = %d; want %d", holder, tt.wantHolder)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if (warning != "") != tt.wantWarning {
				t.Fatalf("warning = %q, wantWarning %v", warning, tt.wantWarning)
			}
		})
	}
}

// TestClaude_CarryTranscript pins which copy of a session's transcript the resolved account's directory ends up holding.
// The account 2 is the one every row resolves to, and a carry never writes the account file.
// Each copy's content names the account it was written under.
func TestClaude_CarryTranscript(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	base := time.Unix(2_000_000, 0)
	tests := []struct {
		name string
		// prime tells the engine the prime worktree, told beam.account 2 and holding the row of account 1.
		// Otherwise the engine is told a task worktree whose row `set` wrote for account 2.
		prime bool
		// copies maps an account number to the write time of its copy of the transcript.
		copies map[int]time.Time
		// wantCopied is what CarryTranscript reports.
		wantCopied bool
		// wantContent is the account whose copy account 2's project holds afterwards; 0 means it holds none.
		wantContent int
	}{
		{name: "ATranscriptOnlyUnderAnotherDirectoryIsCopiedIntoAProjectThatDoesNotExist", copies: map[int]time.Time{1: base}, wantCopied: true, wantContent: 1},
		{name: "ANewerCopyReplacesTheResolvedDirectorysOlderOne", copies: map[int]time.Time{1: base.Add(time.Minute), 2: base}, wantCopied: true, wantContent: 1},
		{name: "TheResolvedDirectorysNewestCopyIsLeftAlone", copies: map[int]time.Time{1: base, 2: base.Add(time.Minute)}, wantContent: 2},
		{name: "ATranscriptNowhereIsNotCopiedAndTheCheckRefuses"},
		{name: "APrimeWhoseSettingMovedToAnotherAccountIsCarriedIntoTheAccountItsLaunchSettlesTo", prime: true, copies: map[int]time.Time{1: base}, wantCopied: true, wantContent: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			accountDir := t.TempDir()
			workdir := filepath.Join(t.TempDir(), "work")
			worktree := shuttleengine.Worktree{Name: "t", Kind: shuttleengine.WorktreeTask, AccountDir: accountDir}
			if tt.prime {
				worktree = shuttleengine.Worktree{Name: "p", Kind: shuttleengine.WorktreePrime, AccountDir: accountDir, Account: toldAccountSetting("B")}
			}
			engine, _ := engineWithAccounts(t, "", worktree, registeredOneTwo...)
			loginAccounts(t, engine.home, 1, 2)
			if tt.prime {
				seedRows(t, accountDir, map[string]accountRow{worktree.Name: {Value: "A", Letter: "A", Account: "1"}})
			} else if err := engine.SetAccount("B"); err != nil {
				t.Fatalf("SetAccount(B) error: %v", err)
			}
			accountBefore, err := os.ReadFile(accountFilePath(accountDir))
			if err != nil {
				t.Fatalf("read the seeded account file: %v", err)
			}
			transcriptOf := func(number int) string {
				return filepath.Join(projectDirUnder(filepath.Join(numberedConfigDir(engine.home, number), projectsDirName), workdir), resumeTestID+".jsonl")
			}
			forkOf := func(number int) string {
				return filepath.Join(projectDirUnder(filepath.Join(numberedConfigDir(engine.home, number), projectsDirName), workdir), resumeTestID, subagentsDirName, "agent-1.jsonl")
			}
			contentOf := func(number int) string { return fmt.Sprintf("from %d", number) }
			for number, writtenAt := range tt.copies {
				for _, path := range []string{transcriptOf(number), forkOf(number)} {
					writeClaudeLayer(t, path, contentOf(number))
					if err := os.Chtimes(path, writtenAt, writtenAt); err != nil {
						t.Fatal(err)
					}
				}
			}

			copied, err := engine.CarryTranscript(resumeTestID, workdir, "")
			if err != nil {
				t.Fatalf("CarryTranscript() error: %v", err)
			}
			if copied != tt.wantCopied {
				t.Errorf("CarryTranscript() = %v; want %v", copied, tt.wantCopied)
			}

			_, checkErr := engine.CheckResume(resumeTestID, workdir, "")
			if accountAfter, err := os.ReadFile(accountFilePath(accountDir)); err != nil || string(accountAfter) != string(accountBefore) {
				t.Errorf("account file after the carry and the check = %q, %v; want %q unchanged", accountAfter, err, accountBefore)
			}
			if tt.wantContent == 0 {
				if !errors.Is(checkErr, shuttleengine.ErrNoTranscript) {
					t.Errorf("CheckResume() error = %v; want ErrNoTranscript", checkErr)
				}
				return
			}
			if checkErr != nil {
				t.Errorf("CheckResume() error = %v; want the carried transcript found", checkErr)
			}
			want := contentOf(tt.wantContent)
			for _, path := range []string{transcriptOf(2), forkOf(2)} {
				if got, err := os.ReadFile(path); err != nil || string(got) != want {
					t.Errorf("%s = %q, err %v; want %q", path, got, err, want)
				}
			}
			for number := range tt.copies {
				if got, err := os.ReadFile(transcriptOf(number)); number != 2 && (err != nil || string(got) != contentOf(number)) {
					t.Errorf("source %s = %q, err %v; want it left in place", transcriptOf(number), got, err)
				}
			}
		})
	}
}

// TestClaude_ResumeFollowsTheRunDirRecord pins which account a resume of a run's session runs under.
// A record naming a registered number decides.
// A fresh pick would take account 1, which account 2's use ranks last.
// A record naming `default` or a number the registry lacks resolves afresh.
// It is rewritten and carries the transcript there.
// A transcript an older build's tented session wrote is carried off that session's own config directory.
func TestClaude_ResumeFollowsTheRunDirRecord(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// record is the account.json the run directory holds.
		record launchedAccount
		// copyOn is the account whose directory holds the session's transcript.
		copyOn int
		// wantAccount is the account the run directory's record names afterwards, and the one the transcript is carried to.
		wantAccount string
		// tented puts the transcript in the config directory an older build ran copyOn's tented sessions on.
		tented bool
	}{
		{name: "ARecordNamingARegisteredNumberStaysOnItThoughThePickWouldTakeAnother", record: launchedAccount{Account: "2"}, copyOn: 1, wantAccount: "2"},
		{name: "ARecordNamingDefaultResolvesAfreshAndIsRewritten", record: launchedAccount{Account: "default"}, copyOn: 2, wantAccount: "1"},
		{name: "ARecordNamingAnUnregisteredNumberResolvesAfreshAndIsRewritten", record: launchedAccount{Account: "3"}, copyOn: 2, wantAccount: "1"},
		{name: "AnOlderTentedSessionIsCarriedIntoItsAccountsOwnDirectory", record: launchedAccount{Account: "2"}, copyOn: 2, wantAccount: "2", tented: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			worktree := shuttleengine.Worktree{Name: "t", Kind: shuttleengine.WorktreeTask}
			engine, _ := verbsEngine(t, "", worktree, forecastNow, registeredOneTwo...)
			loginAccounts(t, engine.home, 1, 2)
			seedUsage(t, engine, map[string]usageRecord{"2": windowsRecord(forecastNow.Add(4*time.Hour), map[string]float64{fiveHourWindow: 95})})
			runDir, workdir := t.TempDir(), filepath.Join(t.TempDir(), "work")
			if err := writeLaunchedAccount(runDir, tt.record); err != nil {
				t.Fatalf("write the run's account record: %v", err)
			}
			copyDir := numberedConfigDir(engine.home, tt.copyOn)
			if tt.tented {
				stateDir, err := engine.userStateDir()
				if err != nil {
					t.Fatalf("userStateDir() error: %v", err)
				}
				copyDir = filepath.Join(stateDir, "claude-tent", fmt.Sprint(tt.copyOn))
			}
			writeClaudeLayer(t, filepath.Join(projectDirUnder(filepath.Join(copyDir, projectsDirName), workdir), resumeTestID+".jsonl"), "{}\n")

			copied, err := engine.CarryTranscript(resumeTestID, workdir, runDir)
			if err != nil {
				t.Fatalf("CarryTranscript() error: %v", err)
			}
			if wantCopied := tt.tented || fmt.Sprint(tt.copyOn) != tt.wantAccount; copied != wantCopied {
				t.Errorf("CarryTranscript() = %v; want %v", copied, wantCopied)
			}
			if got, found, err := readLaunchedAccount(runDir); err != nil || !found || got.Account != tt.wantAccount {
				t.Errorf("run record = %+v, found %v, err %v; want account %s", got, found, err, tt.wantAccount)
			}
			if _, err := engine.CheckResume(resumeTestID, workdir, runDir); err != nil {
				t.Errorf("CheckResume() error = %v; want the carried transcript found", err)
			}
		})
	}
}

// TestClaude_ResumeWithNoRunDirLaunchesWhereItsTranscriptWasCarried pins a resume that names no run directory.
// It launches on the account its transcript was carried to, though a pick for the launch's kind would take another.
func TestClaude_ResumeWithNoRunDirLaunchesWhereItsTranscriptWasCarried(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	worktree := shuttleengine.Worktree{Name: "t", Kind: shuttleengine.WorktreeTask}
	engine, _ := verbsEngine(t, "", worktree, forecastNow, registeredOneTwo...)
	loginAccounts(t, engine.home, 1, 2)
	reset := forecastNow.Add(time.Hour)
	five := func(percentage float64) map[string]float64 { return map[string]float64{fiveHourWindow: percentage} }
	seedUsage(t, engine, map[string]usageRecord{"1": windowsRecord(reset, five(20)), "2": windowsRecord(reset, five(42))})
	// Account 1 measured the launch's kind at 30 points an hour and all its sessions at 15.
	// At 20% used it therefore outranks account 2 at 42% for a session of no known kind, and not for the launch's.
	samples := []usageSample{
		sampleAt(40*time.Minute, reset, five(10), buildOpus),
		sampleAt(20*time.Minute, reset, five(20), buildOpus),
		sampleAt(0, reset, five(20), activeLaunch{Kind: "orch", Model: "opus"}),
	}
	if err := updateCacheRecord(samplePath(machineDirOf(t, engine), "1"), func(sampleLog) (sampleLog, error) { return sampleLog{Samples: samples}, nil }); err != nil {
		t.Fatalf("seed the sample log of account 1: %v", err)
	}
	workdir := filepath.Join(t.TempDir(), "work")
	writeClaudeLayer(t, filepath.Join(projectDirUnder(filepath.Join(numberedConfigDir(engine.home, 2), projectsDirName), workdir), resumeTestID+".jsonl"), "{}\n")

	if copied, err := engine.CarryTranscript(resumeTestID, workdir, ""); err != nil || !copied {
		t.Fatalf("CarryTranscript() = %v, %v; want the transcript copied off account 2", copied, err)
	}
	if _, err := engine.CheckResume(resumeTestID, workdir, ""); err != nil {
		t.Fatalf("CheckResume() error = %v; want the carried transcript found", err)
	}
	runDir := t.TempDir()
	spec := shuttleengine.Spec{Prompt: "carry on", PromptEngine: engineName, Role: "build", ModelChoice: shuttleengine.ModelChoice{Model: "opus"}, ResumeSessionID: resumeTestID}
	if _, err := engine.Prepare(runDir, spec, shuttleengine.Config{}); err != nil {
		t.Fatalf("Prepare() error: %v", err)
	}
	if got, found, err := readLaunchedAccount(runDir); err != nil || !found || got.Account != "1" {
		t.Errorf("run record = %+v, found %v, err %v; want account 1, the one the transcript was carried to", got, found, err)
	}
}

func TestSessionHolder(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// entry is the one registry file's content; empty leaves the registry empty.
		entry string
		// laterEntry, when set, is a second registry file read after entry.
		laterEntry string
		// secondEntry, when set, is the one file of a second registry directory.
		secondEntry string
		// secondMissing adds a second registry directory that does not exist.
		secondMissing bool
		// missingRegistry points the read at a registry directory that does not exist.
		missingRegistry bool
		// unreadableRegistry points the read at a registry path that is a regular file, so it cannot be read as a directory.
		unreadableRegistry bool
		alive              bool
		startReadable      bool
		wantPID            int
		wantFound          bool
		wantErr            bool
	}{
		{name: "LiveEntryWithAMatchingStartTimeNamesItsPID", entry: `{"pid":4242,"sessionId":%q,"procStart":"100"}`, alive: true, startReadable: true, wantPID: 4242, wantFound: true},
		{name: "LiveEntryWithAnUnreadableStartTimeStillNamesItsPID", entry: `{"pid":4242,"sessionId":%q,"procStart":"100"}`, alive: true, wantPID: 4242, wantFound: true},
		{name: "ReusedPIDHoldsNothing", entry: `{"pid":4242,"sessionId":%q,"procStart":"99"}`, alive: true, startReadable: true},
		{name: "DeadPIDHoldsNothing", entry: `{"pid":4242,"sessionId":%q,"procStart":"100"}`, startReadable: true},
		{name: "AnotherSessionsEntryHoldsNothing", entry: `{"pid":4242,"sessionId":"ffffffff-ffff-4fff-8fff-ffffffffffff%.0s"}`, alive: true, startReadable: true},
		{name: "MissingRegistryHoldsNothing", missingRegistry: true},
		{name: "UnreadableRegistryIsAnError", unreadableRegistry: true, wantErr: true},
		{name: "UndecodableEntryIsAnError", entry: "{not json", alive: true, startReadable: true, wantErr: true},
		{name: "LiveHolderBehindAnUndecodableEntryIsStillFound", entry: "{not json", laterEntry: `{"pid":4242,"sessionId":%q,"procStart":"100"}`, alive: true, startReadable: true, wantPID: 4242, wantFound: true},
		{name: "LiveEntryInASecondRegistryHolds", secondEntry: `{"pid":4242,"sessionId":%q,"procStart":"100"}`, alive: true, startReadable: true, wantPID: 4242, wantFound: true},
		{name: "LiveHolderBesideAMissingSecondRegistryIsFound", entry: `{"pid":4242,"sessionId":%q,"procStart":"100"}`, secondMissing: true, alive: true, startReadable: true, wantPID: 4242, wantFound: true},
		{name: "DeadHolderBesideAMissingSecondRegistryHoldsNothing", entry: `{"pid":4242,"sessionId":%q,"procStart":"100"}`, secondMissing: true, startReadable: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, registryDir := resumeFixture(t, false)
			if tt.entry != "" {
				writeRegistryEntry(t, registryDir, "a.json", fmt.Sprintf(tt.entry, resumeTestID))
			}
			if tt.laterEntry != "" {
				writeRegistryEntry(t, registryDir, "b.json", fmt.Sprintf(tt.laterEntry, resumeTestID))
			}
			if tt.missingRegistry {
				registryDir = filepath.Join(registryDir, "missing")
			}
			if tt.unreadableRegistry {
				writeRegistryEntry(t, registryDir, "notadir", "x")
				registryDir = filepath.Join(registryDir, "notadir")
			}
			registryDirs := []string{registryDir}
			if tt.secondEntry != "" {
				_, second := resumeFixture(t, false)
				writeRegistryEntry(t, second, "c.json", fmt.Sprintf(tt.secondEntry, resumeTestID))
				registryDirs = append(registryDirs, second)
			}
			if tt.secondMissing {
				registryDirs = append(registryDirs, filepath.Join(registryDir, "second-missing"))
			}
			alive := func(int) bool { return tt.alive }
			start := func(int) (string, bool) { return "100", tt.startReadable }

			pid, found, err := sessionHolder(resumeTestID, registryDirs, alive, start)

			if (err != nil) != tt.wantErr {
				t.Fatalf("sessionHolder() error = %v; want error %v", err, tt.wantErr)
			}
			if pid != tt.wantPID || found != tt.wantFound {
				t.Errorf("sessionHolder() = %d, %v; want %d, %v", pid, found, tt.wantPID, tt.wantFound)
			}
		})
	}
}
