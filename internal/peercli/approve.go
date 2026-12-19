// approve.go runs the approve verb.
// Every approval shows the pairing code, the hubs and the slot cap at a terminal.
// It records the peer on the operator's yes.

package peercli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/term"

	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/lymnet/farmserve"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/peerengine"
)

const (
	// confirmPrompt ends the text an approval shows, and asks for the one yes.
	confirmPrompt = "Approve? [y/N] "
	// hubChoicePrompt ends the question that asks which hubs to admit.
	hubChoicePrompt = "Hubs to admit, by number such as 1,2; empty takes those marked default: "
	// slotsPrompt ends the question that asks for the slot cap.
	slotsPrompt = "Slots, or Enter to keep the figure shown: "
	// hubsWayForward names the flag that names the hubs on the command line.
	hubsWayForward = "name the hubs to admit with --hubs <origin>[,<origin>...]"
)

// noReleaseTravelsNote says what an approval leaves undone while neither machine trusts a release key.
const noReleaseTravelsNote = "neither machine trusts a release key, so no release travels between the two until both trust one key; " +
	"`lym machine release trust` or a new approval after one side has made a key gives it"

// approveRequest is what the approve command line names.
type approveRequest struct {
	// peer is the machine to approve.
	peer string
	// token is the --offer token, empty when the flag is not given.
	token string
	// hubs are the --hubs origins, and hubsGiven reports that the flag is given.
	hubs      []string
	hubsGiven bool
	// slots is the --slots cap, and slotsGiven reports that the flag is given.
	slots      int
	slotsGiven bool
}

// approvalSubject is the peer's side of an approval.
type approvalSubject struct {
	// offer is the token's offer, the pending offer, or the approved peer's entry for a change of an approved peer.
	offer peerengine.Offer
	// offered reports that offer comes from a token or the pending store, not from the record.
	offered bool
	// pendingDigest is the digest of the pending offer, empty for a token or a change.
	pendingDigest string
}

// runApprove records peer as approved after the operator's yes at a terminal, and returns the exit code.
// It approves the --offer token, else the peer's one pending offer, else changes an approved peer's hubs and slots.
// Every form shows the pairing code both machines derive, the hubs by origin with their OS packages and the slot cap.
// With no --hubs it lists the candidate hubs and asks which to admit, every one but those declined before by default.
// With no --slots it shows this machine's slot capacity and asks the operator to keep it or type another cap.
// It refuses inside a tent, under a strand, with no terminal, for a slot count below 1 and for an approval of no hub.
// The refusal with no terminal names --hubs and --slots when the command line lacks them.
// It names the slots verb too when the approval changes no more than an approved peer's slot cap.
// Its result names the farm server's pool, the sum of the approved peers' caps, beside that slot capacity when it reads.
// A pool above the threads is named in a note and never refused.
func runApprove(out io.Writer, d deps, request approveRequest) int {
	if refusal := refuseGrant(d); refusal != "" {
		return outputErr(out, "approve", refusal)
	}
	if request.slotsGiven && request.slots < 1 {
		return outputErr(out, "approve", "--slots must be 1 or more; way forward: pass --slots 1 or more, or leave it out to be asked")
	}
	if !d.terminal() {
		var missing []string
		if !request.hubsGiven {
			missing = append(missing, "--hubs <origin>[,<origin>...]")
		}
		if !request.slotsGiven {
			missing = append(missing, "--slots <count>")
		}
		wayForward := "way forward: run the verb in a terminal"
		if len(missing) > 0 {
			wayForward += ", naming " + strings.Join(missing, " and ") + " or answering its questions for them"
		}
		return outputErr(out, "approve", "the approval shows the pairing code and asks for the operator's yes at a terminal, "+
			"and this process has none; "+wayForward+slotsOnlyWayForward(d, request))
	}
	dirs, err := d.dirs()
	if err != nil {
		return outputErr(out, "approve", err.Error())
	}
	machine, err := d.machine()
	if err != nil {
		return outputErr(out, "approve", err.Error()+"; way forward: set the name with lym machine name <name>")
	}
	record, err := peerengine.ReadRecord(dirs)
	if err != nil {
		return outputErr(out, "approve", err.Error())
	}
	subject, refusal := subjectOf(dirs, record, machine, request)
	if refusal != "" {
		return outputErr(out, "approve", refusal)
	}

	own, err := peerengine.BuildOffer(dirs, peerengine.OfferRequest{Machine: machine, Peer: request.peer})
	if err != nil {
		return outputErr(out, "approve", err.Error())
	}
	code, err := peerengine.PairingCode(own, subject.offer)
	if err != nil {
		return outputErr(out, "approve", err.Error()+"; way forward: run `lym peer offer "+machine+"` on "+request.peer+
			" after the release keys agree, and approve with its token as --offer")
	}
	accepted, revoked := heldHubs(record, subject.offer, d.farmUser())
	hubs, refusal := admittedHubs(d, record, subject, request, accepted, revoked)
	if refusal != "" {
		return outputErr(out, "approve", refusal)
	}
	// With --slots the capacity is only reported, so a failed read leaves it 0 and refuses nothing.
	capacity, source, err := slotCapacity(d)
	if err != nil && !request.slotsGiven {
		return outputErr(out, "approve", err.Error()+"; way forward: pass --slots with the cap")
	}
	slots := request.slots
	if !request.slotsGiven {
		if slots, refusal = askedSlots(d, request.peer, capacity, source); refusal != "" {
			return outputErr(out, "approve", refusal)
		}
	}
	_, trusting, err := lymrelease.Trusted(dirs.Release)
	if err != nil {
		return outputErr(out, "approve", "read the release key this machine trusts: "+err.Error())
	}
	pins := subject.offered && !trusting && subject.offer.ReleaseKey != ""

	shown := accepted
	if revoked {
		// A revoked peer's hubs keep no packages, so the text shows none for them.
		shown = make([]peerengine.AcceptedHub, len(accepted))
		for i, hub := range accepted {
			shown[i] = peerengine.AcceptedHub{Origin: hub.Origin}
		}
	}
	// Only a change of an approved peer gives a declined hub its packages back.
	var declined []peerengine.DeclinedHub
	if !subject.offered {
		declined = declinedHubs(record, request.peer)
	}
	yes, err := d.confirm(approvalText(code, subject.offer, hubs, slots, pins, shown, declined))
	if err != nil {
		return outputErr(out, "approve", "read the operator's answer: "+err.Error())
	}
	if !yes {
		return outputErr(out, "approve", "the answer was not yes, so nothing changed; way forward: run `lym peer approve "+request.peer+"` again to be asked again")
	}

	approved, written, err := peerengine.Approve(dirs, peerengine.Approval{
		Machine: machine, Peer: request.peer, Token: request.token, Pending: subject.pendingDigest != "", PendingDigest: subject.pendingDigest,
		Hubs: hubs, Slots: slots, FarmUser: d.farmUser(),
	})
	if err != nil {
		return outputErr(out, "approve", approvalFailure(dirs, approved, request.peer, err))
	}
	if err := peerengine.SyncLinkLine(dirs, request.peer); err != nil {
		return outputErr(out, "approve", linkLineRefusal(dirs, err, ""))
	}
	result := approvedResult(d, dirs, approved, written, request.peer, capacity)
	result["pairing_code"] = code
	switch {
	case pins:
		result["pinned_release_key"] = subject.offer.ReleaseKey
	case subject.offered && !trusting && subject.offer.ReleaseKey == "":
		result["release_note"] = noReleaseTravelsNote
	}
	return output.Ok(out, map[string]any{peerEnvelopeKey: result})
}

// slotsOnlyWayForward returns the way forward to the slots verb that the refusal with no terminal adds.
// It returns "" when the approval may change more than the slot cap.
// It names the verb for a peer the record approves that has no pending offer, and only with no --offer token.
// --hubs must be left out or name the hubs accepted already, and --slots must be left out or differ from the cap held.
// State that cannot be read adds nothing, since the refusal stands without it.
func slotsOnlyWayForward(d deps, request approveRequest) string {
	if request.token != "" {
		return ""
	}
	dirs, err := d.dirs()
	if err != nil {
		return ""
	}
	record, err := peerengine.ReadRecord(dirs)
	if err != nil {
		return ""
	}
	index := slices.IndexFunc(record.Peers, func(held peerengine.Peer) bool { return held.Name == request.peer })
	if index < 0 {
		return ""
	}
	if pending, err := peerengine.PendingOffers(dirs, request.peer, time.Now()); err != nil || len(pending) > 0 {
		return ""
	}
	approved := record.Peers[index]
	if request.slotsGiven && request.slots == approved.Slots {
		return ""
	}
	if request.hubsGiven {
		var named, accepted []string
		for _, origin := range request.hubs {
			named = append(named, peerengine.StripOriginCredentials(strings.TrimSpace(origin)))
		}
		for _, hub := range approved.Hubs {
			accepted = append(accepted, hub.Origin)
		}
		slices.Sort(named)
		slices.Sort(accepted)
		if !slices.Equal(slices.Compact(named), accepted) {
			return ""
		}
	}
	count := "<count>"
	if request.slotsGiven {
		count = strconv.Itoa(request.slots)
	}
	return "; peer " + request.peer + " is approved already, so to change its slot cap alone run `lym peer slots " + request.peer + " " +
		count + "`, which takes --yes from a shell outside any lym session"
}

// subjectOf returns what the approval of request approves from, or the refusal with its way forward.
// A token names the offer.
// With none, the peer's one pending offer does, or the approved peer's entry while it has none pending.
func subjectOf(dirs peerengine.Dirs, record peerengine.Record, machine string, request approveRequest) (approvalSubject, string) {
	peer := request.peer
	if request.token != "" {
		offer, err := peerengine.ReadOffer(request.token)
		if err != nil {
			return approvalSubject{}, err.Error()
		}
		if offer.Machine != peer {
			return approvalSubject{}, fmt.Sprintf("the offer token comes from machine %s, not %s; way forward: "+
				"approve it under the name %s, or run a fresh `lym peer offer %s` on %s", offer.Machine, peer, offer.Machine, machine, peer)
		}
		return approvalSubject{offer: offer, offered: true}, ""
	}
	held, err := peerengine.PendingOffers(dirs, peer, time.Now())
	if err != nil {
		return approvalSubject{}, err.Error()
	}
	index := slices.IndexFunc(record.Peers, func(candidate peerengine.Peer) bool { return candidate.Name == peer })
	switch {
	case len(held) > 1:
		return approvalSubject{}, "peer " + peer + ": " + peerengine.ErrTwoPendingOffers.Error()
	case len(held) == 1:
		digest, err := held[0].Digest()
		if err != nil {
			return approvalSubject{}, err.Error()
		}
		return approvalSubject{offer: held[0].Offer, offered: true, pendingDigest: digest}, ""
	case index < 0:
		return approvalSubject{}, "peer " + peer + " has no pending offer on this machine; way forward: run `lym peer start` on both machines " +
			"so discovery exchanges the offers, or pass --offer with a token from `lym peer offer " + machine + "` run on " + peer
	}
	approved := record.Peers[index]
	return approvalSubject{offer: peerengine.Offer{Machine: approved.Name, PublicKey: approved.PublicKey, SSH: approved.SSH, Mode: approved.Mode}}, ""
}

// admittedHubs returns the origins the approval admits, or the refusal with its way forward.
// --hubs names them; without it the operator picks from the candidate hubs, all but those declined before by default.
// An approval that would leave the peer with no hub is refused.
func admittedHubs(
	d deps, record peerengine.Record, subject approvalSubject, request approveRequest, accepted []peerengine.AcceptedHub, revoked bool,
) ([]string, string) {
	noHub := "the approval would leave peer " + request.peer + " with no hub to run work for; way forward: " + hubsWayForward
	if request.hubsGiven {
		hubs := make([]string, 0, len(request.hubs))
		for _, origin := range request.hubs {
			hubs = append(hubs, peerengine.StripOriginCredentials(strings.TrimSpace(origin)))
		}
		if len(hubs) == 0 {
			return nil, noHub
		}
		return hubs, ""
	}
	candidates, defaults := hubChoices(record, subject, request.peer, accepted, revoked)
	if len(candidates) == 0 {
		return nil, "the offer names no hub and the peer has none accepted, so " + noHub
	}
	answer, err := d.ask(hubChoiceText(request.peer, candidates, defaults), hubChoicePrompt)
	if err != nil {
		return nil, "read the operator's answer: " + err.Error()
	}
	hubs, err := chosenHubs(answer, candidates, defaults)
	if err != nil {
		return nil, err.Error() + "; way forward: run the verb again and answer with numbers from the list, or " + hubsWayForward
	}
	if len(hubs) == 0 {
		return nil, noHub
	}
	return hubs, ""
}

// hubChoices returns the hubs the operator picks from and those an empty answer takes.
// From an offer they are the offer's hubs and the hubs accepted already, unless the approval revokes those;
// the default leaves out a hub the record lists as declined with the same packages.
// For a change of an approved peer they are its accepted hubs, taken by default, and its declined ones.
func hubChoices(
	record peerengine.Record, subject approvalSubject, peer string, accepted []peerengine.AcceptedHub, revoked bool,
) (candidates, defaults []string) {
	add := func(list []string, origin string) []string {
		if slices.Contains(list, origin) {
			return list
		}
		return append(list, origin)
	}
	if subject.offered {
		for _, hub := range subject.offer.Hubs {
			candidates = add(candidates, hub.Origin)
		}
		defaults = undeclinedHubs(subject.offer, record, peer)
		if !revoked {
			for _, hub := range accepted {
				candidates = add(candidates, hub.Origin)
				defaults = add(defaults, hub.Origin)
			}
		}
		return candidates, defaults
	}
	for _, hub := range accepted {
		candidates = add(candidates, hub.Origin)
		defaults = add(defaults, hub.Origin)
	}
	for _, hub := range declinedHubs(record, peer) {
		candidates = add(candidates, hub.Origin)
	}
	return candidates, defaults
}

// declinedHubs returns the hubs the record lists as declined for peer.
func declinedHubs(record peerengine.Record, peer string) []peerengine.DeclinedHub {
	if index := slices.IndexFunc(record.Peers, func(held peerengine.Peer) bool { return held.Name == peer }); index >= 0 {
		return record.Peers[index].Declined
	}
	return nil
}

// hubChoiceText returns the question that lists candidates by number and marks those in defaults.
func hubChoiceText(peer string, candidates, defaults []string) string {
	var text strings.Builder
	fmt.Fprintf(&text, "Which hubs may %s run work for on this machine?\n", peer)
	for i, origin := range candidates {
		mark := ""
		if slices.Contains(defaults, origin) {
			mark = " (default)"
		}
		fmt.Fprintf(&text, "  %d. %s%s\n", i+1, origin, mark)
	}
	return text.String()
}

// chosenHubs returns the candidates the answer names by number, in the answer's order, and defaults for an empty answer.
// Numbers are separated by commas or spaces; an answer that holds anything but numbers of the list is refused.
func chosenHubs(answer string, candidates, defaults []string) ([]string, error) {
	answer = strings.TrimSpace(answer)
	if answer == "" {
		return defaults, nil
	}
	var chosen []string
	for _, field := range strings.FieldsFunc(answer, func(r rune) bool { return r == ',' || unicode.IsSpace(r) }) {
		number, err := strconv.Atoi(field)
		if err != nil || number < 1 || number > len(candidates) {
			return nil, fmt.Errorf("the answer %q names no hub of the list: each part must be a number from 1 to %d", answer, len(candidates))
		}
		if origin := candidates[number-1]; !slices.Contains(chosen, origin) {
			chosen = append(chosen, origin)
		}
	}
	return chosen, nil
}

// slotCapacity returns this machine's slot capacity and the words that name its source.
// It is the largest retired gate.farm.slots a live hub's machine file still sets, the count the farm ran on before.
// With none it is the largest gate.slots of the live hubs.
// With no live hub it is the count that suits the hardware threads.
func slotCapacity(d deps) (int, string, error) {
	live, err := d.liveHubs()
	if err != nil {
		return 0, "", fmt.Errorf("read this machine's live hubs for its slot capacity: %w", err)
	}
	retired, slots := 0, 0
	for _, hub := range live {
		retired = max(retired, hub.RetiredFarmSlots)
		slots = max(slots, hub.Slots)
	}
	switch {
	case retired > 0:
		return retired, "the retired gate.farm.slots this machine's farm ran on", nil
	case slots > 0:
		return slots, "the largest gate.slots of this machine's live hubs", nil
	}
	return farmserve.DefaultSlots(d.threads()), "two per 16 of this machine's hardware threads", nil
}

// askedSlots shows capacity with its source and returns the cap the operator keeps with Enter or types instead.
// An answer that is no count of 1 or more is refused with its way forward.
func askedSlots(d deps, peer string, capacity int, source string) (int, string) {
	answer, err := d.ask(fmt.Sprintf("Slots: %s's runs may take at most %d at once, from %s.\n", peer, capacity, source), slotsPrompt)
	if err != nil {
		return 0, "read the operator's answer: " + err.Error()
	}
	answer = strings.TrimSpace(answer)
	if answer == "" {
		return capacity, ""
	}
	slots, err := strconv.Atoi(answer)
	if err != nil || slots < 1 {
		return 0, fmt.Sprintf("the answer %q is no slot count of 1 or more; way forward: run the verb again and answer with a count, or pass --slots <count>", answer)
	}
	return slots, ""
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
	declined := declinedHubs(record, peer)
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
// declined are the declined hubs whose packages the yes records again.
// When the yes pins the offer's release key, it holds that key too.
func approvalText(
	code string, offer peerengine.Offer, hubs []string, slots int, pins bool,
	held []peerengine.AcceptedHub, declined []peerengine.DeclinedHub,
) string {
	var text strings.Builder
	fmt.Fprintf(&text, "Approve machine %s to run work on this machine.\n", offer.Machine)
	fmt.Fprintf(&text, "Pairing code: %s\n", code)
	text.WriteString("The other machine must show the same code.\n")
	text.WriteString("Hubs it may run work for, with the OS packages its setup installs:\n")
	for _, origin := range hubs {
		packages := "none"
		if names := hubPackages(offer, held, declined, origin); len(names) > 0 {
			packages = strings.Join(names, ", ")
		}
		note := ""
		if !slices.ContainsFunc(offer.Hubs, func(hub peerengine.OfferHub) bool { return hub.Origin == origin }) &&
			slices.ContainsFunc(held, func(hub peerengine.AcceptedHub) bool { return hub.Origin == origin }) {
			note = " (accepted before, not in this offer)"
		}
		fmt.Fprintf(&text, "  %s: %s%s\n", origin, packages, note)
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

// hubPackages returns the packages of the hub with origin.
// They are the offer's when it lists the hub, else those of its accepted entry, else those of its declined one.
func hubPackages(offer peerengine.Offer, held []peerengine.AcceptedHub, declined []peerengine.DeclinedHub, origin string) []string {
	if index := slices.IndexFunc(offer.Hubs, func(hub peerengine.OfferHub) bool { return hub.Origin == origin }); index >= 0 {
		return offer.Hubs[index].Packages
	}
	if index := slices.IndexFunc(held, func(hub peerengine.AcceptedHub) bool { return hub.Origin == origin }); index >= 0 {
		return held[index].Packages
	}
	if index := slices.IndexFunc(declined, func(hub peerengine.DeclinedHub) bool { return hub.Origin == origin }); index >= 0 {
		return declined[index].Packages
	}
	return nil
}

// terminalAsk writes text and prompt to stderr, reads one line from in and returns it.
// A closed stdin reads as an empty line.
func terminalAsk(in *bufio.Reader, text, prompt string) (string, error) {
	if _, err := fmt.Fprint(os.Stderr, text, prompt); err != nil {
		return "", err
	}
	line, err := in.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return line, nil
}

// terminalConfirm asks text with the confirm prompt on in and reports whether the answer is y or yes.
// A closed stdin reads as no.
func terminalConfirm(in *bufio.Reader, text string) (bool, error) {
	line, err := terminalAsk(in, text, confirmPrompt)
	if err != nil {
		return false, err
	}
	answer := strings.ToLower(strings.TrimSpace(line))
	return answer == "y" || answer == "yes", nil
}

// stdioIsTerminal reports whether both in and errOut are terminals.
func stdioIsTerminal(in, errOut *os.File) bool {
	return term.IsTerminal(int(in.Fd())) && term.IsTerminal(int(errOut.Fd()))
}
