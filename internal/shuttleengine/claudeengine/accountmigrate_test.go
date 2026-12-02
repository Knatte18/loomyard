// accountmigrate_test.go tests the migration of the machine file's retired account list into the registered accounts.

package claudeengine

import (
	"maps"
	"os"
	"reflect"
	"slices"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestClaude_MigratesTheRetiredAccounts pins what an account verb makes of a machine file holding the retired list.
// The list registers each numbered directory of positive weight with its windows and seeds its usage.
// The first of two entries naming one number wins, and a threshold outside 1 to 100 is dropped.
// The retired keys go.
// A file that registers an account stays as it is.
// So does a list naming no numbered directory, and so does a file under an engine told no account directory.
func TestClaude_MigratesTheRetiredAccounts(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		retiredList = "accounts:\n" +
			"  - {name: work, config_dir: ~/.claude-account2, weight: 1, windows: {five_hour: 80, seven_day: 0}}\n" +
			"  - {name: other, config_dir: ~/.claude-account2, weight: 1, windows: {five_hour: 50}}\n" +
			"  - {name: spare, config_dir: ~/.claude-account3, weight: 0}\n" +
			"  - {name: elsewhere, config_dir: ~/.claude-work, weight: 1}\n" +
			"account_pins:\n  hub: work\n"
		unnumberedList = "accounts:\n  - {name: elsewhere, config_dir: ~/.claude-work, weight: 1}\n"
	)
	now := time.Unix(3_000_000, 0)
	kept := usageRecord{
		Windows:      map[string]usageWindow{"five_hour": {UsedPercentage: 42, ResetsAt: now.Add(time.Hour).Unix()}},
		BlockedUntil: now.Add(30 * time.Minute).UTC(),
	}
	tests := []struct {
		name    string
		machine string
		// wantRegistered is the registered accounts once the verb has run.
		wantRegistered map[string]RegisteredAccount
		// wantKeys is the machine file's top-level keys once the verb has run, sorted.
		wantKeys []string
		// wantSeeded reports whether account 2's usage record holds what the list kept under its name.
		wantSeeded bool
		// noAccountDir builds the engine without an account directory.
		noAccountDir bool
	}{
		{
			name: "AnEngineToldNoAccountDirectoryLeavesTheFileAsItIs", machine: retiredList, noAccountDir: true,
			wantRegistered: map[string]RegisteredAccount{}, wantKeys: []string{retiredAccountPinsKey, retiredAccountsKey},
		},
		{
			name: "ANumberedDirectoryRegistersItsNumberWithItsWindowsAndUsage", machine: retiredList,
			wantRegistered: map[string]RegisteredAccount{"2": {Windows: map[string]int{"five_hour": 80}}},
			wantKeys:       []string{registeredAccountsKey},
			wantSeeded:     true,
		},
		{
			name: "AFileThatRegistersAnAccountIsLeftAsItIs", machine: retiredList + "registered_accounts:\n  1: {}\n",
			wantRegistered: map[string]RegisteredAccount{"1": {}},
			wantKeys:       []string{retiredAccountPinsKey, retiredAccountsKey, registeredAccountsKey},
		},
		{
			name: "AListNamingNoNumberedDirectoryIsLeftAsItIs", machine: unnumberedList,
			wantRegistered: map[string]RegisteredAccount{}, wantKeys: []string{retiredAccountsKey},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			worktree := shuttleengine.Worktree{Name: "t", Kind: shuttleengine.WorktreeTask}
			var engine *Claude
			accountDir := t.TempDir()
			if tt.noAccountDir {
				engine, _ = engineWithAccounts(t, tt.machine, worktree)
				engine.now = func() time.Time { return now }
			} else {
				engine, accountDir = verbsEngine(t, tt.machine, worktree, now)
			}
			if err := updateCacheRecord(usageFilePath(accountDir, "work"), func(usageRecord) (usageRecord, error) { return kept, nil }); err != nil {
				t.Fatalf("seed the usage kept under the retired name: %v", err)
			}

			if _, err := engine.ShowAccounts(); err != nil {
				t.Fatalf("ShowAccounts() error: %v", err)
			}

			cfg, err := LoadConfig(engine.dirs)
			if err != nil {
				t.Fatalf("LoadConfig() error: %v", err)
			}
			if got := cfg.RegisteredAccounts; !maps.EqualFunc(got, tt.wantRegistered, func(a, b RegisteredAccount) bool { return reflect.DeepEqual(a, b) }) {
				t.Errorf("registered accounts = %+v; want %+v", got, tt.wantRegistered)
			}
			document, err := os.ReadFile(configengine.MachineFile(engine.dirs.Board, "claude"))
			if err != nil {
				t.Fatalf("read the machine file: %v", err)
			}
			var keys map[string]any
			if err := yaml.Unmarshal(document, &keys); err != nil {
				t.Fatalf("unmarshal the machine file: %v", err)
			}
			if got := slices.Sorted(maps.Keys(keys)); !slices.Equal(got, tt.wantKeys) {
				t.Errorf("machine file keys = %v; want %v\n%s", got, tt.wantKeys, document)
			}
			seeded, err := readCacheRecord[usageRecord](usageFilePath(accountDir, "2"))
			if err != nil {
				t.Fatalf("read the usage record of account 2: %v", err)
			}
			if got := reflect.DeepEqual(seeded.Windows, kept.Windows) && seeded.BlockedUntil.Equal(kept.BlockedUntil); got != tt.wantSeeded {
				t.Errorf("account 2's usage = %+v; seeded from the retired record = %v, want %v", seeded, got, tt.wantSeeded)
			}
		})
	}
}
