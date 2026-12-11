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
// and the pair's own beam.yaml holds them too.
// The prime's committed beam.yaml holds a worktree-wide key and an account number.
// An uncommitted edit of the board's list holds every letter the numbers need.
// No number is renamed while that edit stands, and the stamp stays absent; default becomes auto all the same.
// The prime's beam.yaml stays in the prime, unfolded.
// With the edit discarded, a second walk adds B and C to the list in a board commit.
// That commit is made before the pair and the prime commit their renames to C.
// The prime's file still waits, since its fold ran before the list took C; a third walk folds it.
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
	gitkit.CommitFile(t, h.PrimeRecords(), beamRel, "max_runs: 4\naccount: 3\n", "fixture: the prime sets a worktree-wide key and an older build's account number")
	gitkit.CommitFile(t, h.PairRecordsSibling("pair-a"), beamRel, "account: 3\ntask_account: default\n", "fixture: the pair holds an older build's account values")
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
	gitkit.Git(t, h.BoardDir(), "remote", "remove", "origin")
	uncommittedList := []byte(configengine.SparseBaseHeader + "\naccount_letters: [A, B, C]\n")
	if err := os.WriteFile(filepath.Join(h.BoardDir(), claudeRel), uncommittedList, 0o644); err != nil {
		t.Fatalf("edit the board's claude.yaml: %v", err)
	}

	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("Ensure with the board's list uncommitted: %v", err)
	}

	if _, found := stampKey(t, geom); found {
		t.Errorf("stamp written although numbers wait for the board's list to be committed")
	}
	accounts, _ := boardAccounts(t, h)
	if want := map[string]string{"only-account": "2", "with-settings": "auto"}; !maps.Equal(accounts, want) {
		t.Errorf("entry accounts with the list uncommitted = %v; want %v", accounts, want)
	}
	pairBeam := map[string]any{"account": 3, "task_account": "auto"}
	if got := yamlValues(t, readOrEmpty(t, filepath.Join(h.PairRecordsSibling("pair-a"), beamRel))); !maps.Equal(got, pairBeam) {
		t.Errorf("pair beam.yaml with the list uncommitted = %v; want %v, the number held while C is uncommitted", got, pairBeam)
	}
	if got := yamlValues(t, readOrEmpty(t, filepath.Join(h.BoardDir(), beamRel))); len(got) != 0 {
		t.Errorf("board beam.yaml with the list uncommitted = %v; want no key, the prime's file held back", got)
	}
	primeBeam := filepath.Join(h.PrimeRecords(), beamRel)
	if got, want := yamlValues(t, readOrEmpty(t, primeBeam)), map[string]any{"max_runs": 4, "account": 3}; !maps.Equal(got, want) {
		t.Errorf("prime beam.yaml with the list uncommitted = %v; want %v, held in the prime", got, want)
	}
	if got := primeFoldCommits(t, h.PrimeRecords()); got != 0 {
		t.Errorf("prime commits titled with the fold subject = %d; want 0", got)
	}
	assertClean(t, h.PrimeRecords())

	gitkit.Git(t, h.BoardDir(), "checkout", "--", claudeRel)
	var listAtPairCommit string
	beforeCommit := func(worktreePath string) {
		if filepath.Clean(worktreePath) == filepath.Clean(h.PairCodeWorktree("pair-a")) {
			listAtPairCommit = gitkit.Git(t, h.BoardDir(), "show", "HEAD:"+filepath.ToSlash(claudeRel))
		}
	}
	if err := hubreconcile.EnsureWithHooks(geom, hubreconcile.Options{}, nil, beforeCommit); err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	var claude struct {
		AccountLetters []string `yaml:"account_letters"`
	}
	if err := yaml.Unmarshal([]byte(listAtPairCommit), &claude); err != nil || !slices.Equal(claude.AccountLetters, []string{"A", "B", "C"}) {
		t.Errorf("board's committed claude.yaml when the pair commits = %q, %v; want account_letters [A B C]", listAtPairCommit, err)
	}
	accounts, runSettings := boardAccounts(t, h)
	// The first walk's carry already renamed with-settings, so its run_settings were kept through that rename.
	if want := map[string]string{"only-account": "B", "with-settings": "auto"}; !maps.Equal(accounts, want) {
		t.Errorf("entry accounts = %v; want %v", accounts, want)
	}
	if got, want := runSettings["with-settings"], map[string]any{"drift": map[string]any{"scope": "full"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("run_settings of with-settings = %v; want %v, kept beside the account rename", got, want)
	}
	pairRecords := h.PairRecordsSibling("pair-a")
	if got, want := yamlValues(t, readOrEmpty(t, filepath.Join(pairRecords, beamRel))), map[string]any{"account": "C", "task_account": "auto"}; !maps.Equal(got, want) {
		t.Errorf("%s beam.yaml = %v; want %v", pairRecords, got, want)
	}
	for _, records := range []string{h.PrimeRecords(), pairRecords} {
		assertClean(t, records)
	}
	if got, want := yamlValues(t, readOrEmpty(t, primeBeam)), map[string]any{"max_runs": 4, "account": "C"}; !maps.Equal(got, want) {
		t.Errorf("prime beam.yaml after the second walk = %v; want %v, renamed and still in the prime", got, want)
	}
	if got := primeFoldCommits(t, h.PrimeRecords()); got != 0 {
		t.Errorf("prime commits titled with the fold subject after the second walk = %d; want 0", got)
	}

	if err := hubreconcile.Ensure(geom, hubreconcile.Options{}); err != nil {
		t.Fatalf("third Ensure: %v", err)
	}
	if got, want := yamlValues(t, readOrEmpty(t, filepath.Join(h.BoardDir(), beamRel))), map[string]any{"max_runs": 4, "account": "C"}; !maps.Equal(got, want) {
		t.Errorf("board beam.yaml after the third walk = %v; want %v, the prime's renamed file folded in", got, want)
	}
	if _, err := os.Stat(primeBeam); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("prime beam.yaml after the third walk: stat error = %v; want the file folded into the board's and removed", err)
	}
	if got := primeFoldCommits(t, h.PrimeRecords()); got != 1 {
		t.Errorf("prime commits titled with the fold subject after the third walk = %d; want 1", got)
	}
	assertClean(t, h.PrimeRecords())
	// The board's background pusher commits the entry carry, which is a board write.
	// Only the config files the hub-wide commit carries are therefore checked as committed.
	if status := gitkit.Git(t, h.BoardDir(), "status", "--porcelain", "--", configengine.ConfigDir(h.BoardDir())); status != "" {
		t.Errorf("board config dir is dirty after Ensure:\n%s", status)
	}
	if got, err := os.ReadFile(machineFile); err != nil || string(got) != machine {
		t.Errorf("machine file = %q, %v; want it left as %q", got, err, machine)
	}
	assertMailed(t, h.BoardDir(), "only-account beam.account: 2 is retired; it now reads B", foldNotice(h, "beam"))
	assertSlackFlagMailedOnce(t, h.BoardDir())
	assertReinterpretationDone(t, h.BoardDir(), slack)
}
