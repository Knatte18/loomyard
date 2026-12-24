// doc.go carries the package-level doc comment for lymnet/testkit/netkit and the source of its recording.

// Package netkit makes releases, and the machines that sign or receive them, for tests.
// It also holds named sets of farm language facts and named sets of hub facts.
// A stand-in for the peer service's hub facts reader answers with one of the hub sets.
// A stand-in for the host's machine mail holds letters in memory and delivers to the orchs a test names.
// It keeps with each delivered letter whether it was told to trust the sending machine's orch.
// Every record it writes, the release key included, has the same form as a real one,
// and that key comes from a fixed seed.
// A machine it makes is handed temporary directories of the test for its state and for an install to unpack into.
//
// installed_plugins.json is a recording of Claude Code's installed-plugins record.
// It holds the record's `version` and its user-scope `ly@loomyard` entry, less the entry's path fields.
// It was cut on 2026-12-14 from the `plugins/installed_plugins.json` of a Claude Code config directory.
// The Claude Code version was 2.1.346.
package netkit
