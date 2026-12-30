// Package tentconfig owns the hub-wide tent.yaml: which of the programs lym starts are to run in a tent.
//
// `tent.gates` is on or off, and `tent.agents` lists the kinds of agent, by their role in agents.yaml.
// Both are off in the template, and nothing starts in a tent while they are.
// No start reads either key yet: a gate and an agent start outside a tent whatever they hold.
//
// Both keys are classified guard, so only the hub's own file holds them, and the hub view shows them and never sets them.
// The config verbs refuse every agent session a write of the module.
//
// Windows has no tents, so a file with a switch on does not load there.
// A write that sets one is therefore refused, and so is each start that asks whether it belongs in a tent.
//
// The package runs nothing, so the config registry can import it.
package tentconfig
