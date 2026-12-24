// peerhelper_other_test.go — off Linux no test binary acts as the connecting-peer helper.

//go:build !linux

package creelengine

// runPeerHelperWhenAsked does nothing.
func runPeerHelperWhenAsked() {}
