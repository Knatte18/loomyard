// cli_test.go covers the `lym peer` verbs through the command built over temporary directories.

package peercli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/farmserve"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/peerservice"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/netkit"
)

const (
	releaseSeed = 1
	// harnessThreads is the hardware thread count the harness's machine reports.
	harnessThreads = 4
	peerHub        = "git@example.com:org/hub.git"
	farmSSH        = "ssh://lymfarm@septim.lan:22"
	// foreignKeyLine is a line of the operator's authorized keys that no peer verb may touch.
	foreignKeyLine = "ssh-ed25519 AAAAforeign operator@laptop\n"
)

// harness is one machine's directories and seams.
type harness struct {
	name string
	dirs peerengine.Dirs
	d    deps
	// asked holds the text of each yes-or-no question a verb put to the operator.
	asked []string
	// answer is what the operator answers that question; newHarness sets yes.
	answer bool
	// systemd answers the machine's systemctl and loginctl calls from recordings.
	systemd *farmkit.Systemd
	// unitDir is the directory the machine's unit files are written to.
	unitDir string
}

// newHarness returns the machine of newUnjoinedHarness, joined to send and to run tier runs for every linked sender.
func newHarness(t *testing.T, name string, farmUser bool) *harness {
	t.Helper()
	h := newUnjoinedHarness(t, name, farmUser)
	send := true
	h.joinAs(t, peerengine.JoinRequest{Send: &send, FarmFor: &peerengine.FarmFor{All: true}})
	return h
}

// joinAs records, past the join verb and its question, the join or the change of role that request names.
func (h *harness) joinAs(t *testing.T, request peerengine.JoinRequest) {
	t.Helper()
	request.FarmUser = h.d.farmUser()
	if _, err := peerengine.Join(h.dirs, request); err != nil {
		t.Fatal(err)
	}
}

// newUnjoinedHarness returns the machine called name that trusts the release key of releaseSeed and has not joined.
// Its policy directory exists, so a farm-user machine writes its policy file.
func newUnjoinedHarness(t *testing.T, name string, farmUser bool) *harness {
	t.Helper()
	state := t.TempDir()
	policyDir := filepath.Join(t.TempDir(), "policy")
	if err := os.Mkdir(policyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dirs := peerengine.Dirs{
		Release:    lymrelease.Dirs{State: state, Credential: filepath.Join(state, lymdirs.CredentialDirName)},
		State:      state,
		PolicyFile: filepath.Join(policyDir, lymdirs.FarmPolicyFileName),
		Lym:        "/opt/operator/lym",

		SetupRecordDir: filepath.Join(t.TempDir(), "setup"),
	}
	if err := os.MkdirAll(dirs.Release.Credential, 0o700); err != nil {
		t.Fatal(err)
	}
	dirs.AuthorizedKeys = filepath.Join(t.TempDir(), ".ssh", "authorized_keys")
	dirs.Path = "/usr/bin:/bin"
	if err := os.MkdirAll(filepath.Dir(dirs.AuthorizedKeys), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dirs.AuthorizedKeys, []byte(foreignKeyLine), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := lymrelease.StoreKey(dirs.Release, netkit.Signer(releaseSeed)); err != nil {
		t.Fatal(err)
	}
	systemd := farmkit.NewSystemd(t)
	unitDir := filepath.Join(t.TempDir(), "systemd", "user")
	h := &harness{name: name, dirs: dirs, systemd: systemd, unitDir: unitDir, answer: true, d: deps{
		dirs:     func() (peerengine.Dirs, error) { return dirs, nil },
		machine:  func() (string, error) { return name, nil },
		farmUser: func() bool { return farmUser },
		wsl:      func() (string, bool) { return "", false },
		operator: func() (string, error) { return "operator", nil },

		ownTailscale: func() bool { return false },
		units: func() (farmserve.UserUnits, error) {
			return farmserve.UserUnits{Dir: unitDir, Booted: func() bool { return true }, Run: systemd.Run}, nil
		},
		stateEnv:   func() []string { return nil },
		threads:    func() int { return harnessThreads },
		strandName: func() string { return "" },
		hubFarm:    func(string) (hubFarm, bool, error) { return hubFarm{}, false, nil },
		liveHubs:   func() ([]linkedHub, error) { return nil, nil },
		localBeams: func(*lymcwd.Location) ([]string, error) { return nil, nil },
		sshSession: func() (string, string) { return "", "" },
		terminal:   func() bool { return true },
		askRound: func(context.Context, peerengine.Dirs, string) ([]peerservice.Found, error) {
			return nil, nil
		},
		slackMachines: func() ([]string, error) { return nil, nil },
	}}
	h.d.confirm = func(text string) (bool, error) {
		h.asked = append(h.asked, text)
		return h.answer, nil
	}
	return h
}

// link links the harness's machine with sender's, which serves in mode, takes logins at ssh and names hubs.
// Each side sends and farms for the other.
func (h *harness) link(t *testing.T, sender *harness, mode peerengine.Mode, ssh string, hubs ...peerengine.OfferHub) {
	t.Helper()
	word, err := peerengine.BuildOffer(sender.dirs, peerengine.OfferRequest{
		Machine: sender.name, Peer: h.name, Mode: mode, SSH: ssh, Hubs: hubs, Send: true, Farms: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	farmkit.LinkPeer(t, h.dirs, h.d.farmUser(), word)
}

// run runs `lym peer <args>` and returns the exit code and output.
func (h *harness) run(t *testing.T, args ...string) (int, string) {
	t.Helper()
	var out bytes.Buffer
	code := clihelp.ExecuteIn(newCommand(h.d), t.TempDir(), &out, args)
	return code, out.String()
}

// record returns the peer record of the machine.
func (h *harness) record(t *testing.T) peerengine.Record {
	t.Helper()
	record, err := peerengine.ReadRecord(h.dirs)
	if err != nil {
		t.Fatal(err)
	}
	return record
}

func TestPeerVerbs(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("a granting verb under a strand is refused and leaves the record unchanged", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			args []string
		}{
			{"slots under a strand", []string{"slots", "4"}},
			{"slots with --yes under a strand", []string{"slots", "4", "--yes"}},
			{"keep-off under a strand", []string{"keep-off", "all"}},
			{"keep-off remove under a strand", []string{"keep-off", "all", "--remove"}},
			{"forget under a strand", []string{"forget", "septim"}},
			{"block remove under a strand", []string{"block", "septim", "--remove"}},
			{"admit under a strand", []string{"admit", "septim"}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h := newUnjoinedHarness(t, "neve", false)
				h.d.strandName = func() string { return "weaver-1" }
				code, out := h.run(t, tt.args...)
				if code == 0 || !strings.Contains(out, "outside any lym session") {
					t.Errorf("%v exit = %d, output %q; want a refusal naming a shell outside any lym session", tt.args, code, out)
				}
				if len(h.asked) != 0 {
					t.Errorf("%v asked %q; want the refusal before any question", tt.args, h.asked)
				}
				if diff := cmp.Diff(peerengine.Record{}, h.record(t)); diff != "" {
					t.Errorf("record after the refusal mismatch (-want +got):\n%s", diff)
				}
			})
		}
	})

	t.Run("admit outside an SSH login is refused and records nothing", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, "neve", false)
		before := h.record(t)

		code, out := h.run(t, "admit", "septim")

		if code == 0 || !strings.Contains(out, "SSH login") {
			t.Errorf("admit exit = %d, output %q; want a refusal naming the SSH login", code, out)
		}
		if diff := cmp.Diff(before, h.record(t)); diff != "" {
			t.Errorf("record after the refusal mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("a linked peer is listed, and a forget on a farm-user machine drops it with its key note", func(t *testing.T) {
		t.Parallel()
		septim := newHarness(t, "septim", true)
		neve := newHarness(t, "neve", true)
		hub := peerengine.OfferHub{Origin: peerHub, Packages: []string{"git", "libssl-dev"}}
		neve.link(t, septim, peerengine.ModeFarmUser, farmSSH, hub)
		if err := peerservice.RecordMeeting(neve.dirs, peerservice.Meeting{Machine: "septim", Linked: true, Mail: true}); err != nil {
			t.Fatalf("RecordMeeting() = %v", err)
		}

		code, out := neve.run(t, "list")
		if code != 0 || !strings.Contains(out, "septim") || !strings.Contains(out, `"link":"tailnet","linked":true,"mail":true`) {
			t.Errorf("list exit = %d, output %q; want it to name septim, linked and taking mail", code, out)
		}

		code, out = neve.run(t, "forget", "septim")
		if code != 0 || !strings.Contains(out, "parked") || !strings.Contains(out, "lym peer start") || strings.Contains(out, "authorized_keys") {
			t.Errorf("forget exit = %d, output %q; want it to say the ports stay parked and name `lym peer start`", code, out)
		}
		code, out = neve.run(t, "list")
		if code != 0 || strings.Contains(out, `"link":"tailnet"`) {
			t.Errorf("list after forget exit = %d, output %q; want the peer no longer linked", code, out)
		}

		neve.link(t, septim, peerengine.ModeFarmUser, farmSSH, hub)
		code, out = neve.run(t, "list")
		if code != 0 || !strings.Contains(out, `"link":"tailnet"`) || strings.Contains(out, "parked until") {
			t.Errorf("list after a second link exit = %d, output %q; want septim as linked alone", code, out)
		}

		// many is joined to send and farms for every peer but giver; taker alone does not farm for it, and gone is away.
		// The link to shell is open over SSH.
		many := newHarness(t, "many", false)
		for _, name := range []string{"both", "taker", "giver", "gone", "shell"} {
			word, err := peerengine.BuildOffer(newHarness(t, name, false).dirs, peerengine.OfferRequest{
				Machine: name, Peer: many.name, Mode: peerengine.ModeOwnUser, Send: true, Farms: name != "taker",
			})
			if err != nil {
				t.Fatal(err)
			}
			farmkit.LinkPeer(t, many.dirs, false, word)
			if name == "gone" {
				continue
			}
			meeting := peerservice.Meeting{Machine: name, Linked: true, SSH: name == "shell"}
			if err := peerservice.RecordMeeting(many.dirs, meeting); err != nil {
				t.Fatalf("RecordMeeting() = %v", err)
			}
		}
		many.joinAs(t, peerengine.JoinRequest{FarmFor: &peerengine.FarmFor{Machines: []string{"both", "taker", "gone", "shell"}}})

		type listedPeer struct {
			Name      string `json:"name"`
			Link      string `json:"link"`
			RunsThere string `json:"runs_there"`
			RunsHere  string `json:"runs_here"`
		}
		var listed struct {
			Peer struct {
				Joined bool         `json:"joined"`
				Role   string       `json:"role"`
				Peers  []listedPeer `json:"peers"`
			} `json:"peer"`
		}
		code, out = many.run(t, "list")
		if err := json.Unmarshal([]byte(out), &listed); err != nil || code != 0 {
			t.Fatalf("list exit = %d, output %q, error %v; want a JSON envelope", code, out, err)
		}
		// Each want is "possible" or a text the cause holds.
		wants := []listedPeer{
			{"both", "tailnet", "possible", "possible"},
			{"taker", "tailnet", "`lym peer join --farm-for many` on taker", "possible"},
			{"giver", "tailnet", "possible", "`lym peer join --farm-for both,taker,gone,shell,giver` on this machine"},
			{"gone", "away", "gone is away", "gone is away"},
			{"shell", "ssh", "linked over SSH alone", "linked over SSH alone"},
		}
		if len(listed.Peer.Peers) != len(wants) {
			t.Fatalf("list peers = %+v; want %d", listed.Peer.Peers, len(wants))
		}
		holds := func(got, want string) bool {
			return got == want || want != "possible" && strings.Contains(got, want)
		}
		for i, want := range wants {
			got := listed.Peer.Peers[i]
			if got.Name != want.Name || got.Link != want.Link || !holds(got.RunsThere, want.RunsThere) || !holds(got.RunsHere, want.RunsHere) {
				t.Errorf("list peer %d = %+v; want %+v", i, got, want)
			}
		}

		// A record an earlier build wrote holds approvals and no join.
		old := newUnjoinedHarness(t, "old", false)
		if err := os.MkdirAll(filepath.Dir(old.dirs.RecordPath()), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(old.dirs.RecordPath(), []byte(`{"peers":[{"name":"septim"}]}`), 0o600); err != nil {
			t.Fatal(err)
		}
		code, out = old.run(t, "list")
		if err := json.Unmarshal([]byte(out), &listed); err != nil || code != 0 {
			t.Fatalf("list exit = %d, output %q, error %v; want a JSON envelope", code, out, err)
		}
		if got := listed.Peer; got.Joined || len(got.Peers) != 0 || !strings.Contains(got.Role, "lym peer join") ||
			!strings.Contains(got.Role, "septim") {
			t.Errorf("list of an unjoined record = %+v; want not joined, no peer, and a role naming the join and septim", got)
		}
	})

	t.Run("slots changes only the pool after a yes or with --yes, and refuses what it may not change", func(t *testing.T) {
		t.Parallel()
		neve := newHarness(t, "neve", false)
		neve.link(t, newHarness(t, "septim", false), peerengine.ModeOwnUser, "", peerengine.OfferHub{Origin: peerHub, Packages: []string{"git"}})
		neve.joinAs(t, peerengine.JoinRequest{Slots: 2})
		linked := neve.record(t)
		keys, err := os.ReadFile(neve.dirs.AuthorizedKeys)
		if err != nil {
			t.Fatal(err)
		}

		refusals := []struct {
			name     string
			args     []string
			terminal bool
			want     string
		}{
			{"NoTerminalAndNoYes", []string{"slots", "6"}, false, "pass --yes from a shell outside any lym session"},
			{"ACountBelowOne", []string{"slots", "0", "--yes"}, false, `the slot count \"0\" is no whole number of 1 or more`},
			{"ANoAnswer", []string{"slots", "6"}, true, "the answer was not yes, so nothing changed"},
		}
		neve.answer = false
		for _, tt := range refusals {
			neve.d.terminal = func() bool { return tt.terminal }
			code, out := neve.run(t, tt.args...)
			if code == 0 || !strings.Contains(out, tt.want) {
				t.Errorf("%s: %v exit = %d, output %q; want a refusal naming %q", tt.name, tt.args, code, out, tt.want)
			}
			if diff := cmp.Diff(linked, neve.record(t)); diff != "" {
				t.Errorf("%s: record after the refusal mismatch (-want +got):\n%s", tt.name, diff)
			}
		}

		neve.answer = true
		code, out := neve.run(t, "slots", "6")
		if code != 0 {
			t.Fatalf("slots exit = %d, output %q; want 0", code, out)
		}
		question := neve.asked[len(neve.asked)-1]
		if want := "Slots: from 2 to 6 runs at once, on 4 hardware threads."; !strings.Contains(question, want) {
			t.Errorf("the question %q; want it to hold %q", question, want)
		}
		want := linked
		want.Slots = 6
		if diff := cmp.Diff(want, neve.record(t)); diff != "" {
			t.Errorf("record after slots mismatch (-want +got):\n%s", diff)
		}
		// A pool of 6 passes the 4 threads: it is named in a note and still set.
		var report struct {
			Peer struct {
				Slots         int    `json:"slots"`
				PreviousSlots int    `json:"previous_slots"`
				Threads       int    `json:"threads"`
				PoolNote      string `json:"pool_note"`
			} `json:"peer"`
		}
		if err := json.Unmarshal([]byte(out), &report); err != nil {
			t.Fatalf("slots output %q is not JSON: %v", out, err)
		}
		got := report.Peer
		if got.Slots != 6 || got.PreviousSlots != 2 || got.Threads != 4 || !strings.Contains(got.PoolNote, "pool of 6") {
			t.Errorf("slots report = %+v; want a pool of 6 replacing 2 over 4 threads with a note", got)
		}
		if after, err := os.ReadFile(neve.dirs.AuthorizedKeys); err != nil || string(after) != string(keys) {
			t.Errorf("authorized keys after slots = %q, %v; want them unchanged, %q", after, err, keys)
		}

		asked := len(neve.asked)
		neve.d.terminal = func() bool { return false }
		if code, out := neve.run(t, "slots", "3", "--yes"); code != 0 || len(neve.asked) != asked || neve.record(t).Slots != 3 {
			t.Errorf("slots --yes with no terminal exit = %d, output %q, %d new questions; want 0, no question and 3 slots",
				code, out, len(neve.asked)-asked)
		}
	})

	t.Run("list in a hub whose farm destination several peers match names gate.farm.peers", func(t *testing.T) {
		t.Parallel()
		neve := newHarness(t, "neve", false)
		for _, name := range []string{"septim", "twin"} {
			neve.link(t, newHarness(t, name, true), peerengine.ModeFarmUser, farmSSH, peerengine.OfferHub{Origin: peerHub})
		}
		neve.d.hubFarm = func(string) (hubFarm, bool, error) { return hubFarm{SSH: farmSSH}, true, nil }

		code, out := neve.run(t, "list")

		if code != 0 || !strings.Contains(out, "matches several linked peers") {
			t.Errorf("list exit = %d, output %q; want it to say several peers match", code, out)
		}
	})

	t.Run("a link, a forget, a block and a leave keep the relay key lines in step and leave a foreign line", func(t *testing.T) {
		t.Parallel()
		neve := newHarness(t, "neve", false)
		septim := newHarness(t, "septim", false)
		hub := peerengine.OfferHub{Origin: peerHub}
		linkOwnUser := func() {
			t.Helper()
			neve.link(t, septim, peerengine.ModeOwnUser, "", hub)
		}
		// wantKeys is the authorized keys file while septim is linked and serves as its own user.
		wantKeys := func() string {
			key := strings.Fields(neve.record(t).Peers[0].PublicKey)
			return foreignKeyLine + `restrict,command="PATH='/usr/bin:/bin' '/opt/operator/lym' peer link septim" ` +
				key[0] + " " + key[1] + " lym-peer-septim\n"
		}
		checkKeys := func(step, want string) {
			t.Helper()
			got, err := os.ReadFile(neve.dirs.AuthorizedKeys)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != want {
				t.Errorf("authorized keys after %s = %q; want %q", step, got, want)
			}
		}

		linkOwnUser()
		checkKeys("an own-user link", wantKeys())

		neve.link(t, septim, peerengine.ModeFarmUser, farmSSH, hub)
		checkKeys("the peer says it serves as a farm user", foreignKeyLine)

		linkOwnUser()
		checkKeys("the peer says it serves as its own user again", wantKeys())

		if code, out := neve.run(t, "forget", "septim"); code != 0 {
			t.Fatalf("forget exit = %d, output %q; want 0", code, out)
		}
		checkKeys("a forget", foreignKeyLine)

		// A block of the one machine the farm role names drops that role and disables the server's unit with no stop.
		linkOwnUser()
		neve.joinAs(t, peerengine.JoinRequest{OwnUser: true, FarmFor: &peerengine.FarmFor{Machines: []string{"septim"}}})
		neve.startServing(t)
		code, out := neve.run(t, "block", "septim")
		if code != 0 || !strings.Contains(out, "no farm role") || !strings.Contains(out, "lym peer block septim --remove") ||
			!strings.Contains(out, "lym peer join --farm-for septim") {
			t.Fatalf("block exit = %d, output %q; want 0, the farm role dropped and both steps back", code, out)
		}
		disabled := neve.callsHolding("--user disable", netdirs.OwnFarmServerUnitName)
		if len(disabled) != 1 || strings.Contains(disabled[0], "--now") || neve.record(t).Farms() {
			t.Errorf("disable calls after the block = %q, Farms() = %v; want one with no --now and no farm role", disabled, neve.record(t).Farms())
		}
		checkKeys("a block", foreignKeyLine)

		neve.link(t, newHarness(t, "twin", false), peerengine.ModeOwnUser, "", hub)
		neve.systemd.SetState(netdirs.OwnFarmServerUnitName, "active")
		before := len(neve.systemd.Calls)
		code, out = neve.run(t, "leave")
		if code != 0 || !strings.Contains(out, "lym peer join") {
			t.Fatalf("leave exit = %d, output %q; want 0 naming the join", code, out)
		}
		neve.systemd.Calls = neve.systemd.Calls[before:]
		for _, unit := range []string{netdirs.PeerServiceUnitName, netdirs.OwnFarmServerUnitName} {
			if held := neve.callsHolding("--user disable --now", unit); len(held) != 1 {
				t.Errorf("disable calls of %s at the leave = %q; want one", unit, held)
			}
		}
		record := neve.record(t)
		if record.Joined || len(record.Peers) != 0 || len(record.Blocked) != 1 || record.Blocked[0].Name != "septim" {
			t.Errorf("record after the leave = %+v; want no join, no peer and the block of septim", record)
		}
		checkKeys("a leave", foreignKeyLine)
	})

	t.Run("a join that drops the farm role says the farm server stops, turns serving off and disables its unit", func(t *testing.T) {
		t.Parallel()
		neve := newHarness(t, "neve", false)
		neve.joinAs(t, peerengine.JoinRequest{OwnUser: true})
		neve.startServing(t)

		code, got := neve.join(t, "--farm-for", "none")

		if code != 0 || len(neve.asked) != 1 || !strings.Contains(neve.asked[0], "farm server stops") {
			t.Fatalf("join = exit %d, error %q, questions %q; want 0 and one question naming the stop", code, got.Error, neve.asked)
		}
		if held := neve.callsHolding("--user disable --now", netdirs.OwnFarmServerUnitName); len(held) != 1 {
			t.Errorf("disable calls = %q; want one", held)
		}
		policy, err := peerengine.ReadRecordPolicy(neve.dirs.RecordPath())
		if err != nil {
			t.Fatal(err)
		}
		if !policy.ServingOff {
			t.Errorf("ReadRecordPolicy().ServingOff = false; want true with no farm role")
		}
	})

	t.Run("list in a hub names an unlinked peer and an unmatched farm destination with the way forward", func(t *testing.T) {
		t.Parallel()
		neve := newUnjoinedHarness(t, "neve", false)
		neve.d.hubFarm = func(string) (hubFarm, bool, error) {
			return hubFarm{Peers: []string{"osl46"}, SSH: "ssh://lymfarm@farm.lan:2222"}, true, nil
		}
		code, out := neve.run(t, "list")
		want := []string{"osl46", "ssh://lymfarm@farm.lan:2222", "two joined machines then link", "not joined", "lym peer join"}
		for _, text := range want {
			if code != 0 || !strings.Contains(out, text) {
				t.Errorf("list exit = %d, output %q; want it to contain %q", code, out, text)
			}
		}
	})

	t.Run("keep-off and its removal show in list, an unknown row is refused and a hub with the farm off is named", func(t *testing.T) {
		t.Parallel()
		neve := newHarness(t, "neve", true)
		row := langtable.Shipped().Names()[0]
		kept := func(step string) []string {
			t.Helper()
			code, out := neve.run(t, "list")
			var envelope struct {
				Peer struct {
					KeptOff []string `json:"kept_off"`
				} `json:"peer"`
			}
			if err := json.Unmarshal([]byte(out), &envelope); err != nil || code != 0 {
				t.Fatalf("list after %s exit = %d, output %q, error %v; want a JSON envelope", step, code, out, err)
			}
			return envelope.Peer.KeptOff
		}

		code, out := neve.run(t, "keep-off", "no-such-row")
		if code == 0 || !strings.Contains(out, row) || !strings.Contains(out, "way forward") {
			t.Errorf("keep-off of an unknown row exit = %d, output %q; want a refusal naming %s", code, out, row)
		}
		neve.link(t, newHarness(t, "septim", true), peerengine.ModeFarmUser, farmSSH, peerengine.OfferHub{Origin: peerHub})
		if code, out := neve.run(t, "keep-off", row); code != 0 || strings.Contains(out, `"note"`) {
			t.Fatalf("keep-off exit = %d, output %q; want 0 with no note, since the policy file took the change", code, out)
		}
		if diff := cmp.Diff([]string{row}, kept("keep-off")); diff != "" {
			t.Errorf("list kept_off after keep-off mismatch (-want +got):\n%s", diff)
		}

		// quiet says it runs no tier run for neve, and wall blocks neve.
		for _, name := range []string{"quiet", "wall"} {
			word, err := peerengine.BuildOffer(newHarness(t, name, true).dirs, peerengine.OfferRequest{
				Machine: name, Peer: neve.name, Mode: peerengine.ModeFarmUser, SSH: "ssh://lymfarm@" + name + ".lan:22",
				Send: true, Farms: name != "quiet",
			})
			if err != nil {
				t.Fatal(err)
			}
			farmkit.LinkPeer(t, neve.dirs, true, word)
		}
		if err := peerengine.RecordBlockedBy(neve.dirs, "wall"); err != nil {
			t.Fatal(err)
		}

		whole := linkedHub{Scoper: row, Enabled: true, Peers: []string{"septim"}, Listen: "0.0.0.0:1", FarmLanguage: true}
		hubNamed := func(name string, change func(*linkedHub)) linkedHub {
			hub := whole
			hub.Shortname = name
			if change != nil {
				change(&hub)
			}
			return hub
		}
		neve.d.liveHubs = func() ([]linkedHub, error) {
			return []linkedHub{
				hubNamed("alpha", func(hub *linkedHub) { hub.Enabled = false }),
				hubNamed("beta", func(hub *linkedHub) { hub.Peers = []string{"neve"} }),
				hubNamed("gamma", nil),
				hubNamed("delta", func(hub *linkedHub) { hub.Scoper, hub.Enabled = "no-such-row", false }),
				hubNamed("epsilon", func(hub *linkedHub) { hub.Peers, hub.SSH = nil, farmSSH }),
				hubNamed("zeta", func(hub *linkedHub) { hub.Listen = "" }),
				hubNamed("eta", func(hub *linkedHub) { hub.Peers = []string{"unlinked"} }),
				hubNamed("theta", func(hub *linkedHub) { hub.FarmLanguage = false }),
				hubNamed("iota", func(hub *linkedHub) { hub.Peers = []string{"quiet"} }),
				hubNamed("kappa", func(hub *linkedHub) { hub.Peers = []string{"wall"} }),
			}, nil
		}
		neve.d.localBeams = func(*lymcwd.Location) ([]string, error) { return []string{"", "beam-one"}, nil }
		code, out = neve.run(t, "list")
		for _, want := range []string{
			"hub alpha:", "gate.farm.enabled", "hub beta:", "hub zeta:", "gate.farm.listen", "hub eta:", "hub theta:",
			"the root of hub gamma:", "beam beam-one of hub gamma:", "beam beam-one of hub epsilon:",
			"hub iota:", "`lym peer join --farm-for neve`", "hub kappa:", "`lym peer block neve --remove`",
		} {
			if code != 0 || !strings.Contains(out, want) {
				t.Errorf("list exit = %d, output %q; want it to contain %q", code, out, want)
			}
		}
		for _, unwanted := range []string{"delta", "of hub alpha", `"hub epsilon:`, `"hub gamma:`} {
			if strings.Contains(out, unwanted) {
				t.Errorf("list output %q; want no %q: no line for a hub of another row, a hub with a peer to send to, or a beam of a hub that stays whole", out, unwanted)
			}
		}

		neve.d.localBeams = func(*lymcwd.Location) ([]string, error) { return nil, errors.New("beams unread") }
		if _, out := neve.run(t, "list"); !strings.Contains(out, "hub alpha:") || !strings.Contains(out, "beams unread") {
			t.Errorf("list output %q; want the beams' error beside the lines of the hubs that stay whole", out)
		}

		if code, out := neve.run(t, "keep-off", row, "--remove"); code != 0 {
			t.Fatalf("keep-off --remove exit = %d, output %q; want 0", code, out)
		}
		if got := kept("keep-off --remove"); len(got) != 0 {
			t.Errorf("list kept_off after the removal = %v; want none", got)
		}
		if code, out := neve.run(t, "keep-off", row, "--remove"); code == 0 || !strings.Contains(out, "lym peer list") {
			t.Errorf("a second keep-off --remove exit = %d, output %q; want a refusal naming `lym peer list`", code, out)
		}
	})

	t.Run("keep-off on a farm-user machine names the record-alone note only while it has no policy directory", func(t *testing.T) {
		t.Parallel()
		neve := newHarness(t, "neve", true)
		if err := os.RemoveAll(filepath.Dir(neve.dirs.PolicyFile)); err != nil {
			t.Fatal(err)
		}
		if code, out := neve.run(t, "keep-off", "all"); code != 0 || !strings.Contains(out, "no policy directory") || !strings.Contains(out, "lym peer start") {
			t.Errorf("keep-off exit = %d, output %q; want 0 with a note that the change is in the record alone, naming `lym peer start`", code, out)
		}
	})
}

func TestPeerLinkServesOnlyALinkedSendersHub(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	hub := func(shortname string, enabled bool, peers ...string) linkedHub {
		return linkedHub{
			Shortname: shortname, Enabled: enabled, Peers: peers,
			Prime: &lymcwd.Location{HubPath: "/hubs/" + shortname, WorktreeName: "main"},
		}
	}
	hubs := []linkedHub{hub("alpha", true, "septim"), hub("beta", false, "septim"), hub("gamma", true, "twin")}
	tests := []struct {
		name       string
		peer       string
		command    string
		connection string
		// want is the whole output when it starts with a brace, and otherwise the text the refusal holds.
		want string
		// sendOff takes the send role from the machine that serves the login.
		sendOff bool
	}{
		{"WithNoCommand", "septim", "", "c", "are not both set", false},
		{"WithNoConnection", "septim", "hubs", "", "are not both set", false},
		{"AnUnlinkedPeer", "stranger", "hubs", "c", "lym peer join", false},
		{"AMachineThatDoesNotSend", "septim", "hubs", "c", "lym peer join --send", true},
		{"ThePeerWordForAMachineNotAdmittedOverSSH", "septim", "peer", "c", "lym peer join --ssh", false},
		{"AnotherCommand", "septim", "shell", "c", "`hubs` or `hub \\u003cshortname\\u003e`", false},
		{"AHubThatIsOff", "septim", "hub beta", "c", "lym config gate --set farm.enabled=true", false},
		{"AHubThatDoesNotNameThePeer", "septim", "hub gamma", "c", "--set 'farm.peers=[twin, septim]'", false},
		{"AHubNoLiveEntryNames", "septim", "hub delta", "c", "no live hub of this machine has the short name delta", false},
		{"HubsListsTheHubThatIsOnAndNamesThePeer", "septim", "hubs", "c", `{"ok":true,"peer":{"hubs":["alpha"]}}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			septim := newHarness(t, "septim", false)
			neve := newHarness(t, "neve", false)
			neve.link(t, septim, peerengine.ModeNone, "", peerengine.OfferHub{Origin: peerHub})
			if tt.sendOff {
				send := false
				neve.joinAs(t, peerengine.JoinRequest{Send: &send})
			}
			neve.d.sshSession = func() (string, string) { return tt.command, tt.connection }
			neve.d.liveHubs = func() ([]linkedHub, error) { return hubs, nil }
			var out bytes.Buffer

			code := runLink(t.Context(), strings.NewReader(""), &out, neve.d, tt.peer)

			if strings.HasPrefix(tt.want, "{") {
				if code != 0 || strings.TrimSpace(out.String()) != tt.want {
					t.Errorf("runLink() = %d, %q; want 0, %q", code, out.String(), tt.want)
				}
				return
			}
			if code == 0 || !strings.Contains(out.String(), tt.want) {
				t.Errorf("runLink() = %d, %q; want a refusal holding %q", code, out.String(), tt.want)
			}
		})
	}
}

func TestUnlinkedHubPeersCountsAnOwnUserPeerOnlyWhenTheListNamesIt(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	record := peerengine.Record{Peers: []peerengine.Peer{{Name: "osl46", SSH: farmSSH, Mode: peerengine.ModeOwnUser}}}
	tests := []struct {
		name string
		hub  hubFarm
		// want is what the one line names; empty means no line.
		want string
	}{
		{"AMatchOfTheSSHAlone", hubFarm{SSH: farmSSH}, "matches osl46, which serves as its own user and is linked to a hub by gate.farm.peers alone"},
		{"AMatchTheListNames", hubFarm{SSH: farmSSH, Peers: []string{"osl46"}}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			lines := unlinkedHubPeers(record, tt.hub, "neve")
			if tt.want == "" && len(lines) != 0 || tt.want != "" && (len(lines) != 1 || !strings.Contains(lines[0], tt.want)) {
				t.Errorf("unlinkedHubPeers() = %q; want %q", lines, tt.want)
			}
		})
	}
}
