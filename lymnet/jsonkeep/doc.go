// Package jsonkeep keeps the keys of a JSON object that a Go type does not declare,
// so a program that rewrites a file loses nothing a newer build wrote there.
//
// Merge serves a write that replaces a whole file: it carries the keys over at every depth of the type.
// UnknownMembers and AppendUnknown serve a type that holds such keys itself, one on decode and the other on encode.
// UnknownMembersOfList does the first for every element of a long list at once,
// so the caller decodes the whole file in one pass and not each element on its own.
//
// A key matches a declared one as encoding/json matches it, also in another case.
// A kept value stays raw, so a number keeps its exact digits.
// The package does no I/O.
package jsonkeep
