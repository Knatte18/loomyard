// hubfacts.go declares the hub facts the peer service asks its host for each time it says what this machine is.

package peerservice

// Hub is the part of one hub's facts that an offer carries.
type Hub struct {
	// Origin is the hub's origin repository without credentials.
	Origin string
	// Peers are the machine names the hub's settings let link to it.
	Peers []string
	// Packages are the OS packages a machine needs to run the hub's work, each once.
	Packages []string
}

// HubFacts reads this machine's hubs for the peer service.
// The host implements it, and the peer service asks again at each offer exchange since the facts change while it runs.
type HubFacts interface {
	// Hubs returns this machine's live hubs whose farm is on, in origin order.
	// A hub whose facts do not read is left out, and an error means no hub could be read.
	Hubs() ([]Hub, error)
}
