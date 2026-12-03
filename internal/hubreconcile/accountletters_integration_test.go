// accountletters_integration_test.go covers the walk's rename of an older build's account values to letters.
// It runs against a real hubforge hub whose board sets an account letter list.

package hubreconcile_test

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubreconcile"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// boardAccounts returns the account field and the run_settings of each board entry, each by slug.
func boardAccounts(t *testing.T, h *hubforge.Hub) (map[string]string, map[string]map[string]any) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(h.BoardDir(), "board.json"))
	if err != nil {
		t.Fatalf("read board.json: %v", err)
	}
	var board struct {
		Entries []struct {
			Slug        string         `json:"slug"`
			Account     string         `json:"account"`
			RunSettings map[string]any `json:"run_settings"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(data, &board); err != nil {
		t.Fatalf("parse board.json %s: %v", data, err)
	}
	accounts := map[string]string{}
	runSettings := map[string]map[string]any{}
	for _, entry := range board.Entries {
		accounts[entry.Slug] = entry.Account
		runSettings[entry.Slug] = entry.RunSettings
	}
	return accounts, runSettings
}

// yamlValues returns the top-level values of the YAML document data, failing the test when it does not parse.
func yamlValues(t *testing.T, data string) map[string]any {
	t.Helper()
	var values map[string]any
	if err := yaml.Unmarshal([]byte(data), &values); err != nil {
		t.Fatalf("parse %q: %v", data, err)
	}
	return values
}

// TestEnsure_RenamesLegacyAccountValuesToListedLetters walks a hub whose committed list holds A alone.
// The board's entries hold an older build's account number and default, one entry with no run_settings,
// and the prime's and the pair's own beam.yaml hold them too.
// An uncommitted edit of the board's list holds every letter the numbers need.
// No number is renamed while that edit stands.
// A first walk cannot reach the board's remote and so skips its hub-wide write.
// A pair call on the prime follows, then a second walk whose hub-wide write runs.
// default becomes auto all the same.
// With the edit discarded, a third walk adds B and C to the list in a board commit.
// That commit is made before the prime commits its rename to C.
// The machine file is never touched.
// The board's slack.yaml holds a value the reinterpretation flags, and a notifier error leaves the walk done.
func TestEnsure_RenamesLegacyAccountValuesToListedLetters(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := newStaleHub(t)
	geom := geometryOf(h)
	claudeRel := configengine.ConfigFileRel("claude")
	beamRel := configengine.ConfigFileRel("beam")
	gitkit.CommitFile(t, h.BoardDir(), claudeRel, configengine.SparseBaseHeader+"\naccount_letters: [A]\n", "fixture: the hub lists the letter A")
	gitkit.CommitFile(t, h.BoardDir(), "board.json", `{"version":1,"entries":[`+
		`{"id":0,"slug":"only-account","title":"OA","kind":"task","account":"2"},`+
		`{"id":1,"slug":"with-settings","title":"WS","kind":"task","account":"default","run_settings":{"drift":{"scope":"full"}}}]}`,
		"fixture: entries hold an older build's account values")
	gitkit.CommitFile(t, h.PrimeRecords(), beamRel, "account: 3\ntask_account: default\n", "fixture: the prime holds an older build's account values")
	gitkit.CommitFile(t, h.PairRecordsSibling("pair-a"), beamRel, "account: default\n", "fixture: the pair holds an older build's default")
	const slack = "remind_after_min: 0\n"
	gitkit.CommitFile(t, h.BoardDir(), configengine.ConfigFileRel("slack"), slack, "fixture: slack.yaml holding a value the reinterpretation flags")
	unmarkReinterpretation(t, h.BoardDir())
	orchMail.answer(h.BoardDir(), mailAnswer{err: errors.New("creel is down")})
	machineFile := configengine.MachineFile(h.BoardDir(), "claude")
	const machine = "account_numbers:\n  C: 4\n"
	if err := os.MkdirAll(filepath.Dir(machineFile), 0o755); err != nil {
		t.Fatalf("create the machine file's dir: %v", err)
	}
	if err := os.WriteFile(machineFile, []byte(machine), 0o644); err != nil {
		t.Fatalf("write the machine file: %v", err)
	}
	gitkit.Git(t, h.BoardDir(), "remote", "set-url", "origin", filepath.Join(t.TempDir(), "missing.git"))
	uncommittedList := []byte(configengine.SparseBaseHeader + "\naccount_letters: [A, B, C]\n")
	if err := os.WriteFile(filepath.Join(h.BoardDir(), claudeRel), uncommittedList, 0o644); err != nil {
		t.Fatalf("edit the board's claude.yaml: %v", err)
	}

	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("Ensure with the board's remote unreachable: %v", err)
	}

	if _, found := stampKey(t, geom); found {
		t.Errorf("stamp written although the hub-wide write was skipped")
	}
	accounts, _ := boardAccounts(t, h)
	if want := map[string]string{"only-account": "2", "with-settings": "default"}; !maps.Equal(accounts, want) {
		t.Errorf("entry accounts after a skipped hub-wide write = %v; want %v, since a skipped hub-wide write runs no carry", accounts, want)
	}
	primeBeam := map[string]any{"account": 3, "task_account": "auto"}
	if got := yamlValues(t, readOrEmpty(t, filepath.Join(h.PrimeRecords(), beamRel))); !maps.Equal(got, primeBeam) {
		t.Errorf("prime beam.yaml after a skipped hub-wide write = %v; want %v, the number held while C is uncommitted", got, primeBeam)
	}
	assertClean(t, h.PrimeRecords())
	if err := hubreconcile.Ensure(geom, hubreconcile.Options{Pair: h.PrimeWorktree()}); err != nil {
		t.Fatalf("Ensure on the prime alone: %v", err)
	}
	if got := yamlValues(t, readOrEmpty(t, filepath.Join(h.PrimeRecords(), beamRel))); !maps.Equal(got, primeBeam) {
		t.Errorf("prime beam.yaml after a pair call = %v; want %v, the number held while C is uncommitted", got, primeBeam)
	}

	gitkit.Git(t, h.BoardDir(), "remote", "remove", "origin")
	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("Ensure with the board's list uncommitted: %v", err)
	}
	if _, found := stampKey(t, geom); found {
		t.Errorf("stamp written although numbers wait for the board's list to be committed")
	}
	accounts, _ = boardAccounts(t, h)
	if want := map[string]string{"only-account": "2", "with-settings": "auto"}; !maps.Equal(accounts, want) {
		t.Errorf("entry accounts with the list uncommitted = %v; want %v", accounts, want)
	}
	if got := yamlValues(t, readOrEmpty(t, filepath.Join(h.PrimeRecords(), beamRel))); !maps.Equal(got, primeBeam) {
		t.Errorf("prime beam.yaml with the list uncommitted = %v; want %v", got, primeBeam)
	}

	gitkit.Git(t, h.BoardDir(), "checkout", "--", claudeRel)
	var listAtPrimeCommit string
	beforeCommit := func(worktreePath string) {
		if filepath.Clean(worktreePath) == filepath.Clean(h.PrimeWorktree()) {
			listAtPrimeCommit = gitkit.Git(t, h.BoardDir(), "show", "HEAD:"+filepath.ToSlash(claudeRel))
		}
	}
	if err := hubreconcile.EnsureWithHooks(geom, hubreconcile.Options{}, nil, beforeCommit); err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	var claude struct {
		AccountLetters []string `yaml:"account_letters"`
	}
	if err := yaml.Unmarshal([]byte(listAtPrimeCommit), &claude); err != nil || !slices.Equal(claude.AccountLetters, []string{"A", "B", "C"}) {
		t.Errorf("board's committed claude.yaml when the prime commits = %q, %v; want account_letters [A B C]", listAtPrimeCommit, err)
	}
	accounts, runSettings := boardAccounts(t, h)
	// The second walk's carry already renamed with-settings, so its run_settings were kept through that rename.
	if want := map[string]string{"only-account": "B", "with-settings": "auto"}; !maps.Equal(accounts, want) {
		t.Errorf("entry accounts = %v; want %v", accounts, want)
	}
	if got, want := runSettings["with-settings"], map[string]any{"drift": map[string]any{"scope": "full"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("run_settings of with-settings = %v; want %v, kept beside the account rename", got, want)
	}
	for _, tt := range []struct {
		records string
		want    map[string]any
	}{
		{h.PrimeRecords(), map[string]any{"account": "C", "task_account": "auto"}},
		{h.PairRecordsSibling("pair-a"), map[string]any{"account": "auto"}},
	} {
		if got := yamlValues(t, readOrEmpty(t, filepath.Join(tt.records, beamRel))); !maps.Equal(got, tt.want) {
			t.Errorf("%s beam.yaml = %v; want %v", tt.records, got, tt.want)
		}
		assertClean(t, tt.records)
	}
	// The board's background pusher commits the entry carry, which is a board write.
	// Only the config files the hub-wide commit carries are therefore checked as committed.
	if status := gitkit.Git(t, h.BoardDir(), "status", "--porcelain", "--", configengine.ConfigDir(h.BoardDir())); status != "" {
		t.Errorf("board config dir is dirty after Ensure:\n%s", status)
	}
	if got, err := os.ReadFile(machineFile); err != nil || string(got) != machine {
		t.Errorf("machine file = %q, %v; want it left as %q", got, err, machine)
	}
	assertMailed(t, h.BoardDir(), "only-account beam.account: 2 is retired; it now reads B")
	assertSlackFlagMailedOnce(t, h.BoardDir())
	assertReinterpretationDone(t, h.BoardDir(), slack)
}
