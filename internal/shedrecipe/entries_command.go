// entries_command.go implements the Command registry entry, whose rows take the key command.

package shedrecipe

import (
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

const (
	// commandEngine is the registry name and error label of the Command entry.
	commandEngine = "Command"
	// commandTimeout is the time a Command row's command may run.
	commandTimeout = 30 * time.Second

	commandRefWayForward = "way forward: set command to a module.key setting reference in the row's config"
	commandKeyWayForward = "way forward: remove the key; a Command row takes command alone, and a switch moves to the row's entry_gate"
)

// commandEntry is the Constructor for the "Command" registry row.
// The row's command is a required module.key setting reference.
// The producer's dependencies come from Env.Command, with Setting and ExecutableSetting taken from Env itself;
// a nil Env.ExecutableSetting builds.
func commandEntry(row RowIdentity, cfg Config, env Env) (shedengine.ShedProducer, error) {
	if err := configRejectUnknown(cfg, "command"); err != nil {
		return nil, fmt.Errorf("%w; row %q: %s", err, row.Name, commandKeyWayForward)
	}
	commandRef, err := commandSettingRef(row, cfg, "command", env)
	if err != nil {
		return nil, err
	}

	deps := env.Command
	deps.Setting = env.Setting
	deps.ExecutableSetting = env.ExecutableSetting
	return shedadapters.NewCommandProducer(row.Name, shedadapters.CommandRow{
		CommandModule: commandRef.Module,
		CommandKey:    commandRef.Key,
		Timeout:       commandTimeout,
	}, deps), nil
}

// commandSettingRef reads the required module.key reference cfg holds under key.
func commandSettingRef(row RowIdentity, cfg Config, key string, env Env) (settingReference, error) {
	if _, err := configString(cfg, key, false); err != nil {
		return settingReference{}, fmt.Errorf("shedrecipe: %s: row %q: %w; %s", commandEngine, row.Name, err, commandRefWayForward)
	}
	ref, named, err := settingRef(commandEngine, row, cfg, key, env)
	if err != nil {
		return settingReference{}, err
	}
	if !named {
		return settingReference{}, fmt.Errorf("shedrecipe: %s: row %q: config key %q is required; %s", commandEngine, row.Name, key, commandRefWayForward)
	}
	return ref, nil
}
