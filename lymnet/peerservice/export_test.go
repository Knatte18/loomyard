// export_test.go gives the external tests the token a raw peer proves with and the end of a round of dials.

package peerservice

// DiscoveryToken is the token of an exchange, which a test that plays the other service proves with.
var DiscoveryToken = discoveryToken

// OnDialRoundEnd makes d call ended each time a round of dials ends.
// It must be called before Run.
func OnDialRoundEnd(d *Discovery, ended func()) {
	d.roundEnded = ended
}
