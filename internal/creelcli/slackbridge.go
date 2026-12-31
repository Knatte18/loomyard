// slackbridge.go holds the bridge that decides, for one hub, how an orch's posts reach other machines and Slack.

package creelcli

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/netstate"
	"github.com/Knatte18/loomyard/internal/slackengine"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/peerservice"
)

// slackBridge answers, for one hub, this machine's names, whether an orch may post to another machine,
// and whether a post to the hub's relay reaches Slack.
// It also wakes this machine's peer links for a posted message.
// Every call reads its inputs afresh, so a pressed button, a new token or a new link applies at the next post.
type slackBridge struct {
	geometry func() (slackengine.Geometry, error)
	// beams returns the slugs of the hub's beams.
	beams func() ([]string, error)
	// names returns this machine's current name and its former names.
	names func() (string, []string, error)
	// peerDirs returns the directories of this machine's peer link, whose meeting record says which links carry mail.
	peerDirs func() (peerengine.Dirs, error)
	// hubPathOf returns the path of the one hub on this machine that recorded a shortname.
	hubPathOf func(shortname string) (string, error)
}

// newSlackBridge returns the bridge of the hub at hubPath.
func newSlackBridge(hubPath string) *slackBridge {
	return &slackBridge{
		geometry:  func() (slackengine.Geometry, error) { return hubgeom.SlackGeometry(hubPath) },
		beams:     func() ([]string, error) { return hubBeamSlugs(hubPath) },
		names:     machinename.Names,
		peerDirs:  netstate.PeerDirs,
		hubPathOf: HubPathOf,
	}
}

// hubBeamSlugs lists the slugs of the local beams of the hub at hubPath, and fails on a pair it cannot read.
func hubBeamSlugs(hubPath string) ([]string, error) {
	primeName := strings.TrimSuffix(filepath.Base(hubPath), fabriclayout.HubSuffix)
	prime, err := lymcwd.NamedWorktree(hubPath, primeName)
	if err != nil {
		return nil, err
	}
	// A beam missing from the list may not post as a beam, so no beam may be left out.
	pairs, err := hubgeom.LocalBeams(prime)
	if err != nil {
		return nil, err
	}
	slugs := make([]string, 0, len(pairs))
	for _, pair := range pairs {
		slugs = append(slugs, pair.Slug)
	}
	return slugs, nil
}

// Names returns this machine's current name and its former names.
func (b *slackBridge) Names() (string, []string, error) {
	return b.names()
}

// SendReady returns nil when orch may post to an orch of machine, and an error otherwise.
// Only the hub's own orch and the orches of its beams may post to another machine.
// None may while another hub on this machine has the hub's shortname.
// A peer link that carries mail to machine is enough without Slack.
// Otherwise the orch's Slack button must be on, and Slack must be configured.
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
	// A letter names its hub by shortname alone, so the answer to one from a shared shortname finds no hub.
	// Any other failed lookup says nothing about sharing, so it stops no post.
	if _, err := b.hubPathOf(geom.Shortname); errors.Is(err, hubregistry.ErrSharedShortname) {
		return err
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

// MachineMailPosted has this machine's open peer links look for the posted message at once.
// A failure is only logged, since each link also looks for messages on a timer.
func (b *slackBridge) MachineMailPosted() {
	dirs, err := b.peerDirs()
	if err == nil {
		err = peerservice.SignalMail(dirs)
	}
	if err != nil {
		logger.Warn("creel machine mail: the peer links are not woken for a post, so it goes out when a link next looks for mail", "error", err)
	}
}

// slackSendReady returns nil when the Slack relay may carry orch's mail across machines, and an error otherwise.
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

// meetings returns the meetings recorded on this machine's peer link,
// or the error of a meeting record that does not read.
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

// peerLinkStep returns the step that opens a peer link carrying mail to machine,
// worded from what the meeting record shows of it.
// found is false when the record holds no meeting of machine, and readErr is the error of a record that does not read.
func peerLinkStep(machine string, meeting peerservice.Meeting, found bool, readErr error) string {
	switch {
	case readErr != nil:
		return fmt.Sprintf("the peer link's meeting record does not read: %v; way forward: fix what it names, then post again", readErr)
	case !found:
		return fmt.Sprintf("the operator runs `lym peer join` on this machine and on %[1]s, from a shell outside any lym session, "+
			"unless both have joined; then run `lym peer start` on each machine whose peer service is not running, "+
			"and `lym peer list` shows the link to %[1]s", machine)
	case !meeting.Linked && meeting.Cause != "":
		return fmt.Sprintf("no link to %[1]s stands (%[2]s); run `lym peer list`, which shows the way forward", machine, meeting.Cause)
	case !meeting.Linked:
		return fmt.Sprintf("have %[1]s on with its peer service started by `lym peer start` there, and run `lym peer start` here, "+
			"which starts this machine's peer service unless it runs; `lym peer list` then shows whether %[1]s is linked", machine)
	}
	return fmt.Sprintf("the link to %s is open but takes no mail, and its meeting record holds one mail flag for both sides, "+
		"so it cannot name the side that carries none; update lym on both machines, and restart a peer service whose binary predates peer mail: "+
		"no lym verb restarts a running one, so the operator stops it, through its unit or its process, and runs `lym peer start`",
		machine)
}

// RelayPostReady reports whether the hub's relay runs for a post from sender.
// A refused post comes back as an error, and then the result is false.
// An orch thread counts as the orch of its worktree.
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

// relayUnreadable returns the error refusing a post to the Slack relay, naming what could not be read.
// Nothing then says whether the relay would post it, so the post is refused.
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
