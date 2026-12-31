// Package tentconfig owns the hub-wide tent.yaml: which of the programs lym starts are to run in a tent.
//
// `tent.gates` is on or off, and `tent.agents` lists the kinds of agent, by their role in agents.yaml.
// Both are off in the template, and nothing starts in a tent while they are.
//
// `tent.agents` puts the sessions of a named kind in a tent, or does not start them.
// The kind `burler` names the reviewers of that role, and `burler-fixer` the agent that fixes what they found.
// The agents outside the runs are kinds of their own: `orch`, `triage`, `intake`, `board-tidy` and `friction`.
// So is `agent`, the one the operator starts from the status bar.
// A session with no role in agents.yaml, such as one of `lym shuttle run`, starts outside a tent whatever the list holds.
//
// `tent.gates` puts everything lym runs of what an agent can write in a tent:
// the tiers and builds of a gate, a plan's verify lines, a drift capture, the formatters and a plan check's Go type load.
// `tent.outside_tiers` names the tiers that cannot run there, such as one that needs the user bus or tenter itself.
// Such a tier runs as it does with the switch off, and so does a build that runs for it.
// A call from inside a tent is refused such a tier, unless it is an orch's.
//
// Every key is classified guard, so only the hub's own file holds them, and the hub view shows them and never sets them.
// The config verbs refuse every agent session a write of the module.
//
// Windows has no tents, so a file with a switch on does not load there.
// A write that sets one is therefore refused, and so is each start that asks whether it belongs in a tent.
//
// The package runs nothing, so the config registry can import it.
package tentconfig
