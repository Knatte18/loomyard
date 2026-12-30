// Package state provides generic locked typed JSON I/O for persistent state.
// A locked-JSON read-modify-write needs one lock that spans both the read and the write.
// Reading with ReadJSON, mutating in the caller's own frame and writing with WriteJSON releases the lock in between,
// so a concurrent writer can land its own value in that gap and have it silently clobbered.
// UpdateJSON closes that window:
// it holds one lock at lockPath across the read, the caller's mutate and the write.
//
// ReadJSON and WriteJSON both acquire lockPath,
// so nesting one inside a lock the caller already holds on the same path hangs.
//
// UpdateJSON's guarantee runs in one direction only.
// It serialises its caller against every other write to the file.
// It cannot serialise a different writer that computes its own payload outside any lock and then writes under one;
// closing that direction requires the other writer to route through UpdateJSON as well.
//
// # Unknown keys
//
// No read refuses a field its type does not declare.
// Every write keeps each key of the file it replaces that the record's Go type does not declare,
// so a record a newer binary wrote loses nothing when an older one rewrites it.
// A kept key lands after the declared ones, in the old file's order, with its raw value, so its exact digits survive.
// A struct merges key by key, matching declared names as encoding/json does, case-insensitively;
// promoted fields of embedded structs count as declared.
// A pointer merges through to its element.
// A map merges the values under keys both files hold and adds no key the new map lacks.
// A slice or array element merges only with an old element that decodes to the same value.
// The one at its own index is preferred,
// so an element updated in place loses its unknown keys, and one that only moved keeps them.
// A type that encodes itself is opaque and is written whole:
// a json.Marshaler or json.Unmarshaler, json.RawMessage, an interface, or a scalar.
// An absent file, or one that does not parse, adds nothing.
// Only keys already in the file being replaced pass through.
//
// # Reads create nothing
//
// Only writes create directories.
// WriteJSON, WriteFile and UpdateJSON make the record's directory, and ReadJSON and RewriteFile make none.
package state
