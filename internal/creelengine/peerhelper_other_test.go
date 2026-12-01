// peerhelper_other_test.go — off Linux no test binary acts as the connecting-peer helper.

//go:build !linux

package creelengine

// runPeerHelperWhenAsked does nothing, since no test off Linux runs the binary as a helper.
func runPeerHelperWhenAsked() {}
