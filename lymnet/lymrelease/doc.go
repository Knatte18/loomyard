// Package lymrelease builds, signs, verifies, stores and installs a release.
// A receiver checks a release against a trusted key, so whoever carries it need not be trusted.
// The caller hands in the per-user lym state directory, and for an install the directory it unpacks into.
//
// A release is a signed manifest, the lym binary it names by hash, and a tar of the plugin's tracked files.
// The manifest names the commit, a serial, the platform (GOOS/GOARCH) and the plugin's marketplace, name and version.
// It also names lym's SHA-256 and the plugin tree hash.
// The signature is ed25519 over the manifest's JSON bytes.
//
// The plugin tree hash is the SHA-256 of a listing with one line per file, sorted by relative path.
// A line holds the file's git mode, the SHA-256 of its content and its path.
// A symlink's content is its link text.
// No permission bit, mtime, uid or gid enters the listing.
// Only a symlink's type and the owner's execute bit are read from a tree on disk.
// It therefore maps to the same modes whatever umask it was written under.
//
// The serial orders releases.
// It is the deploy's UTC time in nanoseconds, or one above the highest serial already known when that is larger,
// so a clock set back still yields a higher serial.
//
// A signing machine holds a release key, whose private half sits in the credential directory.
// A receiving machine holds a pin, which names the signing machine and its public key.
// The pin is that machine's whole trust root: whoever can write it decides which releases the machine accepts.
// With a pin, the trusted key is the pinned one, even on a machine that also holds a key.
// With a key and no pin, a machine trusts its own public key.
// A machine with neither is not linked.
// A release whose probe failed is recorded as refused beside the pin, until the pin changes or another replaces it.
//
// A machine holds a verified release when the manifest verifies and the installed lym hashes to its value.
// The plugin counts when Claude Code's installed-plugins record names it at the manifest's version:
// its cache version directory must then match the plugin tree hash.
// The markers Claude Code itself writes at the top of that directory do not count.
// A plugin the record does not name counts as matching, so a skipped plugin leaves the release verified.
// A dev build or a later hand deploy changes the installed lym, so the machine then holds none.
//
// An install probes a new lym before it replaces the installed one, by running `lym quarry probe`.
// On a pass the probe answers with a JSON envelope whose commit key holds the build's commit.
//
// An install replaces these: lym, the plugin's cache version directory and the release directory.
// It keeps user and hub config, stencils, heddle layers and the credential directory.
// It also keeps all state outside the plugin's cache version directory, as a hand deploy does.
// An install that dies part way leaves a machine that holds no release and installs again.
// A marker in the release directory stands from before the release is stored until lym is in place.
// While it stands InstalledSerial names no release, and Decide has the stored release installed again.
// ReleaseSerial names the stored serial all the same, so no older release is installed meanwhile.
//
// Share copies the release a machine holds, with its lym, into a directory every user of the machine reads.
package lymrelease
