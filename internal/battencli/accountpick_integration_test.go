// accountpick_integration_test.go drives the Worktree-Create row's Claude account check over a hubforge hub:
// where the row checks a worktree's account, and what the real check refuses or drops.
// It also drives dobby's admission of a task start, and the session it reserves.

package battencli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	"github.com/Knatte18/loomyard/internal/standalonestate"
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
// An absent account file holds no row.
func accountRowOf(t *testing.T, h *hubforge.Hub, worktree string) (map[string]any, bool) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(fabriclayout.ClaudeAccountsDir(h.Location.HubPath), lymdirs.ClaudeAccountsFileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, false
	}
	if err != nil {
		t.Fatalf("read the account file: %v", err)
	}
	var file struct {
		Rows map[string]map[string]any `json:"rows"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatalf("decode the account file: %v", err)
	}
	row, held := file.Rows[worktree]
	return row, held
}

// TestAdmitTaskStart_ReservesTheFirstSessionsKindAndModel pins what dobby's admission of a task start reserves.
// The reservation is a session of the first writer's row, on the model its model-spec resolves to.
// The model-spec and its aliases are read under the task's own run settings, with none of the prime's local files.
// It reserves no kind or model where the first session is not that writer's, runs on no account or cannot be read.
//
// It is not parallel, since it sets HOME and XDG_STATE_HOME.
// The account directories are read under the first, and the registry and ledger under the second.
func TestAdmitTaskStart_ReservesTheFirstSessionsKindAndModel(t *testing.T) {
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
	writeTestFile(t, configengine.LocalFile(h.Location.AnchorPath(), "beam"), "account: 1\n")
	// The prime's own local file, which no task worktree reads.
	writeTestFile(t, configengine.LocalFile(h.Location.AnchorPath(), "darn"), "writer: haiku\n")
	writeTestFile(t, filepath.Join(home, accountkit.AccountDirName, accountkit.CredentialsFileName), "{}")
	stateDir, err := standalonestate.UserStateDir()
	if err != nil {
		t.Fatalf("UserStateDir() error: %v", err)
	}
	ledgerPath := filepath.Join(stateDir, lymdirs.ClaudeRegistryDirName, lymdirs.ClaudeLedgerFileName)

	tests := []struct {
		slug   string
		fields string
		kind   string
		model  string
	}{
		{"acct-darn", `"recipe":"darn"`, "Darn-Write", "opus"},
		{"acct-settings", `"recipe":"darn","run_settings":{"darn":{"writer":"sonnet"}}`, "Darn-Write", "sonnet"},
		{"acct-alias", `"recipe":"darn","run_settings":{"models":{"opus":{"engine":"claude","model":"fable"}}}`, "Darn-Write", "fable"},
		{"acct-no-writer", `"recipe":"darn","run_settings":{"darn":{"writer":""}}`, "", ""},
		{"acct-codex", `"recipe":"darn","run_settings":{"darn":{"writer":"sol"}}`, "", ""},
		{"acct-llm-driver", `"recipe":"darn","run_settings":{"shed":{"driver_kind":"llm"}}`, "", ""},
		{"acct-unreadable", `"recipe":"darn","run_settings":{"nonesuch":{"key":1}}`, "", ""},
		{"acct-no-record", `"recipe":"tapestry","discussed":true`, "Discussion-Write", "opus"},
		{"acct-dependent", `"recipe":"jacquard","depends_on":["acct-darn"]`, "", ""},
	}
	entries := make([]string, len(tests))
	for i, tt := range tests {
		entries[i] = fmt.Sprintf(`{"id":%d,"slug":%q,"title":"T","kind":"task","labels":["bug"],%s}`, i, tt.slug, tt.fields)
	}
	writeHubBoard(t, h, `{"version":1,"entries":[`+strings.Join(entries, ",")+`]}`)

	// The subtests are not parallel, since they share one machine's session ledger.
	for _, tt := range tests {
		t.Run(tt.slug, func(t *testing.T) {
			// An account with no measured rate holds only a few reservations, so each start gets an empty ledger.
			if err := os.Remove(ledgerPath); err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("remove the session ledger: %v", err)
			}
			admission, err := AdmitTaskStart(h.Location, tt.slug)
			if err != nil {
				t.Fatalf("AdmitTaskStart(%s) error: %v", tt.slug, err)
			}
			if !admission.Admitted {
				t.Fatalf("AdmitTaskStart(%s) = %+v; want admitted", tt.slug, admission)
			}
			data, err := os.ReadFile(ledgerPath)
			if err != nil {
				t.Fatalf("read the session ledger: %v", err)
			}
			type reservation struct {
				Kind     string `json:"kind"`
				Model    string `json:"model"`
				Worktree string `json:"worktree"`
			}
			var ledger struct {
				Reservations map[string]reservation `json:"reservations"`
			}
			if err := json.Unmarshal(data, &ledger); err != nil {
				t.Fatalf("decode the session ledger: %v", err)
			}
			var held []reservation
			for _, r := range ledger.Reservations {
				held = append(held, r)
			}
			if want := []reservation{{tt.kind, tt.model, tt.slug}}; !reflect.DeepEqual(held, want) {
				t.Errorf("ledger reservations after %s = %+v; want %+v", tt.slug, held, want)
			}
		})
	}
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

// TestCheckWorktreeAccount_RefusesEarlyAndPicksNothing pins the real account check at worktree creation.
// The machine registers account 1 and the prime's beam.account is 1.
// An account directory with no login stops the create naming the directory.
// A worktree made with a login gets no row, since each session picks its account at its own launch.
// A new worktree under a slug whose old row survives drops that row.
// An entry naming a number the machine does not register stops the create naming the way to register it.
//
// It is not parallel: the account directories are read under HOME and the registry under XDG_STATE_HOME, which it sets.
func TestCheckWorktreeAccount_RefusesEarlyAndPicksNothing(t *testing.T) {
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

	const noLogin = "acct-no-login"
	if err := create(noLogin); err == nil || !strings.Contains(err.Error(), accountDir) {
		t.Errorf("CreateWorktree(%s) with no login = %v; want a refusal naming %s", noLogin, err, accountDir)
	}

	writeTestFile(t, filepath.Join(accountDir, accountkit.CredentialsFileName), "{}")
	const fixed = "acct-fixed"
	if err := create(fixed); err != nil {
		t.Fatalf("CreateWorktree(%s) = %v; want nil", fixed, err)
	}
	if row, held := accountRowOf(t, h, fixed); held {
		t.Errorf("row of %s = %v; want none, since a creation picks nothing", fixed, row)
	}

	const reused = "acct-reused"
	accountFile := filepath.Join(fabriclayout.ClaudeAccountsDir(h.Location.HubPath), lymdirs.ClaudeAccountsFileName)
	writeTestFile(t, accountFile, `{"rows":{"`+reused+`":{"value":"A","letter":"A","account":"1","pinned":true}}}`)
	if err := create(reused); err != nil {
		t.Fatalf("CreateWorktree(%s) = %v; want nil", reused, err)
	}
	if row, held := accountRowOf(t, h, reused); held {
		t.Errorf("row of %s over a surviving row = %v; want it dropped", reused, row)
	}

	const unregistered = "acct-unregistered"
	writeHubBoard(t, h, `{"version":1,"entries":[{"id":0,"slug":"`+unregistered+`","title":"T","kind":"task","labels":["bug"],"account":"3"}]}`)
	if err := create(unregistered); err == nil || !strings.Contains(err.Error(), "lym claude account register 3") {
		t.Errorf("CreateWorktree(%s) naming account 3 = %v; want a refusal naming `lym claude account register 3`", unregistered, err)
	}
}
