// accountmigrate_test.go tests the migration of the machine file's retired account list into the machine-wide registry.

package claudeengine

import (
	"maps"
	"os"
	"path/filepath"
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
// The list adds each numbered directory of positive weight to the registry, beside the numbers already registered.
// The first of two entries naming one number changes nothing, and a number of weight 0 is not added.
// The retired keys `accounts` and `account_pins` go, and no usage is seeded.
// The retired `registered_accounts` stays and registers nothing.
// A list naming no numbered directory is left as it is.
// The verb migrates under an engine told no account directory too.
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
		linkedList     = "accounts:\n  - {name: linked, config_dir: ~/.claude-account4, weight: 1}\n"
	)
	now := time.Unix(3_000_000, 0)
	kept := usageRecord{
		Windows:      map[string]usageWindow{"five_hour": {UsedPercentage: 42, ResetsAt: now.Add(time.Hour).Unix()}},
		BlockedUntil: now.Add(30 * time.Minute).UTC(),
	}
	tests := []struct {
		name    string
		machine string
		// registered is the registry's numbers before the verb runs.
		registered []int
		// wantRegistered is the registry's numbers once the verb has run.
		wantRegistered []int
		// wantKeys is the machine file's top-level keys once the verb has run, sorted.
		wantKeys []string
		// noAccountDir builds the engine without an account directory.
		noAccountDir bool
		// linkedToDefault makes `~/.claude-account<n>` a link to the default config directory; 0 makes none.
		linkedToDefault int
	}{
		{name: "AnEngineToldNoAccountDirectoryMigratesToo", machine: retiredList, noAccountDir: true, wantRegistered: []int{2}},
		{name: "ANumberedDirectoryRegistersItsNumberAndTheRetiredKeysGo", machine: retiredList, wantRegistered: []int{2}},
		{
			name: "TheNumbersJoinThoseAlreadyRegisteredAndARetiredRegistrationStaysUnread", machine: retiredList + "registered_accounts:\n  3: {}\n",
			registered: []int{1}, wantRegistered: []int{1, 2}, wantKeys: []string{retiredRegisteredAccountsKey},
		},
		{name: "AListNamingNoNumberedDirectoryIsLeftAsItIs", machine: unnumberedList, wantKeys: []string{retiredAccountsKey}},
		{
			name: "ANumberedDirectoryLinkedToTheDefaultDirectoryRegistersNothing", machine: linkedList,
			linkedToDefault: 4, wantKeys: []string{retiredAccountsKey},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			worktree := shuttleengine.Worktree{Name: "t", Kind: shuttleengine.WorktreeTask}
			var engine *Claude
			if tt.noAccountDir {
				engine, _ = engineWithAccounts(t, tt.machine, worktree, tt.registered...)
				engine.now = func() time.Time { return now }
			} else {
				engine, _ = verbsEngine(t, tt.machine, worktree, now, tt.registered...)
			}
			usageDir := machineDirOf(t, engine)
			if tt.linkedToDefault != 0 {
				defaultDir := filepath.Join(engine.home, claudeConfigDirName)
				if err := os.MkdirAll(defaultDir, 0o755); err != nil {
					t.Fatalf("create the default config directory: %v", err)
				}
				if err := os.Symlink(defaultDir, numberedConfigDir(engine.home, tt.linkedToDefault)); err != nil {
					t.Skipf("link account %d to the default directory: %v", tt.linkedToDefault, err)
				}
			}
			if err := updateCacheRecord(usageFilePath(usageDir, "work"), func(usageRecord) (usageRecord, error) { return kept, nil }); err != nil {
				t.Fatalf("seed the usage kept under the retired name: %v", err)
			}

			if _, err := engine.ShowAccounts(); err != nil {
				t.Fatalf("ShowAccounts() error: %v", err)
			}

			registered, err := engine.registeredNumbers()
			if err != nil {
				t.Fatalf("registeredNumbers() error: %v", err)
			}
			if !slices.Equal(registered, tt.wantRegistered) {
				t.Errorf("registered numbers = %v; want %v", registered, tt.wantRegistered)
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
			seeded, err := readCacheRecord[usageRecord](usageFilePath(usageDir, "2"))
			if err != nil {
				t.Fatalf("read the usage record of account 2: %v", err)
			}
			// A registered account 2 is read once on the show, which marks its empty record as having taken the hubs' reading.
			want := usageRecord{}
			if slices.Contains(tt.wantRegistered, 2) {
				want = usageRecord{HubReadingTaken: true}
			}
			if len(seeded.Windows) == 0 {
				seeded.Windows = nil
			}
			if !reflect.DeepEqual(seeded, want) {
				t.Errorf("account 2's usage = %+v; want %+v, nothing seeded from the retired one", seeded, want)
			}
		})
	}
}
