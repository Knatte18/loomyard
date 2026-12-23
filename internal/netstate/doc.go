// doc.go carries the package-level doc comment for internal/netstate.

// Package netstate is lym's resolver of the per-user state directory it hands to the release and peer packages.
// It also owns the lock there that says a production deploy that signs releases is installing and signing.
package netstate
