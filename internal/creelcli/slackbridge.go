// slackbridge.go fills creel's MachineBridge seam for the hub the daemon serves.
// It reads the peer link's meeting record for the link route and the Slack engine for the relay route.

package creelcli

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/netstate"
	"github.com/Knatte18/loomyard/internal/slackengine"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/peerservice"
)

// slackBridge is creel's MachineBridge over one hub.
// It tells the daemon this machine's names and whether an orch may post to another machine.
// Such a post goes over a peer link that carries mail to that machine, or else through Slack.
// It also tells the daemon whether a post to the hub's relay program reaches Slack.
// Every call reads its inputs afresh, so a pressed button, a new token or a new link applies at the next post.
type slackBridge struct {
	// geometry reads the hub's Slack geometry.
	geometry func() (slackengine.Geometry, error)
	// beams lists the slugs of the hub's beams.
	beams func() ([]string, error)
	// names answers this machine's current name and its former names.
	names func() (string, []string, error)
	// peerDirs returns the directories of this machine's peer link, whose meeting record says which links carry mail.
	peerDirs func() (peerengine.Dirs, error)
}

// newSlackBridge returns the bridge of the hub at hubPath.
// It reads the hub's files, this machine's names and the current user's peer link.
func newSlackBridge(hubPath string) *slackBridge {
	return &slackBridge{
		geometry: func() (slackengine.Geometry, error) { return hubgeom.SlackGeometry(hubPath) },
		beams:    func() ([]string, error) { return hubBeamSlugs(hubPath) },
		names:    machinename.Names,
		peerDirs: netstate.PeerDirs,
	}
}

// hubBeamSlugs lists the slugs of the local beams of the hub at hubPath, read through the prime's dobby start.
func hubBeamSlugs(hubPath string) ([]string, error) {
	primeName := strings.TrimSuffix(filepath.Base(hubPath), fabriclayout.HubSuffix)
	prime, err := lymcwd.NamedWorktree(hubPath, primeName)
	if err != nil {
		return nil, err
	}
	pairs, err := hubgeom.DobbyStart(prime).Beams()
	if err != nil {
		return nil, err
	}
	slugs := make([]string, 0, len(pairs))
	for _, pair := range pairs {
		slugs = append(slugs, pair.Slug)
	}
	return slugs, nil
}

// Names answers this machine's current name and its former names.
func (b *slackBridge) Names() (string, []string, error) {
	return b.names()
}

// SendReady answers nil when orch may post to an orch of machine.
// It refuses an orch that is neither the hub's own nor a beam's, on either route.
// A peer link that carries mail to machine then lets the post through, and the Slack setup is not read.
// With no such link, or a meeting record that does not read, the Slack route decides:
// it refuses a button that is off and a machine or hub the Slack engine finds unconfigured.
// Such a refusal names its Slack step and the peer-link step the meeting record calls for.
func (b *slackBridge) SendReady(orch, machine string) error {
	geom, err := b.geometry()
	if err != nil {
		return err
	}
	hasButton, err := b.hasButton(geom.Shortname, orch)
	if err != nil {
		return err
	}
	if !hasButton {
		return fmt.Errorf("creel: only the hub's orch or a beam's orch posts to another machine, and %s is neither; "+
			"way forward: ask the hub's orch or a beam's orch to post it", orch)
	}
	meetings, readErr := b.meetings()
	if peerservice.MailMachines(meetings)[machine] {
		return nil
	}
	if err := slackSendReady(geom, orch); err != nil {
		meeting, found := meetingOf(meetings, machine)
		return fmt.Errorf("%w; or, to carry the mail without Slack: %s", err, peerLinkStep(machine, meeting, found, readErr))
	}
	return nil
}

// slackSendReady answers nil when the Slack relay may carry orch's mail across machines.
// It refuses a button that is off and a machine or hub the Slack engine finds unconfigured.
func slackSendReady(geom slackengine.Geometry, orch string) error {
	on, err := slackengine.ForwardingOn(geom.ForwardingPath, orch)
	if err != nil {
		return err
	}
	if !on {
		return fmt.Errorf("creel: the slack button of %s is off, so the Slack relay carries none of its mail across machines; "+
			"way forward: press the button on its status bar", orch)
	}
	_, _, err = slackengine.RequireConfigured(geom)
	return err
}

// meetings returns the meetings the peer service has recorded on this machine's peer link.
// It returns the error of a meeting record that does not read.
func (b *slackBridge) meetings() ([]peerservice.Meeting, error) {
	dirs, err := b.peerDirs()
	if err != nil {
		return nil, err
	}
	return peerservice.ReadMeetings(dirs)
}

// meetingOf returns the meeting of machine among meetings, and found false when they hold none.
func meetingOf(meetings []peerservice.Meeting, machine string) (peerservice.Meeting, bool) {
	at := slices.IndexFunc(meetings, func(meeting peerservice.Meeting) bool { return meeting.Machine == machine })
	if at < 0 {
		return peerservice.Meeting{}, false
	}
	return meetings[at], true
}

// tentedPeerVerbs names who runs the peer verbs for a sender inside a tent, where they refuse.
const tentedPeerVerbs = "`lym peer join` and `lym peer start` refuse inside a tent, so a tented sender asks the operator to run them"

// peerLinkStep words the step that opens a peer link carrying mail to machine, from what the meeting record shows of it.
// found is false when the record holds no meeting of machine, and readErr is the error of a record that does not read.
func peerLinkStep(machine string, meeting peerservice.Meeting, found bool, readErr error) string {
	switch {
	case readErr != nil:
		return fmt.Sprintf("the peer link's meeting record does not read: %v; way forward: fix what it names, then post again", readErr)
	case !found || !meeting.Approves:
		return fmt.Sprintf("the operator runs `lym peer approve` at a terminal on each machine that does not yet approve the other: "+
			"here when `lym peer list` lists no approval of %[1]s, and on %[1]s for this machine unless %[1]s already approves it, "+
			"which this machine cannot read without a meeting; when this machine already approves %[1]s, run `lym peer join %[1]s`, "+
			"which names whether this machine's peer service is started and whether this machine discovers %[1]s or needs the token flow; %[2]s",
			machine, tentedPeerVerbs)
	case !meeting.Linked:
		return fmt.Sprintf("the operator runs `lym peer approve %[1]s` at a terminal here when `lym peer list` lists no approval of %[1]s; "+
			"otherwise have %[1]s on with its peer service started by `lym peer start` there, and this machine's own peer service started: "+
			"run `lym peer join %[1]s`, then `lym peer start` here when it reports `not started`; %[2]s",
			machine, tentedPeerVerbs)
	}
	return fmt.Sprintf("the link to %s is open but takes no mail, and its meeting record holds one mail flag for both sides, "+
		"so it cannot name the side that carries none; update lym on both machines, and restart a peer service whose binary predates peer mail: "+
		"no lym verb restarts a running one, so the operator stops it, through its unit or its process, and runs `lym peer start`; %s",
		machine, tentedPeerVerbs)
}

// RelayPostReady answers whether the hub's relay runs, for a post from sender to the relay's program.
// It refuses the senders whose mail the relay drops unposted:
// one that is no orch strand, an orch of neither the hub nor a beam, and an orch whose slack button is off.
// An orch thread counts as the orch of its worktree.
// Each refusal names its way forward.
// A read that fails refuses the post too, with a way forward.
// The daemon then cannot tell whether the relay would post it.
func (b *slackBridge) RelayPostReady(sender string) (bool, error) {
	geom, err := b.geometry()
	if err != nil {
		return false, relayUnreadable("the hub's Slack geometry", err)
	}
	if !creelengine.IsOrchStrand(sender) {
		return false, fmt.Errorf("creel: the Slack relay posts only an orch's mail and %s is no orch, so it would drop this post; "+
			"way forward: report the text in your pane, or ask your orch to post it", sender)
	}
	orch, err := agentname.Format(geom.Shortname, agentname.TaskSlug(sender), agentname.RoleOrch)
	if err != nil {
		return false, relayUnreadable("the orch name of "+sender, err)
	}
	hasButton, err := b.hasButton(geom.Shortname, orch)
	if err != nil {
		return false, relayUnreadable("the hub's beam listing", err)
	}
	if !hasButton {
		return false, fmt.Errorf("creel: %s has no slack button, so the Slack relay drops its mail; "+
			"way forward: report the text in your pane, or ask the hub's orch or a beam's orch to post it", orch)
	}
	on, err := slackengine.ForwardingOn(geom.ForwardingPath, orch)
	if err != nil {
		return false, relayUnreadable("the forwarding record", err)
	}
	if !on {
		return false, fmt.Errorf("creel: the slack button of %s is off, so the Slack relay drops its mail; "+
			"way forward: press the button on its status bar, or report the text in your pane", orch)
	}
	live, err := slackengine.RelayLive(geom)
	if err != nil {
		return false, relayUnreadable("the relay's lock", err)
	}
	return live, nil
}

// relayUnreadable refuses a post to the Slack relay because what could not be read.
// Nothing then says whether the relay would post it.
func relayUnreadable(what string, err error) error {
	return fmt.Errorf("creel: could not read %s, so the post to the Slack relay is refused: %w; "+
		"way forward: run lym slack status, or report the text in your pane", what, err)
}

// hasButton reports whether orch is the orch of the hub with shortname or the orch of one of its beams.
func (b *slackBridge) hasButton(shortname, orch string) (bool, error) {
	prime, err := agentname.Format(shortname, "", agentname.RoleOrch)
	if err != nil {
		return false, err
	}
	if orch == prime {
		return true, nil
	}
	slugs, err := b.beams()
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(slugs, func(slug string) bool {
		beamOrch, err := agentname.Format(shortname, slug, agentname.RoleOrch)
		return err == nil && beamOrch == orch
	}), nil
}
