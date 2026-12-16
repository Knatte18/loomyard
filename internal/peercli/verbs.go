// verbs.go runs the offer, approve, revoke and serve verbs.
// Each guards its caller, calls peerengine and reports the result.

package peercli

import (
	"io"
	"net"
	"strings"

	"github.com/Knatte18/loomyard/internal/farmcore"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/peerengine"
)

const (
	// peerEnvelopeKey is the envelope key the peer verbs carry their result under.
	peerEnvelopeKey = "peer"
	// grantRefusalWayForward ends the refusal of a granting verb in a tent or under a strand.
	grantRefusalWayForward = "way forward: run the verb from a shell outside any lym session"
	// setupWayForward names the step that carries a record change to the farm user's policy file.
	setupWayForward = "way forward: the operator runs this machine's peer setup script"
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
		return "this process runs inside a tent, and this verb grants a peer access to this machine; " + grantRefusalWayForward
	case d.strandName() != "":
		return "this process runs under a lym strand, and this verb grants a peer access to this machine; " + grantRefusalWayForward
	}
	return ""
}

// policyNote returns the line a verb adds for how its change reached the policy, "" when nothing needs saying.
func policyNote(written peerengine.PolicyWrite) string {
	if written == peerengine.PolicyAwaitsSetup {
		return "the change is in the peer record alone, since this machine has no policy directory yet; " + setupWayForward
	}
	return ""
}

// farmDestination returns destination written as the farm user's ssh:// destination, with its host and port.
// A destination that names no host reads as a placeholder.
func farmDestination(destination string) string {
	endpoint, ok := farmcore.ParseDestination(destination)
	if !ok {
		endpoint, ok = farmcore.ParseDestination(lymdirs.FarmUserName + "@" + strings.TrimPrefix(destination, "ssh://"))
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
// It refuses a destination that ssh does not reach as written.
// On a machine with the farm user it refuses a destination that logs in as another user.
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
		if endpoint, _ := farmcore.ParseDestination(ssh); endpoint.User != lymdirs.FarmUserName {
			return outputErr(out, "offer", "the destination "+ssh+" logs in as "+quoted(endpoint.User)+
				", and a sender matches the farm by the farm user; way forward: pass --ssh "+farmDestination(ssh))
		}
	}
	token, err := peerengine.MakeOffer(dirs, peerengine.OfferRequest{Machine: machine, Peer: peer, SSH: ssh, Mode: mode})
	if err != nil {
		return outputErr(out, "offer", err.Error())
	}
	return output.Ok(out, map[string]any{peerEnvelopeKey: map[string]any{"offer": token, "mode": mode}})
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
	record, written, err := peerengine.Approve(dirs, peerengine.Approval{
		Machine: machine, Peer: peer, Token: token, Hubs: hubs, Slots: slots, FarmUser: d.farmUser(),
	})
	if err != nil {
		return outputErr(out, "approve", err.Error())
	}
	result := map[string]any{"peers": len(record.Peers), "approved": peer}
	if note := policyNote(written); note != "" {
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
	farmUser := d.farmUser()
	_, written, err := peerengine.Revoke(dirs, peer, farmUser)
	if err != nil {
		return outputErr(out, "revoke", err.Error())
	}
	result := map[string]any{"revoked": peer}
	var notes []string
	if farmUser {
		notes = append(notes, "the peer's key stays in the farm user's authorized_keys until the operator reruns the peer setup script, "+
			"and the forced command refuses the peer from now on")
	}
	if note := policyNote(written); note != "" {
		notes = append(notes, note)
	}
	if len(notes) > 0 {
		result["note"] = strings.Join(notes, "; ")
	}
	return output.Ok(out, map[string]any{peerEnvelopeKey: result})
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
	if ownUser {
		mode = peerengine.ModeOwnUser
	}
	_, written, err := peerengine.SetServing(dirs, on, mode, d.farmUser())
	if err != nil {
		return outputErr(out, verb, err.Error())
	}
	result := map[string]any{"serving": on}
	if note := policyNote(written); note != "" {
		result["note"] = note
	}
	return output.Ok(out, map[string]any{peerEnvelopeKey: result})
}
