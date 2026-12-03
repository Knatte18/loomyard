// accountpick_integration_test.go drives the Worktree-Create row's Claude account resolution over a hubforge hub:
// where the row resolves a worktree's account, and the row the real resolution writes or refuses.

package battencli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/testkit/accountkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestWire_CreateWorktreeResolvesTheNewWorktreesAccount pins where the create row resolves a worktree's account.
// A create resolves once after the add, afresh.
// A row re-entered over the complete pair resolves once keeping the row it holds.
// A failed add resolves nothing, and a refused resolution fails the create.
func TestWire_CreateWorktreeResolvesTheNewWorktreesAccount(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	type resolve struct {
		slug    string
		keepRow bool
	}
	var resolves []resolve
	var refusal error
	wireRecording := func(t *testing.T, slug string) *battenCLI {
		t.Helper()
		c := wireForHub(t, h, slug, nil)
		if c.resolveAccount == nil {
			t.Fatal("wire left resolveAccount nil; want the resolution seam filled")
		}
		c.resolveAccount = func(_ *lymcwd.Location, slug string, keepRow bool) error {
			resolves = append(resolves, resolve{slug, keepRow})
			return refusal
		}
		return c
	}

	const created = "acct-created"
	if err := wireRecording(t, created).env.CreateWorktree(context.Background(), holdNothing); err != nil {
		t.Fatalf("CreateWorktree(%s): %v", created, err)
	}
	if want := []resolve{{created, false}}; !reflect.DeepEqual(resolves, want) {
		t.Errorf("resolutions after a create = %v; want %v", resolves, want)
	}

	resolves = nil
	if err := wireRecording(t, created).env.CreateWorktree(context.Background(), holdNothing); err != nil {
		t.Fatalf("CreateWorktree(%s) over the complete pair: %v", created, err)
	}
	if want := []resolve{{created, true}}; !reflect.DeepEqual(resolves, want) {
		t.Errorf("resolutions after a row re-entered over the complete pair = %v; want %v", resolves, want)
	}

	resolves = nil
	const leftover = "acct-leftover"
	cfg, err := fabricengine.LoadConfig(fabricengine.ConfigDirs(h.Location))
	if err != nil {
		t.Fatalf("load the fabric config: %v", err)
	}
	mustRunGit(t, h.PrimeWorktree(), "branch", cfg.BranchPrefix+leftover)
	if err := wireRecording(t, leftover).env.CreateWorktree(context.Background(), holdNothing); err == nil {
		t.Fatalf("CreateWorktree(%s) = nil; want the leftover branch refused", leftover)
	}
	if len(resolves) != 0 {
		t.Errorf("resolutions after a failed add = %v; want none", resolves)
	}

	refusal = errors.New("planted refusal")
	const refused = "acct-refused"
	if err := wireRecording(t, refused).env.CreateWorktree(context.Background(), holdNothing); !errors.Is(err, refusal) {
		t.Errorf("CreateWorktree(%s) with a refused resolution = %v; want the refusal", refused, err)
	}
}

// accountRowOf reads the row the hub's account file holds for worktree, and whether it holds one.
func accountRowOf(t *testing.T, h *hubforge.Hub, worktree string) (map[string]string, bool) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(fabriclayout.ClaudeAccountsDir(h.Location.HubPath), lymdirs.ClaudeAccountsFileName))
	if err != nil {
		t.Fatalf("read the account file: %v", err)
	}
	var file struct {
		Rows map[string]map[string]string `json:"rows"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatalf("decode the account file: %v", err)
	}
	row, held := file.Rows[worktree]
	return row, held
}

// writeTestFile writes content at path, creating its directory.
func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile(%q): %v", path, err)
	}
}

// TestResolveWorktreeAccount_WritesOrRefusesTheRow pins the row the real resolution writes at worktree creation.
// The machine registers account 1 and the prime's beam.account is 1.
// An account directory with no login stops the create naming the directory.
// A worktree made with a login gets the row of value 1 on letter A and account 1,
// and a rebuild keeps it after the prime's value changes.
// A new worktree under a slug whose old row survives writes its row from the current value.
// So does one whose create stopped between the add and the resolution, once it is created again.
// An entry naming a number the machine does not register stops the create naming the way to register it.
//
// It is not parallel: the account directories are read under HOME and the registry under XDG_STATE_HOME, which it sets.
func TestResolveWorktreeAccount_WritesOrRefusesTheRow(t *testing.T) {
	tiergate.Require(t, 1)

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	keeper, ok := shuttleengines.AccountKeeper(configengine.Dirs{}, shuttleengine.Worktree{})
	if !ok {
		t.Fatal("AccountKeeper() found none")
	}
	if err := keeper.RegisterAccount(1); err != nil {
		t.Fatalf("RegisterAccount(1) = %v; want nil", err)
	}
	primeAccount := configengine.LocalFile(h.Location.AnchorPath(), "beam")
	writeTestFile(t, primeAccount, "account: 1\n")
	accountDir := filepath.Join(home, accountkit.AccountDirName)
	create := func(slug string) error {
		return wireForHub(t, h, slug, nil).env.CreateWorktree(context.Background(), holdNothing)
	}
	wantFixed := map[string]string{"value": "1", "letter": "A", "account": "1"}

	const noLogin = "acct-no-login"
	if err := create(noLogin); err == nil || !strings.Contains(err.Error(), accountDir) {
		t.Errorf("CreateWorktree(%s) with no login = %v; want a refusal naming %s", noLogin, err, accountDir)
	}

	writeTestFile(t, filepath.Join(accountDir, accountkit.CredentialsFileName), "{}")
	const fixed = "acct-fixed"
	if err := create(fixed); err != nil {
		t.Fatalf("CreateWorktree(%s) = %v; want nil", fixed, err)
	}
	if row, held := accountRowOf(t, h, fixed); !held || !reflect.DeepEqual(row, wantFixed) {
		t.Errorf("row of %s = %v, %v; want %v", fixed, row, held, wantFixed)
	}

	writeTestFile(t, primeAccount, "account: default\n")
	if err := create(fixed); err != nil {
		t.Fatalf("CreateWorktree(%s) rebuilt = %v; want nil", fixed, err)
	}
	if row, held := accountRowOf(t, h, fixed); !held || !reflect.DeepEqual(row, wantFixed) {
		t.Errorf("row of %s after a rebuild = %v, %v; want the kept %v", fixed, row, held, wantFixed)
	}

	writeTestFile(t, primeAccount, "account: 1\n")
	const reused = "acct-reused"
	accountFile := filepath.Join(fabriclayout.ClaudeAccountsDir(h.Location.HubPath), lymdirs.ClaudeAccountsFileName)
	stale := `{"rows":{"` + fixed + `":{"value":"1","account":"1"},"` + reused + `":{"value":"default","account":"default"}}}`
	writeTestFile(t, accountFile, stale)
	if err := create(reused); err != nil {
		t.Fatalf("CreateWorktree(%s) = %v; want nil", reused, err)
	}
	if row, held := accountRowOf(t, h, reused); !held || !reflect.DeepEqual(row, wantFixed) {
		t.Errorf("row of %s over a surviving row = %v, %v; want %v", reused, row, held, wantFixed)
	}

	const interrupted = "acct-interrupted"
	writeTestFile(t, accountFile, `{"rows":{"`+interrupted+`":{"value":"default","account":"default"}}}`)
	stopped := errors.New("stopped before the resolution")
	interruptedRun := wireForHub(t, h, interrupted, nil)
	interruptedRun.resolveAccount = func(*lymcwd.Location, string, bool) error { return stopped }
	if err := interruptedRun.env.CreateWorktree(context.Background(), holdNothing); !errors.Is(err, stopped) {
		t.Fatalf("CreateWorktree(%s) stopped before the resolution = %v; want the stop", interrupted, err)
	}
	if err := create(interrupted); err != nil {
		t.Fatalf("CreateWorktree(%s) created again = %v; want nil", interrupted, err)
	}
	if row, held := accountRowOf(t, h, interrupted); !held || !reflect.DeepEqual(row, wantFixed) {
		t.Errorf("row of %s created again over a surviving row = %v, %v; want %v", interrupted, row, held, wantFixed)
	}

	const unregistered = "acct-unregistered"
	writeHubBoard(t, h, `{"version":1,"entries":[{"id":0,"slug":"`+unregistered+`","title":"T","kind":"task","labels":["bug"],"account":"3"}]}`)
	if err := create(unregistered); err == nil || !strings.Contains(err.Error(), "lym claude account register 3") {
		t.Errorf("CreateWorktree(%s) naming account 3 = %v; want a refusal naming `lym claude account register 3`", unregistered, err)
	}
}
