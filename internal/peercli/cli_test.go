// cli_test.go covers the `lym peer` verbs through the command built over temporary directories.

package peercli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/gateslot"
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
	// harnessAddress is the tailnet address the harness's machine reports.
	harnessAddress = "100.64.0.7"
	peerHub        = "git@example.com:org/hub.git"
	farmSSH        = "ssh://lymfarm@septim.lan:22"
	neveSSH        = "ssh://lymfarm@neve.lan:22"
	// foreignKeyLine is a line of the operator's authorized keys that no peer verb may touch.
	foreignKeyLine = "ssh-ed25519 AAAAforeign operator@laptop\n"
)

// harness is one machine's directories and seams.
type harness struct {
	name string
	dirs peerengine.Dirs
	d    deps
	// asked holds the text of each yes-or-no question the approval put to the operator.
	asked []string
	// answer is what the operator answers the approval's yes-or-no question; newHarness sets yes.
	answer bool
	// hubQuestions holds the text of each question that asked which hubs to admit.
	hubQuestions []string
	// hubAnswer is what the operator answers that question; empty takes the default hubs.
	hubAnswer string
	// slotQuestions holds the text of each question that asked for the slot cap.
	slotQuestions []string
	// slotAnswer is what the operator answers that question; empty keeps the figure shown.
	slotAnswer string
	// systemd answers the machine's systemctl and loginctl calls from recordings.
	systemd *farmkit.Systemd
	// unitDir is the directory the machine's unit files are written to.
	unitDir string
}

// newHarness returns the machine called name that trusts the release key of releaseSeed.
// Its policy directory exists, so a farm-user machine writes its policy file.
func newHarness(t *testing.T, name string, farmUser bool) *harness {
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
		dirs:        func() (peerengine.Dirs, error) { return dirs, nil },
		machine:     func() (string, error) { return name, nil },
		farmUser:    func() bool { return farmUser },
		wsl:         func() (string, bool) { return "", false },
		operator:    func() (string, error) { return "operator", nil },
		tailnet:     func() (string, bool) { return harnessAddress, true },
		hostName:    func() (string, error) { return name + ".lan", nil },
		sshdAnswers: func(string) bool { return true },
		units: func() (farmserve.UserUnits, error) {
			return farmserve.UserUnits{Dir: unitDir, Booted: func() bool { return true }, Run: systemd.Run}, nil
		},
		stateEnv:   func() []string { return nil },
		threads:    func() int { return harnessThreads },
		inTent:     func() bool { return false },
		strandName: func() string { return "" },
		hubFarm:    func(string) (hubFarm, bool, error) { return hubFarm{}, false, nil },
		liveHubs:   func() ([]linkedHub, error) { return nil, nil },
		localBeams: func(*lymcwd.Location) ([]string, error) { return nil, nil },
		sshSession: func() (string, string) { return "", "" },
		terminal:   func() bool { return true },
		discovers:  func(context.Context) bool { return true },
	}}
	h.d.confirm = func(text string) (bool, error) {
		h.asked = append(h.asked, text)
		return h.answer, nil
	}
	h.d.ask = func(text, prompt string) (string, error) {
		if prompt == slotsPrompt {
			h.slotQuestions = append(h.slotQuestions, text)
			return h.slotAnswer, nil
		}
		h.hubQuestions = append(h.hubQuestions, text)
		return h.hubAnswer, nil
	}
	return h
}

// recordPendingFrom records at h the offer sender makes for h, as discovery would, and returns it.
func (h *harness) recordPendingFrom(t *testing.T, sender *harness, mode peerengine.Mode, hubs ...peerengine.OfferHub) peerengine.Offer {
	t.Helper()
	offer, err := peerengine.BuildOffer(sender.dirs, peerengine.OfferRequest{Machine: sender.name, Peer: h.name, Mode: mode, Hubs: hubs})
	if err != nil {
		t.Fatal(err)
	}
	if err := peerengine.RecordPending(h.dirs, offer, peerengine.PendingSource{Address: "100.64.0.9"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	return offer
}

// pairing is what an approval from a pending offer reports beside the common fields.
type pairing struct {
	PairingCode      string `json:"pairing_code"`
	PinnedReleaseKey string `json:"pinned_release_key"`
	ReleaseNote      string `json:"release_note"`
}

// pairingOf returns the pairing fields in the output of an approve.
func pairingOf(t *testing.T, out string) pairing {
	t.Helper()
	var envelope struct {
		Peer pairing `json:"peer"`
	}
	if err := json.Unmarshal([]byte(out), &envelope); err != nil {
		t.Fatalf("approve output %q is not JSON: %v", out, err)
	}
	return envelope.Peer
}

// pairingCodeShape matches a pairing code: 26 base32 characters in groups of four.
var pairingCodeShape = regexp.MustCompile(`^[A-Z2-7]{4}( [A-Z2-7]{4}){5} [A-Z2-7]{2}$`)

// run runs `lym peer <args>` and returns the exit code and output.
func (h *harness) run(t *testing.T, args ...string) (int, string) {
	t.Helper()
	var out bytes.Buffer
	code := clihelp.ExecuteIn(newCommand(h.d), t.TempDir(), &out, args)
	return code, out.String()
}

// offerToken returns the token the machine hands peer, taken from the envelope's offer field.
func (h *harness) offerToken(t *testing.T, peer string, extra ...string) string {
	t.Helper()
	code, out := h.run(t, append([]string{"offer", peer}, extra...)...)
	if code != 0 {
		t.Fatalf("offer exit = %d, output %q; want 0", code, out)
	}
	_, after, found := strings.Cut(out, `"offer":"`)
	if !found {
		t.Fatalf("offer output %q; want an offer field", out)
	}
	token, _, _ := strings.Cut(after, `"`)
	return token
}

// approvedPool is the pool report an approve prints.
type approvedPool struct {
	PoolSlots    int    `json:"pool_slots"`
	DefaultSlots int    `json:"default_slots"`
	Threads      int    `json:"threads"`
	PoolNote     string `json:"pool_note"`
}

// approvedPoolOf returns the pool report in the output of an approve.
func approvedPoolOf(t *testing.T, out string) approvedPool {
	t.Helper()
	var envelope struct {
		Peer approvedPool `json:"peer"`
	}
	if err := json.Unmarshal([]byte(out), &envelope); err != nil {
		t.Fatalf("approve output %q is not JSON: %v", out, err)
	}
	return envelope.Peer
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

	t.Run("a granting verb under a strand or in a tent is refused and leaves the record unchanged", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name   string
			args   []string
			tent   bool
			strand string
		}{
			{"approve under a strand", []string{"approve", "septim", "--hubs", peerHub}, false, "weaver-1"},
			{"approve in a tent", []string{"approve", "septim", "--hubs", peerHub}, true, ""},
			{"approve with no hubs under a strand", []string{"approve", "septim"}, false, "weaver-1"},
			{"approve with no hubs in a tent", []string{"approve", "septim"}, true, ""},
			{"slots under a strand", []string{"slots", "septim", "4"}, false, "weaver-1"},
			{"slots with --yes in a tent", []string{"slots", "septim", "4", "--yes"}, true, ""},
			{"serve on under a strand", []string{"serve", "on"}, false, "weaver-1"},
			{"serve on in a tent", []string{"serve", "on"}, true, ""},
			{"keep-off under a strand", []string{"keep-off", "all"}, false, "weaver-1"},
			{"keep-off in a tent", []string{"keep-off", "all"}, true, ""},
			{"keep-off remove under a strand", []string{"keep-off", "all", "--remove"}, false, "weaver-1"},
			{"keep-off remove in a tent", []string{"keep-off", "all", "--remove"}, true, ""},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h := newHarness(t, "neve", false)
				h.d.inTent = func() bool { return tt.tent }
				h.d.strandName = func() string { return tt.strand }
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

	t.Run("an offer then an approval makes the peer listed, and a revoke on a farm-user machine drops it with its key note", func(t *testing.T) {
		t.Parallel()
		septim := newHarness(t, "septim", true)
		septim.d.liveHubs = func() ([]linkedHub, error) {
			packages := gateslot.Config{
				Scoper: "go", Languages: langtable.Shipped(), Farm: gateslot.FarmConfig{Packages: []string{"git", "libssl-dev"}},
			}.OfferPackages()
			return []linkedHub{{Enabled: true, Peers: []string{"neve"}, Origin: peerHub, Packages: packages}}, nil
		}
		token := septim.offerToken(t, "neve", "--ssh", farmSSH)
		neve := newHarness(t, "neve", true)
		neveToken := neve.offerToken(t, "septim", "--ssh", neveSSH)
		neve.recordPendingFrom(t, septim, peerengine.ModeFarmUser)

		code, out := neve.run(t, "approve", "septim", "--offer", token, "--hubs", peerHub)
		if code != 0 || !strings.Contains(out, "lym peer start") {
			t.Fatalf("approve exit = %d, output %q; want 0 with a note naming `lym peer start`", code, out)
		}
		if left, err := peerengine.PendingOffers(neve.dirs, "septim", time.Now()); err != nil || len(left) != 0 {
			t.Errorf("pending offers after the approval by token = %v, %v; want none", left, err)
		}
		wantHubs := []string{peerHub, "git libssl-dev"}
		if got := neve.record(t).Peers[0].Hubs[0]; got.Origin != wantHubs[0] || strings.Join(got.Packages, " ") != wantHubs[1] {
			t.Errorf("approved hub = %q with packages %q; want %q with packages %q", got.Origin, got.Packages, wantHubs[0], wantHubs[1])
		}
		if shown := pairingOf(t, out).PairingCode; len(neve.asked) != 1 || shown == "" || !strings.Contains(neve.asked[0], shown) {
			t.Errorf("approve --offer asked %q with pairing_code %q; want one question that shows the code", neve.asked, shown)
		}
		if code, out := septim.run(t, "approve", "neve", "--offer", neveToken, "--hubs", peerHub); code != 0 {
			t.Fatalf("approve of neve exit = %d, output %q; want 0", code, out)
		}
		if code, out := septim.run(t, "list"); code != 0 || !strings.Contains(out, "neve") || !strings.Contains(out, "approved here") {
			t.Errorf("list at septim exit = %d, output %q; want it to name neve as approved here", code, out)
		}
		// A cap of 1 under 4 threads: the default count is 1 and the pool needs no note.
		if got, want := approvedPoolOf(t, out), (approvedPool{PoolSlots: 1, DefaultSlots: 1, Threads: 4}); got != want {
			t.Errorf("approve pool report = %+v; want %+v", got, want)
		}
		if err := peerservice.RecordMeeting(neve.dirs, peerservice.Meeting{Machine: "septim", Approves: true, Linked: true, Mail: true}); err != nil {
			t.Fatalf("RecordMeeting() = %v", err)
		}
		code, out = neve.run(t, "list")
		if code != 0 || !strings.Contains(out, "septim") || !strings.Contains(out, `"link":"approved here","linked":true,"mail":true`) {
			t.Errorf("list exit = %d, output %q; want it to name septim as approved here, linked and taking mail", code, out)
		}

		code, out = neve.run(t, "revoke", "septim")
		if code != 0 || !strings.Contains(out, "parked") || !strings.Contains(out, "lym peer start") || strings.Contains(out, "authorized_keys") {
			t.Errorf("revoke exit = %d, output %q; want it to say the ports stay parked and name `lym peer start`", code, out)
		}
		code, out = neve.run(t, "list")
		if code != 0 || strings.Contains(out, "approved here") {
			t.Errorf("list after revoke exit = %d, output %q; want the peer no longer approved", code, out)
		}

		code, out = neve.run(t, "approve", "septim", "--offer", token, "--hubs", peerHub, "--slots", "5")
		if code != 0 {
			t.Fatalf("approve after a revoke exit = %d, output %q; want 0", code, out)
		}
		// A cap of 5 passes the 4 threads: the pool is named in a note and still approved.
		if got := approvedPoolOf(t, out); got.PoolSlots != 5 || got.Threads != 4 || !strings.Contains(got.PoolNote, "sum to 5") {
			t.Errorf("approve of a cap above the threads pool report = %+v; want a pool of 5 over 4 threads with a note", got)
		}
		code, out = neve.run(t, "list")
		if code != 0 || !strings.Contains(out, "approved here") || strings.Contains(out, "revoked") {
			t.Errorf("list after a second approval exit = %d, output %q; want septim as approved alone", code, out)
		}
	})

	t.Run("an approval from a pending offer shows the code, hubs and packages, and one yes records them with the relay key line", func(t *testing.T) {
		t.Parallel()
		neve := newHarness(t, "neve", false)
		septim := newHarness(t, "septim", false)
		neve.recordPendingFrom(t, septim, peerengine.ModeOwnUser, peerengine.OfferHub{Origin: peerHub, Packages: []string{"git", "libssl-dev"}})

		code, out := neve.run(t, "approve", "septim", "--slots", "2")

		if code != 0 {
			t.Fatalf("approve exit = %d, output %q; want 0", code, out)
		}
		shown := pairingOf(t, out).PairingCode
		if !pairingCodeShape.MatchString(shown) {
			t.Errorf("pairing_code = %q; want 26 characters in groups of four", shown)
		}
		if len(neve.asked) != 1 {
			t.Fatalf("approve asked %q; want one question", neve.asked)
		}
		for _, want := range []string{shown, peerHub, "git, libssl-dev"} {
			if !strings.Contains(neve.asked[0], want) {
				t.Errorf("the question %q; want it to hold %q", neve.asked[0], want)
			}
		}
		peer := neve.record(t).Peers[0]
		if len(peer.Hubs) != 1 || peer.Hubs[0].Origin != peerHub || strings.Join(peer.Hubs[0].Packages, " ") != "git libssl-dev" || peer.Slots != 2 {
			t.Errorf("approved peer = %+v; want the hub %s with git and libssl-dev, and 2 slots", peer, peerHub)
		}
		keys, err := os.ReadFile(neve.dirs.AuthorizedKeys)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(keys), "peer link septim") {
			t.Errorf("authorized keys %q; want the relay key line of septim", keys)
		}
		if left, err := peerengine.PendingOffers(neve.dirs, "septim", time.Now()); err != nil || len(left) != 0 {
			t.Errorf("pending offers after the approval = %v, %v; want none", left, err)
		}
	})

	t.Run("a plain yes on a new offer keeps the accepted hubs, and a padded --hubs value shows its packages", func(t *testing.T) {
		t.Parallel()
		const otherHub = "git@example.com:org/other.git"
		neve := newHarness(t, "neve", false)
		septim := newHarness(t, "septim", false)
		hubPackages := func() map[string]string {
			packages := map[string]string{}
			for _, hub := range neve.record(t).Peers[0].Hubs {
				packages[hub.Origin] = strings.Join(hub.Packages, " ")
			}
			return packages
		}
		neve.recordPendingFrom(t, septim, peerengine.ModeOwnUser, peerengine.OfferHub{Origin: peerHub, Packages: []string{"git"}})
		if code, out := neve.run(t, "approve", "septim"); code != 0 {
			t.Fatalf("first approve exit = %d, output %q; want 0", code, out)
		}

		neve.recordPendingFrom(t, septim, peerengine.ModeOwnUser, peerengine.OfferHub{Origin: otherHub, Packages: []string{"jq"}})
		if code, out := neve.run(t, "approve", "septim"); code != 0 {
			t.Fatalf("plain approve exit = %d, output %q; want 0", code, out)
		}
		if diff := cmp.Diff(map[string]string{peerHub: "git", otherHub: "jq"}, hubPackages()); diff != "" {
			t.Errorf("accepted hubs after a plain yes mismatch (-want +got):\n%s", diff)
		}
		if shown := neve.asked[1]; !strings.Contains(shown, peerHub+": git (accepted before") || strings.Contains(shown, "stops accepting") {
			t.Errorf("the question %q; want the kept hub with its packages, marked as accepted before, and no hub it stops accepting", shown)
		}

		neve.recordPendingFrom(t, septim, peerengine.ModeOwnUser, peerengine.OfferHub{Origin: otherHub, Packages: []string{"jq"}})
		if code, out := neve.run(t, "approve", "septim", "--hubs", " "+otherHub+" "); code != 0 {
			t.Fatalf("padded approve exit = %d, output %q; want 0", code, out)
		}
		if diff := cmp.Diff(map[string]string{otherHub: "jq"}, hubPackages()); diff != "" {
			t.Errorf("accepted hubs after a padded --hubs mismatch (-want +got):\n%s", diff)
		}
		if shown := neve.asked[2]; !strings.Contains(shown, otherHub+": jq") || !strings.Contains(shown, "stops accepting work for: "+peerHub) {
			t.Errorf("the question %q; want the padded hub with its packages and the hub it stops accepting", shown)
		}
	})

	t.Run("a token approval by a machine that trusts no release key and a token that names none says no release travels", func(t *testing.T) {
		t.Parallel()
		neve := newHarness(t, "neve", false)
		septim := newHarness(t, "septim", false)
		for _, machine := range []*harness{neve, septim} {
			if err := os.Remove(filepath.Join(machine.dirs.Release.Credential, netdirs.ReleaseKeyFileName)); err != nil {
				t.Fatal(err)
			}
		}

		code, out := neve.run(t, "approve", "septim", "--offer", septim.offerToken(t, "neve"), "--hubs", peerHub)

		if code != 0 || !strings.Contains(pairingOf(t, out).ReleaseNote, "neither machine trusts a release key") {
			t.Errorf("approve exit = %d, output %q; want 0 with a release note naming that neither machine trusts a key", code, out)
		}
	})

	t.Run("two machines approve each other from their pending offers and show one code", func(t *testing.T) {
		t.Parallel()
		neve := newHarness(t, "neve", false)
		septim := newHarness(t, "septim", false)
		neve.recordPendingFrom(t, septim, peerengine.ModeOwnUser)
		septim.recordPendingFrom(t, neve, peerengine.ModeOwnUser)

		_, neveOut := neve.run(t, "approve", "septim", "--hubs", peerHub)
		_, septimOut := septim.run(t, "approve", "neve", "--hubs", peerHub)

		if neveCode, septimCode := pairingOf(t, neveOut).PairingCode, pairingOf(t, septimOut).PairingCode; neveCode == "" || neveCode != septimCode {
			t.Errorf("pairing codes = %q and %q; want one code, shown on both machines", neveCode, septimCode)
		}
	})

	t.Run("a machine trusting no release key pins the peer's on the yes and keeps the code the other machine shows", func(t *testing.T) {
		t.Parallel()
		neve := newHarness(t, "neve", false)
		if err := os.Remove(filepath.Join(neve.dirs.Release.Credential, netdirs.ReleaseKeyFileName)); err != nil {
			t.Fatal(err)
		}
		septim := newHarness(t, "septim", false)
		offered := neve.recordPendingFrom(t, septim, peerengine.ModeOwnUser)
		septim.recordPendingFrom(t, neve, peerengine.ModeOwnUser)

		code, neveOut := neve.run(t, "approve", "septim", "--hubs", peerHub)

		if code != 0 || offered.ReleaseKey == "" || pairingOf(t, neveOut).PinnedReleaseKey != offered.ReleaseKey {
			t.Fatalf("approve exit = %d, output %q; want 0 naming the pinned key %q", code, neveOut, offered.ReleaseKey)
		}
		if !strings.Contains(neve.asked[0], offered.ReleaseKey) || !strings.Contains(neve.asked[0], "the same yes pins") {
			t.Errorf("the question %q; want the peer's release key and that the yes pins it", neve.asked[0])
		}
		if _, trusting, err := lymrelease.Trusted(neve.dirs.Release); err != nil || !trusting {
			t.Errorf("Trusted() = %v, %v after the yes; want a trusted key", trusting, err)
		}
		_, septimOut := septim.run(t, "approve", "neve", "--hubs", peerHub)
		if got, want := pairingOf(t, septimOut).PairingCode, pairingOf(t, neveOut).PairingCode; got != want {
			t.Errorf("the second machine's code = %q; want the first's %q", got, want)
		}
	})

	t.Run("an approval from a pending offer that is not answered yes, has no terminal, finds two offers or admits no hub changes nothing", func(t *testing.T) {
		t.Parallel()
		hub := peerengine.OfferHub{Origin: peerHub, Packages: []string{"git"}}
		tests := []struct {
			name       string
			args       []string
			offerHubs  []peerengine.OfferHub
			hubAnswer  string
			slotAnswer string
			noTerm     bool
			answer     bool
			twoOffers  bool
			want       string
			wantAsked  int
			// otherToken passes, as --offer, the token of a machine other than the named peer.
			otherToken bool
		}{
			{"ANoAnswer", []string{"--hubs", peerHub}, nil, "", "", false, false, false, "nothing changed", 1, false},
			{"NoTerminalAndNoHubsOrSlots", nil, []peerengine.OfferHub{hub}, "", "", true, true, false,
				"naming --hubs \\u003corigin\\u003e[,\\u003corigin\\u003e...] and --slots \\u003ccount\\u003e or answering its questions", 0, false},
			{"NoTerminalAndNoSlots", []string{"--hubs", peerHub}, nil, "", "", true, true, false,
				"in a terminal, naming --slots \\u003ccount\\u003e or answering", 0, false},
			{"TwoPendingOffers", []string{"--hubs", peerHub}, nil, "", "", false, true, true, "--offer", 0, false},
			{"AnOfferOfNoHubAndNoHubs", nil, nil, "", "", false, true, false,
				"with no hub to run work for; way forward: name the hubs to admit with --hubs", 0, false},
			{"AHubAnswerOffTheList", nil, []peerengine.OfferHub{hub}, "1,3", "", false, true, false, "names no hub of the list", 0, false},
			{"ASlotAnswerThatIsNoCount", []string{"--hubs", peerHub}, nil, "", "0", false, true, false, "is no slot count of 1 or more", 0, false},
			{"ATokenOfAnotherMachine", []string{"--hubs", peerHub}, nil, "", "", false, true, false, "comes from machine twin, not septim", 0, true},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				neve := newHarness(t, "neve", false)
				neve.answer = tt.answer
				neve.hubAnswer = tt.hubAnswer
				neve.slotAnswer = tt.slotAnswer
				neve.d.terminal = func() bool { return !tt.noTerm }
				held := 1
				neve.recordPendingFrom(t, newHarness(t, "septim", false), peerengine.ModeOwnUser, tt.offerHubs...)
				if tt.twoOffers {
					neve.recordPendingFrom(t, newHarness(t, "septim", false), peerengine.ModeOwnUser)
					held = 2
				}

				args := append([]string{"approve", "septim"}, tt.args...)
				if tt.otherToken {
					args = append(args, "--offer", newHarness(t, "twin", false).offerToken(t, "neve"))
				}

				code, out := neve.run(t, args...)

				if code == 0 || !strings.Contains(out, tt.want) {
					t.Errorf("approve exit = %d, output %q; want a refusal naming %q", code, out, tt.want)
				}
				if len(neve.asked) != tt.wantAsked {
					t.Errorf("approve asked %d questions; want %d", len(neve.asked), tt.wantAsked)
				}
				if diff := cmp.Diff(peerengine.Record{}, neve.record(t)); diff != "" {
					t.Errorf("record after the refusal mismatch (-want +got):\n%s", diff)
				}
				if left, err := peerengine.PendingOffers(neve.dirs, "septim", time.Now()); err != nil || len(left) != held {
					t.Errorf("pending offers after the refusal = %d, %v; want the %d kept", len(left), err, held)
				}
			})
		}
	})

	t.Run("an approval with no --hubs or --slots asks for both, and a re-approve shows the code and offers the slot capacity", func(t *testing.T) {
		t.Parallel()
		const otherHub = "git@example.com:org/other.git"
		neve := newHarness(t, "neve", false)
		septim := newHarness(t, "septim", false)
		neve.recordPendingFrom(t, septim, peerengine.ModeOwnUser,
			peerengine.OfferHub{Origin: peerHub, Packages: []string{"git"}}, peerengine.OfferHub{Origin: otherHub, Packages: []string{"jq"}})
		neve.hubAnswer = "2"
		neve.slotAnswer = " 2 "

		code, out := neve.run(t, "approve", "septim")

		if code != 0 {
			t.Fatalf("approve exit = %d, output %q; want 0", code, out)
		}
		firstCode := pairingOf(t, out).PairingCode
		// A machine with no live hub offers the thread default, 1 under the harness's 4 threads.
		wantSlotQuestion := "Slots: septim's runs may take at most 1 at once, from two per 16 of this machine's hardware threads.\n"
		if len(neve.slotQuestions) != 1 || neve.slotQuestions[0] != wantSlotQuestion {
			t.Errorf("slot questions = %q; want one, %q", neve.slotQuestions, wantSlotQuestion)
		}
		if got := neve.record(t).Peers[0].Slots; got != 2 {
			t.Errorf("approved peer slots = %d; want the 2 the operator typed", got)
		}
		wantQuestion := "Which hubs may septim run work for on this machine?\n  1. " + peerHub + " (default)\n  2. " + otherHub + " (default)\n"
		if len(neve.hubQuestions) != 1 || neve.hubQuestions[0] != wantQuestion {
			t.Errorf("hub questions = %q; want one, %q", neve.hubQuestions, wantQuestion)
		}
		peer := neve.record(t).Peers[0]
		if len(peer.Hubs) != 1 || peer.Hubs[0].Origin != otherHub || len(peer.Declined) != 1 || peer.Declined[0].Origin != peerHub {
			t.Errorf("approved peer = %+v; want %s admitted and %s declined", peer, otherHub, peerHub)
		}

		neve.hubAnswer, neve.slotAnswer = "", ""
		neve.d.liveHubs = func() ([]linkedHub, error) { return []linkedHub{{Slots: 6}, {Slots: 3, RetiredFarmSlots: 8}}, nil }
		code, out = neve.run(t, "approve", "septim")

		if code != 0 {
			t.Fatalf("re-approve exit = %d, output %q; want 0", code, out)
		}
		if got := pairingOf(t, out).PairingCode; got != firstCode || len(neve.asked) != 2 || !strings.Contains(neve.asked[1], firstCode) {
			t.Errorf("re-approve pairing_code = %q, asked %q; want a second question showing the first approval's code %q", got, neve.asked, firstCode)
		}
		wantReSlotQuestion := "Slots: septim's runs may take at most 8 at once, from the retired gate.farm.slots this machine's farm ran on.\n"
		if len(neve.slotQuestions) != 2 || neve.slotQuestions[1] != wantReSlotQuestion {
			t.Errorf("re-approve slot questions = %q; want the second %q", neve.slotQuestions, wantReSlotQuestion)
		}
		wantReQuestion := "Which hubs may septim run work for on this machine?\n  1. " + otherHub + " (default)\n  2. " + peerHub + "\n"
		if len(neve.hubQuestions) != 2 || neve.hubQuestions[1] != wantReQuestion {
			t.Errorf("re-approve hub questions = %q; want the second %q", neve.hubQuestions, wantReQuestion)
		}
		peer = neve.record(t).Peers[0]
		if len(peer.Hubs) != 1 || peer.Hubs[0].Origin != otherHub || peer.Slots != 8 {
			t.Errorf("re-approved peer = %+v; want %s kept at the 8 slots Enter took", peer, otherHub)
		}
		if got := approvedPoolOf(t, out); got.DefaultSlots != 8 || got.PoolSlots != 8 {
			t.Errorf("re-approve pool report = %+v; want a default and a pool of 8", got)
		}

		// With no retired count the largest gate.slots is offered, and a declined hub comes back with its packages.
		neve.hubAnswer = "2"
		neve.d.liveHubs = func() ([]linkedHub, error) { return []linkedHub{{Slots: 6}, {Slots: 3}}, nil }
		code, out = neve.run(t, "approve", "septim")

		if code != 0 {
			t.Fatalf("re-approve of a declined hub exit = %d, output %q; want 0", code, out)
		}
		wantSlotsQuestion := "Slots: septim's runs may take at most 6 at once, from the largest gate.slots of this machine's live hubs.\n"
		if len(neve.slotQuestions) != 3 || neve.slotQuestions[2] != wantSlotsQuestion {
			t.Errorf("slot questions = %q; want the third %q", neve.slotQuestions, wantSlotsQuestion)
		}
		peer = neve.record(t).Peers[0]
		if len(peer.Hubs) != 1 || peer.Hubs[0].Origin != peerHub || strings.Join(peer.Hubs[0].Packages, " ") != "git" || peer.Slots != 6 {
			t.Errorf("re-approved peer = %+v; want %s with git, and 6 slots", peer, peerHub)
		}
		if len(neve.asked) != 3 || !strings.Contains(neve.asked[2], peerHub+": git") {
			t.Errorf("questions = %q; want the third to name git for %s", neve.asked, peerHub)
		}

		// A given --slots needs no capacity, so unreadable live hubs refuse nothing.
		neve.hubAnswer = ""
		neve.d.liveHubs = func() ([]linkedHub, error) { return nil, errors.New("hubs unread") }
		code, out = neve.run(t, "approve", "septim", "--slots", "3")

		if code != 0 || strings.Contains(out, "default_slots") || neve.record(t).Peers[0].Slots != 3 {
			t.Errorf("approve --slots with unreadable hubs exit = %d, output %q; want 0, 3 slots and no default_slots", code, out)
		}

		// The engine takes an empty hub set, which leaves the peer approved with declined hubs alone.
		if _, _, err := peerengine.Approve(neve.dirs, peerengine.Approval{Machine: "neve", Peer: "septim"}); err != nil {
			t.Fatal(err)
		}
		before := neve.record(t)
		code, out = neve.run(t, "approve", "septim", "--slots", "3")

		if code == 0 || !strings.Contains(out, "with no hub to run work for; way forward: name the hubs to admit with --hubs") {
			t.Errorf("re-approve that admits no hub exit = %d, output %q; want a refusal naming --hubs", code, out)
		}
		if diff := cmp.Diff(before, neve.record(t)); diff != "" {
			t.Errorf("record after the refusal mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("slots changes only an approved peer's cap after a yes or with --yes, and refuses what it may not change", func(t *testing.T) {
		t.Parallel()
		neve := newHarness(t, "neve", false)
		neve.recordPendingFrom(t, newHarness(t, "septim", false), peerengine.ModeOwnUser, peerengine.OfferHub{Origin: peerHub, Packages: []string{"git"}})
		if code, out := neve.run(t, "approve", "septim", "--slots", "2"); code != 0 {
			t.Fatalf("approve exit = %d, output %q; want 0", code, out)
		}
		approved := neve.record(t)
		keys, err := os.ReadFile(neve.dirs.AuthorizedKeys)
		if err != nil {
			t.Fatal(err)
		}

		neve.d.terminal = func() bool { return false }
		code, out := neve.run(t, "approve", "septim", "--hubs", peerHub, "--slots", "6")
		if code == 0 || !strings.Contains(out, "is approved already, so to change its slot cap alone run `lym peer slots septim 6`") {
			t.Errorf("approve with no terminal exit = %d, output %q; want a refusal naming `lym peer slots septim 6`", code, out)
		}
		// Each of these asks for more than a cap change, or for none, so the refusal stays without the slots verb.
		notCapOnly := []struct {
			name string
			args []string
		}{
			{"OtherHubs", []string{"approve", "septim", "--hubs", "git@example.com:org/other.git", "--slots", "6"}},
			{"TheCapAlreadyHeld", []string{"approve", "septim", "--slots", "2"}},
			{"AnUnapprovedPeer", []string{"approve", "twin", "--slots", "6"}},
		}
		for _, tt := range notCapOnly {
			code, out := neve.run(t, tt.args...)
			if code == 0 || strings.Contains(out, "lym peer slots") {
				t.Errorf("%s: %v exit = %d, output %q; want a refusal that leaves out `lym peer slots`", tt.name, tt.args, code, out)
			}
		}
		refusals := []struct {
			name     string
			args     []string
			terminal bool
			want     string
		}{
			{"NoTerminalAndNoYes", []string{"slots", "septim", "6"}, false, "pass --yes from a shell outside any lym session"},
			{"ACountBelowOne", []string{"slots", "septim", "0", "--yes"}, false, `the slot count \"0\" is no whole number of 1 or more`},
			{"AnUnapprovedPeer", []string{"slots", "twin", "3", "--yes"}, false, "approve it with `lym peer approve twin`"},
			{"ANoAnswer", []string{"slots", "septim", "6"}, true, "the answer was not yes, so nothing changed"},
		}
		neve.answer = false
		for _, tt := range refusals {
			neve.d.terminal = func() bool { return tt.terminal }
			code, out := neve.run(t, tt.args...)
			if code == 0 || !strings.Contains(out, tt.want) {
				t.Errorf("%s: %v exit = %d, output %q; want a refusal naming %q", tt.name, tt.args, code, out, tt.want)
			}
			if diff := cmp.Diff(approved, neve.record(t)); diff != "" {
				t.Errorf("%s: record after the refusal mismatch (-want +got):\n%s", tt.name, diff)
			}
		}

		neve.answer = true
		code, out = neve.run(t, "slots", "septim", "6")
		if code != 0 {
			t.Fatalf("slots exit = %d, output %q; want 0", code, out)
		}
		question := neve.asked[len(neve.asked)-1]
		for _, want := range []string{"Slots: from 2 to 6 runs at once.", "the approved peers' slots sum from 2 to 6, on 4 hardware threads."} {
			if !strings.Contains(question, want) {
				t.Errorf("the question %q; want it to hold %q", question, want)
			}
		}
		want := approved
		want.Peers = []peerengine.Peer{approved.Peers[0]}
		want.Peers[0].Slots = 6
		if diff := cmp.Diff(want, neve.record(t)); diff != "" {
			t.Errorf("record after slots mismatch (-want +got):\n%s", diff)
		}
		// A cap of 6 passes the 4 threads: the pool is named in a note and still set.
		if got := approvedPoolOf(t, out); got.PoolSlots != 6 || got.Threads != 4 || !strings.Contains(got.PoolNote, "sum to 6") {
			t.Errorf("slots pool report = %+v; want a pool of 6 over 4 threads with a note", got)
		}
		if after, err := os.ReadFile(neve.dirs.AuthorizedKeys); err != nil || string(after) != string(keys) {
			t.Errorf("authorized keys after slots = %q, %v; want them unchanged, %q", after, err, keys)
		}

		asked := len(neve.asked)
		neve.d.terminal = func() bool { return false }
		if code, out := neve.run(t, "slots", "septim", "3", "--yes"); code != 0 || len(neve.asked) != asked || neve.record(t).Peers[0].Slots != 3 {
			t.Errorf("slots --yes with no terminal exit = %d, output %q, %d new questions; want 0, no question and 3 slots",
				code, out, len(neve.asked)-asked)
		}
	})

	t.Run("list in a hub whose farm destination several peers match names gate.farm.peers", func(t *testing.T) {
		t.Parallel()
		neve := newHarness(t, "neve", false)
		for _, name := range []string{"septim", "twin"} {
			token := newHarness(t, name, true).offerToken(t, "neve", "--ssh", farmSSH)
			if code, out := neve.run(t, "approve", name, "--offer", token, "--hubs", peerHub); code != 0 {
				t.Fatalf("approve %s exit = %d, output %q; want 0", name, code, out)
			}
		}
		neve.d.hubFarm = func(string) (hubFarm, bool, error) { return hubFarm{SSH: farmSSH}, true, nil }

		code, out := neve.run(t, "list")

		if code != 0 || !strings.Contains(out, "matches several approved peers") {
			t.Errorf("list exit = %d, output %q; want it to say several peers match", code, out)
		}
	})

	t.Run("approve and revoke keep an own-user peer's relay key line in the authorized keys and leave a foreign line", func(t *testing.T) {
		t.Parallel()
		neve := newHarness(t, "neve", false)
		ownUserOffer := func() string {
			septim := newHarness(t, "septim", false)
			if code, out := septim.run(t, "serve", "on", "--own-user"); code != 0 {
				t.Fatalf("serve on --own-user exit = %d, output %q; want 0", code, out)
			}
			septim.startServing(t)
			return septim.offerToken(t, "neve")
		}
		farmUserOffer := func() string { return newHarness(t, "septim", true).offerToken(t, "neve", "--ssh", farmSSH) }
		approve := func(token string) {
			t.Helper()
			if code, out := neve.run(t, "approve", "septim", "--offer", token, "--hubs", peerHub); code != 0 {
				t.Fatalf("approve exit = %d, output %q; want 0", code, out)
			}
		}
		// wantKeys is the authorized keys file while septim is approved with an own-user offer.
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

		approve(ownUserOffer())
		checkKeys("an own-user approval", wantKeys())

		code, out := neve.run(t, "serve", "on", "--own-user")
		var envelope struct {
			Peer struct {
				Note string `json:"note"`
			} `json:"peer"`
		}
		if err := json.Unmarshal([]byte(out), &envelope); err != nil {
			t.Fatalf("serve on --own-user output %q is not JSON: %v", out, err)
		}
		note := envelope.Peer.Note
		if code != 0 || !strings.Contains(note, "`lym peer offer septim`") || !strings.Contains(note, "`lym peer approve neve --offer <token>`") {
			t.Errorf("serve on --own-user exit = %d, note %q; want a note naming the fresh offer of septim", code, note)
		}
		if !strings.Contains(note, "first run `lym peer start` here") {
			t.Errorf("serve on --own-user with no recorded port noted %q; want `lym peer start` named ahead of the offer", note)
		}

		approve(farmUserOffer())
		checkKeys("an approval of a farm-user offer", foreignKeyLine)

		approve(ownUserOffer())
		checkKeys("an own-user approval again", wantKeys())

		if code, out := neve.run(t, "revoke", "septim"); code != 0 {
			t.Fatalf("revoke exit = %d, output %q; want 0", code, out)
		}
		checkKeys("a revoke", foreignKeyLine)
	})

	t.Run("an offer of a destination with a port and no scheme is refused naming the ssh form", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, "septim", false)
		code, out := h.run(t, "offer", "neve", "--ssh", "lymfarm@septim.lan:2222")
		if code == 0 || !strings.Contains(out, "ssh://lymfarm@septim.lan:2222") {
			t.Errorf("offer exit = %d, output %q; want a refusal naming the ssh:// form", code, out)
		}
	})

	t.Run("an own-user machine's offer names the operator's user at its address and port only while an sshd answers", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name    string
			answers bool
			want    string
		}{
			{"AnSSHDAnswers", true, "ssh://operator@" + harnessAddress + ":22"},
			{"NoSSHDAnswers", false, ""},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h := newHarness(t, "septim", false)
				h.startServing(t)
				h.d.sshdAnswers = func(string) bool { return tt.answers }
				offer, err := peerengine.ReadOffer(h.offerToken(t, "neve"))
				if err != nil {
					t.Fatal(err)
				}
				if offer.SSH != tt.want || offer.SSHUser != "" {
					t.Errorf("offer destination = %q, user %q; want %q and no user", offer.SSH, offer.SSHUser, tt.want)
				}
			})
		}
	})

	t.Run("a WSL distribution's offer names no host and its note names --ssh", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, "septim", true)
		h.d.wsl = func() (string, bool) { return "Ubuntu-24.04", true }
		if code, got := h.start(t); code != 0 {
			t.Fatalf("start exit = %d, error %q; want 0", code, got.Error)
		}

		code, out := h.run(t, "offer", "neve")

		var envelope struct {
			Peer struct {
				Offer string `json:"offer"`
				Note  string `json:"note"`
			} `json:"peer"`
		}
		if err := json.Unmarshal([]byte(out), &envelope); err != nil || code != 0 {
			t.Fatalf("offer exit = %d, output %q, error %v; want a JSON envelope", code, out, err)
		}
		offer, err := peerengine.ReadOffer(envelope.Peer.Offer)
		if err != nil {
			t.Fatal(err)
		}
		if offer.SSH != "" || offer.SSHUser != "lymfarm" || offer.SSHPort != "2222" || !strings.Contains(envelope.Peer.Note, "--ssh") {
			t.Errorf("offer = %q, %q, %q, note %q; want no host, lymfarm at 2222 and a note naming --ssh",
				offer.SSH, offer.SSHUser, offer.SSHPort, envelope.Peer.Note)
		}
	})

	t.Run("an offer names the hubs that admit the peer with their packages", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			row  string
			want []string
		}{
			{"ARowWithNoSystemPackages", "go", []string{"git", "libssl-dev"}},
			{"ARowWithSystemPackages", "dotnet", []string{"git", "libssl-dev", "libunwind8", "libicu-dev"}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h := newHarness(t, "septim", false)
				packages := gateslot.Config{
					Scoper: tt.row, Languages: langtable.Shipped(),
					Farm: gateslot.FarmConfig{Packages: []string{"git", "libssl-dev"}},
				}.OfferPackages()
				h.d.liveHubs = func() ([]linkedHub, error) {
					return []linkedHub{
						{Enabled: true, Peers: []string{"neve"}, Origin: peerHub, Packages: packages},
						{Enabled: true, Peers: []string{"twin"}, Origin: "git@example.com:org/twin.git"},
						{Enabled: false, Peers: []string{"neve"}, Origin: "git@example.com:org/off.git"},
					}, nil
				}

				offer, err := peerengine.ReadOffer(h.offerToken(t, "neve"))

				if err != nil {
					t.Fatal(err)
				}
				if diff := cmp.Diff([]peerengine.OfferHub{{Origin: peerHub, Packages: tt.want}}, offer.Hubs); diff != "" {
					t.Errorf("offer hubs mismatch (-want +got):\n%s", diff)
				}
			})
		}
	})

	t.Run("an offer is refused while no port is recorded, and on a farm-user machine at another port", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name     string
			farmUser bool
			ownUser  bool
			started  bool
			args     []string
			want     string
		}{
			{"FarmUserMachineWithNoRecordedPort", true, false, false, nil, "lym peer start"},
			{"OwnUserMachineWithNoRecordedPort", false, true, false, nil, "lym peer start"},
			{"FarmUserMachineAtAnotherPort", true, false, true, []string{"--ssh", "ssh://lymfarm@septim.lan:2200"}, "--ssh-port 2200"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h := newHarness(t, "septim", tt.farmUser)
				if tt.ownUser {
					if code, out := h.run(t, "serve", "on", "--own-user"); code != 0 {
						t.Fatalf("serve on --own-user exit = %d, output %q; want 0", code, out)
					}
				}
				if tt.started {
					h.startServing(t)
				}
				code, out := h.run(t, append([]string{"offer", "neve"}, tt.args...)...)
				if code == 0 || !strings.Contains(out, tt.want) {
					t.Errorf("offer exit = %d, output %q; want a refusal naming %q", code, out, tt.want)
				}
			})
		}
	})

	t.Run("serve off writes serving_off to the policy file", func(t *testing.T) {
		t.Parallel()
		neve := newHarness(t, "neve", true)
		if code, out := neve.run(t, "serve", "off"); code != 0 {
			t.Fatalf("serve off exit = %d, output %q; want 0", code, out)
		}
		policy, err := peerengine.ReadPolicy(neve.dirs.PolicyFile)
		if err != nil {
			t.Fatal(err)
		}
		if !policy.ServingOff {
			t.Errorf("ReadPolicy().ServingOff = false; want true after serve off")
		}
	})

	t.Run("list in a hub names an unapproved peer and an unmatched farm destination with the way forward", func(t *testing.T) {
		t.Parallel()
		neve := newHarness(t, "neve", false)
		neve.d.hubFarm = func(string) (hubFarm, bool, error) {
			return hubFarm{Peers: []string{"osl46"}, SSH: "ssh://lymfarm@farm.lan:2222"}, true, nil
		}
		code, out := neve.run(t, "list")
		want := []string{"osl46", "ssh://lymfarm@farm.lan:2222", "discovery", "lym peer offer", "lym peer approve", "lym peer start"}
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
		token := newHarness(t, "septim", true).offerToken(t, "neve", "--ssh", farmSSH)
		if code, out := neve.run(t, "approve", "septim", "--offer", token, "--hubs", peerHub); code != 0 {
			t.Fatalf("approve exit = %d, output %q; want 0", code, out)
		}
		if code, out := neve.run(t, "keep-off", row); code != 0 || strings.Contains(out, `"note"`) {
			t.Fatalf("keep-off exit = %d, output %q; want 0 with no note, since the policy file took the change", code, out)
		}
		if diff := cmp.Diff([]string{row}, kept("keep-off")); diff != "" {
			t.Errorf("list kept_off after keep-off mismatch (-want +got):\n%s", diff)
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
				hubNamed("eta", func(hub *linkedHub) { hub.Peers = []string{"unapproved"} }),
				hubNamed("theta", func(hub *linkedHub) { hub.FarmLanguage = false }),
			}, nil
		}
		neve.d.localBeams = func(*lymcwd.Location) ([]string, error) { return []string{"", "beam-one"}, nil }
		code, out = neve.run(t, "list")
		for _, want := range []string{
			"hub alpha:", "gate.farm.enabled", "hub beta:", "hub zeta:", "gate.farm.listen", "hub eta:", "hub theta:",
			"the root of hub gamma:", "beam beam-one of hub gamma:", "beam beam-one of hub epsilon:",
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

	t.Run("an offer on a farm-user machine with another user's destination is refused naming the farm user", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, "septim", true)
		code, out := h.run(t, "offer", "neve", "--ssh", "ssh://root@septim.lan:22")
		if code == 0 || !strings.Contains(out, "ssh://"+lymdirs.FarmUserName+"@septim.lan:22") {
			t.Errorf("offer exit = %d, output %q; want a refusal naming the farm user's destination", code, out)
		}
	})
}

func TestPeerLinkRefusesAllButAnApprovedPeersHub(t *testing.T) {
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
		tent       bool
		// want is the whole output when it starts with a brace, and otherwise the text the refusal holds.
		want string
	}{
		{"InsideATent", "septim", "hubs", "c", true, "sshd runs this verb"},
		{"WithNoCommand", "septim", "", "c", false, "are not both set"},
		{"WithNoConnection", "septim", "hubs", "", false, "are not both set"},
		{"AnUnapprovedPeer", "stranger", "hubs", "c", false, "lym peer approve"},
		{"AnotherCommand", "septim", "shell", "c", false, "`hubs` or `hub \\u003cshortname\\u003e`"},
		{"AHubThatIsOff", "septim", "hub beta", "c", false, "lym config gate --set farm.enabled=true"},
		{"AHubThatDoesNotNameThePeer", "septim", "hub gamma", "c", false, "--set 'farm.peers=[twin, septim]'"},
		{"AHubNoLiveEntryNames", "septim", "hub delta", "c", false, "no live hub of this machine has the short name delta"},
		{"HubsListsTheHubThatIsOnAndNamesThePeer", "septim", "hubs", "c", false, `{"ok":true,"peer":{"hubs":["alpha"]}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			septim := newHarness(t, "septim", false)
			neve := newHarness(t, "neve", false)
			token := septim.offerToken(t, "neve")
			if code, out := neve.run(t, "approve", "septim", "--offer", token, "--hubs", peerHub); code != 0 {
				t.Fatalf("approve exit = %d, output %q; want 0", code, out)
			}
			neve.d.inTent = func() bool { return tt.tent }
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
