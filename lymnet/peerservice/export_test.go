// export_test.go exposes the end of a round of dials, the bytes a machine relays and the lack of a local network.
// It also exposes the timer of a link's mail and the wait after a failed farm try.

package peerservice

import "time"

// ErrNoLocalNetwork is the error of a machine that is on no local network.
var ErrNoLocalNetwork = errNoLocalNetwork

// HoldMailTimer makes the wait after each round of mail on a link of d never end, so that only a wake starts a round.
// A woken round starts a millisecond or more after the last one.
// It must be called before Run.
func HoldMailTimer(d *Discovery) {
	d.mailAfter = func(time.Duration) <-chan time.Time { return nil }
	d.mailFloor = time.Millisecond
}

// HoldFarmTries makes the wait after a failed try outlast any test, for each farm connection d first tries from now on.
func HoldFarmTries(d *Discovery) {
	d.farmMu.Lock()
	defer d.farmMu.Unlock()
	d.farmTryFloor = time.Hour
}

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
