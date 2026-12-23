// machinemail.go holds the stand-in for the host's machine mail, which keeps letters in memory.

package netkit

import (
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/Knatte18/lymnet/farmwire"
)

// DeliveredLetter is a letter the stand-in took, with the machine it came from.
type DeliveredLetter struct {
	Peer string
	// TrustOrch is what the first delivery of the letter said of the trust in that machine's orch.
	TrustOrch bool
	Letter    farmwire.PeerMail
}

// SettledLetter is a letter the stand-in settled, with the machine that answered it and that machine's refusal.
type SettledLetter struct {
	Peer    string
	Letter  farmwire.PeerMail
	Refusal string
}

// StandInMachineMail is a peerservice.MachineMail over letters a test holds in memory.
// Deliver takes a letter to an orch Orchs names, once however often it comes.
// It refuses a letter to another name of a shortname an orch of Orchs has, and answers an error for any other shortname.
// Outbound answers the letters Hold holds for a machine that no Settle has settled.
// The zero value holds no letter and takes none, and it is safe for concurrent use.
type StandInMachineMail struct {
	// Orchs are the orchs of this machine that take letters.
	Orchs []string

	mu        sync.Mutex
	outbound  map[string][]farmwire.PeerMail
	settled   []SettledLetter
	delivered []DeliveredLetter
}

// Hold holds letters for orchs of the machine peer, after those it holds already.
func (m *StandInMachineMail) Hold(peer string, letters ...farmwire.PeerMail) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.outbound == nil {
		m.outbound = map[string][]farmwire.PeerMail{}
	}
	m.outbound[peer] = append(m.outbound[peer], letters...)
}

// Outbound implements peerservice.MachineMail.
func (m *StandInMachineMail) Outbound(peer string) ([]farmwire.PeerMail, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.outbound[peer]), nil
}

// Settle implements peerservice.MachineMail: it records the answer and holds the letter no more.
func (m *StandInMachineMail) Settle(peer string, letter farmwire.PeerMail, refusal string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if held, found := m.outbound[peer]; found {
		m.outbound[peer] = slices.DeleteFunc(held, func(held farmwire.PeerMail) bool {
			return held.From == letter.From && held.ID == letter.ID
		})
	}
	m.settled = append(m.settled, SettledLetter{Peer: peer, Letter: letter, Refusal: refusal})
	return nil
}

// Deliver implements peerservice.MachineMail.
func (m *StandInMachineMail) Deliver(peer string, trustOrch bool, letter farmwire.PeerMail) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !slices.Contains(m.Orchs, letter.To) {
		shortname, _, _ := strings.Cut(letter.To, ":")
		held := slices.ContainsFunc(m.Orchs, func(orch string) bool {
			orchShortname, _, _ := strings.Cut(orch, ":")
			return orchShortname == shortname
		})
		if !held {
			return "", fmt.Errorf("no hub of this machine reads the shortname %s", shortname)
		}
		return fmt.Sprintf("no orch of this machine is called %s", letter.To), nil
	}
	taken := slices.ContainsFunc(m.delivered, func(held DeliveredLetter) bool {
		return held.Peer == peer && held.Letter.From == letter.From && held.Letter.ID == letter.ID
	})
	if !taken {
		m.delivered = append(m.delivered, DeliveredLetter{Peer: peer, TrustOrch: trustOrch, Letter: letter})
	}
	return "", nil
}

// Delivered returns the letters the stand-in took, in the order they came.
func (m *StandInMachineMail) Delivered() []DeliveredLetter {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.delivered)
}

// Settled returns the answers the stand-in settled, in the order they came.
func (m *StandInMachineMail) Settled() []SettledLetter {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.settled)
}
