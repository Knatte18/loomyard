// setup.go runs `lym machine setup`: the report of what this machine lacks for lym and its live hubs,
// and the install of what has a route after the operator's yes at a terminal.

package machinecli

import (
	"io"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/githubclient"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/machinesetup"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// runSetup runs `lym machine setup` over d, adding the programs of the rows languages names, and returns the exit code.
// It exits non-zero while the report, or the check after an install, is not complete.
func runSetup(out io.Writer, d deps, languages []string) int {
	result, err := machinesetup.Setup(d.setup, machinesetup.Request{Table: langtable.Shipped(), Languages: languages})
	// A refusal before any install has no outcome to show.
	if err != nil && !result.Installed {
		return output.Err(out, "lym machine setup: "+err.Error())
	}
	fields := map[string]any{"setup": result}
	if err != nil {
		return output.ErrFields(out, "lym machine setup: "+err.Error(), fields)
	}
	if !result.Complete() {
		return output.ErrFields(out, "lym machine setup: an item is missing, below its floor or refused, or a hub's config did not load; "+
			"way forward: apply each item's fix or the hub's way forward, then run lym machine setup again", fields)
	}
	return output.Ok(out, fields)
}

// setupDeps returns the setup's seams over this host and its terminal.
// It adds the live hubs, the GitHub token and the Claude accounts.
func setupDeps() machinesetup.Deps {
	d := machinesetup.HostDeps()
	d.LiveHubs = func() ([]machinesetup.Hub, error) {
		dir, err := recordDir()
		if err != nil {
			return nil, err
		}
		entries, err := liveHubEntries(dir)
		if err != nil {
			return nil, err
		}
		hubs := make([]machinesetup.Hub, 0, len(entries))
		for _, entry := range entries {
			hubs = append(hubs, machinesetup.Hub{Shortname: entry.Shortname, Path: entry.HubPath})
		}
		return hubs, nil
	}
	d.HubNeeds = hubSetupNeeds
	d.CheckToken = githubclient.CheckToken
	d.Accounts = func() ([]machinesetup.Account, error) {
		registered, err := registeredAccounts()
		if err != nil {
			return nil, err
		}
		accounts := make([]machinesetup.Account, 0, len(registered))
		for _, account := range registered {
			accounts = append(accounts, machinesetup.Account{Number: account.Number, LoggedIn: account.LoggedIn})
		}
		return accounts, nil
	}
	return d
}

// hubSetupNeeds loads the gate and shuttle config of the prime of the hub at hub, from the prime's own config dirs.
func hubSetupNeeds(hub string) (machinesetup.HubNeeds, error) {
	prime, err := hubgeom.PrimeOfHub(hub)
	if err != nil {
		return machinesetup.HubNeeds{}, err
	}
	dirs := hubgeom.OwnSettingDirs(prime)
	gate, err := gateslot.LoadConfig(dirs)
	if err != nil {
		return machinesetup.HubNeeds{}, err
	}
	shuttle, err := shuttleengine.LoadConfig(dirs, shuttleengine.ConfigSpec().Name)
	if err != nil {
		return machinesetup.HubNeeds{}, shuttleengine.TentingUnreadable(err)
	}
	tenting := shuttle.Tenting != shuttleengine.TentingSwitchOff
	return machinesetup.HubNeeds{Scoper: gate.Scoper, Toolchains: gate.Farm.Toolchains, Tenting: tenting}, nil
}
