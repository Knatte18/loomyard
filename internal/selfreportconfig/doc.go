// doc.go carries the package godoc for selfreportconfig.

// Package selfreportconfig owns the hub-wide selfreport.yaml:
// what happens to a report an agent wants filed as an issue on LoomYard's public repository.
//
// The module's one key, selfreport.agent_issues, takes one of three values:
//
//   - off, the default: no agent files an issue, and no agent is started to reflect over friction notes.
//   - ask: an agent's report becomes a user note on the hub's own board, and only the operator files it.
//   - send: an agent files the issue itself.
//
// The key guards what leaves the machine, so a worktree's local override cannot set it.
// The operator's own shell is not bound by it.
//
// A hub that holds no selfreport.yaml gets the template's value.
// The caller hands LoadConfig the directories.
package selfreportconfig
