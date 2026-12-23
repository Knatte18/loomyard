// doc.go documents the hubregistry package.

// Package hubregistry keeps the machine record of hubs.
// It records which hub path holds which shortname, creel socket and repository on this machine.
//
// The record lives in the hub directory under the per-user lym state directory.
// That directory holds the record and its lock and nothing else.
// A hub records itself in the machine record when its creel daemon starts.
// A sender's daemon resolves a receiving hub's shortname to its path through the record.
// Every caller passes the state directory, so a test's records live in the test's own directory.
//
// A hub's Bolt shortname record decides what its machine-record entry still means,
// so that record is a cache of paths a lookup always checks against it.
// Until every daemon writes the hub directory, a reader also takes an older binary's record.
// That record sits directly in the state directory, and it serves the hubs the machine record lacks.
//
// A hub's identity across machines is its repository name, owner/repo, read from its prime's origin remote;
// creel.trusted_hubs lists hubs by it, since a shortname resolves per machine and may be taken again.
// A hub with no origin remote, or a non-GitHub one, has no repository name.
// The package also answers a name to show for any hub:
// the repository's name without the owner, or the directory's name without the hub suffix when there is none.
package hubregistry
