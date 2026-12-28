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
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/farmserve"
	"github.com/Knatte18/lymnet/farmwire"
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
	// answer is what the operator answers that question;
	// it starts as yes.
	answer bool
	// systemd answers the machine's systemctl and loginctl calls from recordings.
	systemd *farmkit.Systemd
	// unitDir is the directory the machine's unit files are written to.
	unitDir string
}

// newHarness returns the machine called name that trusts the test release key
// and has joined to send and to run tier runs for every linked sender.
// Its policy directory exists, so a farm-user machine writes its policy file.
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

// newUnjoinedHarness returns the machine called name that trusts the test release key and has not joined.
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
		liveHubs:   func() ([]linkedHub, error) { return nil, nil },
		localBeams: func(*lymcwd.Location) ([]string, error) { return nil, nil },
		sshSession: func() (string, string) { return "", "" },
		terminal:   func() bool { return true },
		askRound: func(context.Context, peerengine.Dirs, string) ([]peerservice.Found, error) {
			return nil, nil
		},
		localFinding:  func(peerengine.Dirs) (peerservice.LocalFinding, error) { return peerservice.LocalFinding{}, nil },
		askLocal:      func(context.Context, string, string) ([]peerservice.LocalMachine, error) { return nil, nil },
		tell:          func(string) {},
		slackMachines: func() ([]string, error) { return nil, nil },
		farmStatus: func(stateDir string) (farmserve.PeerStatus, error) {
			return farmserve.ReadPeerStatus(filepath.Join(stateDir, netdirs.OwnFarmStatusDirName))
		},
	}}
	h.d.confirm = func(text string) (bool, error) {
		h.asked = append(h.asked, text)
		return h.answer, nil
	}
	return h
}

// link links the machine with sender's,which serves in mode, takes logins at ssh and names hubs.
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
			{"gaming change under a strand", []string{"gaming", "--slots", "1"}},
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
		if code != 0 || !strings.Contains(out, "lym peer start") || strings.Contains(out, "authorized_keys") {
			t.Errorf("forget exit = %d, output %q; want it to name `lym peer start` and no key file", code, out)
		}
		code, out = neve.run(t, "list")
		if code != 0 || strings.Contains(out, `"link":"tailnet"`) {
			t.Errorf("list after forget exit = %d, output %q; want the peer no longer linked", code, out)
		}

		neve.link(t, septim, peerengine.ModeFarmUser, farmSSH, hub)
		code, out = neve.run(t, "list")
		if code != 0 || !strings.Contains(out, `"link":"tailnet"`) {
			t.Errorf("list after a second link exit = %d, output %q; want septim as linked alone", code, out)
		}

		// many is joined to send and farms for every peer but giver; taker alone does not farm for it, and gone is away.
		// The link to shell is open over SSH, and the one to distant through both.
		// Only gone leads to lost.
		many := newHarness(t, "many", false)
		via := map[string]string{"distant": "both", "lost": "gone"}
		for _, name := range []string{"both", "taker", "giver", "gone", "shell", "distant", "lost"} {
			word, err := peerengine.BuildOffer(newHarness(t, name, false).dirs, peerengine.OfferRequest{
				Machine: name, Peer: many.name, Mode: peerengine.ModeOwnUser, Send: true, Farms: name != "taker",
			})
			if err != nil {
				t.Fatal(err)
			}
			if relay := via[name]; relay != "" {
				sighting := peerengine.Sighting{Name: name, PublicKey: word.PublicKey, Relay: relay}
				learned, err := peerengine.LearnPeer(many.dirs, sighting, false)
				if err != nil || learned.Verdict != peerengine.LearnAdmitted {
					t.Fatalf("LearnPeer(%s) = %+v, %v; want it admitted", name, learned, err)
				}
				if _, err := peerengine.RecordPeerWord(many.dirs, name, word, false); err != nil {
					t.Fatal(err)
				}
			} else {
				farmkit.LinkPeer(t, many.dirs, false, word)
			}
			if name == "gone" || name == "lost" {
				continue
			}
			meeting := peerservice.Meeting{Machine: name, Linked: true, SSH: name == "shell", Relay: via[name]}
			if err := peerservice.RecordMeeting(many.dirs, meeting); err != nil {
				t.Fatalf("RecordMeeting() = %v", err)
			}
		}
		many.joinAs(t, peerengine.JoinRequest{FarmFor: &peerengine.FarmFor{Machines: []string{"both", "taker", "gone", "shell", "distant", "lost"}}})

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
			{"giver", "tailnet", "possible", "`lym peer join --farm-for both,taker,gone,shell,distant,lost,giver` on this machine"},
			{"gone", "away", "gone is away", "gone is away"},
			{"shell", "ssh", "possible", "possible"},
			{"distant", "via both", "possible", "possible"},
			{"lost", "away", "only through gone, which is away", "only through gone, which is away"},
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

		if code, out := many.run(t, "forget", "gone"); code != 0 || !strings.Contains(out, "through gone alone: lost") {
			t.Errorf("forget of a relay exit = %d, output %q; want it to name the peer known through it alone", code, out)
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

		// Each change of disk-root keeps what the earlier ones set.
		bounded := peerengine.DiskRootSettings{SetBoundMB: 50000}
		off := peerengine.DiskRootSettings{Off: true, SetBoundMB: 50000}
		for _, step := range []struct {
			change   string
			want     peerengine.DiskRootSettings
			wantCode int
		}{{"50000", bounded, 0}, {"off", off, 0}, {"0", off, 1}, {"on", bounded, 0}, {"auto", peerengine.DiskRootSettings{}, 0}} {
			code, out := neve.run(t, "disk-root", step.change)
			if got := neve.record(t).DiskRoot; got != step.want || (code != 0) != (step.wantCode != 0) {
				t.Errorf("disk-root %s exit = %d, output %q, settings %+v; want exit %d and %+v", step.change, code, out, got, step.wantCode, step.want)
			}
		}
		if code, out := neve.run(t, "disk-root", "empty"); code != 0 || neve.record(t).DiskRoot.EmptyBefore.IsZero() {
			t.Errorf("disk-root empty exit = %d, output %q; want 0 and the request recorded", code, out)
		}
	})

	t.Run("gaming sets what the host looks for, lowers the pool while a listed program runs and gives it back", func(t *testing.T) {
		t.Parallel()
		septim := newHarness(t, "septim", true)
		septim.link(t, newHarness(t, "neve", false), peerengine.ModeOwnUser, "", peerengine.OfferHub{Origin: peerHub})
		septim.joinAs(t, peerengine.JoinRequest{Slots: 4})
		if code, out := septim.run(t, "gaming", "--slots", "1"); code == 0 || !strings.Contains(out, "lym peer slots") {
			t.Errorf("gaming outside WSL exit = %d, output %q; want a refusal naming `lym peer slots`", code, out)
		}
		septim.d.wsl = func() (string, bool) { return "Ubuntu", true }
		idle := newUnjoinedHarness(t, "idle", true)
		idle.d.wsl = septim.d.wsl
		if code, out := idle.run(t, "gaming", "--slots", "1"); code == 0 || !strings.Contains(out, "lym peer join --farm-for all") {
			t.Errorf("gaming with no farm role exit = %d, output %q; want a refusal naming `lym peer join --farm-for all`", code, out)
		}

		code, out := septim.run(t, "gaming", "--program", "Game", "--program", "d:/Games/", "--program", "game.EXE", "--cpus", "16-18,2", "--slots", "1")
		if code != 0 {
			t.Fatalf("gaming exit = %d, output %q; want 0", code, out)
		}
		set := septim.record(t)
		for _, refused := range [][]string{
			{"--program", `Games\game`}, {"--program", `D:\Games\game.exe`}, {"--program", "game*"}, {"--cpus", "4-2"}, {"--cpus", "all"}, {"--slots", "-1"},
			{"--threads", "-1"}, {"--cpu-order", "0-15,,16-31"},
		} {
			if code, out := septim.run(t, append([]string{"gaming"}, refused...)...); code == 0 || !strings.Contains(out, "way forward") {
				t.Errorf("gaming %q exit = %d, output %q; want a refusal with its way forward", refused, code, out)
			}
			if diff := cmp.Diff(set, septim.record(t)); diff != "" {
				t.Errorf("record after the refusal of %q mismatch (-want +got):\n%s", refused, diff)
			}
		}

		now := time.Now()
		// report tells which program runs, and returns what the host is to look for and the pool the policy file then offers.
		report := func(program string) (peerengine.GamingWatch, peerengine.Policy) {
			t.Helper()
			watch, err := peerengine.ReportGaming(septim.dirs, farmkit.HostReport(t, program, farmkit.TwoCacheHost(), "0-31"), now, true)
			if err != nil {
				t.Fatal(err)
			}
			policy, err := peerengine.ReadPolicy(septim.dirs.PolicyFile)
			if err != nil {
				t.Fatal(err)
			}
			return watch, policy
		}
		watch, policy := report("game.exe")
		want := peerengine.GamingWatch{Programs: []string{"Game.exe", `d:\Games`}, CPUs: []int{2, 16, 17, 18}}
		if diff := cmp.Diff(want, watch); diff != "" {
			t.Errorf("ReportGaming() mismatch (-want +got):\n%s", diff)
		}
		if during, after := policy.Pool(now), policy.Pool(now.Add(3*time.Minute)); during != 1 || after != 4 {
			t.Errorf("the pool while a listed program runs = %d, and once the report ran out %d; want 1 and 4", during, after)
		}
		if code, out := septim.run(t, "gaming"); code != 0 || !strings.Contains(out, `"running":"game.exe"`) {
			t.Errorf("gaming exit = %d, output %q; want game.exe as running", code, out)
		}
		if _, policy := report(""); policy.Pool(now) != 4 {
			t.Errorf("the pool once no listed program runs = %d; want 4", policy.Pool(now))
		}

		report("game.exe")
		if code, out := septim.run(t, "gaming", "--program", ""); code != 0 {
			t.Fatalf("gaming with an empty list exit = %d, output %q; want 0", code, out)
		}
		watch, policy = report("game.exe")
		if diff := cmp.Diff(peerengine.GamingWatch{Programs: []string{}, CPUs: []int{}}, watch); diff != "" || policy.Pool(now) != 4 {
			t.Errorf("with an empty list the pool = %d, want 4, and ReportGaming() mismatch (-want +got):\n%s", policy.Pool(now), diff)
		}

		// The thread count holds with and without a listed program, which only ever lowers it.
		for _, step := range []struct {
			args    []string
			program string
			want    string
			pool    int
		}{
			{[]string{"--threads", "25"}, "", "8-31", 4},
			{[]string{"--program", "game.exe", "--cpus", "16-31"}, "game.exe", "16-31", 1},
			{[]string{"--threads", "8"}, "", "24-31", 4},
			{nil, "game.exe", "24-31", 1},
			{[]string{"--threads", "0"}, "game.exe", "", 1},
			{nil, "", "", 4},
			{nil, "game.exe", "16-31", 1},
		} {
			if code, out := septim.run(t, append([]string{"gaming"}, step.args...)...); code != 0 {
				t.Fatalf("gaming %q exit = %d, output %q; want 0", step.args, code, out)
			}
			watch, policy := report(step.program)
			if got := peerengine.FormatCPUs(watch.CPUs); got != step.want || policy.Pool(now) != step.pool {
				t.Errorf("after gaming %q with %q running the farm has the CPUs %q and %d slots; want %q and %d",
					step.args, step.program, got, policy.Pool(now), step.want, step.pool)
			}
		}
		if code, out := septim.run(t, "gaming", "--threads", "33"); code == 0 || !strings.Contains(out, "at most 32") {
			t.Errorf("gaming with more threads than the machine has exit = %d, output %q; want a refusal naming 32", code, out)
		}
	})

	t.Run("an SSH admission, a forget, a block and a leave keep the key lines in step and leave a foreign line", func(t *testing.T) {
		t.Parallel()
		neve := newHarness(t, "neve", false)
		septim := newHarness(t, "septim", false)
		hub := peerengine.OfferHub{Origin: peerHub}
		linkOwnUser := func() {
			t.Helper()
			neve.link(t, septim, peerengine.ModeOwnUser, "", hub)
		}
		// admit takes sender as a peer whose login over SSH neve admits.
		admit := func(sender *harness) {
			t.Helper()
			word, err := peerengine.BuildOffer(sender.dirs, peerengine.OfferRequest{
				Machine: sender.name, Peer: neve.name, Mode: peerengine.ModeOwnUser, Hubs: []peerengine.OfferHub{hub}, Send: true, Farms: true,
			})
			if err != nil {
				t.Fatal(err)
			}
			learned, err := peerengine.AdmitPeer(neve.dirs, word, peerengine.SSHLink{Admitted: true}, neve.d.farmUser())
			if err != nil || learned.Verdict != peerengine.LearnAdmitted {
				t.Fatalf("AdmitPeer(%s) = %+v, %v; want the machine admitted", sender.name, learned, err)
			}
		}
		// wantKeys is the authorized keys file while septim's login over SSH is admitted.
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
		checkKeys("an own-user link", foreignKeyLine)

		admit(septim)
		checkKeys("an SSH admission", wantKeys())

		neve.link(t, septim, peerengine.ModeFarmUser, farmSSH, hub)
		checkKeys("the admitted peer says it serves as a farm user", wantKeys())

		if code, out := neve.run(t, "forget", "septim"); code != 0 {
			t.Fatalf("forget exit = %d, output %q; want 0", code, out)
		}
		checkKeys("a forget", foreignKeyLine)

		// A block of the one machine the farm role names drops that role and disables the server's unit with no stop.
		admit(septim)
		checkKeys("a second SSH admission", wantKeys())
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

		admit(newHarness(t, "twin", false))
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

	t.Run("a join that drops the farm role says the farm server stops, turns serving off and disables its unit with no stop", func(t *testing.T) {
		t.Parallel()
		neve := newHarness(t, "neve", false)
		neve.joinAs(t, peerengine.JoinRequest{OwnUser: true})
		neve.startServing(t)

		code, got := neve.join(t, "--farm-for", "none")

		if code != 0 || len(neve.asked) != 1 || !strings.Contains(neve.asked[0], "farm server stops") {
			t.Fatalf("join = exit %d, error %q, questions %q; want 0 and one question naming the stop", code, got.Error, neve.asked)
		}
		held := neve.callsHolding("--user disable", netdirs.OwnFarmServerUnitName)
		if len(held) != 1 || strings.Contains(held[0], "--now") {
			t.Errorf("disable calls = %q; want one with no --now", held)
		}
		policy, err := peerengine.ReadRecordPolicy(neve.dirs.RecordPath())
		if err != nil {
			t.Fatal(err)
		}
		if !policy.ServingOff {
			t.Errorf("ReadRecordPolicy().ServingOff = false; want true with no farm role")
		}
	})

	t.Run("list names a failed release until a start lifts it, and a release the farm server refused", func(t *testing.T) {
		t.Parallel()
		neve := newHarness(t, "neve", true)
		recorded, err := peerengine.RecordFailedRelease(neve.dirs, peerengine.FailedRelease{Serial: 12, Cause: "swap is on"}, "")
		if err != nil || !recorded {
			t.Fatalf("RecordFailedRelease() = %v, %v; want it recorded", recorded, err)
		}
		statusDir := filepath.Join(neve.dirs.State, netdirs.OwnFarmStatusDirName)
		if err := os.MkdirAll(statusDir, 0o700); err != nil {
			t.Fatal(err)
		}
		status := farmserve.PeerRuns{Refused: []farmwire.ReleaseRefusal{{Serial: 13, Cause: "its probe failed"}}}
		if err := farmserve.WritePeerRuns(statusDir, status); err != nil {
			t.Fatal(err)
		}

		code, out := neve.run(t, "list")

		for _, want := range []string{"release 12 did not start", "swap is on", "`lym peer start`", "refused release 13", "its probe failed"} {
			if code != 0 || !strings.Contains(out, want) {
				t.Errorf("list exit = %d, output %q; want it to contain %q", code, out, want)
			}
		}
		if code, got := neve.start(t); code != 0 {
			t.Fatalf("start exit = %d, error %q; want 0", code, got.Error)
		}
		if _, out := neve.run(t, "list"); strings.Contains(out, "release 12") || !strings.Contains(out, "release 13") {
			t.Errorf("list after a start = %q; want release 13 alone", out)
		}
	})

	t.Run("list names the join on a machine that has not joined, and once joined the machines found but not linked", func(t *testing.T) {
		t.Parallel()
		code, out := newUnjoinedHarness(t, "neve", false).run(t, "list")
		for _, text := range []string{"not joined", "lym peer join"} {
			if code != 0 || !strings.Contains(out, text) {
				t.Errorf("list exit = %d, output %q; want it to contain %q", code, out, text)
			}
		}

		// A second machine that claims a linked peer's name is listed with the first.
		joined := newHarness(t, "neve", false)
		joined.linkSeptim(t)
		joined.hears(foundAt("osl", "192.168.1.5:22", 'o'), foundAt("septim", "192.168.1.6:22", 's'),
			foundAt("septim", "192.168.1.9:22", 't'), foundAt("twin", "192.168.1.7:22", 'a'), foundAt("twin", "192.168.1.8:22", 'b'))
		code, out = joined.run(t, "list")
		var listed struct {
			Peer struct {
				Found []struct {
					Name    string `json:"name"`
					Address string `json:"address"`
					State   string `json:"state"`
				} `json:"found"`
				LocalNetwork []string `json:"local_network"`
			} `json:"peer"`
		}
		if err := json.Unmarshal([]byte(out), &listed); err != nil || code != 0 {
			t.Fatalf("list exit = %d, output %q, error %v; want a JSON envelope", code, out, err)
		}
		found := listed.Peer.Found
		if len(found) != 5 || found[0].Name != "osl" || !strings.Contains(found[0].State, "`lym peer join osl`") ||
			found[1].Address != "192.168.1.6:22" || found[2].Address != "192.168.1.9:22" ||
			found[3].Address != "192.168.1.7:22" || !strings.Contains(found[4].State, "192.168.1.7:22 and 192.168.1.8:22") ||
			!strings.Contains(found[4].State, "--ssh") {
			t.Errorf("list found = %+v; want osl with its join, and each machine called septim or twin, the twins with --ssh", found)
		}
		if cannot := listed.Peer.LocalNetwork; len(cannot) != 1 || !strings.Contains(cannot[0], "no host key") {
			t.Errorf("list local_network = %q; want why this machine is not found", cannot)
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

		whole := linkedHub{Languages: []linkedLanguage{{Row: row, Farms: true}}, Enabled: true, Paired: true}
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
				hubNamed("gamma", nil),
				hubNamed("delta", func(hub *linkedHub) {
					hub.Languages, hub.Enabled = []linkedLanguage{{Row: "no-such-row", Farms: true}}, false
				}),
				hubNamed("sigma", func(hub *linkedHub) {
					hub.Languages, hub.Enabled = []linkedLanguage{{Row: "no-such-row", Farms: true}, {Row: row, Farms: true}}, false
				}),
				hubNamed("zeta", func(hub *linkedHub) { hub.Paired = false }),
				hubNamed("theta", func(hub *linkedHub) { hub.Languages = []linkedLanguage{{Row: row}} }),
			}, nil
		}
		neve.d.localBeams = func(*lymcwd.Location) ([]string, error) { return []string{"", "beam-one"}, nil }
		code, out = neve.run(t, "list")
		for _, want := range []string{
			"hub alpha:", "gate.farm.enabled", "hub zeta:", "holds no farm token", "hub theta:",
			"hub sigma: its gate runs of the row " + row,
			"the root of hub gamma:", "beam beam-one of hub gamma:",
		} {
			if code != 0 || !strings.Contains(out, want) {
				t.Errorf("list exit = %d, output %q; want it to contain %q", code, out, want)
			}
		}
		for _, unwanted := range []string{"delta", "no-such-row", "of hub alpha", `"hub gamma:`} {
			if strings.Contains(out, unwanted) {
				t.Errorf("list output %q; want no %q: no line for a hub of another row, a hub with a peer to send to, or a beam of a hub that stays whole", out, unwanted)
			}
		}

		neve.d.localBeams = func(*lymcwd.Location) ([]string, error) { return nil, errors.New("beams unread") }
		if _, out := neve.run(t, "list"); !strings.Contains(out, "hub alpha:") || !strings.Contains(out, "beams unread") {
			t.Errorf("list output %q; want the beams' error beside the lines of the hubs that stay whole", out)
		}

		// A hub with its farm on stays whole while no linked peer takes this machine's runs, and the line names why.
		for _, bar := range []struct {
			peer   string
			farms  bool
			blocks bool
			want   string
		}{
			{"", false, false, "linked with no peer"},
			{"quiet", false, false, "`lym peer join --farm-for neve`"},
			{"wall", true, true, "`lym peer block neve --remove`"},
		} {
			barred := newHarness(t, "neve", true)
			if bar.peer != "" {
				word, err := peerengine.BuildOffer(newHarness(t, bar.peer, true).dirs, peerengine.OfferRequest{
					Machine: bar.peer, Peer: barred.name, Mode: peerengine.ModeFarmUser, SSH: "ssh://lymfarm@" + bar.peer + ".lan:22",
					Send: true, Farms: bar.farms,
				})
				if err != nil {
					t.Fatal(err)
				}
				farmkit.LinkPeer(t, barred.dirs, true, word)
			}
			if bar.blocks {
				if err := peerengine.RecordBlockedBy(barred.dirs, bar.peer); err != nil {
					t.Fatal(err)
				}
			}
			if code, out := barred.run(t, "keep-off", row); code != 0 {
				t.Fatalf("keep-off exit = %d, output %q; want 0", code, out)
			}
			barred.d.liveHubs = func() ([]linkedHub, error) { return []linkedHub{hubNamed("beta", nil)}, nil }
			if code, out := barred.run(t, "list"); code != 0 || !strings.Contains(out, "hub beta:") || !strings.Contains(out, bar.want) {
				t.Errorf("list with the peer %q linked alone exit = %d, output %q; want hub beta named for %q", bar.peer, code, out, bar.want)
			}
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

func TestPeerLinkRefusesALoginItDoesNotServe(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name       string
		peer       string
		command    string
		connection string
		// want is a text the refusal holds.
		want string
	}{
		{"WithNoCommand", "septim", "", "c", "are not both set"},
		{"WithNoConnection", "septim", "peer", "", "are not both set"},
		{"AnUnlinkedPeer", "stranger", "peer", "c", "lym peer join"},
		{"AnotherCommand", "septim", "shell", "c", "ask for `peer`"},
		{"ThePeerWordForAMachineNotAdmittedOverSSH", "septim", "peer", "c", "lym peer join --ssh"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			septim := newHarness(t, "septim", false)
			neve := newHarness(t, "neve", false)
			neve.link(t, septim, peerengine.ModeNone, "", peerengine.OfferHub{Origin: peerHub})
			neve.d.sshSession = func() (string, string) { return tt.command, tt.connection }
			var out bytes.Buffer

			code := runLink(t.Context(), strings.NewReader(""), &out, neve.d, tt.peer)

			if code == 0 || !strings.Contains(out.String(), tt.want) {
				t.Errorf("runLink() = %d, %q; want a refusal holding %q", code, out.String(), tt.want)
			}
		})
	}
}
