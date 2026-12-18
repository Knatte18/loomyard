// cli_test.go covers the `lym peer` verbs through the command built over temporary directories.

package peercli

import (
	"bytes"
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
	"github.com/Knatte18/lymnet/peerengine"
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
	dirs peerengine.Dirs
	d    deps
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
	return &harness{dirs: dirs, systemd: systemd, unitDir: unitDir, d: deps{
		dirs:     func() (peerengine.Dirs, error) { return dirs, nil },
		machine:  func() (string, error) { return name, nil },
		farmUser: func() bool { return farmUser },
		wsl:      func() (string, bool) { return "", false },
		operator: func() (string, error) { return "operator", nil },
		tailnet:  func() (string, bool) { return harnessAddress, true },
		hostName: func() (string, error) { return name + ".lan", nil },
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
	}}
}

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
				if diff := cmp.Diff(peerengine.Record{}, h.record(t)); diff != "" {
					t.Errorf("record after the refusal mismatch (-want +got):\n%s", diff)
				}
			})
		}
	})

	t.Run("an offer then an approval makes the peer listed, and a revoke on a farm-user machine drops it with its key note", func(t *testing.T) {
		t.Parallel()
		septim := newHarness(t, "septim", true)
		token := septim.offerToken(t, "neve", "--ssh", farmSSH)
		neve := newHarness(t, "neve", true)
		neve.offerToken(t, "septim", "--ssh", neveSSH)

		code, out := neve.run(t, "approve", "septim", "--offer", token, "--hubs", peerHub)
		if code != 0 || !strings.Contains(out, "lym peer start") {
			t.Fatalf("approve exit = %d, output %q; want 0 with a note naming `lym peer start`", code, out)
		}
		// A cap of 1 under 4 threads: the default count is 1 and the pool needs no note.
		if got, want := approvedPoolOf(t, out), (approvedPool{PoolSlots: 1, DefaultSlots: 1, Threads: 4}); got != want {
			t.Errorf("approve pool report = %+v; want %+v", got, want)
		}
		code, out = neve.run(t, "list")
		if code != 0 || !strings.Contains(out, "septim") || !strings.Contains(out, "approved here") {
			t.Errorf("list exit = %d, output %q; want it to name septim as approved here", code, out)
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

	t.Run("an own-user machine's offer names the operator's user at its address and recorded port", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, "septim", false)
		h.startServing(t)
		offer, err := peerengine.ReadOffer(h.offerToken(t, "neve"))
		if err != nil {
			t.Fatal(err)
		}
		if want := "ssh://operator@" + harnessAddress + ":22"; offer.SSH != want {
			t.Errorf("offer destination = %q; want %q", offer.SSH, want)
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
		want := []string{"osl46", "ssh://lymfarm@farm.lan:2222", "lym machine release trust", "lym peer approve", "lym peer start"}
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
