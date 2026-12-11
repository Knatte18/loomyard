// placeaccount.go implements `lym claude account set` run in the prime or a beam:
// the write of beam.account through the config verb, and the detached relaunch of the worktree's orch on the new account.

package claudecli

import (
	"bytes"
	"fmt"
	"os"
	"strings"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configcli"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// orchAccountKeyName is the full name of the setting the orch of the prime or a beam runs under.
var orchAccountKeyName = configengine.KeyName(beamsetting.Module, beamsetting.AccountKey)

// setPlaceAccount sets the account the orch of the prime or beam at location runs under to value; kind says which it is.
// It refuses a value of no form, a letter the hub's list lacks and a letter whose number this machine does not register.
// It also refuses a worktree whose local override file holds a key it would write.
// When the worktree's own files set no beam.task_account, the tasks keep the account they resolve to before the change.
// It does that by writing the account there.
// It writes both keys through the config verb, which commits and syncs them:
// in a beam's own beam.yaml, and in the prime in the Bolt checkout's beam.yaml, the prime's tracked config.
// It then starts the orch's relaunch detached and returns once it started; the relaunch waits for this process to exit.
// It returns the task account it wrote, empty when it wrote none.
func setPlaceAccount(location *lymcwd.Location, keeper shuttleengine.AccountKeeper, kind shuttleengine.WorktreeKind, value string) (string, error) {
	if err := keeper.CheckAccountValue(value, true); err != nil {
		return "", err
	}
	if err := refuseLocalAccount(location, beamsetting.AccountKey); err != nil {
		return "", err
	}
	taskAccount, err := tasksAccountToKeep(location, kind)
	if err != nil {
		return "", err
	}
	args := []string{beamsetting.Module}
	if taskAccount != "" {
		if err := refuseLocalAccount(location, beamsetting.TaskAccountKey); err != nil {
			return "", err
		}
		args = append(args, "--set", beamsetting.TaskAccountKey+"="+taskAccount)
	}
	args = append(args, "--set", beamsetting.AccountKey+"="+value)
	var written bytes.Buffer
	if code := clihelp.ExecuteIn(configcli.Command(), location.WorktreePath(), &written, args); code != 0 {
		return "", fmt.Errorf("the config verb did not set %s: %s", orchAccountKeyName, strings.TrimSpace(written.String()))
	}
	if err := orchcli.StartAccountMove(location, os.Getpid()); err != nil {
		wrote := fmt.Sprintf("%s is set to %s", orchAccountKeyName, value)
		if taskAccount != "" {
			wrote += fmt.Sprintf(" and %s to %s", configengine.KeyName(beamsetting.Module, beamsetting.TaskAccountKey), taskAccount)
		}
		return taskAccount, fmt.Errorf("%s, but the orch's relaunch did not start: %w; way forward: run `lym beam start` in %s, whose check relaunches the orch on its account",
			wrote, err, location.WorktreePath())
	}
	return taskAccount, nil
}

// refuseLocalAccount refuses the worktree at location when its local override file holds the account key key.
// That file wins over the beam.yaml a set writes, so the write of that key would change nothing.
func refuseLocalAccount(location *lymcwd.Location, key string) error {
	anchor := location.AnchorPath()
	name := configengine.KeyName(beamsetting.Module, key)
	file, err := dobbyengine.OwnAccountFile(hubgeom.OwnSettingDirs(location), key)
	if err != nil {
		return fmt.Errorf("read where %s is set in %s: %w", name, location.WorktreeName, err)
	}
	if file != configengine.LocalFile(anchor, beamsetting.Module) {
		return nil
	}
	return fmt.Errorf("%s is set in %s, which wins over the beam.yaml account set writes; way forward: run `lym config %s --layer local --unset %s` in %s, then run account set again",
		name, file, beamsetting.Module, key, location.WorktreePath())
}

// tasksAccountToKeep returns the account the tasks directly below the prime or beam at location resolve to now.
// It returns empty when the worktree's own files set beam.task_account, which keeps the tasks' account already.
func tasksAccountToKeep(location *lymcwd.Location, kind shuttleengine.WorktreeKind) (string, error) {
	if _, set, err := dobbyengine.OwnTaskAccount(hubgeom.OwnSettingDirs(location)); err != nil || set {
		return "", err
	}
	prime, err := hubgeom.PrimeWithoutGit(location)
	if err != nil {
		return "", fmt.Errorf("place the prime to read the account of the tasks below %s: %w", location.WorktreeName, err)
	}
	slug := ""
	if kind == shuttleengine.WorktreeBeam {
		slug = location.WorktreeName
	}
	chain, err := hubgeom.TaskSettingChain(prime, slug)
	if err != nil {
		return "", fmt.Errorf("read the account of the tasks below %s: %w", location.WorktreeName, err)
	}
	// A chain built for a slug the board lacks takes its head for a task, which a beam is not.
	chain.Places[0].Entry = false
	value, _, err := dobbyengine.LookupTaskAccount(chain)
	if err != nil {
		return "", fmt.Errorf("read the account of the tasks below %s: %w", location.WorktreeName, err)
	}
	return value, nil
}
