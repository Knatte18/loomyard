// export_test.go gives the external tests the end of a round of dials and the bytes a machine relays.

package peerservice

// OnDialRoundEnd makes d call ended each time a round of dials ends.
// It must be called before Run.
func OnDialRoundEnd(d *Discovery, ended func()) {
	d.roundEnded = ended
}

// OnRelayedPiece makes d hand carried each piece of bytes it relays, which carried may change, before it passes it on.
// It must be called before Run.
func OnRelayedPiece(d *Discovery, carried func(piece []byte)) {
	d.relaying = carried
}
