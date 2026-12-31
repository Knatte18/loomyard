// strands.go reads whether an agent's strand still stands, or has ended or left its name to a new strand.

package relayengine

import "github.com/Knatte18/loomyard/internal/creelengine"

// listStrands returns the hub's strands and reports whether the listing is known.
func (m *Relay) listStrands() ([]creelengine.Strand, bool) {
	if m.deps.Strands == nil {
		return nil, false
	}
	strands, err := m.deps.Strands()
	if m.noteStep("list the hub's strands", err) != nil {
		return nil, false
	}
	return strands, true
}

// strandGUID returns the identity of the strand that holds name now, and reports whether the listing is known.
// The identity is empty when no strand holds the name or the listing is unknown.
func (m *Relay) strandGUID(name string) (guid string, known bool) {
	strands, known := m.listStrands()
	return guidOf(strands, name), known
}

// senderIdentity returns the identity of the strand that holds sender now.
// ended reports that a known listing holds no strand of the name, so the sender has ended.
// An unknown listing gives an empty identity and does not count as ended.
func (m *Relay) senderIdentity(sender string) (guid string, ended bool) {
	guid, known := m.strandGUID(sender)
	return guid, known && guid == ""
}

// guidOf returns the identity of the strand of strands that holds name, empty when none does.
func guidOf(strands []creelengine.Strand, name string) string {
	for _, strand := range strands {
		if strand.Name == name {
			return strand.GUID
		}
	}
	return ""
}

// hasEnded reports whether the strand name with the identity guid is missing from strands, the hub's whole listing.
// A strand that took over the name does not count as it.
// An empty guid is an unknown identity, which any strand of the name matches.
func hasEnded(strands []creelengine.Strand, name, guid string) bool {
	holder := guidOf(strands, name)
	return holder == "" || (guid != "" && holder != guid)
}
