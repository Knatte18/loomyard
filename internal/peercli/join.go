// join.go runs `lym peer join`: the groundwork of a pairing, which names what each machine lacks and approves nothing.

package peercli

import (
	"context"
	"io"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/lymnet/farmserve"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/peerservice"
	"github.com/Knatte18/lymnet/tailnet"
)

// tokenFlowSentence names the pairings that discovery cannot make, which keep the offer token.
const tokenFlowSentence = "a machine off the tailnet, a tagged node or a second WSL distribution keeps the token flow: " +
	"`lym peer offer <this machine> --ssh …` on that machine and `lym peer approve <machine> --offer <token>` here"

// startHereLack is the lack of a machine whose peer service no `lym peer start` has started.
const startHereLack = "the peer service is not started; way forward: run `lym peer start` here"

// runJoin names what this machine and peer lack for a pairing, and returns the exit code.
// It refuses inside a tent, and runs under a strand.
// It starts the peer service only where a `lym peer start` has started it before, and approves nothing.
func runJoin(ctx context.Context, out io.Writer, d deps, peer string) int {
	if d.inTent() {
		return outputErr(out, "join", "this process runs inside a tent, and this verb may start the peer service; "+
			"way forward: run it from a shell outside the tent, or have the orch run it")
	}
	dirs, err := d.dirs()
	if err != nil {
		return outputErr(out, "join", err.Error())
	}
	machine, err := d.machine()
	if err != nil {
		return outputErr(out, "join", err.Error()+"; way forward: set the name with lym machine name <name>")
	}
	record, err := peerengine.ReadRecord(dirs)
	if err != nil {
		return outputErr(out, "join", err.Error())
	}
	pending, err := peerengine.PendingOffers(dirs, peer, time.Now())
	if err != nil {
		return outputErr(out, "join", err.Error())
	}
	meetings, err := peerservice.ReadMeetings(dirs)
	if err != nil {
		return outputErr(out, "join", err.Error())
	}
	lacking, err := lackingRootSteps(d, dirs, record, false)
	if err != nil {
		return outputErr(out, "join", err.Error())
	}

	here, there := joinLacks(record, pending, meetings, peer, d.discovers(ctx))
	service := "not started"
	if record.PeerService {
		units, err := d.units()
		if err != nil {
			return outputErr(out, "join", err.Error())
		}
		outcome, err := farmserve.UnitStarts{Units: units, Lym: dirs.Lym, StateDir: dirs.State}.PeerService(ctx)
		if err != nil {
			return outputErr(out, "join", err.Error())
		}
		service = "started"
		if outcome.Running {
			service = "running"
		}
	} else {
		here = append([]string{startHereLack}, here...)
	}
	if note := rootStepsNote(lacking); note != "" {
		here = append(here, note)
	}

	result := map[string]any{
		"peer_service": service, "here": nonNil(here), "there": nonNil(there),
		"approvals": joinApprovals(record, pending, meetings, machine, peer),
		"ask_there": "to ask " + peer + "'s orch to run `lym peer start` there, when its orch takes creel's machine mail: `lym creel post " +
			agentname.FormatMachineAddress(peer, "<shortname>:"+agentname.RoleOrch) + ` "lym peer start"` + "`; " +
			"<shortname> is the short name of the hub on that machine",
	}
	return output.Ok(out, map[string]any{peerEnvelopeKey: result})
}

// joinLacks returns what this machine and peer lack before an approval can link them.
// discovers says this machine runs discovery; when it does not, the token flow stands in place of a meeting.
func joinLacks(
	record peerengine.Record, pending []peerengine.PendingOffer, meetings []peerservice.Meeting, peer string, discovers bool,
) (here, there []string) {
	approved := slices.ContainsFunc(record.Peers, func(held peerengine.Peer) bool { return held.Name == peer })
	if discovers && !approved && len(pending) == 0 {
		here = append(here, "no pending offer of "+peer+" and no approval of it; discovery has not exchanged its offer yet")
	}
	met := slices.IndexFunc(meetings, func(meeting peerservice.Meeting) bool { return meeting.Machine == peer })
	switch {
	case met >= 0 && !meetings[met].Approves:
		there = append(there, peer+" does not approve this machine yet")
	case met < 0 && !discovers:
		there = append(there, "this machine does not discover, so the token flow stands in place of a meeting: "+
			"`lym peer offer <this machine> --ssh …` on "+peer+" and `lym peer approve "+peer+" --offer <token>` here")
	case met < 0:
		there = append(there, "no meeting with "+peer+" yet: run `lym peer start` on "+peer+"; "+
			"this machine cannot read whether "+peer+" discovers, and "+tokenFlowSentence)
	}
	return here, there
}

// joinApprovals returns the approvals the operator still gives, each as the command and the machine it runs on.
// This machine's approval is due while the record does not approve the peer, and while a pending offer of the peer waits.
func joinApprovals(
	record peerengine.Record, pending []peerengine.PendingOffer, meetings []peerservice.Meeting, machine, peer string,
) []string {
	approvals := []string{}
	approved := slices.ContainsFunc(record.Peers, func(held peerengine.Peer) bool { return held.Name == peer })
	if !approved || len(pending) > 0 {
		approvals = append(approvals, "the operator runs `lym peer approve "+peer+"` at a terminal on this machine")
	}
	if !slices.ContainsFunc(meetings, func(meeting peerservice.Meeting) bool { return meeting.Machine == peer && meeting.Approves }) {
		approvals = append(approvals, "the operator runs `lym peer approve "+machine+"` at a terminal on "+peer)
	}
	return approvals
}

// discoversHere reports whether this machine runs discovery.
// A WSL distribution does not, since only the other side dials it.
// Neither does a machine whose tailnet status does not read.
func discoversHere(ctx context.Context) bool {
	if peerservice.InWSL() {
		return false
	}
	status, err := tailnet.Read(ctx)
	return err == nil && status.Discovers()
}
