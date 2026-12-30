// Package slackdeploy gives the Slack relay the hub's deploy:
// what one would install, the operator's release of it on the board, and how the released action ended.
package slackdeploy

import (
	"context"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/actionconfig"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/slackengine"
)

// deployFetchBound is how long the fetch from origin behind a deploy's answer may take.
const deployFetchBound = time.Minute

// New returns the deploy of the hub whose prime is prime, as the relay reads and releases it.
// The installed build is read from the file this process was started from, as it stands at each read.
func New(prime *lymcwd.Location) slackengine.Deploys {
	// The path is resolved once: after a deploy replaces the file, os.Executable reads a path that no longer names it.
	executable, executableErr := os.Executable()
	return slackengine.Deploys{
		Plan: func(ctx context.Context) (slackengine.DeployPlan, error) {
			installed, err := buildvcs.Identity{}, executableErr
			if err == nil {
				installed, err = buildvcs.OfFile(executable)
			}
			if err != nil {
				return slackengine.DeployPlan{}, fmt.Errorf("the installed build could not be read: %w", err)
			}
			return planDeploy(ctx, prime, installed)
		},
		Release: func(commit string) (slackengine.DeployAction, error) { return releaseDeploy(prime, commit) },
		Result:  func(action string) (string, error) { return deployResult(prime, action) },
	}
}

// deployScript returns the name of the script that deploys in the hub whose prime is prime.
func deployScript(prime *lymcwd.Location) (string, error) {
	config, err := actionconfig.LoadConfig(fabricengine.ConfigDirs(prime))
	if err != nil {
		return "", err
	}
	return config.DeployScript()
}

// planDeploy returns what a deploy of the hub whose prime is prime would install in place of installed.
// This machine must own the prime, since the hub's actions run on its owner.
func planDeploy(ctx context.Context, prime *lymcwd.Location, installed buildvcs.Identity) (slackengine.DeployPlan, error) {
	script, err := deployScript(prime)
	if err != nil {
		return slackengine.DeployPlan{}, err
	}
	owners, err := boardengine.ReadOwners(fabriclayout.BoardDir(prime.HubPath))
	if err != nil {
		return slackengine.DeployPlan{}, err
	}
	here, err := machinename.ReadIdentity()
	if err != nil {
		return slackengine.DeployPlan{}, err
	}
	if boardengine.OwnedElsewhere(owners.Prime, owners.Registry, here) {
		return slackengine.DeployPlan{}, fmt.Errorf("the machine %s owns this hub's prime and runs its deploys, so give the command in an orch's channel of that machine", owners.Prime)
	}
	fetchCtx, cancel := context.WithTimeout(ctx, deployFetchBound)
	defer cancel()
	landings, err := fabricengine.FetchOriginLandings(fetchCtx, prime, installed.Revision)
	if err != nil {
		return slackengine.DeployPlan{}, fmt.Errorf("the newest commit could not be read from origin: %w", err)
	}
	return slackengine.DeployPlan{
		Script:    script,
		Installed: installed.Label(),
		Current:   installed.Clean() && installed.Revision == landings.Tip,
		Commit:    landings.Tip,
		Listed:    landings.Contains,
		Landings:  landings.Subjects,
	}, nil
}

// releaseDeploy releases the deploy of the hub whose prime is prime for commit alone, as the operator's release.
func releaseDeploy(prime *lymcwd.Location, commit string) (slackengine.DeployAction, error) {
	script, err := deployScript(prime)
	if err != nil {
		return slackengine.DeployAction{}, err
	}
	board, err := boardengine.OpenHub(prime.HubPath)
	if err != nil {
		return slackengine.DeployAction{}, err
	}
	action, waiting, err := board.WithWhy("the operator confirmed the deploy of this commit in Slack").ReleaseDeploy(script, commit)
	return slackengine.DeployAction{Handle: action.Handle, Slug: action.Slug, Waiting: waiting}, err
}

// deployResult words how the action slug of the hub whose prime is prime ended.
// It is empty while the action is released or its run is not settled.
func deployResult(prime *lymcwd.Location, slug string) (string, error) {
	tasks, err := boardengine.ReadTasks(fabriclayout.BoardDir(prime.HubPath))
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(tasks, func(task boardengine.Task) bool { return task.Slug == slug })
	if i < 0 {
		return "is no longer on the board, so its result is unknown", nil
	}
	if boardengine.IsEmptyStatus(tasks[i].Status) {
		return "", nil
	}
	switch *tasks[i].Status {
	case boardengine.StatusDone:
		result := "is done at the commit " + tasks[i].ActionCommit
		if tasks[i].ActionFailure != "" {
			result += ": " + tasks[i].ActionFailure
		}
		return result, nil
	case boardengine.StatusFailed:
		return "failed: " + tasks[i].ActionFailure, nil
	case boardengine.StatusDraft:
		return "was made a draft again before its script ran", nil
	}
	return "", nil
}
