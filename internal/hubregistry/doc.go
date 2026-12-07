// doc.go documents the hubregistry package.

// Package hubregistry keeps the machine record of hubs and the area registry.
// They record which hub path holds which shortname, creel socket and repository on this machine.
//
// Both live in the hub directory under the per-user lym state directory.
// That directory holds them and their locks and nothing else, so an area may be granted read on it.
// A hub records itself in the machine record when its creel daemon starts.
// A daemon that runs inside an area does not, since the hub directory is read-only there.
// Only the start of a hub's area writes the hub's area-registry entry, and no machine-record write touches it.
// A sender's daemon resolves a receiving hub's shortname to its path through the records.
// Every caller passes the state directory, so a test's records live in the test's own directory.
//
// A hub the area registry lists is an area hub.
// Its entry alone names its shortname, socket path and repository.
// Its Bolt shortname record and its prime's origin remote are never read for them.
// The entry stays while the hub's area file exists and its area.enabled is on, or a scope of its area holds a process;
// after that every reader leaves it out and every writer drops it.
// One read or write of the records reads the processes of the machine at most once, however many hubs it judges.
// Outside an area nothing under an area hub is read but its area switch, opened with no symbolic link followed:
// its machine-record entry is left out of every lookup until the registry lists it, and is kept in the record unread.
// Outside an area a hub's Bolt shortname record decides what its machine-record entry still means,
// so that record is a cache of paths a lookup always checks against it;
// inside an area every entry is taken as recorded, since no other hub's files are read there.
// Until every daemon writes the hub directory, a reader outside an area also takes an older binary's record.
// That record sits directly in the state directory, and it serves the hubs the machine record lacks.
//
// A hub's identity across machines is its repository name, owner/repo, read from its prime's origin remote;
// creel.trusted_hubs lists hubs by it, since a shortname resolves per machine and may be taken again.
// A hub with no origin remote, or a non-GitHub one, has no repository name.
package hubregistry
