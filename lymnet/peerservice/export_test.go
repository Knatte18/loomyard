// export_test.go gives the external tests the end of a round of dials.

package peerservice

// OnDialRoundEnd makes d call ended each time a round of dials ends.
// It must be called before Run.
func OnDialRoundEnd(d *Discovery, ended func()) {
	d.roundEnded = ended
}
