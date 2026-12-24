// hubfacts.go declares the hub facts the peer service asks its host for.
// They are what it says of this machine's hubs and how it reaches each hub's farm listener.

package peerservice

import (
	"context"

	"github.com/Knatte18/lymnet/farmwire"
)

// Hub is what the peer service needs of one hub.
type Hub struct {
	// Origin is the hub's origin repository without credentials.
	Origin string
	// Peers are the machine names the hub's settings let link to it.
	Peers []string
	// Packages are the OS packages a machine needs to run the hub's work, each once.
	Packages []string
	// Name is the hub's short name.
	Name string
	// Row is the hub's language row.
	Row string
	// Token is the hub's farm token in hex, empty while the hub has none.
	// A hub without one gets no farm connection.
	Token string
	// Listener is the hub's farm listener, nil for a hub that gets no farm connection.
	Listener FarmEnd
	// HoldRuns has the hub's farm listener admit no new lease and start no new run, and returns once it relays none.
	// The listener admits them again once resume is called.
	// Nil holds none.
	HoldRuns func(ctx context.Context) (resume func(), err error)
	// Calls returns how many gate calls lease or run on the farm of the machine peer through the hub's farm listener.
	// Nil counts none.
	Calls func(peer string) (int, error)
}

// pairing returns what the machine peer needs to serve the hub.
func (h Hub) pairing(peer string) farmwire.Pairing {
	return farmwire.Pairing{
		Hub: h.Name, Token: h.Token, HandshakeVersion: farmwire.HandshakeVersion, Farm: peer, Origin: h.Origin, Row: h.Row,
	}
}

// HubFacts reads this machine's hubs for the peer service.
// The host implements it, and the peer service asks again at each offer exchange since the facts change while it runs.
type HubFacts interface {
	// Hubs returns this machine's live hubs whose farm is on, in origin order.
	// A hub whose facts do not read is left out, and an error means no hub could be read.
	Hubs() ([]Hub, error)
}
