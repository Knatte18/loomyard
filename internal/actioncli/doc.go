// Package actioncli wires the runs of board actions to a real hub and builds the `lym action` group.
//
// `lym action stop` ends the script of a running action, for the operator and an orch alone.
// The group's other verb is hidden: the process of a run's detached runner.
// An operator or an orch files, releases and follows an action with the `lym board` verbs, never here.
//
// DobbyActions gives the prime's dobby what it starts, settles and reports the hub's actions with.
// The runner registers itself under the hub in the run-process registry.
// It moves into a scope of its own, so neither the end nor the memory cap of the dobby that started it takes the script.
package actioncli
