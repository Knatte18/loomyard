// accountpick.go resolves and drops the Claude account row of a worktree that batten or adopt makes or takes over.

package battencli

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomrecipe"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

// dropWorktreeAccountRow removes the Claude account row the slug still holds in the hub of prime.
// It is for a slug a new worktree is about to take.
// It needs no worktree of the slug, and does nothing when no engine keeps accounts.
func dropWorktreeAccountRow(prime *lymcwd.Location, slug string) error {
	worktree := shuttleengine.Worktree{Name: slug, Kind: shuttleengine.WorktreeTask, AccountDir: fabriclayout.ClaudeAccountsDir(prime.HubPath)}
	keeper, ok := shuttleengines.AccountKeeper(fabricengine.ConfigDirs(prime), worktree)
	if !ok {
		return nil
	}
	if err := keeper.DropAccount(); err != nil {
		return fmt.Errorf("drop the Claude account row %q still holds before making its worktree: %w", slug, err)
	}
	return nil
}

// CheckWorktreeAccount checks, when the worktree slug is created, that its account setting resolves.
// It refuses early and picks nothing, since each fresh session picks its account at launch.
// With keepRow unset, any row the slug still holds is dropped first.
// It does nothing when no engine keeps accounts.
// A refusal names its way forward.
// The refused cases are a letter this machine maps to no account, an account whose directory holds no login,
// and a chain that reaches a beam whose worktree is not on this machine.
func CheckWorktreeAccount(prime *lymcwd.Location, slug string, keepRow bool) error {
	pair, err := lymcwd.NamedWorktree(prime.HubPath, slug)
	if err != nil {
		return fmt.Errorf("locate the worktree of %q to resolve its Claude account: %w", slug, err)
	}
	keeper, ok := shuttleengines.AccountKeeper(fabricengine.ConfigDirs(pair), hubgeom.EngineWorktree(pair))
	if !ok {
		return nil
	}
	if !keepRow {
		if err := keeper.DropAccount(); err != nil {
			return fmt.Errorf("drop the Claude account row %q still holds before resolving it afresh: %w", slug, err)
		}
	}
	if err := keeper.CheckAccount(); err != nil {
		return fmt.Errorf("resolve the Claude account of the worktree %q: %w", slug, err)
	}
	return nil
}

// AdmitTaskStart asks whether the account of the task slug admits a session now, and reserves the room when it does.
// The reservation carries the kind and model of the run's first agent session, so the admission rates that session.
// The run's first launch takes the reservation by the worktree's name within its lapse.
// A first session that cannot be read never refuses the start.
// It is logged, and the reservation carries no kind or model.
// An engine without the account capability admits every start.
// A refusal carries the account's forecast and the reason it does not admit.
func AdmitTaskStart(prime *lymcwd.Location, slug string) (dobbyengine.StartAdmission, error) {
	worktree := shuttleengine.Worktree{
		Name:       slug,
		Kind:       shuttleengine.WorktreeTask,
		AccountDir: fabriclayout.ClaudeAccountsDir(prime.HubPath),
		Account: func(pin string) (shuttleengine.WorktreeAccount, error) {
			chain, err := hubgeom.TaskSettingChain(prime, slug)
			if err != nil {
				return shuttleengine.WorktreeAccount{}, err
			}
			chain.Pin = pin
			value, place, err := dobbyengine.LookupTaskAccount(chain)
			if err != nil {
				return shuttleengine.WorktreeAccount{}, err
			}
			return shuttleengine.WorktreeAccount{Value: value, Place: place}, nil
		},
	}
	keeper, ok := shuttleengines.AccountKeeper(fabricengine.ConfigDirs(prime), worktree)
	if !ok {
		return dobbyengine.StartAdmission{Admitted: true}, nil
	}
	kind, model, err := firstSessionKindAndModel(prime, slug)
	if err != nil {
		logger.Warn("battencli: the task's first session is unreadable, reserving with no kind or model", "slug", slug, "error", err)
	}
	reservation, err := keeper.ReserveAccount(kind, model)
	if err != nil {
		return dobbyengine.StartAdmission{}, fmt.Errorf("reserve the Claude account of the task %q: %w", slug, err)
	}
	return dobbyengine.StartAdmission{
		Admitted: reservation.Admitted,
		Account:  renderAccountPick(reservation.Account),
		Forecast: reservation.Forecast,
		Reason:   reservation.Reason,
	}, nil
}

// firstSessionKindAndModel returns the kind and model of the first agent session the run of the task slug launches.
// It reads the recipe the task's board entry runs.
// It reads settings and model aliases as the task worktree will:
// the entry's run profile and run settings are the local layer, and none of prime's local files count.
// Both are empty when, before that session, the run may launch one whose model it cannot tell from one setting.
// An llm driver's session is such a one.
// Both are empty too when that row's model-spec setting is empty or not a string.
// The same holds when the setting names a model of an engine that keeps no accounts.
// Both are empty with an error.
func firstSessionKindAndModel(prime *lymcwd.Location, slug string) (kind, model string, err error) {
	board, err := boardengine.OpenHub(prime.HubPath)
	if err != nil {
		return "", "", err
	}
	task, found, err := board.GetTask(slug)
	if err != nil {
		return "", "", err
	}
	if !found {
		return "", "", fmt.Errorf("the board holds no entry %q", slug)
	}
	recipe := boardRecipe(board, task)
	documents, err := prepareRunSettings(configengine.Dirs{Board: fabriclayout.BoltDir(prime.HubPath)},
		battenshed.RunSettings{Recipe: recipe, Profile: task.Profile, Discussed: task.Discussed, Settings: task.RunSettings})
	if err != nil {
		return "", "", err
	}
	dirs := fabricengine.ConfigDirs(prime)
	held := configengine.LocalDocuments(documents)
	dirs.Local = &held
	setting := configreg.SettingLookup(dirs)
	driver, err := firstRunDriver(prime, slug, recipe, dirs)
	if err != nil || driver == shedrun.DriverLLM {
		return "", "", err
	}
	// A flagged entry with no stored record still enters Discussion, so the record answers, not the flag.
	_, discussed, err := board.DecisionRecord(slug)
	if err != nil {
		return "", "", err
	}
	entries, err := board.ListTasksFull()
	if err != nil {
		return "", "", err
	}
	dependent := len(board.Dependencies(entries).Pending(task)) > 0
	session, found, err := loomrecipe.FirstSessionOf(recipe, discussed, dependent, setting)
	if err != nil || !found {
		return "", "", err
	}
	value, err := setting(session.ModelKey.Module, session.ModelKey.Key)
	if err != nil {
		return "", "", err
	}
	text, isString := value.(string)
	if !isString || text == "" {
		return "", "", nil
	}
	keyName := configengine.KeyName(session.ModelKey.Module, session.ModelKey.Key)
	spec, err := modelspec.Parse(text)
	if err != nil {
		return "", "", fmt.Errorf("the model-spec of %s: %w", keyName, err)
	}
	registry, err := modelspec.LoadRegistry(dirs)
	if err != nil {
		return "", "", err
	}
	resolved, err := registry.Resolve(spec)
	if err != nil {
		return "", "", fmt.Errorf("the model-spec of %s: %w", keyName, err)
	}
	choice := shuttleengine.NewModelChoice(resolved)
	if !shuttleengines.KeepsAccounts(choice.Engine) {
		return "", "", nil
	}
	return session.Row, choice.Model, nil
}

// firstRunDriver returns the driver the run of the task slug is seeded with.
// It is the child driver prime's own seed of the run records, else the driver kind of recipe under dirs.
func firstRunDriver(prime *lymcwd.Location, slug, recipe string, dirs configengine.Dirs) (string, error) {
	seed, found, err := shedrun.ReadSeed(prime, slug)
	if err != nil {
		return "", err
	}
	return childDriverFrom(seed, found, func() (string, error) { return childDriverKind(dirs, recipe) })
}

// renderAccountPick renders a pick as `<letter> [<number>]`, leaving out the letter when it is empty.
func renderAccountPick(pick shuttleengine.AccountPick) string {
	if pick.Letter == "" {
		return fmt.Sprintf("[%d]", pick.Number)
	}
	return fmt.Sprintf("%s [%d]", pick.Letter, pick.Number)
}
