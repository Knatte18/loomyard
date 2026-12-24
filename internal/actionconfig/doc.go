// Package actionconfig owns the hub-wide action.yaml: the scripts an action entry on the board may run.
//
// The module's one key, `action.scripts`, maps a script's name to its settings.
// They are its command and its timeout in minutes.
// Two more say whether only the operator may release an action that names it, and whether it installs a new lym binary.
// The last, `holds_landings`, lets such an action hold back the landing of named tasks until it is done.
// The map is empty as shipped, and its entries merge by name.
// The key is classified executable, so no worktree, machine or local file can set it.
//
// A script runs with the rights of the account lym runs under.
// Agents may change the tracked code such a script calls.
// `operator_release` belongs on each such script that the operator does not trust with those rights.
//
// LoadConfig degrades to the template when the hub holds no action.yaml, so such a hub has no script.
// It refuses a script with no command, with a timeout below one minute, or with a key it does not know,
// so a misspelt `operator_release` never reads as absent.
// The package is a leaf: it only reads settings and runs nothing.
package actionconfig
