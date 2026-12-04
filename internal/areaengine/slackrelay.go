// slackrelay.go names the actions of the slack-relay verb.

package areaengine

// The actions of a slack-relay request.
const (
	// RelayActionStart starts the hub's relay unless one runs; the request's argument names the prime worktree.
	RelayActionStart = "start"
	// RelayActionStop ends the relay the supervisor started.
	RelayActionStop = "stop"
	// RelayActionPresence sets the machine's presence to the request's argument.
	// The answer's relay status reports whether the stored value changed.
	RelayActionPresence = "presence"
	// RelayActionStatus asks for the relay's status, which the answer carries as its relay status.
	RelayActionStatus = "status"
)
