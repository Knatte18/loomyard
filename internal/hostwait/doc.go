// Package hostwait holds the machine-wide wait on a remote host that a network failure starts.
//
// A git network call can fail to reach its host, as on a reset connection, a timeout or an unreachable host.
// Such a failure makes every git network call on the machine to that host wait, in every hub.
// The wait starts at FirstWait and doubles on each further network failure up to LongestWait;
// a call that succeeds clears it.
// A refusal from a host that answered leaves the wait as it stands.
// A caller that must not block for long passes Wait a limit, and a wait that would outlast it is refused unslept.
// The records sit under the per-user lym state directory, one per host with its lock beside it,
// so every lym process of the machine shares them.
// A local path and a loopback host cross no network and never wait.
package hostwait
