// accountletters_test.go tests how an account setting value resolves to a hub letter and an account number.
// It covers the legacy forms, the hub's list of letters and this machine's map of letters to numbers.

package claudeengine

import (
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// lettersEngine returns an engine told no worktree over a temp hub whose registry holds numbers, all logged in.
// machine is the hub's machine-layer claude.yaml, and list the hub's account_letters as a YAML flow sequence;
// empty makes the hub set none.
func lettersEngine(t *testing.T, machine, list string, numbers ...int) *Claude {
	t.Helper()
	engine, board := engineWithAccounts(t, machine, shuttleengine.Worktree{}, numbers...)
	loginAccounts(t, engine.home, numbers...)
	if list != "" {
		writeClaudeLayer(t, configengine.ConfigFile(board, "claude"), strings.Replace(ConfigTemplate(), "account_letters: []", "account_letters: "+list, 1))
	}
	return engine
}

// TestClaude_ResolveAccount_ReadsEveryFormOfTheSetting pins what an account setting value resolves to.
// auto and the legacy default pick over the registered accounts, and a legacy number reads as its letter.
// The hub's list refuses a letter it lacks and a number above 26, and the machine's map moves a letter to a number.
// Without a list the hub's letters are those whose number the machine registers.
func TestClaude_ResolveAccount_ReadsEveryFormOfTheSetting(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// list is the hub's account_letters as a YAML flow sequence; empty sets none.
		list string
		// machine is the machine-layer claude.yaml.
		machine string
		value   string
		// wantPick is the letter and number the value resolves to; unused for a refusal.
		wantPick shuttleengine.AccountPick
		// wantErr lists the texts the refusal holds; empty means the value resolves.
		wantErr []string
		// wantShown lists lines the account report holds.
		wantShown []string
		// registered is the registry's numbers; nil means registeredOneTwo.
		registered []int
		// wantLetters and wantListed are the hub's letters and whether its list sets them, checked when wantLetters is set.
		wantLetters []string
		wantListed  bool
	}{
		{
			name: "AutoTakesTheFirstLoggedInAccountWhenNoneHasUsage", value: "auto", wantPick: shuttleengine.AccountPick{Letter: "A", Number: 1},
			wantLetters: []string{"A", "B"},
		},
		{
			name: "WithNoListAnUnregisteredNumbersLetterIsLeftOutOfTheHubsLetters", value: "auto", registered: registeredOne, wantPick: shuttleengine.AccountPick{Letter: "A", Number: 1},
			wantLetters: []string{"A"},
		},
		{
			name: "AListIsTheHubsLettersInOrderWhateverIsRegistered", list: "[C, A]", value: "auto", wantPick: shuttleengine.AccountPick{Letter: "A", Number: 1},
			wantLetters: []string{"A", "C"}, wantListed: true,
		},
		{name: "TheLegacyDefaultReadsAsAuto", value: "default", wantPick: shuttleengine.AccountPick{Letter: "A", Number: 1}},
		{name: "AutoTakesItsCandidatesFromTheHubsList", list: "[B]", value: "auto", wantPick: shuttleengine.AccountPick{Letter: "B", Number: 2}},
		{name: "ALetterWithNoMapEntryTakesItsPosition", value: "B", wantPick: shuttleengine.AccountPick{Letter: "B", Number: 2}},
		{name: "ALetterTakesItsMapEntry", machine: "account_numbers:\n  C: 2\n", value: "C", wantPick: shuttleengine.AccountPick{Letter: "C", Number: 2}},
		{
			name: "TwoLettersOnOneNumberBothResolveToIt", machine: "account_numbers:\n  A: 2\n", value: "A", wantPick: shuttleengine.AccountPick{Letter: "A", Number: 2},
			wantShown: []string{"account1, no hub letter (", "account2, letters A, B ("},
		},
		{name: "TheSecondOfTwoLettersOnOneNumberResolvesToIt", machine: "account_numbers:\n  A: 2\n", value: "B", wantPick: shuttleengine.AccountPick{Letter: "B", Number: 2}},
		{name: "ALegacyNumberReadsAsItsLetterEvenWhenTheListLacksIt", list: "[A]", value: "2", wantPick: shuttleengine.AccountPick{Letter: "B", Number: 2}},
		{name: "ALetterTheListHoldsResolves", list: "[A]", value: "A", wantPick: shuttleengine.AccountPick{Letter: "A", Number: 1}},
		{name: "ALetterWrittenAsALetterThatTheListLacksIsRefused", list: "[A]", value: "B", wantErr: []string{"claude.account_letters", "not in"}},
		{name: "ANumberAbove26IsRefusedNamingTheLetterList", value: "27", wantErr: []string{"claude.account_letters"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			registered := tt.registered
			if registered == nil {
				registered = registeredOneTwo
			}
			engine := lettersEngine(t, tt.machine, tt.list, registered...)

			got, err := engine.ResolveAccount(tt.value)
			if len(tt.wantErr) > 0 {
				if err == nil {
					t.Fatalf("ResolveAccount(%q) = %+v, nil; want a refusal holding %q", tt.value, got, tt.wantErr)
				}
				for _, want := range tt.wantErr {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("ResolveAccount(%q) error = %v; want it to hold %q", tt.value, err, want)
					}
				}
				return
			}
			if err != nil || got != tt.wantPick {
				t.Errorf("ResolveAccount(%q) = %+v, %v; want %+v", tt.value, got, err, tt.wantPick)
			}
			if tt.wantLetters != nil {
				letters, listed, err := engine.HubLetters()
				if err != nil || listed != tt.wantListed || !slices.Equal(letters, tt.wantLetters) {
					t.Errorf("HubLetters() = %v, %v, %v; want %v, %v, nil", letters, listed, err, tt.wantLetters, tt.wantListed)
				}
			}
			if len(tt.wantShown) > 0 {
				shown, err := engine.ShowAccounts()
				if err != nil {
					t.Fatalf("ShowAccounts() error: %v", err)
				}
				for _, want := range tt.wantShown {
					if !strings.Contains(shown, want) {
						t.Errorf("ShowAccounts() =\n%s\nwant it to hold %q", shown, want)
					}
				}
			}
		})
	}
}
