// gateaccount.go settles the provider account a gate call's commands run under.
// It also names that account by its hub letter for a run record.

package gatecli

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/envconfig"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

// worktreeAccounts returns the keeper of the account that the sessions of location's worktree run under.
// It is nil when no engine keeps accounts.
// The worktree is one of a hub.
func worktreeAccounts(location *lymcwd.Location) shuttleengine.AccountKeeper {
	keeper, _ := shuttleengines.AccountKeeper(fabricengine.ConfigDirs(location), hubgeom.EngineWorktree(location))
	return keeper
}

// isAccountEntry reports whether entry, a NAME=value entry of an environment, sets the account a provider runs under.
func isAccountEntry(entry string) bool {
	name, _, _ := strings.Cut(entry, "=")
	return slices.Contains(shuttleengines.AccountEnvNames(), name)
}

// namesAccount reports whether entry, a NAME=value entry of an environment, sets an account variable to a value.
func namesAccount(entry string) bool {
	_, value, _ := strings.Cut(entry, "=")
	return value != "" && isAccountEntry(entry)
}

// withSessionAccount returns env on the account of inherited, the environment a call was started with.
// That holds when inherited names a registered account with a hub letter, and otherwise env returns unchanged.
func withSessionAccount(env, inherited []string, accounts shuttleengine.AccountKeeper) []string {
	own := slices.DeleteFunc(slices.Clone(inherited), func(entry string) bool { return !namesAccount(entry) })
	if len(own) == 0 || accountLetter(accounts, own) == "" {
		return env
	}
	return append(slices.DeleteFunc(slices.Clone(env), isAccountEntry), own...)
}

// withWorktreeAccount returns env, whose variables of hubEnv are already in it, for a call lym starts itself.
// The result runs its commands on the account of the worktree's sessions, whatever account env names.
// A line on stderr names that account's letter.
// When no account can be chosen, the line says why, and only an account that hubEnv names stays.
// A machine with no registered account gets env unchanged.
func withWorktreeAccount(env []string, hubEnv envconfig.Config, accounts shuttleengine.AccountKeeper, stderr io.Writer) []string {
	if accounts == nil {
		return env
	}
	account, settled, err := accounts.AccountEnv()
	if err != nil {
		fromHub := slices.DeleteFunc(slices.Clone(hubEnv.Entries()), func(entry string) bool { return !namesAccount(entry) })
		outcome := "the tiers run with no account set, so a test that needs one gets the provider's default login"
		if len(fromHub) > 0 {
			outcome = "the tiers keep the account the env module names"
		}
		printLine(stderr, fmt.Sprintf("gate test: no account could be chosen for this gate, so %s: %v", outcome, err))
		return append(slices.DeleteFunc(slices.Clone(env), isAccountEntry), fromHub...)
	}
	if !settled {
		return env
	}
	env = slices.DeleteFunc(slices.Clone(env), isAccountEntry)
	for _, name := range slices.Sorted(maps.Keys(account)) {
		if account[name] != "" {
			env = append(env, name+"="+account[name])
		}
	}
	letter, err := accounts.AccountLetterOf(env)
	if err != nil {
		printLine(stderr, fmt.Sprintf("gate test: this gate runs on the account of the worktree's sessions, whose letter could not be read: %v", err))
		return env
	}
	named := "an account that no hub letter maps to"
	if letter != "" {
		named = "account " + letter
	}
	printLine(stderr, fmt.Sprintf("gate test: this gate runs on %s, as the worktree's sessions do", named))
	return env
}

// accountLetter returns the hub letter of the account a command with the environment env runs under.
// It is empty when env names no registered account that a letter maps to, and when accounts is nil.
// A letter that cannot be read is logged and decides nothing.
func accountLetter(accounts shuttleengine.AccountKeeper, env []string) string {
	if accounts == nil {
		return ""
	}
	letter, err := accounts.AccountLetterOf(env)
	if err != nil {
		logger.Warn("gate test: could not read the letter of the account the gate runs on", "cause", err)
	}
	return letter
}

// recordedAccountLetter returns the hub letter of the account the commands of record's run had on this machine.
// It is empty for a run that started no command here or ran in a tent, which gets no account.
// A letter the record already holds stands.
func (e *execution) recordedAccountLetter(record gateslot.RunRecord) string {
	if record.Carried || record.BlockedBy != "" || record.Tent {
		return ""
	}
	if record.AccountLetter != "" {
		return record.AccountLetter
	}
	onFarmAlone := record.Host != "" && record.SkippedRerun == nil
	emptyScope := !record.Build && record.Command == ""
	if onFarmAlone || emptyScope {
		return ""
	}
	tier := e.cfg.Tiers[tierName(record.Tier)]
	own := renderTierEnv(tier)
	if record.Build {
		own = renderBuildEnv(e.cfg.BuildOf(tier))
	}
	return accountLetter(e.accounts, slices.Concat(e.env, own))
}
