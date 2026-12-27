// doc.go documents the hubregistry package.

// Package hubregistry keeps the machine record of hubs.
// It records which hub path holds which shortname, creel socket and repository on this machine.
//
// The record lives in the hub directory under the per-user lym state directory.
// That directory holds the record and its lock and nothing else.
// A hub enters the machine record when its creel daemon starts, or before that at a gate call that may use a farm.
// The record resolves a hub's shortname to its path.
// The state directory is always passed in, so a test's records live in the test's own directory.
//
// A hub's Bolt shortname record decides what its machine-record entry still means,
// so that record is a cache of paths a lookup always checks against it.
// Until every daemon writes the hub directory, a reader also takes an older binary's record.
// That record sits directly in the state directory, and it serves the hubs the machine record lacks.
//
// A hub's identity across machines is its repository name, owner/repo, read from its prime's origin remote;
// a list of trusted hubs names them by it, since a shortname resolves per machine and may be taken again.
// A hub with no origin remote, or a non-GitHub one, has no repository name.
// The package also answers a name to show for any hub:
// the repository's name without the owner, or the directory's name without the hub suffix when there is none.
package hubregistry
