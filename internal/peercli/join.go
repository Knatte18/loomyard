// join.go runs `lym peer join`: the operator's verb that opts this machine in and records its role.

package peercli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/slackengine"
	"github.com/Knatte18/lymnet/farmserve"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/peerservice"
)

const (
	// sendFlag is the join verb's flag that lets this machine's hubs send tier runs.
	sendFlag = "send"
	// relayFlag is the join verb's flag that has this machine connect two of its peers that have no link of their own.
	relayFlag = "relay"
	// farmForFlag is the join verb's flag that names the senders this machine runs tier runs for.
	farmForFlag = "farm-for"
	// trustOrchFlag is the join verb's flag that names the machines whose orch this machine trusts.
	trustOrchFlag = "trust-orch"
	// farmForAll is the farm-for value that covers every linked sender.
	farmForAll = "all"
	// noMachines is the farm-for and trust-orch value that empties the list.
	noMachines = "none"
	// sshFlag is the join verb's flag that names the SSH destination of a machine to link over the operator's login.
	sshFlag = "ssh"
	// joinAgain is how the operator repeats a join.
	joinAgain = "run `lym peer join` again with the same flags"
	// restartOutsideNote follows a join that found the peer service outside its unit.
	restartOutsideNote = "the peer service runs outside its unit, so the join did not restart it; " +
		"way forward: run `pkill -f 'lym farm peer-service'` and then `lym peer start`"
)

// joinRequest is what the join command line names.
type joinRequest struct {
	// send, relay, farmFor and trustOrch are nil when their flag is not given.
	send      *bool
	relay     *bool
	farmFor   *peerengine.FarmFor
	trustOrch *[]string
	// slots is the --slots pool, and slotsGiven reports that the flag is given.
	slots      int
	slotsGiven bool
	ownUser    bool
	// ssh is the --ssh destination, empty when the flag is not given.
	ssh string
	// found is the machine of the local network the join names, nil when it names none.
	found *foundMachine
}

// farmForOf returns the senders the values of --farm-for name.
func farmForOf(values []string) *peerengine.FarmFor {
	if slices.Equal(values, []string{farmForAll}) {
		return &peerengine.FarmFor{All: true}
	}
	return &peerengine.FarmFor{Machines: listedMachines(values)}
}

// listedMachines returns the machines the values of a list flag name, none for the value "none".
func listedMachines(values []string) []string {
	if slices.Equal(values, []string{noMachines}) {
		return []string{}
	}
	return values
}

// releasePin is the release key a join pins and a machine that named it; the zero releasePin pins none.
type releasePin struct {
	machine string
	key     string
}

// runJoin opts this machine in and records its role after the operator's yes at a terminal, and returns the exit code.
// It asks the machines of the tailnet who they are before its question.
// On a machine that trusts no release key, it pins the one key they name.
// It refuses under a strand, with no terminal and for a slot count below 1.
// It also refuses a name that is neither linked nor among the machines that answered.
// On a machine that awaits its Windows script the join records the role and names the script, and starts nothing.
// It asks no machine there, so a list that names a machine not linked yet records nothing until the script has run.
// With an SSH destination it also links the machine behind it, which counts as found.
// So it does with a machine found on the local network, whose host key the operator confirms first.
func runJoin(ctx context.Context, out io.Writer, d deps, request joinRequest) int {
	if refusal := refuseGrant(d); refusal != "" {
		return outputErr(out, "join", refusal)
	}
	if !d.terminal() {
		return outputErr(out, "join", "the join asks for the operator's yes at a terminal, and this process has none; "+
			"way forward: run `lym peer join` in a terminal outside any lym session")
	}
	if request.slotsGiven && request.slots < 1 {
		return outputErr(out, "join", "--slots must be 1 or more; way forward: pass --slots 1 or more, or leave it out")
	}
	if request.found != nil && request.ssh != "" {
		return outputErr(out, "join", "a join links one machine, and this one names a machine and --ssh; way forward: pass only one of the two")
	}
	dirs, err := d.dirs()
	if err != nil {
		return outputErr(out, "join", err.Error())
	}
	record, err := peerengine.ReadRecord(dirs)
	if err != nil {
		return outputErr(out, "join", err.Error())
	}
	change := peerengine.JoinRequest{
		Send: request.send, Relay: request.relay, FarmFor: request.farmFor, TrustOrch: request.trustOrch,
		Slots: request.slots, OwnUser: request.ownUser, FarmUser: d.farmUser(),
	}
	awaiting, err := awaitsWindowsScript(d, dirs, record, request.ownUser)
	if err != nil {
		return outputErr(out, "join", err.Error())
	}
	machine, err := d.machine()
	if err != nil {
		return outputErr(out, "join", err.Error()+"; way forward: set the name with lym machine name <name>")
	}
	login, announced := sshLogin{destination: request.ssh}, ""
	if request.found != nil {
		if login, err = loginTo(ctx, d, dirs, record, *request.found); err != nil {
			return outputErr(out, "join", err.Error())
		}
		announced = request.found.name
	}
	var found []peerservice.Found
	roundErr := errTailnetUnread
	if !awaiting {
		found, roundErr = d.askRound(ctx, dirs, machine)
	}
	_, trusting, err := lymrelease.Trusted(dirs.Release)
	if err != nil {
		return outputErr(out, "join", "read the release key this machine trusts: "+err.Error())
	}
	if change.Slots == 0 && record.Slots == 0 {
		if change.Capacity, _, err = slotCapacity(d); err != nil {
			return outputErr(out, "join", err.Error()+"; way forward: pass --slots with the pool")
		}
	}
	if login.destination != "" {
		return runJoinOverSSH(ctx, out, d, sshJoin{
			dirs: dirs, record: record, change: change, machine: machine, login: login, announced: announced,
			found: found, roundErr: roundErr, trusting: trusting, awaiting: awaiting,
		})
	}
	if change.Found, err = namedFound(record, found, change); err != nil {
		if awaiting {
			farm := request.farmFor != nil && (request.farmFor.All || len(request.farmFor.Machines) > 0)
			return runJoinNamingUnread(ctx, out, d, dirs, farm)
		}
		return outputErr(out, "join", err.Error())
	}
	var pin releasePin
	if !trusting {
		pin.machine, pin.key, _ = releaseKeyOf(found)
	}
	after, dropped, err := record.Joining(change)
	if err != nil {
		return outputErr(out, "join", err.Error())
	}
	text := joinText(record, after, dropped) + foundText(found, roundErr)
	if !trusting {
		text += releaseKeyText(found)
	}
	if awaiting {
		text += awaitingText
	}
	yes, err := d.confirm(text + slackText(d, after, found))
	if err != nil {
		return outputErr(out, "join", "read the operator's answer: "+err.Error())
	}
	if !yes {
		return outputErr(out, "join", "the answer was not yes, so nothing changed; way forward: "+joinAgain+" to be asked again")
	}
	return recordJoin(ctx, out, d, dirs, change, pin, awaiting)
}

// errTailnetUnread is why a machine that awaits its Windows script asks no machine of the tailnet.
var errTailnetUnread = errors.New("this machine reads the tailnet only once its Windows script has run")

// awaitingText is what the join's question says on a machine that awaits its Windows script.
const awaitingText = "The role takes effect once the setup scripts this join names have run.\n"

// awaitsWindowsScript reports whether this machine reads the tailnet only once its Windows script has run.
// That is a WSL distribution with no tailscale of its own, outside own-user mode, that no such script feeds yet.
// ownUser says the join sets own-user mode.
// In a session with no distribution name, which the script needs, it returns the refusal.
func awaitsWindowsScript(d deps, dirs peerengine.Dirs, record peerengine.Record, ownUser bool) (bool, error) {
	distro, inWSL := d.wsl()
	if !inWSL || d.ownTailscale() || record.Mode == peerengine.ModeOwnUser || ownUser {
		return false, nil
	}
	setup, err := peerengine.ReadSetupRecords(dirs)
	if err != nil {
		return false, err
	}
	if setup.FeedsStatus() {
		return false, nil
	}
	if distro == "" {
		return false, errUnnamedDistro
	}
	return true, nil
}

// namedFound returns, from found, the machines the lists of change name that no linked machine of record is called.
// It refuses a name that is neither, and one that two machines answered with.
func namedFound(record peerengine.Record, found []peerservice.Found, change peerengine.JoinRequest) ([]peerengine.Sighting, error) {
	var linked []string
	if record.Joined {
		for _, peer := range record.Peers {
			linked = append(linked, peer.Name)
		}
	}
	type list struct {
		flag  string
		names []string
	}
	var lists []list
	if change.FarmFor != nil {
		lists = append(lists, list{"--" + farmForFlag, change.FarmFor.Machines})
	}
	if change.TrustOrch != nil {
		lists = append(lists, list{"--" + trustOrchFlag, *change.TrustOrch})
	}

	var named []peerengine.Sighting
	for _, list := range lists {
		for _, name := range list.names {
			if slices.Contains(linked, name) || slices.ContainsFunc(named, func(held peerengine.Sighting) bool { return held.Name == name }) {
				continue
			}
			var answers []peerservice.Found
			for _, answer := range found {
				if answer.Machine == name {
					answers = append(answers, answer)
				}
			}
			switch len(answers) {
			case 0:
				return nil, fmt.Errorf("%s names %s, which is neither linked with this machine nor found on the tailnet; "+
					"linked: %s; found: %s; way forward: run `lym peer join` on that machine with its lym on, "+
					"from a shell outside any lym session, then this join again",
					list.flag, name, listOrNone(linked), listOrNone(foundNames(found)))
			case 1:
				named = append(named, peerengine.Sighting{
					Name: name, PublicKey: answers[0].PublicKey, NodeID: answers[0].Node, Vouched: true,
				})
			default:
				return nil, fmt.Errorf("%s names %s, which %d machines answered as, so neither can be named; "+
					"way forward: %s", list.flag, name, len(answers), renameWayForward)
			}
		}
	}
	return named, nil
}

// renameWayForward is how the operator tells two machines of one name apart.
const renameWayForward = "run `lym machine name <name>` on one of the two, then this join again"

// foundNames returns the names of found in order.
func foundNames(found []peerservice.Found) []string {
	var names []string
	for _, answer := range found {
		names = append(names, answer.Machine)
	}
	return names
}

// listOrNone returns names as one list, or the word none.
func listOrNone(names []string) string {
	return cmp.Or(strings.Join(names, ", "), noMachines)
}

// releaseKeyOf returns the one release key found names and the first machine that names it.
// Both are empty when no machine names a key, and when two name different ones, which differ then reports.
func releaseKeyOf(found []peerservice.Found) (machine, key string, differ bool) {
	for _, answer := range found {
		switch {
		case answer.ReleaseKey == "":
		case key == "":
			machine, key = answer.Machine, answer.ReleaseKey
		case answer.ReleaseKey != key:
			return "", "", true
		}
	}
	return machine, key, false
}

// foundText returns what the join's question says of the round of asking, whose error is roundErr.
func foundText(found []peerservice.Found, roundErr error) string {
	if roundErr != nil {
		return "The machines of the tailnet were not asked who they are: " + roundErr.Error() + "\n"
	}
	if len(found) == 0 {
		return "No machine of the tailnet answered.\n"
	}
	names := foundNames(found)
	text := "Machines found on the tailnet: " + strings.Join(names, ", ") + "\n"
	slices.Sort(names)
	for i := 1; i < len(names); i++ {
		if names[i] == names[i-1] && (i == 1 || names[i] != names[i-2]) {
			text += "Two machines answered as " + names[i] + ", so neither can be named; way forward: " + renameWayForward + "\n"
		}
	}
	return text
}

// releaseKeyText returns what the join's question says of the release key, on a machine that trusts none.
func releaseKeyText(found []peerservice.Found) string {
	_, key, differ := releaseKeyOf(found)
	switch {
	case differ:
		return "The machines found name different release keys, so this join pins none; " +
			"way forward: `lym machine release trust <machine> <public-key>` pins the one you choose.\n"
	case key == "":
		return "This join pins no release key: runs work with peers of the same build, and a later join pins one.\n"
	}
	var naming []string
	for _, answer := range found {
		if answer.ReleaseKey == key {
			naming = append(naming, answer.Machine)
		}
	}
	return fmt.Sprintf("This join pins the release key %s, named by: %s. "+
		"This machine then installs the releases that key signs.\n", key, strings.Join(naming, ", "))
}

// slackText returns what the join's question says of the machines approved over Slack.
// It names each one that is linked after the join or found, and whose orch the join does not leave trusted.
func slackText(d deps, after peerengine.Record, found []peerservice.Found) string {
	approved, err := d.slackMachines()
	if err != nil {
		return "The machines approved over Slack were not read: " + err.Error() + "\n"
	}
	var untrusted []string
	for _, name := range approved {
		at := slices.IndexFunc(after.Peers, func(peer peerengine.Peer) bool { return peer.Name == name })
		switch {
		case at >= 0 && after.Peers[at].TrustOrch:
		case at >= 0 || slices.Contains(foundNames(found), name):
			untrusted = append(untrusted, name)
		}
	}
	if len(untrusted) == 0 {
		return ""
	}
	return "Approved over Slack, and not trusted over a link: " + strings.Join(untrusted, ", ") +
		"; --" + trustOrchFlag + " names the machines whose orch this machine trusts.\n"
}

// slackMachines returns the names of the machines the operator approved over Slack, sorted.
func slackMachines() ([]string, error) {
	paths, err := hubgeom.SlackMachine()
	if err != nil {
		return nil, err
	}
	peers, err := slackengine.ReadPeers(paths.PeersPath)
	if err != nil {
		return nil, err
	}
	return slices.Sorted(maps.Keys(peers.Machines)), nil
}

// runJoinNamingUnread writes the Windows script of a machine whose join names a machine it cannot read yet.
// It records and starts nothing, since the name binds to a key only once that machine answers.
// farm asks for the script of a farm. It returns the exit code.
func runJoinNamingUnread(ctx context.Context, out io.Writer, d deps, dirs peerengine.Dirs, farm bool) int {
	fields, err := readyMachine(ctx, d, dirs, readying{windowsFarm: farm, scriptsOnly: true})
	if err != nil {
		return outputErrWith(out, "join", err.Error(), fields)
	}
	fields["next"] = fmt.Sprintf("%s; this join is not recorded, since it names a machine that is not linked and %v: after that step, %s",
		fields["next"], errTailnetUnread, joinAgain)
	return output.Ok(out, map[string]any{peerEnvelopeKey: fields})
}

// sshJoin is a join that also links one machine over SSH, as far as it is settled before the session opens.
type sshJoin struct {
	dirs peerengine.Dirs
	// record is the record before the join, and change the join the flags name, its lists still by the names they give.
	record  peerengine.Record
	change  peerengine.JoinRequest
	machine string
	login   sshLogin
	// announced is the name the other machine must have, empty for any.
	announced string
	// found are the machines of the tailnet that answered, and roundErr why none was asked.
	found    []peerservice.Found
	roundErr error
	// trusting says this machine trusts a release key.
	trusting bool
	// awaiting says this machine awaits its Windows script.
	awaiting bool
}

// sshPlan is what a join over SSH records once the operator said yes.
type sshPlan struct {
	// base is the join without its lists, and lists the lists, which bind to the entries the link leaves.
	base, lists peerengine.JoinRequest
	// after is the record the yes leaves, and name the name of the far machine's entry there.
	after   peerengine.Record
	name    string
	dropped []string
	pin     releasePin
}

// runJoinOverSSH joins this machine and links the machine behind join.login after one yes.
// It returns the exit code.
// The other machine records nothing before the yes, and nothing changes on either side without it.
func runJoinOverSSH(ctx context.Context, out io.Writer, d deps, join sshJoin) int {
	session, err := d.openAdmission(ctx, join.dirs, join.login, join.machine)
	if err != nil {
		return outputErr(out, "join", err.Error())
	}
	// The record stands by then, so a close that fails leaves only the session's own file behind.
	defer func() { _ = session.Close() }()
	far, err := session.Offer()
	if err != nil {
		return outputErr(out, "join", err.Error())
	}
	if far.Machine == join.machine {
		return outputErr(out, "join", "both machines are called "+far.Machine+"; way forward: "+renameWayForward)
	}
	if join.announced != "" && far.Machine != join.announced {
		return outputErr(out, "join", fmt.Sprintf("the machine announced as %s says it is called %s; way forward: "+
			"wait until `lym peer list` shows its present name, then join by that name", join.announced, far.Machine))
	}
	plan, text, err := planSSHJoin(d, join, far)
	if err != nil {
		return outputErr(out, "join", err.Error())
	}
	yes, err := d.confirm(text)
	if err != nil {
		return outputErr(out, "join", "read the operator's answer: "+err.Error())
	}
	if !yes {
		return outputErr(out, "join", "the answer was not yes, so nothing changed; way forward: "+joinAgain+" to be asked again")
	}
	return recordSSHJoin(ctx, out, d, join, plan, session, far)
}

// planSSHJoin returns what a yes to the join with far records, and the text of its question.
func planSSHJoin(d deps, join sshJoin, far peerengine.Offer) (sshPlan, string, error) {
	// The machine behind the destination stands for any answer of its name.
	others := slices.DeleteFunc(slices.Clone(join.found), func(answer peerservice.Found) bool { return answer.Machine == far.Machine })
	all := append(others, peerservice.Found{Machine: far.Machine, PublicKey: far.PublicKey, ReleaseKey: far.ReleaseKey})
	named, err := namedFound(join.record, all, join.change)
	if err != nil {
		if join.awaiting {
			err = fmt.Errorf("the lists name a machine other than %s that is not linked, and %w; "+
				"way forward: leave it out, and name it in a join once it is linked", far.Machine, errTailnetUnread)
		}
		return sshPlan{}, "", err
	}
	plan := sshPlan{base: join.change}
	plan.base.FarmFor, plan.base.TrustOrch = nil, nil
	mid, dropped, err := join.record.Joining(plan.base)
	if err != nil {
		return sshPlan{}, "", err
	}
	plan.dropped = dropped

	// The key the other machine keeps for this one is known only after the yes,
	// so an entry of its name stands for it until then.
	asked, rekey := far, ""
	if at := slices.IndexFunc(mid.Peers, func(peer peerengine.Peer) bool { return peer.Name == far.Machine }); at >= 0 {
		held := mid.Peers[at]
		asked.PublicKey = held.PublicKey
		if held.PublicKey != far.PublicKey && (held.Farmed || held.TrustOrch) {
			rekey = "If " + far.Machine + " proves to be a new key, this join drops --" + farmForFlag + " and --" + trustOrchFlag +
				" for it unless its flags name it.\n"
		}
	}
	admitted, learned := mid.Admitting(asked, join.login.link())
	if learned.Verdict != peerengine.LearnAdmitted {
		return sshPlan{}, "", errors.New(admissionRefusal(learned.Verdict, join.machine, learned.Name))
	}
	plan.name = learned.Name
	plan.lists = listsOf(join.change, named, far.Machine, learned.Name)
	after, _, err := admitted.Joining(plan.lists)
	if err != nil {
		return sshPlan{}, "", err
	}
	plan.after = after
	if !join.trusting {
		plan.pin.machine, plan.pin.key, _ = releaseKeyOf(all)
	}

	text := joinText(join.record, after, dropped) + foundText(join.found, join.roundErr)
	text += fmt.Sprintf("Links with %s over SSH at %s: the two exchange releases and mail, "+
		"and tier runs as the two roles allow.\n", far.Machine, join.login.destination)
	if !join.trusting {
		text += releaseKeyText(all)
	}
	if far.ReleaseKey == "" && (join.trusting || plan.pin.key != "") {
		text += far.Machine + " trusts no release key, so it pins the one this machine trusts.\n"
	}
	if join.awaiting {
		text += awaitingText
	}
	return plan, text + rekey + slackText(d, after, all), nil
}

// listsOf returns the join of the lists change names alone, with farName in them replaced by name.
// named are the found machines the lists name, of which the one called farName is left out.
func listsOf(change peerengine.JoinRequest, named []peerengine.Sighting, farName, name string) peerengine.JoinRequest {
	renamed := func(names []string) []string {
		out := slices.Clone(names)
		for i := range out {
			if out[i] == farName {
				out[i] = name
			}
		}
		return out
	}
	lists := peerengine.JoinRequest{
		FarmUser: change.FarmUser,
		Found:    slices.DeleteFunc(named, func(sighting peerengine.Sighting) bool { return sighting.Name == farName }),
	}
	if change.FarmFor != nil {
		lists.FarmFor = &peerengine.FarmFor{All: change.FarmFor.All, Machines: renamed(change.FarmFor.Machines)}
	}
	if change.TrustOrch != nil {
		trusted := renamed(*change.TrustOrch)
		lists.TrustOrch = &trusted
	}
	return lists
}

// recordSSHJoin records the join of plan and the link with far on both machines, and returns the exit code.
func recordSSHJoin(ctx context.Context, out io.Writer, d deps, join sshJoin, plan sshPlan, session sshAdmission, far peerengine.Offer) int {
	joined, err := peerengine.Join(join.dirs, plan.base)
	if err != nil {
		return outputErr(out, "join", err.Error())
	}
	failed := func(err error) int {
		return outputErr(out, "join", "the join is recorded, and linking "+far.Machine+" failed: "+err.Error()+
			"; way forward: fix what it names, then "+joinAgain)
	}
	if plan.pin.key != "" {
		if err := peerengine.PinReleaseKey(join.dirs, plan.pin.machine, plan.pin.key); err != nil {
			return failed(err)
		}
	}
	own, err := peerengine.BuildOffer(join.dirs, peerengine.OfferRequest{
		Machine: join.machine, Peer: joined.Record.KeyName(far.PublicKey, far.Machine),
		Mode: joined.Record.ServingMode(plan.base.FarmUser), Send: joined.Record.Send, Farms: plan.after.FarmsFor(plan.name),
	})
	if err != nil {
		return failed(err)
	}
	token, err := peerengine.EncodeOffer(own)
	if err != nil {
		return failed(err)
	}
	if far.PublicKey, err = session.Admit(token); err != nil {
		return failed(err)
	}
	learned, err := peerengine.AdmitPeer(join.dirs, far, join.login.link(), plan.base.FarmUser)
	if err != nil {
		return failed(err)
	}
	if learned.Verdict != peerengine.LearnAdmitted {
		return failed(errors.New(admissionRefusal(learned.Verdict, join.machine, learned.Name)))
	}
	if plan.lists.FarmFor != nil || plan.lists.TrustOrch != nil {
		if _, err := peerengine.Join(join.dirs, plan.lists); err != nil {
			return failed(err)
		}
	}
	if err := session.KeepHostKey(join.dirs.HostKeyPath(learned.Name)); err != nil {
		return failed(fmt.Errorf("keep the confirmed host key: %w", err))
	}
	record, err := peerengine.ReadRecord(join.dirs)
	if err != nil {
		return failed(err)
	}
	return finishJoin(ctx, out, d, join.dirs, record, joined.Dropped, join.awaiting)
}

// recordJoin records the join of change and pins the key of pin.
// It then readies the machine, restarts a running peer service and returns the exit code.
// On a machine that awaits its Windows script, as awaiting says, it starts and restarts nothing.
func recordJoin(
	ctx context.Context, out io.Writer, d deps, dirs peerengine.Dirs, change peerengine.JoinRequest, pin releasePin, awaiting bool,
) int {
	joined, err := peerengine.Join(dirs, change)
	if err != nil {
		return outputErr(out, "join", err.Error())
	}
	// Ahead of the start step, which writes the pinned key into the root step.
	if pin.key != "" {
		if err := peerengine.PinReleaseKey(dirs, pin.machine, pin.key); err != nil {
			return outputErr(out, "join", "the join is recorded, and pinning the release key failed: "+err.Error()+
				"; way forward: fix what it names, then "+joinAgain)
		}
	}
	return finishJoin(ctx, out, d, dirs, joined.Record, joined.Dropped, awaiting)
}

// finishJoin readies the machine of a recorded join, restarts a running peer service and returns the exit code.
// record is the record the join left, and dropped the peers it removed.
// On a machine that awaits its Windows script, as awaiting says, it writes the scripts and starts and restarts nothing.
func finishJoin(
	ctx context.Context, out io.Writer, d deps, dirs peerengine.Dirs, record peerengine.Record, dropped []string, awaiting bool,
) int {
	repair := "; way forward: fix what it names, then " + joinAgain
	fields, err := readyMachine(ctx, d, dirs, readying{scriptsOnly: awaiting})
	if err != nil {
		return outputErrWith(out, "join", "the join is recorded, and readying this machine failed: "+err.Error()+repair, fields)
	}
	if awaiting {
		fields["next"] = fmt.Sprintf("%s; the role is recorded and takes effect once that is done: "+
			"the Windows script starts the peer service and names any step that is left", fields["next"])
		_, trusting, err := lymrelease.Trusted(dirs.Release)
		if err != nil {
			return outputErrWith(out, "join",
				"the join is recorded, and reading the release key this machine trusts failed: "+err.Error()+repair, fields)
		}
		if !trusting {
			fields["next"] = fmt.Sprintf("%s; this machine trusts no release key yet, "+
				"and `lym machine release trust <machine> <public-key>` pins one", fields["next"])
		}
	} else {
		restarted, err := restartPeerService(ctx, d, dirs)
		if err != nil {
			return outputErrWith(out, "join", "the join is recorded, and the peer service did not restart: "+err.Error()+repair, fields)
		}
		if restarted != "" {
			fields["restart"] = restarted
		}
	}
	fields["role"] = roleText(record)
	fields["slots"] = record.Slots
	if _, inWSL := d.wsl(); inWSL && !d.ownTailscale() && record.Mode == peerengine.ModeOwnUser {
		fields["link"] = "this distribution reads no tailnet status; way forward: link it with " +
			"`lym peer join --ssh <destination>`, from a shell outside any lym session"
	}
	if len(dropped) > 0 {
		fields["dropped"] = dropped
	}
	return output.Ok(out, map[string]any{peerEnvelopeKey: fields})
}

// restartPeerService restarts a running peer service and returns what to report of it, "" when none runs.
func restartPeerService(ctx context.Context, d deps, dirs peerengine.Dirs) (string, error) {
	units, err := d.units()
	if err != nil {
		return "", err
	}
	outcome, err := farmserve.UnitStarts{Units: units, Lym: dirs.Lym, StateDir: dirs.State}.RestartPeerService(ctx)
	switch {
	case err != nil:
		return "", err
	case outcome.Outside:
		return restartOutsideNote, nil
	case outcome.Running:
		return "the peer service restarted", nil
	}
	return "", nil
}

// joinText returns what the operator reads before the join's one yes.
// It holds the role after the join, the names its lists drop, the machines it removes and the pool.
func joinText(before, after peerengine.Record, dropped []string) string {
	var text strings.Builder
	text.WriteString("Join this machine. Its role after the join:\n")
	text.WriteString(roleText(after) + "\n")
	var unfarmed, untrusted []string
	for _, held := range before.Peers {
		if held.Farmed && !after.FarmsFor(held.Name) {
			unfarmed = append(unfarmed, held.Name)
		}
		if held.TrustOrch && !slices.ContainsFunc(after.Peers, func(peer peerengine.Peer) bool { return peer.Name == held.Name && peer.TrustOrch }) {
			untrusted = append(untrusted, held.Name)
		}
	}
	if before.FarmAll && !after.FarmAll {
		text.WriteString("It stops running tier runs for every linked sender.\n")
	}
	if len(unfarmed) > 0 {
		fmt.Fprintf(&text, "It stops running tier runs for: %s\n", strings.Join(unfarmed, ", "))
	}
	if before.Farms() && !after.Farms() && after.Mode == peerengine.ModeOwnUser {
		text.WriteString("Its farm server stops, which ends the runs on it.\n")
	}
	if before.Relay && !after.Relay {
		text.WriteString("It stops relaying, which ends the connections between its peers that pass through it.\n")
	}
	if len(untrusted) > 0 {
		fmt.Fprintf(&text, "It stops trusting the orch of: %s\n", strings.Join(untrusted, ", "))
	}
	if len(dropped) > 0 {
		fmt.Fprintf(&text, "Machines an earlier build linked, which this join forgets with their keys: %s\n", strings.Join(dropped, ", "))
	}
	fmt.Fprintf(&text, "Slots: this machine offers %d run slots at once.\n", after.Slots)
	return text.String()
}

// roleText returns the role record gives this machine, a line for each part with what it grants.
// For a record that has not joined it names the verb that opts the machine in.
func roleText(record peerengine.Record) string {
	if !record.Joined {
		return "not joined: the operator opts this machine in with `lym peer join`, from a shell outside any lym session"
	}
	var lines []string
	if record.Send {
		lines = append(lines, "send: this machine's hubs may send tier runs to farms")
	}
	if record.Farms() {
		lines = append(lines, "farm: this machine runs tier runs for "+farmedSenders(record))
	}
	if record.Relay {
		lines = append(lines, "relay: this machine introduces its peers to each other and carries encrypted traffic between those that have no link of their own")
	}
	if len(lines) == 0 {
		lines = append(lines, "no role: this machine does nothing for a peer, and its links carry releases and mail alone")
	}
	var trusted []string
	for _, peer := range record.Peers {
		if peer.TrustOrch {
			trusted = append(trusted, peer.Name)
		}
	}
	if len(trusted) > 0 {
		lines = append(lines, "trusted orchs: "+strings.Join(trusted, ", ")+", whose orch's mail carries an orch's authority here")
	}
	return strings.Join(lines, "\n")
}

// farmedSenders returns the words for the senders record runs tier runs for.
func farmedSenders(record peerengine.Record) string {
	if record.FarmAll {
		return "every linked sender"
	}
	var names []string
	for _, peer := range record.Peers {
		if record.FarmsFor(peer.Name) {
			names = append(names, peer.Name)
		}
	}
	return strings.Join(names, ", ")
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
	return peerengine.DefaultSlots(d.threads()), "two per 16 of this machine's hardware threads", nil
}
