// Package restorebytes measures the bytes a language's dependency restore sends to untrusted hosts.
// The restore runs inside a tent of its own with an empty agent cache.
//
// The measurement serves a choice of tenter's session_bytes budget for agent starts:
// a cold restore is the largest upload an agent's first build makes, and the budget must leave room for it.
//
// # The tent
//
// The measurement takes the agent policy lym ships, read in-process, and changes no hub's tenter config.
// It runs tenter's proxy in-process from tenter's Go package, on an ephemeral loopback port.
// The proxy takes the policy's untrusted ports and hosts and its session, host and new-host budgets, in log mode:
// a budget passed is recorded as an event, and the restore goes on.
// The daily budget is left out, so a measurement spends nothing of the day's budget the agents share.
// The proxy writes its events to a file of the measurement's own, which the restore may not write.
// The restore gets the policy's environment, its proxy variables pointing at that port.
// It also gets the language's tent settings, their agent cache in the measurement's own directory,
// and the temp directory its caller names.
//
// A stage process confines itself through tenter's Landlock restriction before it starts the restore.
// The restore may read and execute every path but those its caller withholds, such as lym's credentials.
// Every other file the user can read stays readable to it, the user's own keys included.
// A token file a hub's policy names stays readable too, since the measurement reads no hub's policy.
// It may write only the checkout, the measurement's own directory, its temp directory and the null device.
// It may connect over TCP to the proxy's port alone, so every byte it sends over TCP passes the proxy and is counted.
// The stage fences TCP alone.
// With no network namespace, the restore's UDP, DNS lookups included, reaches the host's network and is not counted.
// It needs no approval of a config directory, since no `tenter run` reads one: the restriction is the process's own.
//
// # The result
//
// The events give, per host, the tunnels opened and the bytes sent and received.
// They also give the bytes sent across all hosts and the number of requests the proxy refused.
// Each budget the restore passed comes with its limit and the amount it reached.
// A restore that fails still answers what it sent.
package restorebytes
