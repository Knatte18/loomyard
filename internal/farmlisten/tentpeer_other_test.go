// tentpeer_other_test.go: off Linux no test binary acts as the tent peer.

//go:build !linux

package farmlisten_test

// runTentPeerWhenAsked does nothing, since no test off Linux runs the binary as the tent peer.
func runTentPeerWhenAsked() {}
