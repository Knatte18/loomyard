// Package actioncli wires the runs of board actions to a real hub and builds the `lym action` group.
//
// The group holds one hidden verb, the process of a run's detached runner.
// An operator or an orch files, releases and follows an action with the `lym board` verbs, never here.
//
// DobbyActions gives the prime's dobby what it starts and settles the hub's actions with.
// The runner registers itself under the hub in the run-process registry.
// It moves into a scope of its own, so neither the end nor the memory cap of the dobby that started it takes the script.
package actioncli
