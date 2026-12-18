// approve.go approves a peer from the offer discovery left pending.
// The operator confirms the pairing code at a terminal first.

package peercli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/peerengine"
)

// confirmPrompt ends the text an approval shows, and asks for the one yes.
const confirmPrompt = "Approve? [y/N] "

// noReleaseTravelsNote says what an approval leaves undone while neither machine trusts a release key.
const noReleaseTravelsNote = "neither machine trusts a release key, so no release travels between the two until both trust one key; " +
	"`lym machine release trust` or a new approval after one side has made a key gives it"

// approvePending approves the one pending offer of peer after the operator confirms its pairing code.
// It returns the exit code.
// It refuses with no terminal, with no pending offer, with two, and when the answer is not a yes.
// hubs are the origins to accept, and all the offer's hubs the operator has not declined when empty.
func approvePending(out io.Writer, d deps, dirs peerengine.Dirs, machine, peer string, hubs []string, slots int) int {
	if !d.terminal() {
		return outputErr(out, "approve", "the approval asks for the operator's yes at a terminal and this process has none; "+
			"way forward: run the verb in a terminal, or pass --offer with a token from `lym peer offer "+machine+"` run on "+peer)
	}
	held, err := peerengine.PendingOffers(dirs, peer, time.Now())
	if err != nil {
		return outputErr(out, "approve", err.Error())
	}
	switch {
	case len(held) == 0:
		return outputErr(out, "approve", "peer "+peer+" has no pending offer on this machine; way forward: run `lym peer start` on both machines "+
			"so discovery exchanges the offers, or pass --offer with a token from `lym peer offer "+machine+"` run on "+peer)
	case len(held) > 1:
		return outputErr(out, "approve", "peer "+peer+": "+peerengine.ErrTwoPendingOffers.Error())
	}
	pending := held[0]

	own, err := peerengine.BuildOffer(dirs, peerengine.OfferRequest{Machine: machine, Peer: peer})
	if err != nil {
		return outputErr(out, "approve", err.Error())
	}
	code, err := peerengine.PairingCode(own, pending.Offer)
	if err != nil {
		return outputErr(out, "approve", err.Error()+"; way forward: the pending offer keeps its key until the next exchange, "+
			"so run `lym peer offer "+machine+"` on "+peer+" and approve with its token as --offer")
	}
	digest, err := pending.Digest()
	if err != nil {
		return outputErr(out, "approve", err.Error())
	}
	record, err := peerengine.ReadRecord(dirs)
	if err != nil {
		return outputErr(out, "approve", err.Error())
	}
	accepted, revoked := heldHubs(record, pending.Offer, d.farmUser())
	if len(hubs) == 0 {
		hubs = undeclinedHubs(pending.Offer, record, peer)
		if !revoked {
			for _, hub := range accepted {
				if !slices.Contains(hubs, hub.Origin) {
					hubs = append(hubs, hub.Origin)
				}
			}
		}
	} else {
		cleaned := make([]string, len(hubs))
		for i, origin := range hubs {
			cleaned[i] = peerengine.StripOriginCredentials(strings.TrimSpace(origin))
		}
		hubs = cleaned
	}
	_, trusting, err := lymrelease.Trusted(dirs.Release)
	if err != nil {
		return outputErr(out, "approve", "read the release key this machine trusts: "+err.Error())
	}
	pins := !trusting && pending.Offer.ReleaseKey != ""

	shown := accepted
	if revoked {
		// A revoked peer's hubs keep no packages, so the text shows none for them.
		shown = make([]peerengine.AcceptedHub, len(accepted))
		for i, hub := range accepted {
			shown[i] = peerengine.AcceptedHub{Origin: hub.Origin}
		}
	}
	yes, err := d.confirm(approvalText(code, pending.Offer, hubs, slots, pins, shown))
	if err != nil {
		return outputErr(out, "approve", "read the operator's answer: "+err.Error())
	}
	if !yes {
		return outputErr(out, "approve", "the answer was not yes, so nothing changed; way forward: run `lym peer approve "+peer+"` again to be asked again")
	}

	approved, written, err := peerengine.Approve(dirs, peerengine.Approval{
		Machine: machine, Peer: peer, Pending: true, PendingDigest: digest, Hubs: hubs, Slots: slots, FarmUser: d.farmUser(),
	})
	if err != nil {
		return outputErr(out, "approve", approvalFailure(dirs, approved, peer, err))
	}
	if err := peerengine.SyncLinkLine(dirs, peer); err != nil {
		return outputErr(out, "approve", linkLineRefusal(dirs, err, ""))
	}
	result := approvedResult(d, dirs, approved, written, peer)
	result["pairing_code"] = code
	switch {
	case pins:
		result["pinned_release_key"] = pending.Offer.ReleaseKey
	case !trusting && pending.Offer.ReleaseKey == "":
		result["release_note"] = noReleaseTravelsNote
	}
	return output.Ok(out, map[string]any{peerEnvelopeKey: result})
}

// heldHubs returns the hubs the record accepts from the peer that offer names, and whether approving offer revokes them.
// A farm-user machine revokes a peer's hubs when the offer brings another public key than the record holds.
func heldHubs(record peerengine.Record, offer peerengine.Offer, farmUser bool) (hubs []peerengine.AcceptedHub, revoked bool) {
	index := slices.IndexFunc(record.Peers, func(held peerengine.Peer) bool { return held.Name == offer.Machine })
	if index < 0 {
		return nil, false
	}
	return record.Peers[index].Hubs, farmUser && record.Peers[index].PublicKey != offer.PublicKey
}

// undeclinedHubs returns the origins of the hubs offer names.
// It leaves out those peer's record lists as declined with the same packages, in any order.
func undeclinedHubs(offer peerengine.Offer, record peerengine.Record, peer string) []string {
	var declined []peerengine.DeclinedHub
	if index := slices.IndexFunc(record.Peers, func(held peerengine.Peer) bool { return held.Name == peer }); index >= 0 {
		declined = record.Peers[index].Declined
	}
	var origins []string
	for _, hub := range offer.Hubs {
		stillDeclined := slices.ContainsFunc(declined, func(held peerengine.DeclinedHub) bool {
			return held.Origin == hub.Origin &&
				slices.Equal(slices.Sorted(slices.Values(held.Packages)), slices.Sorted(slices.Values(hub.Packages)))
		})
		if !stillDeclined {
			origins = append(origins, hub.Origin)
		}
	}
	return origins
}

// approvalText returns what the operator reads before the one yes.
// It holds the pairing code, the hubs by origin with their packages, and the slot cap.
// A hub the offer does not list shows the packages the record holds for it.
// held are the hubs the record accepts from the peer already, and those the yes stops accepting are named.
// When the yes pins the offer's release key, it holds that key too.
func approvalText(code string, offer peerengine.Offer, hubs []string, slots int, pins bool, held []peerengine.AcceptedHub) string {
	var text strings.Builder
	fmt.Fprintf(&text, "Approve machine %s to run work on this machine.\n", offer.Machine)
	fmt.Fprintf(&text, "Pairing code: %s\n", code)
	text.WriteString("The other machine must show the same code.\n")
	if len(hubs) == 0 {
		text.WriteString("Hubs: none\n")
	} else {
		text.WriteString("Hubs it may run work for, with the OS packages its setup installs:\n")
		for _, origin := range hubs {
			packages := "none"
			if names := hubPackages(offer, held, origin); len(names) > 0 {
				packages = strings.Join(names, ", ")
			}
			note := ""
			if !slices.ContainsFunc(offer.Hubs, func(hub peerengine.OfferHub) bool { return hub.Origin == origin }) &&
				slices.ContainsFunc(held, func(hub peerengine.AcceptedHub) bool { return hub.Origin == origin }) {
				note = " (accepted before, not in this offer)"
			}
			fmt.Fprintf(&text, "  %s: %s%s\n", origin, packages, note)
		}
	}
	var stopped []string
	for _, hub := range held {
		if !slices.Contains(hubs, hub.Origin) {
			stopped = append(stopped, hub.Origin)
		}
	}
	if len(stopped) > 0 {
		fmt.Fprintf(&text, "Hubs it stops accepting work for: %s\n", strings.Join(stopped, ", "))
	}
	fmt.Fprintf(&text, "Slots: at most %d runs at once.\n", slots)
	if pins {
		fmt.Fprintf(&text, "This machine trusts no release key; the same yes pins %s's release key %s.\n", offer.Machine, offer.ReleaseKey)
	}
	return text.String()
}

// hubPackages returns the packages of the hub with origin: the offer's when it lists the hub, else the record's.
func hubPackages(offer peerengine.Offer, held []peerengine.AcceptedHub, origin string) []string {
	if index := slices.IndexFunc(offer.Hubs, func(hub peerengine.OfferHub) bool { return hub.Origin == origin }); index >= 0 {
		return offer.Hubs[index].Packages
	}
	if index := slices.IndexFunc(held, func(hub peerengine.AcceptedHub) bool { return hub.Origin == origin }); index >= 0 {
		return held[index].Packages
	}
	return nil
}

// terminalConfirm writes text and the prompt to stderr, reads one line from stdin and reports whether it is y or yes.
// A closed stdin reads as no.
func terminalConfirm(text string) (bool, error) {
	if _, err := fmt.Fprint(os.Stderr, text, confirmPrompt); err != nil {
		return false, err
	}
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false, err
	}
	answer := strings.ToLower(strings.TrimSpace(line))
	return answer == "y" || answer == "yes", nil
}

// stdioIsTerminal reports whether both in and errOut are terminals.
func stdioIsTerminal(in, errOut *os.File) bool {
	return term.IsTerminal(int(in.Fd())) && term.IsTerminal(int(errOut.Fd()))
}
