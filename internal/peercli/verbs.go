// verbs.go runs the offer, approve, revoke, keep-off and serve verbs.
// Each guards its caller, calls peerengine and reports the result.

package peercli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/lymnet/farmcore"
	"github.com/Knatte18/lymnet/farmserve"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/spawn"
	"github.com/Knatte18/lymnet/sshdest"
)

// tailnetLookupBound bounds the wait for the tailnet address lookup.
const tailnetLookupBound = 5 * time.Second

const (
	// peerEnvelopeKey is the envelope key the peer verbs carry their result under.
	peerEnvelopeKey = "peer"
	// grantRefusalWayForward ends the refusal of a granting verb in a tent or under a strand.
	grantRefusalWayForward = "way forward: run the verb from a shell outside any lym session"
	// revokedRelayNote follows a revoke's failed key line removal: the relay refuses the peer already.
	revokedRelayNote = "; the relay already refuses the peer, since its forced command reads the record"
)

// outputErr prints the refusal of the verb named verb and returns its exit code.
func outputErr(out io.Writer, verb, message string) int {
	return output.Err(out, "lym peer "+verb+": "+message)
}

// refuseGrant returns a refusal when the process may not grant, and "" when it may.
// A tent bounds the grant on a tented machine; the strand check stops the plain form where there is no tent.
func refuseGrant(d deps) string {
	switch {
	case d.inTent():
		return "this process runs inside a tent, and this verb changes which work this machine takes or hands out, which is the operator's to decide; " +
			grantRefusalWayForward
	case d.strandName() != "":
		return "this process runs under a lym strand, and this verb changes which work this machine takes or hands out, which is the operator's to decide; " +
			grantRefusalWayForward
	}
	return ""
}

// policyNote returns the line a verb adds when its change reached the record alone, "" when nothing needs saying.
func policyNote(written peerengine.PolicyWrite) string {
	if written == peerengine.PolicyAwaitsSetup {
		return "the change is in the peer record alone, since this machine has no policy directory yet; " +
			"way forward: run `lym peer start`, which prints the root step that makes it and writes the policy file once it exists"
	}
	return ""
}

// setupNote returns the root steps this machine lacks after record changed, with the way forward, and "" when none lags.
// farmUserPending reads a farm-user machine that has not run `lym peer start` as one whose peer setup script lags.
func setupNote(d deps, dirs peerengine.Dirs, record peerengine.Record, farmUserPending bool) string {
	lacking, err := lackingRootSteps(d, dirs, record, farmUserPending)
	if err != nil {
		return "the root steps this machine lacks could not be read: " + err.Error() + "; " + startWayForward
	}
	if len(lacking) == 0 {
		return ""
	}
	return rootStepsNote(lacking) + "; " + startWayForward
}

// farmUserNote returns the notes of a verb that changed a farm-user machine's record, ending with the way forward.
// lead is a note the verb adds first, "" for none.
func farmUserNote(d deps, dirs peerengine.Dirs, record peerengine.Record, written peerengine.PolicyWrite, lead string) string {
	var notes []string
	for _, note := range []string{lead, policyNote(written), setupNote(d, dirs, record, true)} {
		if note != "" {
			notes = append(notes, note)
		}
	}
	return strings.Join(notes, "; ")
}

// farmDestination returns destination written as the farm user's ssh:// destination, with its host and port.
// A destination that names no host reads as a placeholder.
func farmDestination(destination string) string {
	endpoint, ok := sshdest.Parse(destination)
	if !ok {
		endpoint, ok = sshdest.Parse(lymdirs.FarmUserName + "@" + strings.TrimPrefix(destination, "ssh://"))
	}
	if !ok {
		return "ssh://" + lymdirs.FarmUserName + "@<host>:<port>"
	}
	return "ssh://" + lymdirs.FarmUserName + "@" + net.JoinHostPort(endpoint.Host, endpoint.Port)
}

// portWithoutScheme reports whether destination names a port without the ssh:// prefix.
// ssh reads such a port as part of the host name.
func portWithoutScheme(destination string) bool {
	if strings.HasPrefix(destination, "ssh://") {
		return false
	}
	_, _, err := net.SplitHostPort(destination[strings.LastIndex(destination, "@")+1:])
	return err == nil
}

// runOffer prints the offer token for peer and returns the exit code.
// A machine that serves names its own destination, which offerDestination builds, unless ssh names one.
// It refuses a destination that ssh does not reach as written.
// A machine with the farm user also refuses a destination that logs in as another user.
// It refuses one at another port than the record's as well.
// A sender matches gate.farm.ssh by user.
func runOffer(out io.Writer, d deps, peer, ssh string) int {
	dirs, err := d.dirs()
	if err != nil {
		return outputErr(out, "offer", err.Error())
	}
	machine, err := d.machine()
	if err != nil {
		return outputErr(out, "offer", err.Error()+"; way forward: set the name with lym machine name <name>")
	}
	record, err := peerengine.ReadRecord(dirs)
	if err != nil {
		return outputErr(out, "offer", err.Error())
	}
	farmUser := d.farmUser()
	mode := peerengine.ModeNone
	switch {
	case record.Mode == peerengine.ModeOwnUser:
		mode = peerengine.ModeOwnUser
	case farmUser:
		mode = peerengine.ModeFarmUser
	}
	if ssh != "" && (portWithoutScheme(ssh) || gateslot.CheckFarmSSH(ssh) != nil) {
		return outputErr(out, "offer", "ssh does not reach the destination "+ssh+" as written; way forward: pass --ssh "+farmDestination(ssh))
	}
	if mode == peerengine.ModeFarmUser && ssh != "" {
		endpoint, _ := sshdest.Parse(ssh)
		if endpoint.User != lymdirs.FarmUserName {
			return outputErr(out, "offer", "the destination "+ssh+" logs in as "+quoted(endpoint.User)+
				", and a sender matches the farm by the farm user; way forward: pass --ssh "+farmDestination(ssh))
		}
		if recorded := recordedPort(record); recorded != "" && endpoint.Port != recorded {
			return outputErr(out, "offer", "the destination "+ssh+" names port "+endpoint.Port+", while sshd's drop-in and the Windows port proxy hold port "+
				recorded+"; way forward: pass --ssh with port "+recorded+", or run `lym peer start --ssh-port "+endpoint.Port+"` to move the recorded port")
		}
	}
	if ssh == "" && mode != peerengine.ModeNone {
		if ssh, err = offerDestination(d, record, mode); err != nil {
			return outputErr(out, "offer", err.Error())
		}
	}
	token, err := peerengine.MakeOffer(dirs, peerengine.OfferRequest{
		Machine: machine, Peer: peer, SSH: ssh, Mode: mode, FarmUser: mode == peerengine.ModeFarmUser,
	})
	if err != nil {
		return outputErr(out, "offer", err.Error())
	}
	result := map[string]any{"offer": token, "mode": mode}
	if ssh != "" {
		result["ssh"] = ssh
	}
	if mode == peerengine.ModeFarmUser && ssh != "" {
		offered, err := peerengine.ReadRecord(dirs)
		if err != nil {
			return outputErr(out, "offer", err.Error())
		}
		if note := setupNote(d, dirs, offered, true); note != "" {
			result["note"] = note
		}
	}
	return output.Ok(out, map[string]any{peerEnvelopeKey: result})
}

// recordedPort returns the SSH port the record holds, or the port of the destination it names while it holds none.
// It returns "" when the record names neither.
func recordedPort(record peerengine.Record) string {
	if port, held := record.SetupPort(); held {
		return port
	}
	if endpoint, ok := sshdest.Parse(record.SSH); ok {
		return endpoint.Port
	}
	return ""
}

// offerDestination returns the SSH destination an offer of this machine names, as ssh://<user>@<host>:<port>.
// The user is the farm user in farm-user mode and the operator's login name in own-user mode.
// The host is the tailnet address when the machine has one, else its host name, and the port is the record's.
// It refuses a machine whose record holds no SSH port yet.
func offerDestination(d deps, record peerengine.Record, mode peerengine.Mode) (string, error) {
	port, recorded := record.SetupPort()
	if !recorded {
		return "", errors.New("this machine records no SSH port yet; way forward: run `lym peer start`, which records it")
	}
	login := lymdirs.FarmUserName
	if mode == peerengine.ModeOwnUser {
		var err error
		if login, err = d.operator(); err != nil {
			return "", err
		}
	}
	host, found := d.tailnet()
	if !found {
		var err error
		if host, err = d.hostName(); err != nil {
			return "", fmt.Errorf("resolve this machine's host name: %w; way forward: pass --ssh with this machine's destination", err)
		}
	}
	return "ssh://" + login + "@" + net.JoinHostPort(host, port), nil
}

// tailnetAddress returns this machine's tailnet IPv4 address, and false when it has none.
// It reads the address from `tailscale ip -4`, and a missing program or an answer with no IPv4 address reads as none.
func tailnetAddress() (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), tailnetLookupBound)
	defer cancel()
	answer, err := spawn.Output(spawn.Command(ctx, "tailscale", "ip", "-4"), "the tailnet address lookup")
	if err != nil {
		return "", false
	}
	for line := range strings.Lines(string(answer)) {
		if address, err := netip.ParseAddr(strings.TrimSpace(line)); err == nil && address.Is4() {
			return address.String(), true
		}
	}
	return "", false
}

// quoted returns text in double quotes, or "no user" for empty text.
func quoted(text string) string {
	if text == "" {
		return "no user"
	}
	return `"` + text + `"`
}

// runApprove records peer as approved and returns the exit code.
// It refuses inside a tent, under a strand and for a slot count below 1.
// Its result names the farm server's pool, the sum of the approved peers' caps.
// Beside it stands the default count for the machine's hardware threads.
// A pool above the threads is named in a note and never refused.
func runApprove(out io.Writer, d deps, peer, token string, hubs []string, slots int) int {
	if refusal := refuseGrant(d); refusal != "" {
		return outputErr(out, "approve", refusal)
	}
	if slots < 1 {
		return outputErr(out, "approve", "--slots must be 1 or more; way forward: pass --slots 1 or more")
	}
	dirs, err := d.dirs()
	if err != nil {
		return outputErr(out, "approve", err.Error())
	}
	machine, err := d.machine()
	if err != nil {
		return outputErr(out, "approve", err.Error()+"; way forward: set the name with lym machine name <name>")
	}
	farmUser := d.farmUser()
	record, written, err := peerengine.Approve(dirs, peerengine.Approval{
		Machine: machine, Peer: peer, Token: token, Hubs: hubs, Slots: slots, FarmUser: farmUser,
	})
	if err != nil {
		return outputErr(out, "approve", err.Error())
	}
	if err := peerengine.SyncLinkLine(dirs, peer); err != nil {
		return outputErr(out, "approve", linkLineRefusal(dirs, err, ""))
	}
	threads := d.threads()
	pool := record.Pool()
	result := map[string]any{
		"peers": len(record.Peers), "approved": peer,
		"pool_slots": pool, "default_slots": farmserve.DefaultSlots(threads), "threads": threads,
	}
	if pool > threads {
		result["pool_note"] = fmt.Sprintf("the approved peers' slots sum to %d, above this machine's %d hardware threads; "+
			"the farm server offers them all, and `lym peer approve <machine> --slots <n>` lowers a peer's cap", pool, threads)
	}
	if note := farmUserNote(d, dirs, record, written, ""); note != "" {
		result["note"] = note
	}
	return output.Ok(out, map[string]any{peerEnvelopeKey: result})
}

// runRevoke removes peer and returns the exit code.
func runRevoke(out io.Writer, d deps, peer string) int {
	dirs, err := d.dirs()
	if err != nil {
		return outputErr(out, "revoke", err.Error())
	}
	approved, err := peerengine.ReadRecord(dirs)
	if err != nil {
		return outputErr(out, "revoke", err.Error())
	}
	if !slices.ContainsFunc(approved.Peers, func(candidate peerengine.Peer) bool { return candidate.Name == peer }) {
		// A revoke whose line removal failed leaves the peer out of the record, so its repeat would be refused before the file.
		held, err := peerengine.HasLinkLine(dirs, peer)
		if err != nil {
			return outputErr(out, "revoke", err.Error())
		}
		if held {
			if err := peerengine.SyncLinkLine(dirs, peer); err != nil {
				return outputErr(out, "revoke", linkLineRefusal(dirs, err, revokedRelayNote))
			}
			return output.Ok(out, map[string]any{peerEnvelopeKey: map[string]any{
				"revoked": peer,
				"note":    "peer " + peer + " was no longer approved on this machine; its relay key line is removed from " + dirs.AuthorizedKeys,
			}})
		}
	}
	farmUser := d.farmUser()
	record, written, err := peerengine.Revoke(dirs, peer, farmUser)
	if err != nil {
		return outputErr(out, "revoke", err.Error())
	}
	if err := peerengine.SyncLinkLine(dirs, peer); err != nil {
		return outputErr(out, "revoke", linkLineRefusal(dirs, err, revokedRelayNote))
	}
	result := map[string]any{"revoked": peer}
	if farmUser {
		result["note"] = farmUserNote(d, dirs, record, written,
			"the peer's ports stay parked until this machine's next boot after the drop-in's root step, "+
				"and a forward the peer holds ends within a minute")
	}
	return output.Ok(out, map[string]any{peerEnvelopeKey: result})
}

// runKeepOff keeps the language row off this machine, or with remove lets it run here again, and returns the exit code.
// It refuses inside a tent and under a strand, for both forms, and a row the language table does not name.
func runKeepOff(out io.Writer, d deps, row string, remove bool) int {
	if refusal := refuseGrant(d); refusal != "" {
		return outputErr(out, "keep-off", refusal)
	}
	languages := langtable.Shipped()
	if _, known := languages.Lookup(row); !known && row != farmcore.KeepOffAll {
		return outputErr(out, "keep-off", fmt.Sprintf("%q is not a language row; way forward: name one of %s, or %s for every row",
			row, strings.Join(languages.Names(), ", "), farmcore.KeepOffAll))
	}
	dirs, err := d.dirs()
	if err != nil {
		return outputErr(out, "keep-off", err.Error())
	}
	farmUser := d.farmUser()
	record, written, err := peerengine.SetKeptOff(dirs, row, remove, farmUser)
	if err != nil {
		return outputErr(out, "keep-off", err.Error())
	}
	result := map[string]any{"kept_off": keptOffOf(record)}
	if note := joinNotes(policyNote(written), setupNote(d, dirs, record, false)); note != "" {
		result["note"] = note
	}
	return output.Ok(out, map[string]any{peerEnvelopeKey: result})
}

// joinNotes returns the notes that hold something, joined by semicolons, and "" when none does.
func joinNotes(notes ...string) string {
	var held []string
	for _, note := range notes {
		if note != "" {
			held = append(held, note)
		}
	}
	return strings.Join(held, "; ")
}

// keptOffOf returns the rows the record keeps off, an empty list when it keeps none.
func keptOffOf(record peerengine.Record) []string {
	if record.KeptOff == nil {
		return []string{}
	}
	return record.KeptOff
}

// runServe switches whether this machine takes new work from its peers and returns the exit code.
// Switching on refuses inside a tent and under a strand; ownUser records the own-user mode.
func runServe(out io.Writer, d deps, on, ownUser bool) int {
	verb := "serve off"
	if on {
		verb = "serve on"
		if refusal := refuseGrant(d); refusal != "" {
			return outputErr(out, verb, refusal)
		}
	}
	dirs, err := d.dirs()
	if err != nil {
		return outputErr(out, verb, err.Error())
	}
	mode := peerengine.ModeNone
	offerNote := ""
	if ownUser {
		mode = peerengine.ModeOwnUser
		before, err := peerengine.ReadRecord(dirs)
		if err != nil {
			return outputErr(out, verb, err.Error())
		}
		if on && before.Mode != peerengine.ModeOwnUser && len(before.Peers) > 0 {
			machine, err := d.machine()
			if err != nil {
				return outputErr(out, verb, err.Error()+"; way forward: set the name with lym machine name <name>")
			}
			offerNote = ownUserOfferNote(before, machine)
		}
	}
	record, written, err := peerengine.SetServing(dirs, on, mode, d.farmUser())
	if err != nil {
		return outputErr(out, verb, err.Error())
	}
	result := map[string]any{"serving": on}
	if note := joinNotes(policyNote(written), setupNote(d, dirs, record, false), offerNote); note != "" {
		result["note"] = note
	}
	return output.Ok(out, map[string]any{peerEnvelopeKey: result})
}

// ownUserOfferNote returns the note of a switch to own-user serving.
// It names, for each peer of before, the two commands that replace its entry with one of the new mode.
// It returns "" when before already serves as its own user or holds no peer.
func ownUserOfferNote(before peerengine.Record, machine string) string {
	if before.Mode == peerengine.ModeOwnUser || len(before.Peers) == 0 {
		return ""
	}
	steps := make([]string, 0, len(before.Peers))
	for _, peer := range before.Peers {
		steps = append(steps, "for "+peer.Name+" run `lym peer offer "+peer.Name+"` here and `lym peer approve "+machine+
			" --offer <token>` there")
	}
	lead := "this machine now serves as its own user, so each peer needs a new offer that names that mode: "
	if _, held := before.SetupPort(); !held {
		lead += "first run `lym peer start` here, which records the SSH port an offer names; then "
	}
	return lead + strings.Join(steps, "; ") + "; the approval replaces the peer's entry and its mode, and it repeats the --hubs and --slots given there before, " +
		"since an approval without them drops the hubs and resets the cap"
}

// linkLineRefusal returns the refusal of a verb whose record change went through and whose relay key line did not.
// extra is a sentence the verb adds after the cause, "" for none.
func linkLineRefusal(dirs peerengine.Dirs, err error, extra string) string {
	return "the peer record did change, but the relay key line in " + dirs.AuthorizedKeys + " could not be updated: " + err.Error() +
		extra + "; way forward: fix the cause, then run the same command again"
}
